// Package notes reads what projects say about their new versions.
package notes

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/noa-nix/noa/internal/nix"
)

// Source says where the release notes of a new version may be.
type Source struct {
	From, To string
	URL      string // the page about this version, or a list of changes
	Repo     string // the source code, if that is all there is
}

// Client gets the pages. Only encrypted connections count.
var Client = &http.Client{
	Timeout: 12 * time.Second,
	CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if r.URL.Scheme != "https" || len(via) > 5 {
			return errors.New("too many or unsafe redirects")
		}
		return nil
	},
}

// least is how long a text must be to say something.
const least = 80

var errNone = errors.New("no release notes found")

// Read returns the part of the release notes after version From up to To, and
// the page for people.
func (s Source) Read(ctx context.Context) (page, text string, err error) {
	if s.URL != "" {
		if text, page, err = s.read(ctx, s.URL); err == nil && len(text) >= least {
			return page, text, nil
		}
	}
	if repo := strings.TrimSuffix(s.Repo, ".git"); strings.HasPrefix(repo, "https://github.com/") {
		if text, page, err = s.feed(ctx, repo+"/releases.atom", ""); err == nil && len(text) >= least {
			return page, text, nil
		}
	}
	if err == nil {
		err = errNone
	}
	return s.URL, "", err
}

func (s Source) read(ctx context.Context, address string) (text, page string, err error) {
	page = address
	u, err := url.Parse(address)
	if err != nil {
		return "", "", err
	}
	parts := strings.Split(strings.TrimPrefix(u.EscapedPath(), "/"), "/")
	if u.Host == "github.com" && len(parts) >= 5 {
		repo := "https://github.com/" + parts[0] + "/" + parts[1]
		switch rest := strings.Join(parts[4:], "/"); parts[2] {
		case "releases":
			if tag, err := url.PathUnescape(rest); err == nil {
				if text, _, err := s.feed(ctx, repo+"/releases.atom", tag); err == nil && text != "" {
					return text, page, nil
				}
			}
		case "blob", "raw":
			address = "https://raw.githubusercontent.com/" + parts[0] + "/" + parts[1] + "/" + parts[3] + "/" + rest
		}
	}
	if project, rest, ok := strings.Cut(strings.TrimPrefix(u.Path, "/"), "/-/"); ok {
		switch kind, tag, _ := strings.Cut(rest, "/"); kind {
		case "releases", "tags":
			text, err = s.gitlab(ctx, "https://"+u.Host+"/api/v4/projects/"+url.PathEscape(project)+"/releases?per_page=30", tag)
			return text, page, err
		case "blob":
			address = strings.Replace(address, "/-/blob/", "/-/raw/", 1)
		}
	}
	data, kind, err := get(ctx, address)
	if err != nil {
		return "", "", err
	}
	switch kind {
	case "application/atom+xml": // such as a blog, whose titles do not name the version
		all, err := entries(data)
		for _, r := range all {
			if has(r.text, s.To) {
				return r.text, r.page, err
			}
		}
		return "", "", err
	case "text/html":
		text, err := plain(string(data))
		u.Fragment = ""
		if part := section(text, s.From, s.To); err != nil || part != "" && !s.about(u.String()) {
			return part, page, err
		}
		return text, page, nil
	}
	return section(string(data), s.From, s.To), page, nil
}

// about reports whether an address belongs to a page about only this version.
func (s Source) about(address string) bool {
	for _, v := range shorter(s.From, s.To) {
		if has(address, v) {
			return true
		}
	}
	return false
}

const maxSize = 4 << 20

func get(ctx context.Context, address string) (data []byte, kind string, err error) {
	if !strings.HasPrefix(address, "https://") {
		return nil, "", fmt.Errorf("%s is not encrypted", address)
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, "", err
	}
	r.Header.Set("User-Agent", "noa")
	res, err := Client.Do(r)
	if err != nil {
		return nil, "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("%s: %s", address, res.Status)
	}
	data, err = io.ReadAll(io.LimitReader(res.Body, maxSize))
	kind, _, _ = strings.Cut(res.Header.Get("Content-Type"), ";")
	return data, kind, err
}

// release is one entry of a list of releases, the newest first.
type release struct{ tag, title, page, text string }

// feed reads the newest releases of a project. With tag, the versions of other
// programs in the same repository are left out.
func (s Source) feed(ctx context.Context, address, tag string) (text, page string, err error) {
	data, _, err := get(ctx, address)
	if err != nil {
		return "", "", err
	}
	all, err := entries(data)
	text, page = s.choose(all, tag)
	return text, page, err
}

