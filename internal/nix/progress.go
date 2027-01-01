package nix

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/noa-nix/noa/internal/lang"
)

// Numbers from Nix's internal-json log format (src/libutil/logging.hh).
const (
	actCopyPath     = 100
	actFileTransfer = 101
	actCopyPaths    = 103
	actBuilds       = 104
	actBuild        = 105

	resBuildLogLine = 101
	resProgress     = 105
)

// Activity is something Nix is doing right now.
type Activity struct {
	Name  string
	Verb  string
	Start time.Time
}

// Failure is a derivation that did not build.
type Failure struct {
	Drv  string
	Hash *HashMismatch // set if a download had an unexpected hash
	Log  []string
}

// HashMismatch is reported for fixed-output derivations.
type HashMismatch struct{ Specified, Got string }

// Progress is a snapshot of a running build.
type Progress struct {
	Built, Fetched int
	Bytes          int64
	Active         []Activity
}

// Stale are the inputs that did not answer, so that Nix used an old copy.
type Stale struct {
	Silent  []string
	Limited []string // refused by GitHub because of too many requests
	Changed []string // folders with changes that are not committed
}

// Tracker turns the internal-json log of one Nix command into progress.
type Tracker struct {
	mu       sync.Mutex
	now      func() time.Time
	acts     map[uint64]*act
	doneByte int64
	built    int
	fetched  int
	logs     map[string][]string
	Messages []string // errors, without colours
	Other    []string // anything that is not a log event
	Failures []Failure
	Unlocked string // the input because of which Nix did not save the update
	Stale    Stale
	OnSource func(name string) // called for each input that Nix looks up
}

type act struct {
	kind  int
	name  string
	drv   string
	start time.Time
	bytes int64
}

type event struct {
	Action string            `json:"action"`
	ID     uint64            `json:"id"`
	Type   int               `json:"type"`
	Level  int               `json:"level"`
	Msg    string            `json:"msg"`
	Text   string            `json:"text"`
	Fields []json.RawMessage `json:"fields"`
}

// NewTracker returns an empty tracker.
func NewTracker() *Tracker {
	return &Tracker{now: time.Now, acts: map[uint64]*act{}, logs: map[string][]string{}}
}

var (
	ansi        = regexp.MustCompile("\x1b\\[[0-9;]*m")
	source      = regexp.MustCompile(`(?:api\.github\.com/repos/[^/']+/|^fetching Git repository '.*/)([^/']+?)(?:\.git)?(?:/commits/.*)?'$`)
	stale       = regexp.MustCompile(`(?s)^[^']*'([^']+)'.*(?:using cached version|using expired cached ref|continuing with the most recent version)`)
	unlocked    = regexp.MustCompile(`not writing.* lock file .*unlocked input \('([^']+)'\)`)
	repoName    = regexp.MustCompile(`(?:api\.github\.com/repos/[^/]+/|/)([^/]+?)(?:\.git)?(?:/commits/.*)?$`)
	cannotBuild = regexp.MustCompile(`Cannot build '([^']+\.drv)'`)
	mismatchDrv = regexp.MustCompile(`hash mismatch in fixed-output derivation '([^']+)'`)
	mismatch    = regexp.MustCompile(`specified:\s+(\S+)\s+got:\s+(\S+)`)
)

// Line consumes one line of output.
func (t *Tracker) Line(line string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	raw, ok := strings.CutPrefix(line, "@nix ")
	if !ok {
		if s := strings.TrimSpace(line); s != "" {
			t.Other = append(t.Other, s)
		}
		return
	}
	var e event
	if json.Unmarshal([]byte(raw), &e) != nil {
		return
	}
	switch e.Action {
	case "start":
		t.start(e)
	case "stop":
		if a := t.acts[e.ID]; a != nil && a.kind == actFileTransfer {
			t.doneByte += a.bytes
		}
		delete(t.acts, e.ID)
	case "result":
		t.result(e)
	case "msg":
		msg := ansi.ReplaceAllString(e.Msg, "")
		if e.Level == 0 {
			t.message(msg)
		} else if m := unlocked.FindStringSubmatch(msg); m != nil {
			t.Unlocked = m[1]
		} else if m := stale.FindStringSubmatch(msg); m != nil {
			name := m[1]
			if r := repoName.FindStringSubmatch(name); r != nil {
				name = r[1]
			}
			list := &t.Stale.Silent
			if strings.Contains(msg, "rate limit exceeded") {
				list = &t.Stale.Limited
			}
			if !slices.Contains(*list, name) {
				*list = append(*list, name)
			}
		}
	}
}

