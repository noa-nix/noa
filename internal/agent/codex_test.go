package agent

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCodexSeesOnlyItsLogin(t *testing.T) {
	bwrap, err := exec.LookPath("bwrap")
	if err != nil {
		t.Skip("bwrap is missing")
	}
	sh, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is missing")
	}
	if sh, err = filepath.EvalSymlinks(sh); err != nil {
		t.Fatal(err)
	}
	home, dir, outside := t.TempDir(), t.TempDir(), t.TempDir()
	write := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(home+"/auth.json", "old-login")
	write(home+"/AGENTS.md", "PRIVATE")
	write(home+"/sessions/1.jsonl", "PRIVATE")
	write(outside+"/secret", "PRIVATE")
	if err := os.Symlink(outside+"/secret", home+"/link"); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"config.toml", "empty", "system.md"} {
		write(filepath.Join(dir, f), "")
	}
	args, err := codexSandbox(bwrap, []string{"/nix/store"}, home, dir)
	if err != nil {
		t.Fatal(err)
	}
	// A renewed login may be written in place or moved over the old one
	script := `for f in /codex/* /codex/*/* ` + outside + `/secret /etc/nixos/flake.nix; do [ -f "$f" ] && echo "$f: $(<"$f")"; done; echo new-login >/codex/auth.json; exit 0`
	cmd := exec.CommandContext(t.Context(), args[0], append(args[1:], sh, "-c", script)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		if strings.Contains(string(out), "namespace") {
			t.Skip("no sandbox possible here: " + string(out))
		}
		t.Fatal(err, string(out))
	}
	if s := string(out); strings.Contains(s, "PRIVATE") || strings.Contains(s, "flake.nix") || !strings.Contains(s, "old-login") {
		t.Error(s)
	}
	if got, _ := os.ReadFile(home + "/auth.json"); string(got) != "new-login\n" {
		t.Errorf("the renewed login got lost: %q", got)
	}
}

func TestCodexEnv(t *testing.T) {
	env := codexEnv([]string{"OPENAI_API_KEY=k", "CODEX_API_KEY=k", "https_proxy=p", "HOME=/home/x"}, "t")
	if !slices.Contains(env, "https_proxy=p") || slices.ContainsFunc(env, func(s string) bool { return strings.Contains(s, "API_KEY") || s == "HOME=/home/x" }) {
		t.Error(env)
	}
}

func TestParseCodex(t *testing.T) {
	good := `{"type":"item.completed","item":{"type":"error","message":"a warning"}}
{"type":"item.completed","item":{"type":"agent_message","text":"Let me look."}}
{"type":"item.completed","item":{"type":"agent_message","text":"ok"}}
{"type":"turn.completed","usage":{}}`
	if out, err := parseCodex(good, "", nil); out != "ok" || err != nil {
		t.Error(out, err)
	}
	bad := `{"type":"error","message":"Reconnecting"}
{"type":"turn.failed","error":{"message":"You've hit your usage limit.\nmore"}}`
	if _, err := parseCodex(bad, "x", errors.New("exit 1")); err == nil || err.Error() != "You've hit your usage limit." {
		t.Error(err)
	}
	if _, err := parseCodex("", "WARNING\nbad config\n", errors.New("exit 1")); err == nil || err.Error() != "bad config" {
		t.Error(err)
	}
}
