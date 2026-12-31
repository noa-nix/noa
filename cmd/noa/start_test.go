package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/noa-nix/noa/internal/assist"
	"github.com/noa-nix/noa/internal/command"
	"github.com/noa-nix/noa/internal/nix"
	"github.com/noa-nix/noa/internal/repo"
)

func TestSplit(t *testing.T) {
	all, err := command.Load()
	if err != nil {
		t.Fatal(err)
	}
	for line, want := range map[string][]string{
		"update":                    {"update"},
		"update kargo":              {"update", "kargo"},
		"update my driver please":   {"update my driver please"},
		"install firefox and vlc":   {"install", "firefox", "and", "vlc"},
		"continue with the other":   {"continue", "with", "the", "other"},
		"search vlc":                {"search", "vlc"},
		"search my logs for errors": {"search my logs for errors"},
		"rollback 144":              {"rollback", "144"},
		"why is the fan so loud?":   {"why is the fan so loud?"},
		"history of my wifi errors": {"history of my wifi errors"},
	} {
		if got := split(line, all); !slices.Equal(got, want) {
			t.Errorf("%q: %q", line, got)
		}
	}
}

func TestWaiting(t *testing.T) {
	w := waiting{News: []string{"a", "b", "c", "d", "e"}, Held: []string{"kargo 2"}}
	if got := w.String(); got != "a, b, c, 2 more (held back by a note: kargo 2)" {
		t.Error(got)
	}
	if got := (waiting{}).String(); got != "none" {
		t.Error(got)
	}
}

func TestAnUpdateWithoutNewVersions(t *testing.T) {
	if got := unchanged(&assist.Checked{Exact: true}); !strings.Contains(got, "None of your programs") || !strings.Contains(got, "manual") {
		t.Error(got)
	}
	if got := unchanged(&assist.Checked{Exact: true, Same: true}); !strings.Contains(got, "changes nothing") {
		t.Error(got)
	}
	if got := unchanged(&assist.Checked{Again: []string{"a", "b", "c", "d"}}); !strings.Contains(got, "a, b, c and 1 more") || strings.Contains(got, "None of") {
		t.Error(got)
	}
}

func TestDetails(t *testing.T) {
	lock := func(at string) []byte {
		return []byte(`{"root":"r","nodes":{"r":{"inputs":{"nixpkgs":"n"}},"n":{"locked":{"rev":"` + at + `","lastModified":` + at + `}}}}`)
	}
	c := &assist.Checked{
		Updates: []nix.Change{{Name: "firefox", From: "1", To: "2", Direct: true, Chosen: true}, {Name: "zlib", From: "3", To: "4"}},
		Files:   []repo.Change{{Path: "flake.lock", Before: lock("0"), After: lock("86400")}, {Path: "a.nix", Before: []byte("old\n"), After: []byte("new\x1b[2J\n")}},
		Notes:   []assist.Note{{Names: []string{"firefox", "a", "b", "c"}, To: "2", Page: "https://example.org/2"}},
		Plan:    nix.Plan{Build: []string{"/nix/store/00000000000000000000000000000000-etc.drv"}, Fetch: []string{"/nix/store/00000000000000000000000000000000-firefox-2"}},
	}
	var out []string
	for _, l := range detailed(c) {
		out = append(out, l.Text)
	}
	text := strings.Join(out, "\n")
	for _, want := range []string{"new version (1)\n    firefox", "1 → 2", "3 → 4", "a.nix", "-old", "+new", "nixpkgs +1 day", "firefox, a, b and 1 more 2", "https://example.org/2", "Downloads (1", "    firefox-2", "Built on this computer (1)", "    etc"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in\n%s", want, text)
		}
	}
	if strings.Contains(text, "\x1b") || strings.Contains(text, ".drv") || strings.Contains(text, "lastModified") {
		t.Error(text)
	}
}
