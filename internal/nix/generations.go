package nix

import (
	"cmp"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"time"
)

// Profile is where NixOS keeps the systems that one can go back to.
const Profile = "/nix/var/nix/profiles/system"

// Generation is a system that was active once.
type Generation struct {
	Number int
	Path   string // in the store
	Time   time.Time
}

var generationLink = regexp.MustCompile(`-(\d+)-link$`)

// Generations lists the systems of a profile, the oldest first.
func Generations(profile string) ([]Generation, error) {
	links, err := filepath.Glob(profile + "-*-link")
	if err != nil {
		return nil, err
	}
	var out []Generation
	for _, l := range links {
		m := generationLink.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		n, err := strconv.Atoi(m[1])
		if err != nil {
			continue
		}
		info, err := os.Lstat(l)
		if err != nil {
			return nil, err
		}
		path, err := filepath.EvalSymlinks(l)
		if err != nil {
			continue // cannot be used any more
		}
		out = append(out, Generation{n, path, info.ModTime()})
	}
	slices.SortFunc(out, func(a, b Generation) int { return cmp.Compare(a.Number, b.Number) })
	return out, nil
}
