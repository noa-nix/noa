package nix

import (
	"cmp"
	"slices"
	"strings"
)

// Change is a package whose version differs between two systems.
type Change struct {
	Name     string
	From, To string
	Direct   bool // a program of the system, not only a part of others
	Chosen   bool // the configuration names it
}

type versions map[string]map[string]bool

func versionsOf(paths []string) versions {
	v := versions{}
	for _, p := range paths {
		name, version := SplitName(Name(p))
		// NixOS collects its settings for D-Bus in a folder called dbus-1
		if version == "" || strings.HasPrefix(name, "nixos-system-") || Name(p) == "dbus-1" {
			continue
		}
		if v[name] == nil {
			v[name] = map[string]bool{}
		}
		v[name][version] = true
	}
	return v
}

func newest(set map[string]bool) string {
	best := ""
	for v := range set {
		if best == "" || CompareVersions(v, best) > 0 {
			best = v
		}
	}
	return best
}

func minus(a, b map[string]bool) map[string]bool {
	out := map[string]bool{}
	for v := range a {
		if !b[v] {
			out[v] = true
		}
	}
	return out
}

// Compare lists version changes between the paths of the running system and
// those of the next one. With partial, next holds only the paths that still
// have to be built or fetched, so a version missing there may well remain.
// direct holds the paths the configuration asks for; they sort first.
func Compare(running, next, direct []string, partial bool) []Change {
	old, new, wanted := versionsOf(running), versionsOf(next), versionsOf(direct)
	var out []Change
	for name, nv := range new {
		ov, known := old[name]
		if !known {
			continue
		}
		to, from := minus(nv, ov), minus(ov, nv)
		if len(to) == 0 || (len(from) == 0 && !partial) {
			continue
		}
		c := Change{Name: name, From: newest(from), To: newest(to), Direct: wanted[name] != nil}
		if !partial && CompareVersions(c.To, c.From) < 0 && len(ov)+len(nv) > 2 {
			// Several versions side by side: only the newest ones compare
			if c.From, c.To = newest(ov), newest(nv); c.From == c.To {
				continue
			}
		}
		if c.From == "" || (partial && CompareVersions(c.To, c.From) < 0) {
			continue
		}
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b Change) int {
		if a.Direct != b.Direct {
			if a.Direct {
				return -1
			}
			return 1
		}
		return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out
}

// Again lists what is built or fetched although the running system already has
// it in the same version, for example because a library of it changed.
func Again(running, next []string) []string {
	old := versionsOf(running)
	var out []string
	for name, versions := range versionsOf(next) {
		if len(minus(versions, old[name])) == 0 {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// CompareVersions orders versions by their numeric and alphabetic parts, with
// "1.0-rc1" before "1.0".
func CompareVersions(a, b string) int {
	as, bs := parts(a), parts(b)
	for i := 0; i < max(len(as), len(bs)); i++ {
		var x, y string
		if i < len(as) {
			x = as[i]
		}
		if i < len(bs) {
			y = bs[i]
		}
		if c := comparePart(x, y); c != 0 {
			return c
		}
	}
	return 0
}

func parts(v string) []string {
	var out []string
	cur, digit := "", false
	for _, r := range v {
		isDigit := r >= '0' && r <= '9'
		isAlpha := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
		if cur != "" && (isDigit != digit || (!isDigit && !isAlpha)) {
			out = append(out, cur)
			cur = ""
		}
		if isDigit || isAlpha {
			cur, digit = cur+string(r), isDigit
		}
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}

func comparePart(x, y string) int {
	num := func(s string) bool { return s != "" && s[0] >= '0' && s[0] <= '9' }
	rank := func(s string) int { // pre-release words < end of version < numbers
		switch {
		case num(s):
			return 2
		case s == "":
			return 1
		}
		return 0
	}
	if rx, ry := rank(x), rank(y); rx != ry {
		return cmp.Compare(rx, ry)
	}
	if num(x) {
		x, y = strings.TrimLeft(x, "0"), strings.TrimLeft(y, "0")
		if len(x) != len(y) {
			return cmp.Compare(len(x), len(y))
		}
	}
	return cmp.Compare(x, y)
}
