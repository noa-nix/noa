// Package nix runs Nix and interprets its output.
package nix

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

var (
	storeHash = regexp.MustCompile(`^[0-9a-z]{32}-`)
	// Files that end up in a system closure and look like "name-1.conf".
	fileLike = regexp.MustCompile(`\.(conf|service|socket|timer|target|json|toml|yaml|patch|diff|sh|rules|hook|desktop|xml|tar|tgz|gz|bz2|xz|zip|deb|pem|crt|drv)$`)
	suffixes = []string{"bin", "dev", "lib", "man", "doc", "devdoc", "info", "out", "data", "debug", "static", "terminfo", "getent", "modules", "zstd", "xz", "env"}
)

// Name returns the name part of a store path, without the hash and ".drv".
func Name(storePath string) string {
	return strings.TrimSuffix(storeHash.ReplaceAllString(path.Base(storePath), ""), ".drv")
}

// SplitName splits "kargo-1.12.10-bin" into "kargo" and "1.12.10". The version
// starts after the first dash that no letter follows, as in Nix itself. It is
// empty for names without one, such as generated config files.
func SplitName(name string) (pname, version string) {
	if fileLike.MatchString(name) {
		return name, ""
	}
	for i := 0; i+1 < len(name); i++ {
		if name[i] == '-' && name[i+1] >= '0' && name[i+1] <= '9' {
			pname, version = name[:i], name[i+1:]
			break
		}
	}
	if pname == "" {
		return name, ""
	}
	for {
		i := strings.LastIndexByte(version, '-')
		if i < 0 || !slices.Contains(suffixes, version[i+1:]) {
			return pname, version
		}
		version = version[:i]
	}
}
