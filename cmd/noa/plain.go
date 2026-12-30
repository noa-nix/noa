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
	"github.com/noa-nix/noa/internal/ui"
)

const withoutAI = "noa cannot do this without an AI service. These commands work without one: update, install, search, history and rollback."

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
			a.Note(assist.Printable(p.Name) + " is already installed.")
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
		return false, errors.New("Your configuration has no simple list of programs that noa could extend without AI.")
	}
	const most = 9
	places = places[:min(most, len(places))]
	place := places[0]
	if len(places) > 1 {
		var b strings.Builder
		b.WriteString("Your configuration has several lists of programs:\n")
		for i, p := range places {
			fmt.Fprintf(&b, "  %d  %-34s %s\n", i+1, assist.Printable(p.Path), assist.Printable(p.Name))
		}
		a.Raw(b.String())
		line, _ := a.Ask(ctx, "Which one? (Enter to cancel)")
		n, err := strconv.Atoi(strings.TrimSpace(line))
		if err != nil || n < 1 || n > len(places) {
			a.Note("Nothing was changed.")
			return false, ctx.Err()
		}
		place = places[n-1]
	}
	return true, a.session.Add(ctx, place, names)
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
	line, ok := u.Ask(ctx, "Did you mean \"noa "+assist.Printable(strings.Join(fixed, " "))+"\"? [Y/n]")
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
