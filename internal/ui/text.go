package ui

import (
	"regexp"
	"strings"
	"unicode"
)

const code = "\x1b[36m"

var (
	numbered = regexp.MustCompile(`^\d{1,2}[.)] `)
	sentence = regexp.MustCompile(`[.!?] +(?:\p{Lu}|` + "`)")
)

// format lays out an answer. It knows the little markup that the AI may use:
// points, "! " for what needs attention, **bold** and `commands`. With lead,
// the first line is the result and stands out.
func format(text string, width int, lead bool) []string {
	var out []string
	text = strings.TrimSpace(text)
	if m := sentence.FindStringIndex(text); lead && m != nil && !strings.Contains(text[:m[1]], "\n") {
		text = text[:m[0]+1] + "\n\n" + strings.TrimSpace(text[m[0]+1:]) // the result came with more in the same line
	}
	lines, block := strings.Split(text, "\n"), false
	for i, l := range lines {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "```") {
			block = !block
			continue
		}
		if block && l != "" {
			l = "`" + strings.ReplaceAll(l, "`", "'") + "`"
		}
		if l == "" {
			if len(out) > 0 && out[len(out)-1] != "" {
				out = append(out, "")
			}
			continue
		}
		if lead && len(l) > 2 && l[0] == '`' && strings.Index(l[1:], "`") == len(l)-2 {
			out = append(out, code+l[1:len(l)-1]+reset) // the terminal wraps it, so that it can be copied
			continue
		}
		mark, style, base := "", "", ""
		switch {
		case strings.HasPrefix(l, "- "), strings.HasPrefix(l, "* "), strings.HasPrefix(l, "• "):
			_, l, _ = strings.Cut(l, " ")
			mark, style = "  • ", blue
			if strings.HasPrefix(l, "! ") { // both marks at once
				l, mark, style = l[2:], "  ! ", yellow
			}
		case strings.HasPrefix(l, "! "):
			l, mark, style = l[2:], "  ! ", yellow
		case numbered.MatchString(l):
			var n string
			n, l, _ = strings.Cut(l, " ")
			mark, style = "  "+n+" ", blue
		case strings.HasPrefix(l, "#"):
			l, base = strings.TrimLeft(l, "# "), bold
		case lead && i == 0 && len(lines) > 1 && length(l) <= 200:
			base = bold
		}
		for j, part := range fill(words(l, base), max(10, width-length(mark))) {
			switch {
			case mark == "":
			case j == 0:
				part = style + mark + reset + part
			default:
				part = strings.Repeat(" ", length(mark)) + part
			}
			out = append(out, part)
		}
	}
	return out
}

// words splits a line and gives each word its style, so that a line can be
// broken anywhere between them.
func words(line, base string) []string {
	var out []string
	var word strings.Builder
	isBold, isCode, last := false, false, ""
	flush := func() {
		if word.Len() > 0 {
			if last != "" {
				word.WriteString(reset)
			}
			out = append(out, word.String())
		}
		word.Reset()
		last = ""
	}
	for line != "" {
		switch {
		case !isCode && strings.HasPrefix(line, "**") && (isBold || strings.Contains(line[2:], "**")):
			isBold, line = !isBold, line[2:]
			continue
		case line[0] == '`' && (isCode || strings.Contains(line[1:], "`")):
			isCode, line = !isCode, line[1:]
			continue
		}
		r := []rune(line[:min(len(line), 4)])[0]
		line = line[len(string(r)):]
		if unicode.IsSpace(r) {
			flush()
			continue
		}
		style := base
		if isBold {
			style = bold
		}
		if isCode {
			style = code
		}
		if style != last {
			if last != "" {
				word.WriteString(reset)
			}
			word.WriteString(style)
			last = style
		}
		word.WriteRune(r)
	}
	flush()
	return out
}

// fill puts as many words into each line as fit.
func fill(words []string, width int) []string {
	var out []string
	line := ""
	for _, w := range words {
		if line != "" && length(line)+1+length(w) > width {
			out, line = append(out, line), ""
		}
		if line != "" {
			line += " "
		}
		line += w
	}
	return append(out, line)
}
