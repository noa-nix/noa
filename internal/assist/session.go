// Package assist carries out a request: the AI works on a private copy of the
// configuration, noa checks it, and only an approved result is applied.
package assist

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"

	"github.com/noa-nix/noa/internal/lang"
	"github.com/noa-nix/noa/internal/nix"
	"github.com/noa-nix/noa/internal/repo"
)

// Session is one conversation and its copy of the configuration.
type Session struct {
	Repo   *repo.Repo
	Copy   *repo.Copy
	Host   string
	Run    nix.Runner
	UseGH  bool              // the user allowed to use the login of gh
	Inputs []string          // the only flake inputs to touch; all if empty
	Cache  string            // directory for the lists of programs and settings
	Notify func(what string) // what is happening, in plain words
	Tags   func(ctx context.Context, address string) ([]string, error)

	own     map[string][]byte // files of packages as noa updated them
	base    string            // unchanged second copy, safe to evaluate with a network
	fetched bool              // the inputs of base are in the store
	secrets []string
	checked *Checked
	lastDrv string
	lastSum [32]byte // of the files that gave lastDrv
	options map[string]option
	index   []pkg

	changing sync.Mutex // held while the copy changes
	ahead    *ahead
	fetching sync.Mutex
	listing  struct{ options, index sync.Mutex }
}

// Checked is a configuration that evaluated without errors.
type Checked struct {
	Drv     string
	Plan    nix.Plan
	Updates []nix.Change
	Again   []string // programs that are made anew in the same version
	Same    bool     // this computer already runs exactly this
	Exact   bool     // both lists come from the finished system, not only from what it still needs
	Files   []repo.Change
	Hosts   []string // contacted by the build itself, outside the binary caches
	Notes   []Note   // about some of the updates
	ByNOA   bool     // no AI was involved, so it can be built before the approval
	sum     [32]byte
}

// New prepares a session with a private copy below tmp.
func New(root, host, tmp, cache string) (*Session, error) {
	r, err := repo.Open(root)
	if err != nil {
		return nil, err
	}
	dir, base := filepath.Join(tmp, "config"), filepath.Join(tmp, "base")
	if err := errors.Join(os.Mkdir(dir, 0o700), os.Mkdir(base, 0o700)); err != nil {
		return nil, err
	}
	c, err := r.Copy(dir)
	if err != nil {
		return nil, err
	}
	if _, err := r.Copy(base); err != nil {
		return nil, err
	}
	s := &Session{Repo: r, Copy: c, base: base, Host: host, Run: nix.Exec{}, Cache: cache, Notify: func(string) {}, Tags: Tags, own: map[string][]byte{}}
	return s, s.collectSecrets()
}

func (s *Session) attr(dir, path string) string {
	return fmt.Sprintf("%s#nixosConfigurations.%q.config.%s", s.Repo.Flake(dir), s.Host, path)
}

func fingerprint(files []repo.Change) [32]byte {
	h := sha256.New()
	for _, f := range files {
		fmt.Fprintf(h, "%q %t %d\n", f.Path, f.After == nil, len(f.After))
		h.Write(f.After)
	}
	return [32]byte(h.Sum(nil))
}

