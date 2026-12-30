package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/noa-nix/noa/internal/nix"
)

func TestNews(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	if readNews() != nil || publish(nil) != nil {
		t.Error("there are none yet")
	}
	if err := publish(broken("box", "no such option")); err != nil {
		t.Fatal(err)
	}
	n := readNews()
	if n == nil || n.Problem != "no such option" || n.ID != broken("box", "no such option").ID || n.ID == broken("box", "other").ID {
		t.Error(n)
	}
	// Another system is running by now
	n.Running = "/nix/store/earlier"
	if err := writeFile(newsFile(), n); err != nil || readNews() != nil {
		t.Error(err, readNews())
	}
	if err := publish(nil); err != nil || readNews() != nil {
		t.Error(err)
	}
	if left, _ := filepath.Glob(filepath.Join(stateDir(), ".*")); len(left) > 0 {
		t.Error(left)
	}
}

func TestSummary(t *testing.T) {
	c := []nix.Change{{Name: "firefox", To: "143"}, {Name: "git", To: "2.60"}, {Name: "linux", To: "7.5"}}
	for want, changes := range map[string][]nix.Change{
		"No new versions, only parts of the system that were made anew": nil,
		"A new version: firefox 143":                                    c[:1],
		"3 new versions: linux 7.5, firefox 143, 1 more":                c,
	} {
		if got := summary(changes); got != want {
			t.Errorf("%q", got)
		}
	}
	if c[0].Name != "firefox" {
		t.Error("the order changed")
	}
}

func TestChanges(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	system := t.TempDir()
	if err := os.MkdirAll(stateDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	changed, err := changes(t.Context(), stateDir(), system)
	if err != nil {
		t.Fatal(err)
	}
	expect := func(what string, want bool) {
		t.Helper()
		select {
		case <-changed:
			if !want {
				t.Error("noticed", what)
			}
		case <-time.After(map[bool]time.Duration{true: 5 * time.Second, false: 200 * time.Millisecond}[want]):
			if want {
				t.Error("missed", what)
			}
		}
	}
	if err := writeFile(seenFile(), seen{}); err != nil {
		t.Fatal(err)
	}
	expect("its own file", false)
	if err := publish(&news{ID: "1"}); err != nil {
		t.Fatal(err)
	}
	expect("news", true)
	if err := publish(nil); err != nil {
		t.Fatal(err)
	}
	expect("no more news", true)
	if err := os.Symlink("/nix/store/x", filepath.Join(system, "current-system")); err != nil {
		t.Fatal(err)
	}
	expect("another system", true)
}
