package main

import (
	"context"
	"strings"
	"testing"

	"github.com/noa-nix/noa/internal/agent"
	"github.com/noa-nix/noa/internal/assist"
	"github.com/noa-nix/noa/internal/command"
	"github.com/noa-nix/noa/internal/ui"
)

func TestContinue(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	if _, err := lastConversation(); err == nil {
		t.Error("there is none yet")
	}
	a := &app{UI: ui.New(), title: "install x", talk: &assist.Talk{}}
	a.talk.History = []agent.Message{{User: true, Text: "Install x"}}
	a.keepConversation(&command.Command{Level: "fast"}, 0)
	if _, err := lastConversation(); err == nil {
		t.Error("nothing was answered")
	}
	a.talk.History = append(a.talk.History, agent.Message{Text: "Done"})
	for _, applied := range []bool{false, true} {
		a.applied = applied
		a.keepConversation(&command.Command{Level: "fast", ReadOnly: true}, 0)
		c, err := lastConversation()
		if err != nil || c.Level != "fast" || !c.ReadOnly || c.Title != "install x" || len(c.History) != 2 {
			t.Fatalf("%+v %v", c, err)
		}
		b := &app{UI: ui.New(), talk: &assist.Talk{}}
		text, err := b.resume(context.Background(), c, "and y")
		if err != nil || !strings.HasSuffix(text, "The user now says: and y") || strings.Contains(text, "was approved") != applied || len(b.talk.History) != 2 {
			t.Error(text, err)
		}
	}
}

func TestRecent(t *testing.T) {
	long := strings.Repeat("x", 15_000)
	all := []agent.Message{{User: true, Text: long}, {Text: long}, {User: true, Text: long}, {Text: "b"}, {User: true, Text: "c"}, {Text: "d"}}
	if got := recent(all); len(got) != 4 || !got[0].User {
		t.Errorf("%d messages", len(got))
	}
	if got := recent([]agent.Message{{User: true, Text: long + long + long}, {Text: "a"}}); len(got) != 2 {
		t.Errorf("the last question must stay: %d", len(got))
	}
}
