package agent

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/noa-nix/noa/internal/lang"
	"github.com/noa-nix/noa/internal/proc"
)

// Codex uses the installed, signed-in Codex. Not all of its own tools can be
// turned off, so it runs in a sandbox in which it sees nothing but itself, its
// login and the tools of noa.
type Codex struct{ Model, Effort string }

func (Codex) Name() string { return "Codex" }
func (Codex) Paid() bool   { return false }

// What Codex needs of /etc. The files are often links into the Nix store.
var codexEtc = []string{"/etc/resolv.conf", "/etc/hosts", "/etc/passwd", "/etc/localtime",
	"/etc/ssl/certs/ca-certificates.crt", "/etc/codex/requirements.toml"}

// codexKeeps are the files in the folder of Codex that it may see: the login,
// which it renews now and then, and the locks for that.
var codexKeeps = []string{"auth.json", "auth.json.lock", "auth.lock", "installation_id"}

// codexSandbox returns the start of a command line. dir holds the files of
// this request and appears as /noa.
func codexSandbox(bwrap string, store []string, home, dir string) ([]string, error) {
	args := []string{bwrap, "--unshare-all", "--share-net", "--die-with-parent", "--proc", "/proc", "--dev", "/dev",
		"--tmpfs", "/tmp", "--dir", "/work", "--ro-bind", dir, "/noa", "--ro-bind", filepath.Join(dir, "config.toml"), "/etc/codex/config.toml"}
	for _, p := range store {
		args = append(args, "--ro-bind", p, p)
	}
	for _, f := range codexEtc {
		if real, err := filepath.EvalSymlinks(f); err == nil {
			args = append(args, "--ro-bind", real, f)
		}
	}
	// The folder itself stays writable, because a renewed login that gets lost
	// would sign the user out. Everything else in it is private.
	args = append(args, "--bind", home, "/codex")
	entries, err := os.ReadDir(home)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		at := "/codex/" + e.Name()
		switch {
		case slices.Contains(codexKeeps, e.Name()):
		case e.IsDir():
			args = append(args, "--tmpfs", at)
		case e.Type().IsRegular():
			args = append(args, "--ro-bind", filepath.Join(dir, "empty"), at)
		} // links lead to places that do not exist in the sandbox
	}
	return append(args, "--chdir", "/work", "--"), nil
}

func codexConfig(url string) string {
	return fmt.Sprintf(`model_instructions_file = "/noa/system.md"
approval_policy = "never"
sandbox_mode = "read-only"
web_search = "disabled"
project_doc_max_bytes = 0
sqlite_home = "/tmp"

[features]
shell_tool = false
unified_exec = false
view_image = false
multi_agent = false
apps = false
plugins = false
hooks = false
browser_use = false
computer_use = false
image_generation = false

[agents]
enabled = false

[skills]
include_instructions = false
bundled = { enabled = false }

[mcp_servers.noa]
url = %q
bearer_token_env_var = "NOA_TOKEN"
required = true
tool_timeout_sec = 900
default_tools_approval_mode = "approve"
`, url)
}

// codexEnv passes on only what Codex needs. API keys stay out, because Codex
// would bill them instead of using the subscription.
func codexEnv(env []string, token string) []string {
	out := []string{"HOME=/tmp", "CODEX_HOME=/codex", "PATH=/nonexistent", "NOA_TOKEN=" + token,
		"SSL_CERT_FILE=/etc/ssl/certs/ca-certificates.crt"}
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if slices.Contains([]string{"HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "ALL_PROXY"}, strings.ToUpper(name)) {
			out = append(out, kv)
		}
	}
	return out
}

// Answer implements Provider.
func (c Codex) Answer(ctx context.Context, r Request) (string, error) {
	bin, err := exec.LookPath("codex")
	if err != nil {
		return "", errors.New(lang.T("Codex is not installed"))
	}
	if bin, err = filepath.EvalSymlinks(bin); err != nil {
		return "", err
	}
	bwrap, err := exec.LookPath("bwrap")
	if err != nil {
		return "", errors.New(lang.T("bubblewrap (bwrap) is missing, and noa does not run Codex without it"))
	}
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		user, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		home = filepath.Join(user, ".codex")
	}
	if _, err := os.Stat(filepath.Join(home, "auth.json")); err != nil {
		return "", errors.New(lang.T("Codex is not signed in; run: codex login"))
	}
	// The whole store would contain copies of the configuration
	paths, err := exec.CommandContext(ctx, "nix-store", "-qR", bin).Output()
	if err != nil {
		return "", errors.New(lang.T("noa can only use a Codex that was installed with Nix"))
	}

	srv, err := serveTools(r.Tools)
	if err != nil {
		return "", err
	}
	defer srv.Close()
	dir, err := os.MkdirTemp("", "noa-codex-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	for name, text := range map[string]string{"system.md": r.System, "config.toml": codexConfig(srv.url), "empty": ""} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			return "", err
		}
	}
	sandbox, err := codexSandbox(bwrap, strings.Fields(string(paths)), home, dir)
	if err != nil {
		return "", err
	}
	run := func(stdin string, args ...string) (stdout, stderr string, err error) {
		all := append(append(slices.Clone(sandbox), bin), args...)
		cmd := exec.CommandContext(ctx, all[0], all[1:]...)
		cmd.Env = codexEnv(os.Environ(), srv.token)
		cmd.Stdin = strings.NewReader(stdin)
		proc.Contain(cmd)
		var o, e bytes.Buffer
		cmd.Stdout, cmd.Stderr = &o, &e
		err = cmd.Run()
		return o.String(), e.String(), err
	}

	if out, errs, err := run("", "login", "status"); err != nil || !strings.Contains(out+errs, "ChatGPT") {
		if err == nil {
			return "", errors.New(lang.T("Codex is signed in with an API key, which costs money for each request; sign in with ChatGPT instead"))
		}
		return "", errors.New(cmp.Or(firstLine(out), firstLine(errs), err.Error()))
	}
	args := []string{"exec", "--json", "--ephemeral", "--skip-git-repo-check", "--ignore-user-config", "--ignore-rules",
		"--effort", cmp.Or(c.Effort, "medium")}
	if c.Model != "" {
		args = append(args, "--model", c.Model)
	}
	out, errs, err := run(transcript(r.History), append(args, "-")...)
	answer, err := parseCodex(out, errs, err)
	if err == nil {
		err = srv.reached()
	}
	return answer, err
}

// parseCodex reads the events. The last message is the answer.
func parseCodex(stdout, stderr string, runErr error) (string, error) {
	var answer, failure string
	done := false
	for line := range strings.Lines(stdout) {
		var e struct {
			Type    string
			Message string
			Error   struct{ Message string }
			Item    struct{ Type, Text string }
		}
		if json.Unmarshal([]byte(line), &e) != nil {
			continue
		}
		switch e.Type {
		case "item.completed":
			if e.Item.Type == "agent_message" {
				answer = e.Item.Text
			}
		case "turn.completed":
			done = true
		case "turn.failed":
			failure = e.Error.Message
		case "error":
			failure = cmp.Or(failure, e.Message)
		}
	}
	if done && runErr == nil {
		return answer, nil
	}
	lines := strings.Split(strings.TrimSpace(stderr), "\n")
	return "", errors.New(cmp.Or(firstLine(failure), lines[len(lines)-1], lang.T("Codex stopped without an answer")))
}