func (t *Tracker) start(e event) {
	if m := source.FindStringSubmatch(e.Text); m != nil && t.OnSource != nil {
		t.OnSource(m[1])
	}
	a := &act{kind: e.Type, start: t.now()}
	switch e.Type {
	case actCopyPath:
		a.name = Name(text(e.Fields, 0))
	case actFileTransfer:
		if !strings.Contains(text(e.Fields, 0), ".nar") {
			return // metadata lookups do not count as downloads
		}
	case actBuild:
		a.drv = text(e.Fields, 0)
		a.name = Name(a.drv)
	case actBuilds, actCopyPaths:
	default:
		return
	}
	t.acts[e.ID] = a
}

func (t *Tracker) result(e event) {
	a := t.acts[e.ID]
	if a == nil {
		return
	}
	switch {
	case e.Type == resBuildLogLine && a.drv != "":
		log := append(t.logs[a.drv], ansi.ReplaceAllString(text(e.Fields, 0), ""))
		t.logs[a.drv] = log[max(0, len(log)-50):]
	case e.Type != resProgress:
	case a.kind == actFileTransfer:
		a.bytes = number(e.Fields, 0)
	case a.kind == actBuilds:
		t.built = int(number(e.Fields, 0))
	case a.kind == actCopyPaths:
		t.fetched = int(number(e.Fields, 0))
	}
}

func (t *Tracker) message(msg string) {
	t.Messages = append(t.Messages, msg)
	if m := mismatchDrv.FindStringSubmatch(msg); m != nil {
		f := Failure{Drv: m[1]}
		if h := mismatch.FindStringSubmatch(msg); h != nil {
			f.Hash = &HashMismatch{h[1], h[2]}
		}
		t.Failures = append(t.Failures, f)
		return
	}
	// "dependency failed" only repeats a failure that was reported before
	if m := cannotBuild.FindStringSubmatch(msg); m != nil && !strings.Contains(msg, "failed.\n") || m != nil && strings.Contains(msg, "builder failed") {
		if !slices.ContainsFunc(t.Failures, func(f Failure) bool { return f.Drv == m[1] }) {
			t.Failures = append(t.Failures, Failure{Drv: m[1], Log: t.logs[m[1]]})
		}
	}
}

// Snapshot returns the current progress, longest running activity first.
func (t *Tracker) Snapshot() Progress {
	t.mu.Lock()
	defer t.mu.Unlock()
	p := Progress{Built: t.built, Fetched: t.fetched, Bytes: t.doneByte}
	for _, a := range t.acts {
		switch a.kind {
		case actFileTransfer:
			p.Bytes += a.bytes
		case actCopyPath:
			p.Active = append(p.Active, Activity{a.name, lang.T("downloading"), a.start})
		case actBuild:
			p.Active = append(p.Active, Activity{a.name, lang.T("building"), a.start})
		}
	}
	slices.SortFunc(p.Active, func(a, b Activity) int {
		if c := a.Start.Compare(b.Start); c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})
	return p
}

func text(f []json.RawMessage, i int) string {
	var s string
	if i < len(f) {
		_ = json.Unmarshal(f[i], &s)
	}
	return s
}

func number(f []json.RawMessage, i int) int64 {
	var n int64
	if i < len(f) {
		_ = json.Unmarshal(f[i], &n)
	}
	return n
}
