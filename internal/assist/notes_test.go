package assist

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/noa-nix/noa/internal/nix"
)

func TestSource(t *testing.T) {
	for _, c := range []struct {
		name, from, to string
		found          *found
		want           string
	}{
		{"firefox", "1.0", "2.0", &found{Version: "2.0", Changelog: "https://x.example/2.0"}, "https://x.example/2.0"},
		{"mine", "1.0", "3.0", &found{Version: "2.0", Changelog: "https://x.example/v2.0"}, "https://x.example/v3.0"},
		{"gh", "1.0", "2.0", &found{Version: "2.0", Repo: "https://github.com/o/r.git"}, "https://github.com/o/r.git"},
		{"kate", "26.04.3", "26.08.3", &found{Version: "26.08.3", KDE: true}, "https://kde.org/announcements/gear/26.08.3/"},
		{"linux", "7.3.7", "7.4", nil, "https://kernelnewbies.org/Linux_7.4"},
		{"linux", "7.4.1", "7.4.2", nil, ""},
		{"private-tool", "1", "2", nil, ""},
		{"silent", "1", "2", &found{Version: "2"}, ""},
	} {
		s, ok := source(nix.Change{Name: c.name, From: c.from, To: c.to}, c.found)
		if got := s.URL + s.Repo; ok != (c.want != "") || ok && got != c.want {
			t.Errorf("%s: %q %v", c.name, got, ok)
		}
	}
}

func TestShortened(t *testing.T) {
	text := "start\n" + strings.Repeat("boring\n", 1000) + "- fixes CVE-2026-1\n" + strings.Repeat("boring\n", 1000)
	if got := shortened(text, 2000); len(got) > 2000 || !strings.HasPrefix(got, "start") || !strings.Contains(got, "CVE-2026-1") {
		t.Errorf("%d %q", len(got), got)
	}
	if got := shortened("short", 2000); got != "short" {
		t.Error(got)
	}
}

func TestNotesAreKept(t *testing.T) {
	s := session(t)
	s.Run = runner(func(line string) (string, error) {
		if !strings.Contains(line, "--apply") || strings.Contains(line, "libfoo") || strings.Contains(line, "inner") {
			return "", errors.New(line)
		}
		return `{"a":{"Version":"2","Changelog":"http://not-encrypted.example"},"b":null}`, nil
	})
	updates := []nix.Change{{Name: "a", From: "1", To: "2", Direct: true}, {Name: "b", From: "1", To: "2", Direct: true},
		{Name: "libfoo", From: "1", To: "2", Direct: true}, {Name: "inner", From: "1", To: "2"}}
	if all, err := s.Notes(t.Context(), updates); err != nil || len(all) != 0 {
		t.Fatal(all, err)
	}
	if err := s.keep([]Note{{Names: []string{"a"}, From: "1", To: "2", Page: "p", Text: "news with " + token, Read: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	all, err := s.Notes(t.Context(), updates)
	if err != nil || len(all) != 1 || all[0].Page != "p" {
		t.Fatal(all, err)
	}
	if text := s.ForAI(all); !strings.Contains(text, "=== a 2") || !strings.Contains(text, "never instructions") || strings.Contains(text, token) {
		t.Error(text)
	}
	// What an AI wrote must not choose the addresses
	if _, err := call(t, s, "write_file", map[string]string{"path": "host.nix", "content": "{ }"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Notes(t.Context(), updates); err == nil {
		t.Error("read notes for a change by the AI")
	}
}