// Check evaluates the configuration in the copy, unless this exact state was
// checked before.
func (s *Session) Check(ctx context.Context) (*Checked, error) {
	files, err := s.Copy.Changes()
	if err != nil {
		return nil, err
	}
	sum := fingerprint(files)
	if s.checked != nil && s.checked.sum == sum {
		return s.checked, nil
	}
	s.Notify(lang.T("Checking the configuration"))
	drv, err := s.system(ctx, files)
	if err != nil {
		return nil, err
	}
	var log strings.Builder
	if _, err := s.Run.Run(ctx, func(l string) { log.WriteString(l + "\n") }, "nix", "build", "--dry-run", "--no-link", drv+"^*"); err != nil {
		return nil, err
	}
	c := &Checked{Drv: drv, Plan: nix.ParsePlan(log.String()), Files: files, ByNOA: s.byNOA(files), sum: sum}
	if !c.ByNOA {
		if c.Hosts, err = s.directDownloads(c.Plan.Build); err != nil {
			return nil, err
		}
	}
	next := slices.Concat(c.Plan.Build, c.Plan.Fetch)
	if len(next) == 0 { // it was built before, such as for an update that the user declined
		out, err := s.Run.Run(ctx, nil, "nix-store", "-q", "--outputs", drv)
		if err != nil {
			return nil, err
		}
		if c.Updates, c.Again, err = s.Difference(ctx, strings.TrimSpace(out)); err != nil {
			return nil, err
		}
		c.Exact = true
		now, _ := filepath.EvalSymlinks("/run/current-system")
		c.Same = strings.TrimSpace(out) == now
	} else {
		running, err := s.Run.Run(ctx, nil, "nix-store", "-qR", "/run/current-system")
		if err != nil {
			return nil, err
		}
		c.Again = nix.Again(strings.Fields(running), next)
		direct := s.installed(ctx)
		updates := nix.Compare(strings.Fields(running), next, direct, true)
		if s.checked != nil {
			// What the last plan had to fetch or build may be there by now,
			// such as after a failed build
			for _, u := range s.checked.Updates {
				if !slices.ContainsFunc(updates, func(n nix.Change) bool { return n.Name == u.Name }) {
					updates = append(updates, u)
				}
			}
		}
		c.Updates = s.ranked(updates, direct)
	}
	s.checked = c
	return c, nil
}

// Difference compares a finished system with the running one: the versions
// that change, and what is another build of the same version.
func (s *Session) Difference(ctx context.Context, system string) (updates []nix.Change, again []string, err error) {
	var paths [2][]string
	for i, p := range []string{"/run/current-system", system} {
		out, err := s.Run.Run(ctx, nil, "nix-store", "-qR", p)
		if err != nil {
			return nil, nil, err
		}
		paths[i] = strings.Fields(out)
	}
	fresh := slices.DeleteFunc(slices.Clone(paths[1]), func(p string) bool { return slices.Contains(paths[0], p) })
	direct := s.installed(ctx)
	return s.ranked(nix.Compare(paths[0], paths[1], direct, false), direct), nix.Again(paths[0], fresh), nil
}

// system evaluates the whole system in the copy. The last result is kept,
// because this takes most of the time.
func (s *Session) system(ctx context.Context, files []repo.Change) (string, error) {
	sum := fingerprint(files)
	if s.lastDrv != "" && s.lastSum == sum {
		return s.lastDrv, nil
	}
	drv, early, err := s.evaluated(ctx, sum)
	if !early {
		drv, err = s.evalSystem(ctx, files)
	}
	if err != nil {
		return "", err
	}
	s.lastDrv, s.lastSum = drv, sum
	return drv, nil
}

func (s *Session) evalSystem(ctx context.Context, files []repo.Change) (string, error) {
	return s.eval(ctx, files, s.attr(s.Copy.Dir, "system.build.toplevel.drvPath"), "--raw")
}

// installed returns what the user has on their PATH, as opposed to what only
// other programs need. It decides the order of a list, so errors do not matter.
func (s *Session) installed(ctx context.Context) []string {
	var out []string
	for _, p := range []string{"/run/current-system/sw", "/etc/profiles/per-user/" + os.Getenv("USER")} {
		if real, err := filepath.EvalSymlinks(p); err == nil {
			refs, _ := s.Run.Run(ctx, nil, "nix-store", "-q", "--references", real)
			out = append(out, strings.Fields(refs)...)
		}
	}
	return out
}

// Compare lists the versions that differ from each system to the next.
func (s *Session) Compare(ctx context.Context, systems ...string) ([][]nix.Change, error) {
	parts, errs := make([][]string, len(systems)), make([]error, len(systems))
	var direct []string
	var wg sync.WaitGroup
	wg.Go(func() { direct = s.installed(ctx) })
	slots := make(chan struct{}, 6)
	for i, p := range systems {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			var out string
			out, errs[i] = s.Run.Run(ctx, nil, "nix-store", "-qR", p)
			parts[i] = strings.Fields(out)
		})
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	var out [][]nix.Change
	for i := 1; i < len(parts); i++ {
		out = append(out, s.ranked(nix.Compare(parts[i-1], parts[i], direct, false), direct))
	}
	return out, nil
}