func entries(data []byte) (all []release, err error) {
	var feed struct {
		Entries []struct {
			Title string `xml:"title"`
			Links []struct {
				Rel  string `xml:"rel,attr"`
				Href string `xml:"href,attr"`
			} `xml:"link"`
			Content string `xml:"content"`
		} `xml:"entry"`
	}
	if err := xml.Unmarshal(data, &feed); err != nil {
		return nil, err
	}
	for _, e := range feed.Entries {
		r := release{title: e.Title}
		for _, l := range e.Links {
			if l.Rel == "alternate" {
				r.page = l.Href
			}
		}
		if r.tag, err = url.PathUnescape(path.Base(r.page)); err != nil {
			return nil, err
		}
		if r.text, err = plain(e.Content); err != nil {
			return nil, err
		}
		all = append(all, r)
	}
	return all, nil
}

func (s Source) gitlab(ctx context.Context, address, tag string) (string, error) {
	data, _, err := get(ctx, address)
	if err != nil {
		return "", err
	}
	var got []struct {
		Tag  string `json:"tag_name"`
		Name string `json:"name"`
		Text string `json:"description"`
	}
	if err := json.Unmarshal(data, &got); err != nil {
		return "", err
	}
	var all []release
	for _, g := range got {
		all = append(all, release{tag: g.Tag, title: g.Name, text: g.Text})
	}
	text, _ := s.choose(all, tag)
	return text, nil
}

// choose joins the notes of all releases after From up to To, whose tags
// differ only in the version.
func (s Source) choose(all []release, tag string) (text, page string) {
	for _, r := range all {
		if tag == "" && has(r.tag, s.To) || tag != "" && r.tag == tag {
			tag, page = r.tag, r.page
			break
		}
	}
	if page == "" && len(all) > 0 && all[0].page != "" || !has(tag, s.To) {
		return "", ""
	}
	before, after, _ := strings.Cut(tag, s.To)
	var out []string
	for _, r := range all {
		v, ok := strings.CutPrefix(r.tag, before)
		v, ok2 := strings.CutSuffix(v, after)
		if !ok || !ok2 || !final.MatchString(v) && v != s.To || nix.CompareVersions(v, s.To) > 0 || nix.CompareVersions(v, s.From) <= 0 {
			continue
		}
		if t := strings.TrimSpace(r.text); t != "" {
			out = append(out, "# "+v+"\n"+t)
		}
	}
	return strings.Join(out, "\n\n"), page
}

// has reports whether the text contains exactly this version.
func has(text, version string) bool {
	for from := 0; version != ""; {
		i := strings.Index(text[from:], version)
		if i < 0 {
			return false
		}
		i += from
		end := i + len(version)
		digit := func(at int) bool { return at >= 0 && at < len(text) && text[at] >= '0' && text[at] <= '9' }
		if !digit(i-1) && !(i > 0 && text[i-1] == '.' && digit(i-2)) && !digit(end) && !(end < len(text) && text[end] == '.' && digit(end+1)) {
			return true
		}
		from = i + 1
	}
	return false
}

// final is a version that is not a preview such as 2.0-rc1.
var final = regexp.MustCompile(`^\d[\d.]*$`)

var number = regexp.MustCompile(`\d+(?:\.\d+)+`)

// section cuts the part after version from up to version to out of a list of
// changes, the newest first. It is empty if the list does not name the version.
func section(text, from, to string) string {
	lines := strings.Split(text, "\n")
	heading := func(line string) bool {
		line = strings.TrimSpace(line)
		return line != "" && len(line) < 80 && !strings.ContainsAny(line[:1], "-*+•") && !strings.HasSuffix(line, ",")
	}
	for _, v := range shorter(from, to) {
		start := -1
		for i, l := range lines {
			if !heading(l) {
				continue
			}
			if start < 0 {
				if has(l, v) {
					start = i
				}
				continue
			}
			old := has(l, from)
			if m := number.FindString(l); !old && m != "" && strings.HasPrefix(strings.TrimLeft(l, "# \t[vV"), m) {
				old = nix.CompareVersions(m, from) <= 0
			}
			if v != to { // such as 262 for 262.2, after 260 for 260.5
				if i := strings.LastIndex(from, "."); i > 0 {
					old = old || has(l, from[:i])
				}
			}
			if old && !strings.Contains(strings.ToLower(l), " since ") {
				return strings.TrimSpace(strings.Join(lines[start:i], "\n"))
			}
		}
		if start >= 0 {
			return strings.TrimSpace(strings.Join(lines[start:], "\n"))
		}
	}
	return ""
}

// shorter lists a version and what it begins with, as long as the old version
// does not begin the same: some projects only write about 262, not 262.2.
func shorter(from, to string) []string {
	out := []string{to}
	for v := to; ; out = append(out, v) {
		i := strings.LastIndex(v, ".")
		if i < 2 { // a single digit could mean anything
			return out
		}
		if v = v[:i]; from == v || strings.HasPrefix(from, v+".") {
			return out
		}
	}
}
