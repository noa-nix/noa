package assist

import (
	"context"
	_ "embed"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"github.com/noa-nix/noa/internal/nix"
)

// Program is a package that the user can install.
type Program struct {
	Name, Version, Description string
	Installed                  bool // in this version, as far as noa can tell
}

// FindPrograms returns the packages that fit best, and how many there are.
func (s *Session) FindPrograms(ctx context.Context, words string, limit int) (found []Program, total int, err error) {
	all, err := s.packages(ctx)
	if err != nil {
		return nil, 0, err
	}
	have := map[string]bool{}
	for _, p := range s.installed(ctx) {
		name, version := nix.SplitName(nix.Name(p))
		have[name+" "+version] = true
	}
	hits := fitting(all, len(all), words)
	for _, p := range hits[:min(limit, len(hits))] {
		found = append(found, Program{Name: p.Attr, Version: p.Version, Description: p.Description, Installed: have[p.Attr+" "+p.Version]})
	}
	return found, len(hits), nil
}

func (s *Session) searchPackages(ctx context.Context, a map[string]string) (string, error) {
	s.Notify("Searching programs: " + a["query"])
	all, err := s.packages(ctx)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, p := range fitting(all, 25, a["query"]) {
		fmt.Fprintf(&b, "%s %s: %s\n", p.Attr, p.Version, p.Description)
	}
	return b.String(), nil
}

// Words that programs of the same kind often leave out: a "partition editor"
// may call itself a "partitioning tool".
var kinds = set("client creator editor maker manager player reader viewer")

// fitting returns the packages that fit all words. If there are only a few, it
// adds those that fit without the kind of program.
func fitting(all []pkg, limit int, words string) []pkg {
	const few = 5
	q := newQuery(words)
	found := best(all, limit, q.score)
	rest := slices.DeleteFunc(slices.Clone(q.words), func(w string) bool { return kinds[w] })
	if len(found) >= min(few, limit) || len(rest) == 0 || len(rest) == len(q.words) {
		return found
	}
	for _, p := range best(all, limit, newQuery(strings.Join(rest, " ")).score) {
		if len(found) < limit && !slices.Contains(found, p) {
			found = append(found, p)
		}
	}
	return found
}

//go:embed popular.txt
var popularText string

// popular says how many of 100 computers have a program.
var popular = sync.OnceValue(func() map[string]float64 {
	all := map[string]float64{}
	for line := range strings.Lines(popularText) {
		name, percent, _ := strings.Cut(strings.TrimSpace(line), " ")
		if p, err := strconv.ParseFloat(percent, 64); err == nil {
			all[name] = p
		}
	}
	return all
})

// Words that say nothing about the program.
var filler = set("a an and app application for i in me my need of on or please program programs software some something that the to tool want with")

// Words that mean nearly the same in descriptions of programs.
var alike = func() map[string][]string {
	all := map[string][]string{}
	for _, group := range []string{
		"video movie film media multimedia",
		"music audio sound song media",
		"picture photo photograph",
		"picture image raster",
		"viewer reader",
		"editor manipulation",
		"mail email",
		"messenger messaging chat",
		"modeling creation",
		"ebook book epub",
		"draw paint illustration",
		"partition disk",
		"cd dvd disc optical",
		"monitor viewer",
		"folder directory file",
		"internet web",
		"archive compression zip",
		"virtual virtualization virtualizer",
		"screen desktop",
	} {
		words := strings.Fields(group)
		for _, w := range words {
			for _, other := range words {
				if other != w {
					all[stem(w)] = append(all[stem(w)], stem(other))
				}
			}
		}
	}
	return all
}()

// Parts for other software, which are rarely what somebody looks for.
var parts = set("addon binding bindings components extension frontend library libraries module plugin plugins repository theme unwrapped widget widgets wrapper")

// Package sets that contain programs for users.
var desktops = set("kdePackages xfce mate cinnamon")

func set(words string) map[string]bool {
	all := map[string]bool{}
	for _, w := range strings.Fields(words) {
		all[w] = true
	}
	return all
}

func split(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '+' })
}

// stem makes "editor", "editing" and "edits" the same word.
func stem(word string) string {
	if len(word) > 2 {
		word = strings.TrimSuffix(word, "s")
	}
	for _, end := range []string{"ment", "ing", "er", "or", "e"} {
		if short := strings.TrimSuffix(word, end); len(short) >= 4 {
			word = short
		}
	}
	return word
}

type query struct {
	text  string
	words []string
	stems []string
	parts bool // looks for a library, a plugin or the like
}

func newQuery(text string) query {
	q := query{text: strings.ToLower(strings.TrimSpace(text))}
	for _, w := range split(text) {
		q.parts = q.parts || parts[w]
		if !filler[w] {
			q.words = append(q.words, w)
		}
	}
	if len(q.words) == 0 {
		q.words = split(text)
	}
	for _, w := range q.words {
		q.stems = append(q.stems, stem(w))
	}
	return q
}

// score says how well a package fits, lower is better; -1 means not at all.
func (q query) score(p pkg) int {
	name, description := strings.ToLower(p.Attr), strings.ToLower(p.Description)
	if len(q.words) == 0 {
		return -1
	}
	if name == q.text || name == strings.Join(q.words, "-") {
		return 0
	}
	// Taking all descriptions apart would be slow
	for i, w := range q.words {
		has := func(part string) bool { return strings.Contains(name, part) || strings.Contains(description, part) }
		if !has(w) && !has(q.stems[i]) && !slices.ContainsFunc(alike[q.stems[i]], has) {
			return -1
		}
	}
	group, leaf, nested := strings.Cut(name, ".")
	if !nested {
		group, leaf = "", name
	}
	inName, inText := split(leaf), split(description)
	for i, w := range inText {
		inText[i] = stem(w)
	}
	fit := 0.0
	groupMeant := false
	for i, w := range q.words {
		at := q.stems[i]
		switch {
		case slices.Contains(inName, w):
			fit += 4
		case slices.Contains(inText, at):
			fit += 3.5
		case len(w) > 2 && strings.Contains(leaf, w):
			fit += 3
		case slices.ContainsFunc(alike[at], func(o string) bool { return slices.Contains(inText, o) }):
			fit += 2
		case len(w) > 2 && strings.Contains(description, w):
			fit += 2
		case nested && strings.Contains(group, w):
			fit += 2
			groupMeant = true
		default:
			return -1
		}
	}
	fit = 2 * fit / float64(len(q.words))
	for i := range inText {
		if len(q.stems) > 1 && len(inText)-i >= len(q.stems) && slices.Equal(inText[i:i+len(q.stems)], q.stems) {
			fit += 1.5 // the same phrase
			break
		}
	}
	if leaf == q.text {
		fit += 4
	}
	if set, _, _ := strings.Cut(p.Attr, "."); nested && !groupMeant && !desktops[set] {
		fit -= 4
	}
	part := strings.HasPrefix(leaf, "lib") && !strings.HasPrefix(leaf, "libre") || strings.HasSuffix(leaf, "-unwrapped") ||
		slices.ContainsFunc(split(description), func(w string) bool { return parts[w] })
	switch {
	case !part:
		fit += 0.8 * math.Log2(1+10*popular()[p.Attr])
	case !q.parts:
		fit -= 4 // and if many have it, other programs brought it along
	}
	return 10000 - int(100*fit) + min(len(name), 50)
}
