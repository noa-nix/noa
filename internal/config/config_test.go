package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoad(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	key := filepath.Join(a, "key")
	for f, s := range map[string]string{
		key:                                 "k\n",
		filepath.Join(a, "config.yaml"):     "host: box\nrepo: /a\n",
		filepath.Join(a, "instructions.md"): "one",
		filepath.Join(b, "config.yaml"):     "repo: /b\nproviders:\n  - kind: claude\n  - {kind: chat, name: Mistral, url: 'https://x', key-file: '" + key + "', models: {normal: m}}\n",
		filepath.Join(b, "instructions.md"): "two",
	} {
		if err := os.WriteFile(f, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	c, err := Load([]string{a, b, "/does/not/exist"})
	if err != nil {
		t.Fatal(err)
	}
	if c.Host != "box" || c.Repo != "/b" || c.Instructions != "one\n\ntwo" {
		t.Errorf("%+v", c)
	}
	ps, err := c.Agents("fast")
	if err != nil || len(ps) != 2 || ps[0].Paid() || !ps[1].Paid() || ps[1].Name() != "Mistral" {
		t.Error(ps, err)
	}
}

func TestOnlyTheUserCanAllowTheGHLogin(t *testing.T) {
	system, user := t.TempDir(), t.TempDir()
	defer func(d string) { systemDir = d }(systemDir)
	systemDir = system
	if c, err := Load([]string{system, user}); err != nil || c.UseGHLogin {
		t.Fatalf("it must be off by default: %+v %v", c, err)
	}
	allow := func(dir string) {
		if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("use-gh-login: true\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	allow(user)
	if c, err := Load([]string{system, user}); err != nil || !c.UseGHLogin {
		t.Errorf("%+v %v", c, err)
	}
	allow(system)
	if _, err := Load([]string{system, user}); err == nil {
		t.Error("nobody can allow it for somebody else")
	}
}
