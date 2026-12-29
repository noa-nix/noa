package agent

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Claude uses the installed, signed-in Claude Code. noa never touches the
// login; Claude Code's own tools are off, so it can only use those of noa.
type Claude struct{ Model string }

func (Claude) Name() string { return "Claude" }
func (Claude) Paid() bool   { return false }

func claudeArgs(system, config, model string) []string {
	return []string{
		"-p", "--output-format", "json", "--model", model,
		"--tools", "", "--allowedTools", "mcp__noa",
		"--strict-mcp-config", "--mcp-config", config,
		"--setting-sources", "", "--disable-slash-commands", "--no-session-persistence",
		"--system-prompt", system,
	}
}

// claudeEnv drops API keys: with one set, Claude Code would bill it instead of
// using the subscription. The other variables mark a session it runs inside.
func claudeEnv(env []string) []string {
	out := slices.DeleteFunc(slices.Clone(env), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return name == "ANTHROPIC_API_KEY" || name == "ANTHROPIC_AUTH_TOKEN" ||
			name == "CLAUDECODE" || strings.HasPrefix(name, "CLAUDE_CODE_")
	})
	return append(out, "MCP_TOOL_TIMEOUT=900000") // checking a configuration can take minutes
}

// Answer implements Provider.
func (c Claude) Answer(ctx context.Context, r Request) (string, error) {
	bin, err := exec.LookPath("claude")
	if err != nil {
		return "", errors.New("Claude Code is not installed")
	}
	url, token, stop, err := serveTools(r.Tools)
	if err != nil {
		return "", err
	}
	defer stop()
	dir, err := os.MkdirTemp("", "noa-claude-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	// A private file, because other users can see command lines
	conf, err := json.Marshal(map[string]any{"mcpServers": map[string]any{"noa": map[string]any{
		"type": "http", "url": url, "headers": map[string]string{"Authorization": "Bearer " + token},
	}}})
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "mcp.json")
	if err := os.WriteFile(path, conf, 0o600); err != nil {
		return "", err
	}

	cmd := exec.CommandContext(ctx, bin, claudeArgs(r.System, path, cmp.Or(c.Model, "sonnet"))...)
	cmd.Dir, cmd.Env = dir, claudeEnv(os.Environ())
	cmd.Stdin = strings.NewReader(transcript(r.History))
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = 5 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	runErr := cmd.Run()
	return parseClaude(stdout.Bytes(), stderr.String(), runErr)
}

// parseClaude reads the result. Failures come with subtype "success", so only
// is_error counts.
func parseClaude(stdout []byte, stderr string, runErr error) (string, error) {
	var res struct {
		IsError bool   `json:"is_error"`
		Result  string `json:"result"`
		Subtype string `json:"subtype"`
	}
	if err := json.Unmarshal(stdout, &res); err != nil {
		return "", errors.New(cmp.Or(firstLine(stderr), firstLine(string(stdout)), fmt.Sprint(cmp.Or(runErr, err))))
	}
	if res.IsError || runErr != nil {
		return "", errors.New(cmp.Or(firstLine(res.Result), firstLine(stderr), res.Subtype))
	}
	return res.Result, nil
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return s
}

// transcript writes the conversation as one prompt.
func transcript(history []Message) string {
	if len(history) == 1 {
		return history[0].Text
	}
	var b strings.Builder
	b.WriteString("This is the conversation so far. Files you changed earlier are still changed. Answer the last message.\n")
	for _, m := range history {
		who := "assistant"
		if m.User {
			who = "user"
		}
		fmt.Fprintf(&b, "\n<%s>\n%s\n</%s>\n", who, m.Text, who)
	}
	return b.String()
}

// serveTools offers the tools on a loopback port protected by a random token.
func serveTools(tools []Tool) (url, token string, stop func(), err error) {
	srv := mcp.NewServer(&mcp.Implementation{Name: "noa", Version: "0"}, nil)
	for _, t := range tools {
		srv.AddTool(&mcp.Tool{Name: t.Name, Description: t.Description, InputSchema: t.Schema()},
			func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				out, err := t.Call(ctx, req.Params.Arguments)
				if err != nil {
					out = err.Error()
				}
				return &mcp.CallToolResult{IsError: err != nil, Content: []mcp.Content{&mcp.TextContent{Text: out}}}, nil
			})
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", "", nil, err
	}
	token = rand.Text()
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, nil)
	hs := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	})}
	go hs.Serve(ln) //nolint:errcheck // ends with ErrServerClosed
	return "http://" + ln.Addr().String(), token, func() { hs.Close() }, nil
}
