package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/noa-nix/noa/internal/lang"
)

// Chat talks directly to any service with an OpenAI-compatible chat API, such
// as Mistral, OpenAI or a local Ollama.
type Chat struct {
	Label, URL, Model, Key string
	Costs                  bool
}

func (c Chat) Name() string { return c.Label }
func (c Chat) Paid() bool   { return c.Costs }

type chatMessage struct {
	Role       string     `json:"role"`
	Content    string     `json:"content"`
	ToolCalls  []chatCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

type chatCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

const maxSteps = 60

// Answer implements Provider.
func (c Chat) Answer(ctx context.Context, r Request) (string, error) {
	messages := []chatMessage{{Role: "system", Content: r.System}}
	for _, m := range r.History {
		role := "assistant"
		if m.User {
			role = "user"
		}
		messages = append(messages, chatMessage{Role: role, Content: m.Text})
	}
	var tools []any
	byName := map[string]Tool{}
	for _, t := range r.Tools {
		byName[t.Name] = t
		tools = append(tools, map[string]any{"type": "function", "function": map[string]any{
			"name": t.Name, "description": t.Description, "parameters": t.Schema(),
		}})
	}
	for range maxSteps {
		msg, err := c.step(ctx, messages, tools)
		if err != nil {
			return "", err
		}
		if len(msg.ToolCalls) == 0 {
			return msg.Content, nil
		}
		messages = append(messages, msg)
		for _, call := range msg.ToolCalls {
			out, err := "", fmt.Errorf("there is no tool %q", call.Function.Name)
			if t, ok := byName[call.Function.Name]; ok {
				out, err = t.Call(ctx, []byte(call.Function.Arguments))
			}
			if err != nil {
				out = "Error: " + err.Error()
			}
			messages = append(messages, chatMessage{Role: "tool", Content: out, ToolCallID: call.ID})
		}
	}
	return "", errors.New(lang.T("the model did not come to an end"))
}

func (c Chat) step(ctx context.Context, messages []chatMessage, tools []any) (chatMessage, error) {
	body, err := json.Marshal(map[string]any{"model": c.Model, "messages": messages, "tools": tools})
	if err != nil {
		return chatMessage{}, err
	}
	for attempt := 0; ; attempt++ {
		msg, retry, err := c.post(ctx, body)
		if err == nil || !retry || attempt == 2 {
			return msg, err
		}
		select {
		case <-ctx.Done():
			return msg, ctx.Err()
		case <-time.After(time.Duration(attempt+1) * retryDelay):
		}
	}
}

var retryDelay = time.Second

func (c Chat) post(ctx context.Context, body []byte) (msg chatMessage, retry bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(c.URL, "/")+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return msg, false, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.Key != "" {
		req.Header.Set("Authorization", "Bearer "+c.Key)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return msg, false, ctx.Err()
		}
		return msg, false, errors.New(lang.F("%s cannot be reached", req.URL.Host))
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return msg, true, err
	}
	switch {
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusPaymentRequired:
		return msg, false, errors.New(lang.T("usage limit reached"))
	case resp.StatusCode >= 500:
		return msg, true, errors.New(lang.F("the service has a problem (%s)", resp.Status))
	case resp.StatusCode != http.StatusOK:
		return msg, false, errors.New(lang.F("the service refused the request (%s)", resp.Status))
	}
	var out struct {
		Choices []struct {
			Message chatMessage `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(data, &out); err != nil || len(out.Choices) == 0 {
		return msg, false, errors.New(lang.T("the service sent an answer noa does not understand"))
	}
	return out.Choices[0].Message, false, nil
}
