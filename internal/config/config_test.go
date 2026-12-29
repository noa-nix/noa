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
