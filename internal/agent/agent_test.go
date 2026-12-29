package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type fake struct {
	name  string
	paid  bool
	out   string
	err   error
	calls int
}

func (f *fake) Name() string { return f.name }
func (f *fake) Paid() bool   { return f.paid }
func (f *fake) Answer(context.Context, Request) (string, error) {
	f.calls++
	return f.out, f.err
}

func TestChainFallsBackAndStaysThere(t *testing.T) {
	a, b := &fake{name: "a", err: errors.New("limit")}, &fake{name: "b", out: "hi"}
	var why []string
	c := &Chain{Providers: []Provider{a, b}, OnSwitch: func(n string, err error) { why = append(why, n+": "+err.Error()) }}
	for range 2 {
		if out, err := c.Answer(t.Context(), Request{}); out != "hi" || err != nil {
			t.Fatal(out, err)
		}
	}
	if a.calls != 1 || b.calls != 2 || !slices.Equal(why, []string{"a: limit"}) {
		t.Error(a.calls, b.calls, why)
	}
}

func TestChainNeverPaysUnasked(t *testing.T) {
	p := &fake{name: "p", paid: true, out: "hi"}
	c := &Chain{Providers: []Provider{p}}
	if _, err := c.Answer(t.Context(), Request{}); !errors.Is(err, ErrNoProvider) || p.calls != 0 {
		t.Error(err, p.calls)
	}
	asked := 0
	c = &Chain{Providers: []Provider{p}, AllowPaid: func(string) bool { asked++; return true }}
	for range 2 {
		if _, err := c.Answer(t.Context(), Request{}); err != nil {
			t.Fatal(err)
		}
	}
	if asked != 1 {
		t.Error("asked", asked)
	}
}

var echo = Tool{Name: "echo", Params: []Param{{"text", ""}}, Run: func(_ context.Context, a map[string]string) (string, error) {
	return "<" + a["text"] + ">", nil
}}

func TestChatRunsTools(t *testing.T) {
	retryDelay = time.Millisecond
	step := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		step++
		switch step {
		case 1:
			w.WriteHeader(503)
		case 2:
			io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"","tool_calls":[{"id":"1","type":"function","function":{"name":"echo","arguments":"{\"text\":\"x\"}"}}]}}]}`)
		case 3:
			var req struct{ Messages []chatMessage }
			if err := json.Unmarshal(body, &req); err != nil {
				t.Error(err)
			}
			last := req.Messages[len(req.Messages)-1]
			if last.Role != "tool" || last.Content != "<x>" || last.ToolCallID != "1" {
				t.Errorf("tool result %+v", last)
			}
			io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"done"}}]}`)
		default:
			w.WriteHeader(429)
		}
	}))
	defer srv.Close()
	c := Chat{Label: "x", URL: srv.URL}
	r := Request{History: []Message{{true, "go"}}, Tools: []Tool{echo}}
	if out, err := c.Answer(t.Context(), r); out != "done" || err != nil {
		t.Fatal(out, err)
	}
	if _, err := c.Answer(t.Context(), r); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Error(err)
	}
}

func TestClaudeIsLockedDown(t *testing.T) {
	args := claudeArgs("s", "c", "m")
	i := slices.Index(args, "--tools")
	if i < 0 || args[i+1] != "" || !slices.Contains(args, "--strict-mcp-config") {
		t.Error("Claude Code would keep its own tools")
	}
	// --bare ignores the subscription login
	if slices.Contains(args, "--bare") {
		t.Error("--bare must not be used")
	}
	env := claudeEnv([]string{"A=1", "ANTHROPIC_API_KEY=k", "CLAUDECODE=1", "CLAUDE_CONFIG_DIR=/x"})
	if !slices.Equal(env[:2], []string{"A=1", "CLAUDE_CONFIG_DIR=/x"}) || len(env) != 3 {
		t.Error(env)
	}
}

func TestParseClaude(t *testing.T) {
	if out, err := parseClaude([]byte(`{"is_error":false,"result":"ok"}`), "", nil); out != "ok" || err != nil {
		t.Error(out, err)
	}
	_, err := parseClaude([]byte(`{"is_error":true,"subtype":"success","result":"limit reached\nmore"}`), "", errors.New("exit 1"))
	if err == nil || err.Error() != "limit reached" {
		t.Error(err)
	}
	if _, err := parseClaude(nil, "not signed in\n", errors.New("exit 1")); err == nil || err.Error() != "not signed in" {
		t.Error(err)
	}
}

func TestToolServerNeedsToken(t *testing.T) {
	srv, err := serveTools([]Tool{echo})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	resp, err := http.Post(srv.url, "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Error(resp.Status)
	}
}

func TestAnAnswerWithoutToolsDoesNotCount(t *testing.T) {
	dir := t.TempDir()
	runs := filepath.Join(dir, "runs")
	script := "#!/bin/sh\necho run >> '" + runs + "'\necho '{\"result\":\"I have no tools.\"}'\n"
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	c := &Chain{Providers: []Provider{Claude{}, &fake{name: "b", out: "b"}}}
	out, err := c.Answer(t.Context(), Request{History: []Message{{User: true, Text: "hi"}}, Tools: []Tool{echo}})
	if err != nil || out != "b" {
		t.Errorf("%q %v", out, err)
	}
	if data, _ := os.ReadFile(runs); strings.Count(string(data), "run") != 2 {
		t.Errorf("Claude did not get a second chance: %q", data)
	}
}

func TestToolServerNoticesTheConnection(t *testing.T) {
	srv, err := serveTools([]Tool{echo})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	if err := srv.reached(); !errors.Is(err, errNoTools) {
		t.Error(err)
	}
	client := &http.Client{Transport: bearer(srv.token)}
	s, err := mcp.NewClient(&mcp.Implementation{Name: "t"}, nil).Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: srv.url, HTTPClient: client}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.ListTools(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if err := srv.reached(); err != nil {
		t.Error(err)
	}
}

type bearer string

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(b))
	return http.DefaultTransport.RoundTrip(r)
}

func TestFreeOnlyKeepsPaidProvidersForLater(t *testing.T) {
	asked := 0
	c := &Chain{Providers: []Provider{paid{}}, FreeOnly: true, AllowPaid: func(string) bool { asked++; return true }}
	if _, err := c.Answer(t.Context(), Request{}); err != ErrNoProvider || asked != 0 {
		t.Error(err, asked)
	}
	c.FreeOnly = false
	if out, err := c.Answer(t.Context(), Request{}); out != "paid" || asked != 1 {
		t.Error(out, err, asked)
	}
}

type paid struct{}

func (paid) Name() string                                    { return "paid" }
func (paid) Paid() bool                                      { return true }
func (paid) Answer(context.Context, Request) (string, error) { return "paid", nil }
