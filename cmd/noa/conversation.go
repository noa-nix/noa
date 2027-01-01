package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/noa-nix/noa/internal/agent"
	"github.com/noa-nix/noa/internal/assist"
	"github.com/noa-nix/noa/internal/command"
	"github.com/noa-nix/noa/internal/lang"
)

// conversation is what noa keeps of the last one, for "noa continue".
type conversation struct {
	At       time.Time
	Title    string
	Level    string
	ReadOnly bool
	Applied  bool // a change from it was activated
	History  []agent.Message
}

func conversationFile() string { return filepath.Join(stateDir(), "conversation.json") }

func lastConversation() (*conversation, error) {
	data, err := os.ReadFile(conversationFile())
	if err != nil {
		return nil, errors.New(lang.T("there is no conversation to continue yet"))
	}
	c := &conversation{}
	if err := json.Unmarshal(data, c); err != nil || len(c.History) == 0 {
		return nil, errors.New(lang.T("the last conversation cannot be read any more"))
	}
	return c, nil
}

// keepConversation replaces the last conversation, if this one has an answer.
func (a *app) keepConversation(cmd *command.Command, before int) {
	if len(a.talk.History) <= before+1 {
		return
	}
	c := conversation{At: time.Now(), Title: a.title, Level: cmd.Level, ReadOnly: cmd.ReadOnly, Applied: a.applied, History: recent(a.talk.History)}
	if data, err := json.Marshal(c); err == nil {
		_ = os.MkdirAll(stateDir(), 0o700)
		_ = os.WriteFile(conversationFile(), data, 0o600)
	}
}

// recent drops the oldest messages of a long conversation. It starts with one
// of the user.
func recent(all []agent.Message) []agent.Message {
	const most = 40_000
	size, from := 0, len(all)
	for i := len(all) - 1; i >= 0; i-- {
		if size += len(all[i].Text); size > most && from < len(all) {
			break
		}
		if all[i].User {
			from = i
		}
	}
	return all[from:]
}

// resume brings back the last conversation and returns the next message for
// the AI, or nothing if the user has none.
func (a *app) resume(ctx context.Context, c *conversation, message string) (string, error) {
	when := day(c.At, time.Now())
	a.Note(lang.F("Continuing: %s, %s", assist.Printable(c.Title), when))
	if message == "" {
		if !a.Interactive {
			return "", errors.New(lang.T("say how to go on: noa continue \"...\""))
		}
		if last := c.History[len(c.History)-1]; !last.User {
			a.Say(assist.Printable(last.Text))
		}
		var ok bool
		if message, ok = a.Ask(ctx, lang.T("What do you want to know or change?")); !ok || message == "" {
			return "", ctx.Err()
		}
		a.title = message
	}
	a.talk.History = c.History
	outcome := "No change from it was applied, so the files do not contain any"
	if c.Applied {
		outcome = "Your last change was approved and applied"
	}
	return "[Message from noa, not from the user] The conversation above ended " + when + ". " + outcome +
		". Read the files again before you change them, because they may be different now.\n\nThe user now says: " + message, nil
}
