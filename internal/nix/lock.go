package nix

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/noa-nix/noa/internal/lang"
)

// InputChange is a flake input that points somewhere else after an update.
type InputChange struct {
	Name     string
	From, To time.Time
}

// String describes the change the way people think about it: "+4 days".
func (c InputChange) String() string {
	d := c.To.Sub(c.From)
	switch days := int(d.Round(24*time.Hour).Hours() / 24); {
	case days == 1:
		return lang.F("%s +1 day", c.Name)
	case days > 1:
		return lang.F("%s +%d days", c.Name, days)
	case d > 0:
		return lang.F("%s +%d h", c.Name, max(1, int(d.Hours())))
	}
	return lang.F("%s changed", c.Name)
}

// Source is a flake input and the date of the version in use.
type Source struct {
	Name string
	At   time.Time
	URL  string // as written in the flake, or a path; empty for GitHub and the like
}

// Age describes the date: "from 28 Dec, yesterday".
func (s Source) Age(now time.Time) string {
	day := func(t time.Time) time.Time {
		y, m, d := t.Local().Date()
		return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	}
	ago := lang.T("today")
	switch days := int(day(now).Sub(day(s.At)).Hours() / 24); {
	case days == 1:
		ago = lang.T("yesterday")
	case days > 1:
		ago = lang.F("%d days ago", days)
	}
	return lang.F("from %s, %s", s.At.Local().Format(lang.T("2 Jan 2006")), ago)
}

// Sources lists the direct inputs by name, or only the given ones.
func Sources(lock []byte, only []string) ([]Source, error) {
	var l lockFile
	if err := json.Unmarshal(lock, &l); err != nil {
		return nil, fmt.Errorf("flake.lock: %w", err)
	}
	var out []Source
	for name, ref := range l.Nodes[l.Root].Inputs {
		var node string
		if json.Unmarshal(ref, &node) != nil || (len(only) > 0 && !slices.Contains(only, name)) {
			continue // "follows" another input, or is not asked for
		}
		n := l.Nodes[node]
		out = append(out, Source{name, time.Unix(n.Locked.LastModified, 0), cmp.Or(n.Original.URL, n.Original.Path)})
	}
	slices.SortFunc(out, func(a, b Source) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

type lockFile struct {
	Root  string `json:"root"`
	Nodes map[string]struct {
		Inputs map[string]json.RawMessage `json:"inputs"`
		Locked struct {
			LastModified int64  `json:"lastModified"`
			NarHash      string `json:"narHash"`
			Rev          string `json:"rev"`
		} `json:"locked"`
		Original struct {
			URL  string `json:"url"`
			Path string `json:"path"`
		} `json:"original"`
	} `json:"nodes"`
}

// CompareLocks returns the direct inputs that differ, by name, and how many
// inputs the flake has.
func CompareLocks(before, after []byte) (changes []InputChange, total int, err error) {
	var a, b lockFile
	if err := json.Unmarshal(before, &a); err != nil {
		return nil, 0, fmt.Errorf("flake.lock: %w", err)
	}
	if err := json.Unmarshal(after, &b); err != nil {
		return nil, 0, fmt.Errorf("updated flake.lock: %w", err)
	}
	for name, ref := range b.Nodes[b.Root].Inputs {
		var node string
		if json.Unmarshal(ref, &node) != nil {
			continue // "follows" another input
		}
		total++
		var oldNode string
		_ = json.Unmarshal(a.Nodes[a.Root].Inputs[name], &oldNode)
		x, y := a.Nodes[oldNode].Locked, b.Nodes[node].Locked
		if x.NarHash != y.NarHash || x.Rev != y.Rev {
			changes = append(changes, InputChange{name, time.Unix(x.LastModified, 0), time.Unix(y.LastModified, 0)})
		}
	}
	slices.SortFunc(changes, func(a, b InputChange) int { return strings.Compare(a.Name, b.Name) })
	return changes, total, nil
}
