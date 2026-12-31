package notes

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestSection(t *testing.T) {
	const list = "# Changes\n\n## 1.10.0 (2026-02-02)\nten\n\n## [v1.9.1]\n- fixed in 1.8.0,\nnine\n## 1.8.0\neight\n"
	const news = "NEWS\n\nCHANGES WITH 262:\n  * new\n\nCHANGES WITH 261:\n  * also\n\nCHANGES WITH 260:\n  * old\n"
	for _, c := range []struct{ text, from, to, want, not string }{
		{list, "1.8.0", "1.9.1", "nine", "eight"},
		{list, "1.8.0", "1.10.0", "nine", "eight"},
		{list, "1.8.5", "1.10.0", "nine", "eight"}, // the old version is not in the list
		{list, "1.9.1", "1.10.0", "ten", "nine"},
		{list, "1.10.0", "1.11.0", "", "ten"},
		{list, "1.0.0", "1.8.0", "eight", "nine"},
		{news, "260.5", "262.2", "also", "old"},
		{news, "262.1", "262.2", "", "new"},
		{"App-1.58\nOverview of changes since App-1.56\n* new\nApp-1.56\nold", "1.56.0", "1.58.0", "new", "old"},
		{"uses KV v2 now\n", "1.21.4", "2.0.3", "", "KV"},
	} {
		got := section(c.text, c.from, c.to)
		if (got == "") != (c.want == "") || !strings.Contains(got, c.want) || strings.Contains(got, c.not) {
			t.Errorf("%s to %s: %q", c.from, c.to, got)
		}
	}
}

func TestHas(t *testing.T) {
	for text, want := range map[string]bool{"v1.2": true, "desktop-v1.2": true, "1.2.": true, "11.2": false, "1.23": false, "1.2.3": false, "0.1.2": false, "1.2.3 1.2": true, "": false} {
		if has(text, "1.2") != want {
			t.Error(text)
		}
	}
}

func TestPlain(t *testing.T) {
	got, err := plain(`<html><head><title>x</title></head><body><nav>Menu</nav><main><h2>New &amp; <b>shiny</b></h2><script>bad()</script><ul><li>One
two</li><li>Three</li></ul><p>End</p></main><footer>Legal</footer></body></html>`)
	if err != nil || got != "## New & shiny\n- One two\n- Three\nEnd" {
		t.Errorf("%q %v", got, err)
	}
}

// web answers for all hosts; "host/path" leads to the page.
func web(t *testing.T, pages map[string]string) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		text, ok := pages[r.Header.Get("Real-Host")+r.URL.EscapedPath()]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
		}
		if strings.HasPrefix(text, "<html") {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
		} else if strings.HasPrefix(text, "<?xml") {
			w.Header().Set("Content-Type", "application/atom+xml; charset=UTF-8")
		} else {
			w.Header().Set("Content-Type", "text/plain")
		}
		_, _ = w.Write([]byte(text))
	}))
	to, _ := url.Parse(server.URL)
	old, inner := Client, server.Client().Transport
	Client = &http.Client{Transport: trip(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		r.Header.Set("Real-Host", r.URL.Host)
		r.URL.Host = to.Host
		return inner.RoundTrip(r)
	})}
	t.Cleanup(func() { Client = old; server.Close() })
}

type trip func(*http.Request) (*http.Response, error)

func (f trip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func entry(tag, text string) string {
	return `<entry><title>x</title><link rel="alternate" href="https://github.com/o/r/releases/tag/` + tag + `"/><content type="html">&lt;p&gt;` + text + `&lt;/p&gt;</content></entry>`
}

func TestRead(t *testing.T) {
	three := "three" + strings.Repeat(" and more", 10)
	const two = "two"
	web(t, map[string]string{
		"github.com/o/r/releases.atom": `<?xml version="1.0"?><feed xmlns="http://www.w3.org/2005/Atom">` +
			entry("web-v1.4", "other") + entry("app-v1.4", "too new") + entry("app-v1.3", three) + entry("app-v1.3-rc1", "new preview") + entry("web-v1.3", "other") + entry("app-v1.2", two) + entry("app-v1.1", "one") + `</feed>`,
		"raw.githubusercontent.com/o/r/v1.3/NEWS.md":     "# 1.3\n" + three + "\n# 1.2\ntwo\n# 1.1\none\n",
		"lab.example/api/v4/projects/a%2Fb%2Fc/releases": `[{"tag_name":"v1.3","description":"` + three + `"},{"tag_name":"v1.2","description":"two"},{"tag_name":"v1.1","description":"one"}]`,
		"app.example/1.3/":           "<html><body><main><h1>News</h1><p>" + three + "</p><p>two</p></main></body></html>",
		"blog.example/feed":          `<?xml version="1.0"?><feed xmlns="http://www.w3.org/2005/Atom">` + entry("a", "about 1.4") + entry("b", "about 1.3 two "+three) + `</feed>`,
		"github.com/o/empty/NEWS.md": "see elsewhere",
	})
	for _, s := range []Source{
		{URL: "https://github.com/o/r/releases/tag/app-v1.3"},
		{URL: "https://github.com/o/r/blob/v1.3/NEWS.md"},
		{URL: "https://lab.example/a/b/c/-/releases/v1.3"},
		{URL: "https://app.example/1.3/"},
		{URL: "https://blog.example/feed"},
		{URL: "https://github.com/o/empty/blob/main/NEWS.md", Repo: "https://github.com/o/r.git"},
	} {
		s.From, s.To = "1.1", "1.3"
		page, text, err := s.Read(t.Context())
		if err != nil || !strings.HasPrefix(page, "https://") || !strings.Contains(text, three) || !strings.Contains(text, two) ||
			strings.Contains(text, "one") || strings.Contains(text, "new") || strings.Contains(text, "other") && s.Repo == "" {
			t.Errorf("%+v: %q %q %v", s, page, text, err)
		}
	}
	for _, s := range []Source{{URL: "http://app.example/1.3/"}, {URL: "https://app.example/nothing"}, {}, {URL: "https://github.com/o/r/releases/tag/app-v1.9"}} {
		s.From, s.To = "1.1", "1.9"
		if _, text, err := s.Read(t.Context()); err == nil || text != "" {
			t.Errorf("%+v: %q %v", s, text, err)
		}
	}
}
