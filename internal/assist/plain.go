package assist

import (
	"cmp"
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/noa-nix/noa/internal/lang"
	"github.com/noa-nix/noa/internal/nix"
)

// This file holds what noa knows about a configuration without AI.

var (
	// A name such as vlc, pkgs.vlc or programs.vlc.enable, but not services.x or "x ="
	word = regexp.MustCompile(`(?:\b(?:pkgs|kdePackages|programs)\.)*([A-Za-z0-9_][A-Za-z0-9_+-]*)((?:\.[A-Za-z0-9_+-]+)*(?:\s*=)?)`)
	list = regexp.MustCompile(`(?m)^([ \t]*)[^#\n]*?([A-Za-z][\w.-]*)[ \t]*=\s*(with\s+pkgs;\s*)?\[`)
	// A file that is nothing but a list: { pkgs }: with pkgs; [
	whole = regexp.MustCompile(`^(?:[ \t]*#[^\n]*\n|[ \t]*\n)*()()\{[^{}]*\}:\s*(with\s+pkgs;\s*)\[`)
	// Lists of packages that are not there to be started
	noPrograms = regexp.MustCompile(`(?i)inputs$|fonts|plugins$|librar|extra|extensions$|exclude`)
)

// eachModule calls f with the content of each Nix file that noa may read.
func (s *Session) eachModule(f func(path, text string)) error {
	names, err := s.files()
	if err != nil {
		return err
	}
	for _, n := range names {
		if filepath.Ext(n) != ".nix" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(s.Copy.Dir, n))
		if err != nil {
			return err
		}
		f(n, string(data))
	}
	return nil
}

// ranked puts first what the user will care about: programs that the
// configuration names, then others they can start, then the parts of them. In
// each group, those with a window lead, and then well-known ones.
func (s *Session) ranked(changes []nix.Change, installed []string) []nix.Change {
	named := map[string]bool{}
	_ = s.eachModule(func(_, text string) { // without it, only the order is worse
		for l := range strings.Lines(text) {
			l, _, _ = strings.Cut(l, "#")
			for _, m := range word.FindAllStringSubmatch(l, -1) {
				if m[2] == "" || strings.HasPrefix(m[0], "programs.") {
					named[strings.ToLower(m[1])] = true
				}
			}
		}
	})
	window := map[string]bool{}
	for _, p := range installed {
		if files, _ := os.ReadDir(filepath.Join(p, "share/applications")); len(files) > 0 {
			name, _ := nix.SplitName(nix.Name(p))
			window[name] = true
		}
	}
	group := func(c nix.Change) (n int) {
		switch {
		case c.Chosen:
		case c.Direct:
			n = 2
		default:
			return 4
		}
		if !window[c.Name] {
			n++
		}
		return n
	}
	for i, c := range changes {
		changes[i].Chosen = c.Direct && named[strings.ToLower(c.Name)]
	}
	slices.SortStableFunc(changes, func(a, b nix.Change) int {
		return cmp.Or(cmp.Compare(group(a), group(b)), cmp.Compare(popular()[b.Name], popular()[a.Name]))
	})
	return changes
}

// Place is a list of programs in the configuration.
type Place struct {
	Path, Name  string
	Size        int // lines
	at          int
	before, end string // around each new program
}

// Places finds the lists that programs can be added to, the longest first.
func (s *Session) Places() ([]Place, error) {
	var out []Place
	err := s.eachModule(func(path, text string) {
		for _, m := range append(list.FindAllStringSubmatchIndex(text, -1), whole.FindAllStringSubmatchIndex(text, 1)...) {
			name := text[m[4]:m[5]]
			known := strings.HasSuffix(name, "systemPackages") || strings.HasSuffix(name, "home.packages")
			if !known && (m[6] < 0 || noPrograms.MatchString(name)) {
				continue
			}
			inside, _, _ := strings.Cut(text[m[1]:], "]")
			p := Place{Path: path, Name: name, Size: strings.Count(inside, "\n"), at: m[1], before: " "}
			if rest := text[m[1]:]; strings.HasPrefix(strings.TrimLeft(rest, " \t"), "\n") {
				p.before = "\n" + text[m[2]:m[3]] + "  "
			} else if !strings.HasPrefix(rest, " ") {
				p.end = " "
			}
			if m[6] < 0 {
				p.before += "pkgs."
			}
			out = append(out, p)
		}
	})
	slices.SortStableFunc(out, func(a, b Place) int { return cmp.Compare(b.Size, a.Size) })
	return out, err
}

// Add puts programs into a list.
func (s *Session) Add(ctx context.Context, p Place, programs []string) error {
	path, err := s.resolve(p.Path, true)
	if err != nil {
		return err
	}
	return s.change(ctx, func() error {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var b strings.Builder
		b.Write(data[:p.at])
		for _, name := range programs {
			b.WriteString(p.before + name)
		}
		b.WriteString(p.end)
		b.Write(data[p.at:])
		return os.WriteFile(path, []byte(b.String()), 0o600)
	})
}

// Exact returns the packages with exactly these names. The error says which
// name is unknown and what comes close.
func (s *Session) Exact(ctx context.Context, words []string) ([]Program, error) {
	all, err := s.packages(ctx)
	if err != nil {
		return nil, err
	}
	have := s.versions(ctx)
	var out []Program
	for _, w := range words {
		i := slices.IndexFunc(all, func(p pkg) bool { return p.Attr == w })
		if i < 0 {
			i = slices.IndexFunc(all, func(p pkg) bool { return strings.EqualFold(p.Attr, w) })
		}
		if i < 0 {
			text := lang.F("There is no program with the exact name %q.", w)
			var near []string
			for _, p := range fitting(all, 5, w) {
				near = append(near, p.Attr)
			}
			for _, p := range all {
				if len(near) < 5 && Slip(strings.ToLower(w), p.Attr) {
					near = append(near, p.Attr)
				}
			}
			if len(near) > 0 {
				text += lang.F(" Did you mean one of these? %s", strings.Join(near, ", "))
			}
			return nil, errors.New(Printable(text))
		}
		out = append(out, all[i].program(have))
	}
	return out, nil
}

// versions lists what the user can start, as "name version".
func (s *Session) versions(ctx context.Context) map[string]bool {
	have := map[string]bool{}
	for _, p := range s.installed(ctx) {
		name, version := nix.SplitName(nix.Name(p))
		have[name+" "+version] = true
	}
	return have
}

// Has reports whether the user can start a program with this name.
func (s *Session) Has(ctx context.Context, name string) bool {
	for v := range s.versions(ctx) {
		if n, _, _ := strings.Cut(v, " "); strings.EqualFold(n, name) {
			return true
		}
	}
	return false
}

func (p pkg) program(have map[string]bool) Program {
	return Program{Name: p.Attr, Version: p.Version, Description: p.Description, Installed: have[p.Attr+" "+p.Version]}
}

// Slip reports whether one letter is missing, wrong or too many, or two
// neighbours are swapped.
func Slip(a, b string) bool {
	if a == b {
		return false
	}
	i := 0
	for i < len(a) && i < len(b) && a[i] == b[i] {
		i++
	}
	x, y := a[i:], b[i:]
	switch {
	case x == "" || y == "":
		return len(x)+len(y) == 1
	case x[1:] == y || x == y[1:] || x[1:] == y[1:]:
		return true
	}
	return len(x) > 1 && len(y) > 1 && x[0] == y[1] && x[1] == y[0] && x[2:] == y[2:]
}
