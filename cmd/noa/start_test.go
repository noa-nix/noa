package main

import (
	"slices"
	"testing"

	"github.com/noa-nix/noa/internal/command"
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
