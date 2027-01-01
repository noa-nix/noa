package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/noa-nix/noa/internal/assist"
	"github.com/noa-nix/noa/internal/command"
	"github.com/noa-nix/noa/internal/lang"
	"github.com/noa-nix/noa/internal/ui"
)

var withoutAI = lang.N("noa cannot do this without an AI service. These commands work without one: update, install, remove, search, history and rollback.")

// installPlainly adds programs by their exact names, for when no AI can be
// reached. It is false if there is nothing to do.
func (a *app) installPlainly(ctx context.Context, words []string) (bool, error) {
	programs, err := a.session.Exact(ctx, words)
	if err != nil {
		return false, err
	}
	var names []string
	for _, p := range programs {
		if p.Installed {
			a.Note(lang.F("%s is already installed.", assist.Printable(p.Name)))
			continue
		}
		names = append(names, p.Name)
	}
	if len(names) == 0 {
		return false, nil
	}
	places, err := a.session.Places()
	if err != nil {
		return false, err
	}
	if len(places) == 0 {
		return false, errors.New(lang.T("Your configuration has no simple list of programs that noa could extend without AI."))
	}
	place := places[0]
	if len(places) > 1 {
		var shown []string
		for _, p := range places {
			shown = append(shown, fmt.Sprintf("%-34s %s", assist.Printable(p.Path), assist.Printable(p.Name)))
		}
		chosen := a.choose(ctx, lang.T("Your configuration has several lists of programs:"), shown, false)
		if chosen == nil {
			return false, ctx.Err()
		}
		place = places[chosen[0]]
	}
	return true, a.session.Add(ctx, place, names)
}

// choose asks which of several places in the configuration is meant, and
// returns nothing if the user wants none. With several, they may take all.
func (a *app) choose(ctx context.Context, title string, places []string, several bool) []int {
	const most = 9
	shown := places[:min(most, len(places))]
	several = several && len(shown) == len(places)
	question := lang.T("Which one? (Enter to cancel)")
	if several {
		question = lang.T("Which one? (a number, all, or Enter to cancel)")
	}
	var b strings.Builder
	b.WriteString(title + "\n")
	for i, p := range shown {
		fmt.Fprintf(&b, "  %d  %s\n", i+1, p)
	}
	a.Raw(b.String())
	line, _ := a.Ask(ctx, question)
	line = strings.ToLower(strings.TrimSpace(line))
	if several && line == "all" {
		all := make([]int, len(places))
		for i := range all {
			all[i] = i
		}
		return all
	}
	if n, err := strconv.Atoi(line); err == nil && n >= 1 && n <= len(shown) {
		return []int{n - 1}
	}
	a.Note(lang.T("Nothing was changed."))
	return nil
}

// removePlainly takes programs out of the configuration, if that is simple
// enough to do without AI.
func (a *app) removePlainly(ctx context.Context, words []string) (bool, error) {
	var all []assist.Entry
	for _, w := range words {
		found, err := a.session.Entries(w)
		if err != nil {
			return false, err
		}
		if len(found) == 0 {
			return false, a.stays(ctx, w)
		}
		if len(found) > 1 {
			var places []string
			for _, e := range found {
				places = append(places, where(e))
			}
			chosen := a.choose(ctx, lang.F("%s is in several places of your configuration:", assist.Printable(w)), places, true)
			if chosen == nil {
				return false, ctx.Err()
			}
			var some []assist.Entry
			for _, i := range chosen {
				some = append(some, found[i])
			}
			found = some
		}
		all = append(all, found...)
	}
	if err := a.session.Remove(ctx, all); err != nil {
		return false, err
	}
	for _, w := range words {
		left, err := a.session.Mentions(w)
		if err != nil {
			return false, err
		}
		if len(left) > 0 {
			a.Note(lang.F("Your configuration also mentions %s here, which noa leaves as it is:\n%s", assist.Printable(w), listed(left)))
		}
	}
	return true, nil
}

// stays says why noa cannot remove a program without AI.
func (a *app) stays(ctx context.Context, name string) error {
	left, err := a.session.Mentions(name)
	if err != nil {
		return err
	}
	shown := assist.Printable(name)
	switch {
	case len(left) > 0:
		return errors.New(lang.F("Nothing was changed. Without AI, noa only removes a program from a simple list, or a line that turns it on. For %s it found only this:\n%s", shown, listed(left)))
	case a.session.Has(ctx, name):
		return errors.New(lang.F("Nothing was changed. %s is installed, but your configuration does not name it. Something else brings it along.", shown))
	}
	return errors.New(lang.F("Nothing was changed. Your configuration does not mention %s. Without AI, noa needs the exact name.", shown))
}

func where(e assist.Entry) string {
	const most = 48 // so that it stays on one line
	text := []rune(assist.Printable(e.Text))
	if len(text) > most {
		text = append(text[:most-1], '…')
	}
	return fmt.Sprintf("%-38s %s", assist.Printable(e.Path)+":"+strconv.Itoa(e.Line), string(text))
}

// listed shows the first entries, one on each line.
func listed(all []assist.Entry) string {
	const most = 5
	var out []string
	for _, e := range all[:min(most, len(all))] {
		out = append(out, "  "+where(e))
	}
	if more := len(all) - most; more > 0 {
		out = append(out, lang.F("  and %d more", more))
	}
	return strings.Join(out, "\n")
}

// meant finds the command that somebody probably mistyped.
func meant(typed string, commands map[string]*command.Command) string {
	if len(typed) < 4 {
		return ""
	}
	best := ""
	for _, c := range append(command.Sorted(commands), command.Fixed...) {
		// "updates" or "removed" start a sentence
		if len(c.Name) > 3 && !strings.HasPrefix(typed, c.Name) && assist.Slip(typed, c.Name) {
			best = c.Name
		}
	}
	return best
}

// correct asks about a mistyped command.
func correct(ctx context.Context, u *ui.UI, args []string, commands map[string]*command.Command) []string {
	name := meant(args[0], commands)
	if name == "" || !u.Interactive {
		return args
	}
	fixed := append([]string{name}, args[1:]...)
	line, ok := u.Ask(ctx, lang.F("Did you mean \"noa %s\"? [Y/n]", assist.Printable(strings.Join(fixed, " "))))
	if ok && (strings.TrimSpace(line) == "" || yes(line)) {
		return fixed
	}
	return args
}

// offline reports whether nothing at all can be reached. Behind a proxy noa
// cannot tell.
func offline(ctx context.Context) bool {
	if slices.ContainsFunc([]string{"https_proxy", "HTTPS_PROXY", "all_proxy", "ALL_PROXY"}, func(n string) bool { return os.Getenv(n) != "" }) {
		return false
	}
	ctx, stop := context.WithTimeout(ctx, 3*time.Second)
	defer stop()
	c, err := new(net.Dialer).DialContext(ctx, "tcp", "github.com:443")
	if err == nil {
		c.Close()
	}
	return err != nil
}
