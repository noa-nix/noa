package nix

import (
	"regexp"
	"strconv"
	"strings"
)

// Plan is what `nix build --dry-run` announces.
type Plan struct {
	Build    []string // derivations
	Fetch    []string // store paths
	Download int64    // bytes
}

var fetchLine = regexp.MustCompile(`will be fetched \(([\d.]+) ([KMGT]?i?B) download`)

// ParsePlan reads the output of `nix build --dry-run`.
func ParsePlan(out string) Plan {
	var p Plan
	var list *[]string
	for line := range strings.Lines(out) {
		line = strings.TrimRight(line, "\n")
		switch {
		case strings.Contains(line, "will be built:"):
			list = &p.Build
		case strings.Contains(line, "will be fetched"):
			list = &p.Fetch
			if m := fetchLine.FindStringSubmatch(line); m != nil {
				p.Download = parseSize(m[1], m[2])
			}
		case strings.HasPrefix(line, "  /nix/store/") && list != nil:
			*list = append(*list, strings.TrimSpace(line))
		default:
			list = nil
		}
	}
	return p
}

func parseSize(num, unit string) int64 {
	f, err := strconv.ParseFloat(num, 64)
	if err != nil {
		return 0
	}
	exp := strings.IndexByte("BKMGT", unit[0])
	for range max(exp, 0) {
		f *= 1024
	}
	return int64(f)
}
