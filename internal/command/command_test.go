package command

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, name, text string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestBuiltinsLoadAndUsersOverride(t *testing.T) {
	all, err := Load("/does/not/exist")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"install", "remove", "update", "fix"} {
		if all[n] == nil {
			t.Error("missing", n)
		}
	}
	a := write(t, "install.md", "---\ndescription: mine\n---\nhello")
	b := write(t, "disk.md", "---\ndescription: Disk\nread-only: true\n---\nWhat fills the disk?")
	all, err = Load(a, b)
	if err != nil || all["install"].Description != "mine" || !all["disk"].ReadOnly || all["fix"] == nil {
		t.Error(err, all)
	}
}

func TestBrokenOverrideDoesNotFallBack(t *testing.T) {
	all, err := Load(write(t, "fix.md", "---\ndescription: x\nread_only: true\n---\ny"))
	if err == nil || all["fix"] != nil || all["install"] == nil {
		t.Error(err, all["fix"])
	}
}

func TestRejects(t *testing.T) {
	for name, text := range map[string]string{
		"no settings":         "hello",
		"unknown placeholder": "---\ndescription: x\n---\n{{y}}",
		"unknown step":        "---\ndescription: x\nsteps: [rm]\n---\ny",
		"rest in the middle":  "---\ndescription: x\nargs: [{name: a, rest: true}, {name: b}]\n---\ny",
		"bad level":           "---\ndescription: x\nlevel: max\n---\ny",
	} {
		if _, err := parse("x", name, []byte(text)); err == nil {
			t.Error(name, "was accepted")
		}
	}
	if _, err := parse("help", "x", []byte("---\ndescription: x\n---\ny")); err == nil {
		t.Error("reserved name was accepted")
	}
}

func TestFill(t *testing.T) {
	c, err := parse("backup", "x", []byte("---\ndescription: x\nargs:\n  - {name: when, choices: [daily, weekly]}\n  - {name: dir, pattern: '/.*', optional: true, rest: true}\n---\n{{when}} of {{ dir }}"))
	if err != nil {
		t.Fatal(err)
	}
	// Values are not expanded again
	if got, err := c.Fill([]string{"daily", "/{{when}}", "/b"}); got != "daily of /{{when}} /b" || err != nil {
		t.Error(got, err)
	}
	for _, bad := range [][]string{{}, {"hourly"}, {"daily", "home"}} {
		if _, err := c.Fill(bad); err == nil {
			t.Error("accepted", bad)
		}
	}
	all, _ := Load()
	short, err := parse("short", "x", []byte("---\ndescription: x\n---\ny"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := short.Fill([]string{"my", "driver"}); err == nil || !strings.Contains(err.Error(), "quotes") {
		t.Error(err)
	}
	if c, _ := Match(all, []string{"install firefox please"}); c != nil {
		t.Error("a sentence was taken for a command")
	}
}
