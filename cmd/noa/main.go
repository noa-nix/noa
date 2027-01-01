// noa looks after a NixOS computer in plain language.
package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/noa-nix/noa/internal/agent"
	"github.com/noa-nix/noa/internal/assist"
	"github.com/noa-nix/noa/internal/command"
	"github.com/noa-nix/noa/internal/config"
	"github.com/noa-nix/noa/internal/lang"
	"github.com/noa-nix/noa/internal/repo"
	"github.com/noa-nix/noa/internal/ui"
)

var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	language, _ := lang.Pick("", os.Getenv) // until the settings are read
	lang.Use(language)
	u := ui.New()
	args := os.Args[1:]
	err := run(ctx, u, args)
	// Somebody else changed the configuration, so the plan has to be made again
	for again, tries := (*outdated)(nil), 0; errors.As(err, &again) && tries < 2; tries++ {
		u.Warn(lang.T("\nYour configuration changed while noa was working on it, so nothing was applied.\nnoa now makes the plan again and asks you once more.\n"))
		err = run(ctx, u, again.args)
	}
	stop()
	switch {
	case errors.Is(err, context.Canceled):
		u.Abort(ui.Waiting, lang.T("stopped"))
		u.Note(lang.T("Stopped. Nothing was changed."))
		os.Exit(130)
	case err != nil:
		u.Abort(ui.Failed, lang.T("did not work"))
		u.Error(assist.Cause(err))
		os.Exit(1)
	}
	u.Done()
}

// words separates the options, which may stand anywhere, from the request.
func words(args []string) (rest []string, dry, help bool, err error) {
	for _, a := range args {
		switch {
		case a == "--dry-run":
			dry = true
		case a == "-h" || a == "--help":
			help = true
		case strings.HasPrefix(a, "-"):
			return nil, false, false, errors.New(lang.F("unknown option %s, see noa help", a))
		default:
			rest = append(rest, a)
		}
	}
	return rest, dry, help, nil
}

// outdated means that the configuration changed after noa had read it.
type outdated struct {
	error
	args []string // to try it again
}

func (o *outdated) Unwrap() error { return o.error }

// planAgain is what noa says instead of the user if it continues by itself.
const planAgain = "The configuration changed while you were working, so your last change was not applied. Read the files again and make the same change on the new state."

