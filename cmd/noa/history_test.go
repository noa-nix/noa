package main

import (
	"slices"
	"testing"
	"time"

	"github.com/noa-nix/noa/internal/nix"
)

func TestTakeBack(t *testing.T) {
	all := []nix.Generation{{Number: 1, Path: "a"}, {Number: 2, Path: "b"}, {Number: 3, Path: "c"}, {Number: 5, Path: "b"}}
	known := map[int]applied{2: {"b", "update", "c2"}, 3: {"c", "install x", "c3"}, 5: {"b", "back to 2", ""}}
	c, titles, err := takeBack(all, known, 0, 3)
	if err != nil || !slices.Equal(c, []string{"c3", "c2"}) || !slices.Equal(titles, []string{"install x", "update"}) {
		t.Errorf("%v %v %v", c, titles, err)
	}
	if c, _, err := takeBack(all, known, 2, 3); err != nil || len(c) != 0 {
		t.Errorf("the configuration did not change with 5: %v %v", c, err)
	}
	known[3] = applied{"other", "install x", "c3"}
	if _, _, err := takeBack(all, known, 0, 3); err == nil {
		t.Error("3 is another system than noa remembers")
	}
}

func TestDay(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 30, 0, 0, time.Local)
	for want, at := range map[string]time.Time{
		"today 00:10":     now.Add(-20 * time.Minute),
		"yesterday 23:50": now.Add(-40 * time.Minute),
		"15 Dec 2026":     time.Date(2026, 12, 15, 9, 0, 0, 0, time.Local),
	} {
		if got := day(at, now); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestBrief(t *testing.T) {
	got := brief([]nix.Change{{Name: "a", To: "2"}, {Name: "b", To: "3"}, {Name: "linux", To: "7.4"}})
	if got != "linux 7.4, a 2, 1 more" {
		t.Error(got)
	}
	if brief(nil) != "settings only" {
		t.Error("nothing changed in versions")
	}
}
