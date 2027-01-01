// Package release finds newer releases of the packages that a configuration
// defines itself, and rewrites their files. It handles the common form, one
// GitHub release with checksums, and leaves everything else alone.
package release

import (
	"crypto/sha256"
	"encoding/base64"
	"path"
	"regexp"
	"strings"

	"github.com/noa-nix/noa/internal/lang"
	"github.com/noa-nix/noa/internal/nix"
)

// Package is a package defined in a file of its own.
type Package struct {
	File, Name, Version string
	Repo                string // address on GitHub
	Note                string // what a comment says about changing the version
	Why                 string // why it cannot be updated, if so

	text           string
	prefix, suffix string // of the tag around the version
}

const sri = `sha256-[A-Za-z0-9+/]{43}=`

var (
	fetcher   = regexp.MustCompile(`\bfetch[A-Za-z]+\s*(?:rec\s*)?\{`)
	version   = regexp.MustCompile(`(?m)(^\s*version = ")([^"$]+)(";)`)
	pname     = regexp.MustCompile(`(?m)^\s*pname = "([^"$]+)";`)
	owner     = regexp.MustCompile(`(?m)^\s*owner = "([A-Za-z0-9_.-]+)";`)
	repoName  = regexp.MustCompile(`(?m)^\s*repo = "([A-Za-z0-9_.-]+)";`)
	tag       = regexp.MustCompile(`(?m)^\s*(?:rev|tag) = "([A-Za-z0-9_./-]*)\$\{(?:finalAttrs\.)?version\}([A-Za-z0-9_.-]*)";`)
	source    = regexp.MustCompile(`(?m)(^\s*hash = ")` + sri + `(";)`)
	derived   = regexp.MustCompile(`(?m)(^\s*(?:vendorHash|cargoHash|npmDepsHash) = ")(` + sri + `)(";)`)
	anyHash   = regexp.MustCompile(`sha(?:256|512)-|sha256 =`)
	special   = regexp.MustCompile(`fetchSubmodules|sparseCheckout|leaveDotGit|deepClone|postFetch|fetchLFS`)
	stable    = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)+$`)
	paragraph = regexp.MustCompile(`(?m)(?:^[ \t]*#.*\n?)+`)
	comment   = regexp.MustCompile(`(?m)^[ \t]*#+[ \t]?`)
	sentence  = regexp.MustCompile(`[^.;]+(?:[.;]+[^\s][^.;]*)*[.;]*`)
	bound     = regexp.MustCompile(`(?i)\b(?:pin(?:ned)?|bump|hold|(?:must|should|has to) (?:match|stay)|(?:do not|don't|never) (?:update|upgrade|change)|in sync)\b`)
)

// Parse reads the package in a file. It is nil if there is none.
func Parse(file string, data []byte) *Package {
	text := string(data)
	fetches, versions := fetcher.FindAllString(text, -1), version.FindAllStringSubmatch(text, -1)
	if len(fetches) == 0 || len(versions) != 1 {
		return nil
	}
	p := &Package{File: file, Name: strings.TrimSuffix(path.Base(file), ".nix"), Version: versions[0][2], text: text}
	if m := pname.FindStringSubmatch(text); m != nil {
		p.Name = m[1]
	}
	for _, block := range paragraph.FindAllString(text, -1) {
		block = strings.Join(strings.Fields(comment.ReplaceAllString(block, "")), " ")
		for _, s := range sentence.FindAllString(block, -1) {
			if p.Note == "" && bound.MatchString(s) {
				p.Note = strings.TrimSpace(s)
			}
		}
	}
	o, r, t := owner.FindStringSubmatch(text), repoName.FindStringSubmatch(text), tag.FindStringSubmatch(text)
	switch {
	case len(fetches) != 1 || !strings.HasPrefix(fetches[0], "fetchFromGitHub"):
		p.Why = lang.T("not from GitHub releases")
	case o == nil || r == nil || t == nil:
		p.Why = lang.T("fixed to one commit")
	case special.MatchString(text) || len(source.FindAllString(text, -1)) != 1 ||
		len(anyHash.FindAllString(text, -1)) != 1+len(derived.FindAllString(text, -1)):
		p.Why = lang.T("built in an unusual way")
	default:
		p.Repo, p.prefix, p.suffix = "https://github.com/"+o[1]+"/"+r[1], t[1], t[2]
	}
	return p
}

// Newest returns the highest stable version among the tags, or "" if the
// package has it already.
func (p *Package) Newest(tags []string) string {
	best := p.Version
	for _, t := range tags {
		v, ok := strings.CutPrefix(t, p.prefix)
		if ok {
			v, ok = strings.CutSuffix(v, p.suffix)
		}
		if ok && stable.MatchString(v) && nix.CompareVersions(v, best) > 0 {
			best = v
		}
	}
	if best == p.Version {
		return ""
	}
	return best
}

// Archive is the address of the sources of a version.
func (p *Package) Archive(v string) string {
	return p.Repo + "/archive/refs/tags/" + p.prefix + v + p.suffix + ".tar.gz"
}

// Update returns the file for another version. Checksums that only a build can
// tell are filled with placeholders, which are returned too.
func (p *Package) Update(v, hash string) (text []byte, placeholders []string) {
	out := version.ReplaceAllString(p.text, "${1}"+v+"${3}")
	out = source.ReplaceAllString(out, "${1}"+hash+"${2}")
	out = derived.ReplaceAllStringFunc(out, func(s string) string {
		m := derived.FindStringSubmatch(s)
		sum := sha256.Sum256([]byte("noa " + p.File + m[1] + v))
		fake := "sha256-" + base64.StdEncoding.EncodeToString(sum[:])
		placeholders = append(placeholders, fake)
		return m[1] + fake + m[3]
	})
	return []byte(out), placeholders
}