func run(ctx context.Context, u *ui.UI, args []string) (err error) {
	if len(args) == 1 && args[0] == carryOut {
		return carryOutOrder()
	}
	if len(args) == 1 && args[0] == fromTray {
		return openedFromTray(ctx, u)
	}
	args, dry, help, err := words(args)
	if err != nil {
		return err
	}
	cfg, err := config.Load(config.Dirs())
	if err != nil {
		return err
	}
	language, err := lang.Pick(cfg.Language, os.Getenv)
	if err != nil {
		return err
	}
	lang.Use(language)
	commands, broken := command.Load(cfg.CommandDirs...)
	if broken != nil {
		u.Error(lang.F("Some commands cannot be used:\n%s", broken.Error()))
	}
	if place, err := repo.Look(cfg.Repo); err == nil {
		cfg.Repo = place.Dir // without links
	}
	if len(args) == 1 && args[0] == "version" {
		u.Note("noa " + version)
		return nil
	}
	if help || (len(args) == 1 && args[0] == "help") {
		usage(u, commands)
		return nil
	}
	if len(args) == 0 {
		cache, err := os.UserCacheDir()
		if err != nil {
			return err
		}
		line, ok := overview(ctx, u, cfg, commands, filepath.Join(cache, "noa"))
		if !ok {
			return ctx.Err()
		}
		if args = split(line, commands); args[0] == "help" {
			usage(u, commands)
			return nil
		}
	}

	if len(args) == 1 && args[0] == "tray" {
		return tray(ctx, u)
	}
	args = correct(ctx, u, args, commands)
	cmd, rest := command.Match(commands, args)
	prompt := strings.Join(rest, " ")
	var fixed *command.Command
	if i := slices.IndexFunc(command.Fixed, func(c *command.Command) bool { return c.Name == args[0] }); i >= 0 {
		fixed, rest = command.Fixed[i], args[1:]
		if _, err := fixed.Fill(rest); err != nil {
			return err
		}
	}
	var earlier *conversation
	if fixed != nil && fixed.Name == "continue" {
		if earlier, err = lastConversation(); err != nil {
			return err
		}
		cmd = &command.Command{Level: earlier.Level, ReadOnly: earlier.ReadOnly}
		prompt = strings.Join(rest, " ")
	} else if cmd == nil {
		cmd = &command.Command{Level: "normal"}
	} else if prompt, err = cmd.Fill(rest); err != nil {
		return err
	}
	providers, err := cfg.Agents(cmd.Level)
	if err != nil {
		return err
	}

	if fixed != nil && fixed.Name == "prepare" {
		if place, err := repo.Look(cfg.Repo); err != nil || place.Kind != repo.Ready {
			return cmp.Or(err, errors.New(lang.T("noa has to set up something first. Run noa once in a terminal.")))
		}
		if os.Getenv(needsPower) != "" {
			// Before noa makes its copy, which would be out of date afterwards
			if err := untilPowered(ctx, u, powerDir); err != nil {
				return err
			}
		}
	}
	place, err := prepare(ctx, u, cfg.Repo, dry)
	if err != nil {
		return err
	}
	defer place.cleanUp()
	tmp, err := os.MkdirTemp("", "noa-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	cache, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	s, err := assist.New(cfg.Repo, cfg.Host, tmp, filepath.Join(cache, "noa"))
	if err != nil {
		return err
	}
	defer s.Close()
	var a *app
	updates := slices.Contains(cmd.Steps, "update-inputs")
	defer func() {
		if errors.Is(err, repo.ErrMoved) {
			next := args
			if !updates && a.talk != nil && len(a.talk.History) > 1 {
				next = []string{"continue", planAgain}
			}
			err = &outdated{err, next}
		}
	}()
	a = &app{UI: u, dry: dry, push: cfg.Push, session: s, title: strings.Join(args, " "), host: cfg.Host,
		times: loadTimes(filepath.Join(cache, "noa", "times.json"))}
	s.Notify, s.UseGH, s.Inputs = a.notify, cfg.UseGHLogin, cfg.Inputs
	if fixed != nil && place.Kind != repo.NoFlake {
		words := strings.Join(rest, " ")
		switch fixed.Name {
		case "prepare":
			return a.prepareUpdate(ctx, cfg.Inputs)
		case "history":
			return a.history(ctx, words)
		case "rollback":
			return a.rollback(ctx, words)
		case "search":
			return a.find(ctx, words)
		}
	}
	chain := &agent.Chain{Providers: providers}
	chain.OnSwitch = func(name string, err error) {
		u.Note(lang.F("%s is not available: %s", name, assist.Printable(err.Error())))
	}
	chain.AllowPaid = func(name string) bool {
		line, _ := u.Ask(ctx, lang.F("%s costs money per request. Use it? [y/N]", name))
		return yes(line)
	}
	a.talk = &assist.Talk{Session: s, Chain: chain, ReadOnly: cmd.ReadOnly, Extra: cfg.Instructions}

	if place.Kind == repo.NoFlake {
		return a.convert(ctx, place, strings.Join(os.Args[1:], " "))
	}
	if err := s.EnsureLock(ctx); err != nil {
		return err
	}
	if earlier != nil {
		if a.title = earlier.Title; prompt != "" && prompt != planAgain {
			a.title = prompt
		}
		if prompt, err = a.resume(ctx, earlier, prompt); err != nil || prompt == "" {
			return err
		}
	}
	defer a.keepConversation(cmd, len(a.talk.History))
	if updates {
		next, err := a.update(ctx, cfg.Inputs, rest, prompt, cmd.Explains)
		if err != nil || next == "" {
			return err
		}
		prompt = next
	}
	if slices.Contains(cmd.Steps, "look-up") {
		prompt += "\n\n" + a.lookUp(ctx, rest)
		switch cmd.Name {
		case "install":
			a.plain = func(ctx context.Context) (bool, error) { return a.installPlainly(ctx, rest) }
		case "remove":
			a.plain = func(ctx context.Context) (bool, error) { return a.removePlainly(ctx, rest) }
		}
	}
	return a.converse(ctx, prompt, updates)
}

func yes(s string) bool {
	return slices.Contains([]string{"y", "yes", "j", "ja"}, strings.ToLower(strings.TrimSpace(s)))
}

func usage(u *ui.UI, commands map[string]*command.Command) {
	var b strings.Builder
	b.WriteString(lang.T("noa \"what you want, in your own words\"\n\nCommands\n"))
	for _, c := range append(command.Sorted(commands), command.Fixed...) {
		fmt.Fprintf(&b, "  %-24s %s\n", c.Usage(), c.Description)
	}
	b.WriteString(lang.T("\nOptions\n  --dry-run                show the result, apply nothing\n\nYour own commands go into ~/.config/noa/commands/<name>.md"))
	u.Raw(b.String())
}