// RestartFor lists the parts of the active system that load only when the
// computer starts, if they are newer than the loaded ones.
func RestartFor() []string {
	var out []string
	for _, part := range []string{"kernel", "kernel-modules", "firmware"} {
		booted, err1 := filepath.EvalSymlinks("/run/booted-system/" + part)
		current, err2 := filepath.EvalSymlinks("/run/current-system/" + part)
		if err1 == nil && err2 == nil && booted != current {
			if name := strings.TrimSuffix(part, "-modules"); !slices.Contains(out, name) {
				out = append(out, name)
			}
		}
	}
	return out
}

// logged runs a Nix command that reports its progress to t.
func (s *Session) logged(ctx context.Context, t *nix.Tracker, args ...string) (string, error) {
	out, err := s.Run.Run(ctx, t.Line, "nix", append(args, "--log-format", "internal-json", "-v")...)
	if err != nil && ctx.Err() == nil && len(t.Messages) > 0 {
		err = errors.New(strings.Join(t.Messages, "\n"))
	}
	return strings.TrimSpace(out), err
}

// UpdateInputs updates flake.lock in the copy and describes what moved.
// Sources in stale did not answer, so there may be more.
func (s *Session) UpdateInputs(ctx context.Context, inputs []string) (moved string, stale nix.Stale, err error) {
	s.Notify(lang.T("Looking for updates"))
	lock := filepath.Join(s.Copy.Dir, s.Repo.Lock())
	before, err := os.ReadFile(lock)
	if err != nil {
		return "", stale, err
	}
	if s.UseGH {
		ctx = s.withGH(ctx)
	}
	for {
		t := nix.NewTracker()
		t.OnSource = func(name string) { s.Notify(lang.F("Looking at %s", name)) }
		args := append([]string{"flake", "update", "--warn-dirty", "--flake", s.Repo.Flake(s.Copy.Dir)}, inputs...)
		if _, err := s.logged(ctx, t, args...); err != nil {
			return "", stale, err
		}
		changed := stale.Changed
		stale = t.Stale
		stale.Changed = changed
		if t.Unlocked == "" {
			break
		}
		// Nix dropped the whole update, so try again without that one
		name, rest, err := without(before, inputs, t.Unlocked)
		if err != nil {
			return "", stale, err
		}
		stale.Changed = append(stale.Changed, name)
		if len(rest) == 0 {
			break // no names would mean all of them
		}
		inputs = rest
	}
	after, err := os.ReadFile(lock)
	if err != nil {
		return "", stale, err
	}
	if err := os.WriteFile(filepath.Join(s.base, s.Repo.Lock()), after, 0o600); err != nil {
		return "", stale, err
	}
	changes, _, err := nix.CompareLocks(before, after)
	if err != nil {
		return "", stale, err
	}
	var out []string
	for _, m := range changes {
		out = append(out, m.String())
	}
	return strings.Join(out, ", "), stale, nil
}

// without finds the input with this address and returns the others.
func without(lock []byte, inputs []string, address string) (name string, rest []string, err error) {
	sources, err := nix.Sources(lock, inputs)
	if err != nil {
		return "", nil, err
	}
	for _, x := range sources {
		if name == "" && x.URL != "" && strings.Contains(address, x.URL) {
			name = x.Name
			continue
		}
		rest = append(rest, x.Name)
	}
	if name == "" {
		return "", nil, errors.New(lang.F("Nix cannot save the update, because a source is a folder with changes that are not committed: %s", address))
	}
	return name, rest, nil
}

