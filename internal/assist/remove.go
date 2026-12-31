package assist

import (
	"cmp"
	"context"
	"os"
	"regexp"
	"slices"
	"strings"
)

// Entry is a line of the configuration about a program.
type Entry struct {
	Path string
	Line int
	Text string

	name     string
	from, to int
}

func entry(path, text, name string, from, to int) Entry {
	start := strings.LastIndex(text[:from], "\n") + 1
	line, _, _ := strings.Cut(text[start:], "\n")
	return Entry{Path: path, Line: 1 + strings.Count(text[:from], "\n"), Text: strings.TrimSpace(line), name: name, from: from, to: to}
}

// Entries finds what installs a program and can be removed safely without AI:
// its name in a list of programs, or a line that turns on its module.
func (s *Session) Entries(name string) ([]Entry, error) {
	places, err := s.Places()
	if err != nil {
		return nil, err
	}
	on := regexp.MustCompile(`(?mi)^[ \t]*((?:programs|services|virtualisation)\.` + regexp.QuoteMeta(name) + `\.enable[ \t]*=[ \t]*true[ \t]*;)[ \t]*(?:#.*)?$`)
	var out []Entry
	err = s.eachModule(func(path, text string) {
		for _, p := range places {
			if p.Path != path {
				continue
			}
			for _, at := range items(text, p.at) {
				item := text[at[0]:at[1]]
				if strings.EqualFold(item[strings.LastIndex(item, ".")+1:], name) {
					out = append(out, entry(path, text, name, at[0], at[1]))
				}
			}
		}
		for _, m := range on.FindAllStringSubmatchIndex(text, -1) {
			out = append(out, entry(path, text, name, m[2], m[3]))
		}
	})
	return out, err
}

// Mentions finds all lines with a program, apart from comments.
func (s *Session) Mentions(name string) ([]Entry, error) {
	whole := regexp.MustCompile(`(?i)(?:^|[^\w-])` + regexp.QuoteMeta(name) + `(?:$|[^\w-])`)
	var out []Entry
	err := s.eachModule(func(path, text string) {
		at := 0
		for line := range strings.Lines(text) {
			if code, _, _ := strings.Cut(line, "#"); whole.MatchString(code) {
				out = append(out, entry(path, text, name, at, at))
			}
			at += len(line)
		}
	})
	return out, err
}

// Remove takes entries out of the configuration.
func (s *Session) Remove(ctx context.Context, entries []Entry) error {
	// From the end, so that the places of the others stay right
	entries = slices.Clone(entries)
	slices.SortFunc(entries, func(a, b Entry) int { return cmp.Or(cmp.Compare(a.Path, b.Path), cmp.Compare(b.from, a.from)) })
	entries = slices.CompactFunc(entries, func(a, b Entry) bool { return a.Path == b.Path && a.from == b.from })
	return s.change(ctx, func() error {
		for _, e := range entries {
			path, err := s.resolve(e.Path, true)
			if err != nil {
				return err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if err := os.WriteFile(path, []byte(e.cut(string(data))), 0o600); err != nil {
				return err
			}
		}
		return nil
	})
}

// cut returns the text without the entry. If nothing else is on its line, the
// line goes, and with it a comment above that is only about this program.
func (e Entry) cut(text string) string {
	before, after := text[:e.from], text[e.to:]
	start := strings.LastIndex(before, "\n") + 1
	rest, below, _ := strings.Cut(after, "\n")
	rest = strings.TrimSpace(rest)
	if strings.TrimSpace(before[start:]) != "" || rest != "" && rest[0] != '#' {
		if trimmed := strings.TrimLeft(after, " \t"); len(trimmed) < len(after) {
			return before + trimmed
		}
		return strings.TrimRight(before, " \t") + after
	}
	above := strings.SplitAfter(before[:start], "\n")
	above = above[:len(above)-1] // what follows the last line break is empty
	next, _, _ := strings.Cut(below, "\n")
	next = strings.TrimSpace(next)
	ends := next == "" || next[0] == ']' || next[0] == '}'
	last := func() string { return strings.TrimSpace(above[len(above)-1]) }
	if ends {
		n := len(above)
		for n > 0 && strings.HasPrefix(strings.TrimSpace(above[n-1]), "#") {
			n--
		}
		if strings.Contains(strings.ToLower(strings.Join(above[n:], "")), strings.ToLower(e.name)) {
			above = above[:n]
		}
	}
	if ends && len(above) > 0 && last() == "" {
		above = above[:len(above)-1]
	}
	return strings.Join(above, "") + below
}

// items returns where the plain names of a list are, such as vlc or pkgs.vlc.
// The list begins at from, after its bracket.
func items(text string, from int) [][2]int {
	var out [][2]int
	for i, depth := from, 0; i < len(text); {
		if n := skip(text[i:]); n > 0 {
			i += n
			continue
		}
		switch c := text[i]; {
		case strings.IndexByte("([{", c) >= 0:
			depth++
		case strings.IndexByte(")]}", c) >= 0:
			if depth--; depth < 0 {
				return out
			}
		case letter(c):
			end := i
			for end < len(text) && (letter(text[end]) || strings.IndexByte("0123456789-'.", text[end]) >= 0) {
				end++
			}
			if depth == 0 {
				out = append(out, [2]int{i, end})
			}
			i = end
			continue
		}
		i++
	}
	return nil // the list does not end, so noa misunderstood something
}

func letter(c byte) bool { return c == '_' || c|0x20 >= 'a' && c|0x20 <= 'z' }

// skip returns the length of the comment or string at the start of the text.
func skip(text string) int {
	to := func(end string) int {
		if i := strings.Index(text, end); i >= 0 {
			return i + len(end)
		}
		return len(text)
	}
	switch {
	case strings.HasPrefix(text, "#"):
		return to("\n")
	case strings.HasPrefix(text, "/*"):
		return to("*/")
	case strings.HasPrefix(text, `"`):
		return quoted(text, 1, `"`)
	case strings.HasPrefix(text, "''"):
		return quoted(text, 2, "''")
	}
	return 0
}

func quoted(text string, i int, end string) int {
	for i < len(text) {
		rest := text[i:]
		switch {
		case end == `"` && rest[0] == '\\':
			i += 2
		case end == "''" && (strings.HasPrefix(rest, "'''") || strings.HasPrefix(rest, "''$")):
			i += 3
		case end == "''" && strings.HasPrefix(rest, `''\`):
			i += 4
		case strings.HasPrefix(rest, "$${"):
			i += 3
		case strings.HasPrefix(rest, end):
			return i + len(end)
		case strings.HasPrefix(rest, "${"):
			i += 2
			for depth := 1; depth > 0 && i < len(text); {
				if n := skip(text[i:]); n > 0 {
					i += n
					continue
				}
				switch text[i] {
				case '{':
					depth++
				case '}':
					depth--
				}
				i++
			}
		default:
			i++
		}
	}
	return len(text)
}
