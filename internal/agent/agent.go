// Package agent talks to language models. Models act only through the tools
// noa hands them; noa keeps the conversation, so any provider can take over.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/noa-nix/noa/internal/lang"
)

// Param is one text parameter of a tool.
type Param struct{ Name, Description string }

// Tool is something the model may do.
type Tool struct {
	Name, Description string
	Params            []Param
	Run               func(ctx context.Context, args map[string]string) (string, error)
}

// Schema returns the JSON schema of the parameters, all of them required.
func (t Tool) Schema() json.RawMessage {
	props, required := map[string]any{}, []string{}
	for _, p := range t.Params {
		props[p.Name] = map[string]string{"type": "string", "description": p.Description}
		required = append(required, p.Name)
	}
	out, _ := json.Marshal(map[string]any{
		"type": "object", "properties": props, "required": required, "additionalProperties": false,
	}) // maps of strings always encode
	return out
}

// Call runs the tool with JSON arguments.
func (t Tool) Call(ctx context.Context, raw []byte) (string, error) {
	args := map[string]string{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return "", fmt.Errorf("arguments must be a JSON object of strings: %w", err)
		}
	}
	for _, p := range t.Params {
		if _, ok := args[p.Name]; !ok {
			return "", fmt.Errorf("missing argument %q", p.Name)
		}
	}
	return t.Run(ctx, args)
}

// Message is one turn of the conversation.
type Message struct {
	User bool
	Text string
}

// Request is everything a provider needs to produce the next answer.
type Request struct {
	System  string
	History []Message
	Tools   []Tool
}

// Provider is one way to reach a model.
type Provider interface {
	Name() string
	// Paid reports whether each request costs money on top of a subscription.
	Paid() bool
	Answer(ctx context.Context, r Request) (string, error)
}

// Chain asks providers in order until one answers.
type Chain struct {
	Providers []Provider
	// AllowPaid is asked once per provider before the first paid request.
	AllowPaid func(name string) bool
	// OnSwitch reports why a provider was given up.
	OnSwitch func(name string, err error)
	// FreeOnly passes over providers that would have to be asked for, because
	// the answer is not worth a question. They stay available for later.
	FreeOnly bool
	skip     map[string]bool
	allowed  map[string]bool
}

// ErrNoProvider means that no model could be reached.
var ErrNoProvider error = message(lang.N("no AI service is available"))

// message is an error whose text is translated when it is shown, because it
// is made before the language is known.
type message string

func (m message) Error() string { return lang.T(string(m)) }

// Answer returns the first answer. A provider that failed is not asked again.
func (c *Chain) Answer(ctx context.Context, r Request) (string, error) {
	if c.skip == nil {
		c.skip, c.allowed = map[string]bool{}, map[string]bool{}
	}
	for _, p := range c.Providers {
		name := p.Name()
		if c.skip[name] {
			continue
		}
		if p.Paid() && !c.allowed[name] {
			if c.FreeOnly {
				continue
			}
			if c.AllowPaid == nil || !c.AllowPaid(name) {
				c.skip[name] = true
				continue
			}
			c.allowed[name] = true
		}
		out, err := p.Answer(ctx, r)
		if errors.Is(err, errNoTools) && ctx.Err() == nil {
			out, err = p.Answer(ctx, r) // usually the computer was just busy
		}
		if err == nil && strings.TrimSpace(out) == "" {
			err = errors.New(lang.T("the answer was empty"))
		}
		if err == nil {
			return out, nil
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		c.skip[name] = true
		if c.OnSwitch != nil {
			c.OnSwitch(name, err)
		}
	}
	return "", ErrNoProvider
}
