package notes

import (
	"slices"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

var (
	skipped = []atom.Atom{atom.Script, atom.Style, atom.Nav, atom.Footer, atom.Aside, atom.Noscript, atom.Svg, atom.Form, atom.Button, atom.Head, atom.Template, atom.Select, atom.Img}
	blocks  = []atom.Atom{atom.P, atom.Div, atom.Section, atom.Article, atom.Br, atom.Tr, atom.Ul, atom.Ol, atom.Pre, atom.Table, atom.Dt, atom.Dd, atom.Blockquote, atom.Header}
	titles  = []atom.Atom{atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6}
)

// plain returns the text of the main part of a web page.
func plain(page string) (string, error) {
	root, err := html.Parse(strings.NewReader(page))
	if err != nil {
		return "", err
	}
	find := func(want func(*html.Node) bool) *html.Node {
		for n := range root.Descendants() {
			if n.Type == html.ElementNode && want(n) {
				return n
			}
		}
		return nil
	}
	is := func(key string, values ...string) func(*html.Node) bool {
		return func(n *html.Node) bool {
			return slices.ContainsFunc(n.Attr, func(a html.Attribute) bool {
				return a.Key == key && slices.ContainsFunc(strings.Fields(a.Val), func(v string) bool { return slices.Contains(values, v) })
			})
		}
	}
	for _, want := range []func(*html.Node) bool{
		is("class", "markdown-body"), is("id", "mw-content-text"), is("role", "main"),
		func(n *html.Node) bool { return n.DataAtom == atom.Main },
		is("id", "content"),
	} {
		if n := find(want); n != nil {
			root = n
			break
		}
	}
	var b strings.Builder
	write(&b, root)
	var out []string
	for line := range strings.SplitSeq(b.String(), "\n") {
		if line = strings.Join(strings.Fields(line), " "); line != "" && line != "-" && strings.Trim(line, "#") != "" {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n"), nil
}

func write(b *strings.Builder, n *html.Node) {
	if n.Type == html.TextNode {
		b.WriteString(strings.ReplaceAll(n.Data, "\n", " "))
		return
	}
	if n.Type == html.CommentNode || slices.Contains(skipped, n.DataAtom) {
		return
	}
	block := slices.Contains(blocks, n.DataAtom)
	switch {
	case slices.Contains(titles, n.DataAtom):
		b.WriteString("\n## ")
		block = true
	case n.DataAtom == atom.Li:
		b.WriteString("\n- ")
	case n.DataAtom == atom.Td || n.DataAtom == atom.Th:
		b.WriteString(" ")
	case block:
		b.WriteString("\n")
	}
	for c := range n.ChildNodes() {
		write(b, c)
	}
	if block {
		b.WriteString("\n")
	}
}
