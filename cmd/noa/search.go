package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/noa-nix/noa/internal/assist"
	"github.com/noa-nix/noa/internal/ui"
)

// find lists the programs that fit some words. It needs no AI.
func (a *app) find(ctx context.Context, words string) error {
	s := &ui.Stage{Name: "Searching"}
	s.Start("")
	b := &ui.Board{Stages: []*ui.Stage{s}}
	a.follow(b, s)
	a.Show(b)
	const most = 12
	found, total, err := a.session.FindPrograms(ctx, words, most)
	a.follow(nil, nil)
	if ctx.Err() == nil {
		a.Done()
	}
	if err != nil {
		return err
	}
	if total == 0 {
		a.Note("No program fits \"" + assist.Printable(words) + "\". Use English words, or describe what you need: noa \"...\"")
		return nil
	}
	list := &ui.Board{Heading: "Programs"}
	for _, p := range found {
		text := p.Version + "  " + p.Description
		if p.Installed {
			text = p.Version + "  (installed) " + p.Description
		}
		list.Rows = append(list.Rows, ui.Row{Name: p.Name, Text: assist.Printable(strings.TrimSpace(text))})
	}
	a.Show(list)
	a.Keep()
	if more := total - len(found); more > 0 {
		a.Note(fmt.Sprintf("    and %d more, which fit less well", more))
	}
	a.Note("\nTo install one: noa install <name>")
	return nil
}