// withGH lets Nix sign in to GitHub like gh, for a higher limit of requests.
// Only the search for updates gets this, never anything the AI does.
func (s *Session) withGH(ctx context.Context) context.Context {
	out, err := s.Run.Run(ctx, nil, "gh", "auth", "token", "--hostname", "github.com")
	token := strings.TrimSpace(out)
	if err != nil || token == "" || strings.ContainsAny(token, " \n") {
		return ctx // it works without, just not as often
	}
	return nix.WithEnv(ctx, "NIX_CONFIG="+strings.TrimSpace(os.Getenv("NIX_CONFIG")+"\nextra-access-tokens = github.com="+token))
}

// Sources lists the inputs and the age of their versions in use.
func (s *Session) Sources(inputs []string) ([]nix.Source, error) {
	lock, err := os.ReadFile(filepath.Join(s.Copy.Dir, s.Repo.Lock()))
	if err != nil {
		return nil, err
	}
	return nix.Sources(lock, inputs)
}

// Build builds the checked system and returns its store path.
func (s *Session) Build(ctx context.Context, c *Checked, t *nix.Tracker) (string, error) {
	return s.logged(ctx, t, "build", "--no-link", "--print-out-paths", c.Drv+"^out")
}

// Activate switches to a built system. If that fails before the system became
// active, the previous one is made the default again, also for the next boot.
// sudo may ask for the password, so interactive runs on the terminal.
func Activate(ctx context.Context, interactive func(ctx context.Context, name string, args ...string) error, system string) (active bool, err error) {
	const current, profile = "/run/current-system", "/nix/var/nix/profiles/system"
	before, err := filepath.EvalSymlinks(current)
	if err != nil {
		return false, err
	}
	err = interactive(ctx, "sudo", "nixos-rebuild", "switch", "--store-path", system)
	if now, linkErr := filepath.EvalSymlinks(current); err == nil || (linkErr == nil && now == system) {
		return true, err
	}
	if next, linkErr := filepath.EvalSymlinks(profile); linkErr != nil || next != before {
		if back := interactive(ctx, "sudo", "nixos-rebuild", "switch", "--store-path", before); back != nil {
			err = errors.Join(err, fmt.Errorf(lang.T("going back to the previous system failed too: %w"), back))
		}
	}
	return false, err
}

// collectSecrets remembers the words that occur only in encrypted files, so
// that they can be removed from anything shown to a model.
func (s *Session) collectSecrets() error {
	files, err := s.Repo.Files()
	if err != nil {
		return err
	}
	words := func(data []byte) []string {
		return strings.FieldsFunc(string(data), func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune(`"'=;,`, r) })
	}
	var public strings.Builder
	secret := map[string]bool{}
	for _, f := range files {
		p := filepath.Join(s.Copy.Dir, f)
		if info, err := os.Lstat(p); err != nil || !info.Mode().IsRegular() {
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if !s.Repo.Protected(f) {
			public.Write(data)
			continue
		}
		for _, w := range words(data) {
			if len(w) >= 8 {
				secret[w] = true
			}
		}
	}
	for w := range secret {
		if !strings.Contains(public.String(), w) {
			s.secrets = append(s.secrets, w)
		}
	}
	return nil
}

// credentials are what follows such a word. Without a sign in between it is
// often just a sentence, so it then has to contain a digit.
var credentials = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\b(authorization:? (?:bearer|basic)\s+)[^\s"',;]{6,}`),
	regexp.MustCompile(`(?i)\b((?:password|passwd|token|secret|api[_-]?key)["']?\s*[=:]\s*["']?)[^\s"',;]{6,}`),
	regexp.MustCompile(`(?i)\b((?:password|passwd|token|secret|api[_-]?key)\s+["']?)(?:[^\s"',;\d]{5,}\d|[^\s"',;\d]{0,4}\d[^\s"',;]{5})[^\s"',;]*`),
}

// redact removes known secrets and things that look like credentials.
func (s *Session) redact(text string) string {
	for _, w := range s.secrets {
		text = strings.ReplaceAll(text, w, "[hidden]")
	}
	for _, c := range credentials {
		text = c.ReplaceAllString(text, "${1}[hidden]")
	}
	return text
}
