package main

import (
	"context"
	"strings"

	"github.com/noa-nix/noa/internal/assist"
	"github.com/noa-nix/noa/internal/lang"
	"github.com/noa-nix/noa/internal/ui"
)

// find lists the programs that fit some words. It needs no AI.
func (a *app) find(ctx context.Context, words string) error {
	s := &ui.Stage{Name: lang.T("Searching")}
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
		a.Note(lang.F("No program fits \"%s\". Use English words, or describe what you need: noa \"...\"", assist.Printable(words)))
		return nil
	}
	list := &ui.Board{Heading: lang.T("Programs")}
	for _, p := range found {
		text := p.Version + "  " + p.Description
		if p.Installed {
			text = lang.F("%s  (installed) %s", p.Version, p.Description)
		}
		list.Rows = append(list.Rows, ui.Row{Name: p.Name, Text: assist.Printable(strings.TrimSpace(text))})
	}
	a.Show(list)
	a.Keep()
	if more := total - len(found); more > 0 {
		a.Note(lang.F("    and %d more, which fit less well", more))
	}
	a.Note(lang.T("\nTo install one: noa install <name>"))
	return nil
}
