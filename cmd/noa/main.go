// noa looks after a NixOS computer in plain language.
package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/pmezard/go-difflib/difflib"

	"github.com/noa-nix/noa/internal/agent"
	"github.com/noa-nix/noa/internal/assist"
	"github.com/noa-nix/noa/internal/command"
	"github.com/noa-nix/noa/internal/config"
	"github.com/noa-nix/noa/internal/nix"
	"github.com/noa-nix/noa/internal/ui"
)

var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	u := ui.New()
	err := run(ctx, u, os.Args[1:])
	stop()
	u.Done()
	switch {
	case errors.Is(err, context.Canceled):
		u.Note("Stopped. Nothing was changed.")
		os.Exit(130)
	case err != nil:
		u.Error(assist.Cause(err))
		os.Exit(1)
	}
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
			return nil, false, false, fmt.Errorf("unknown option %s, see noa help", a)
		default:
			rest = append(rest, a)
		}
	}
	return rest, dry, help, nil
}

type app struct {
	*ui.UI
	dry     bool
	session *assist.Session
	talk    *assist.Talk
	title   string // for the commit
}

func run(ctx context.Context, u *ui.UI, args []string) error {
	args, dry, help, err := words(args)
	if err != nil {
		return err
	}
	cfg, err := config.Load(config.Dirs())
	if err != nil {
		return err
	}
	commands, broken := command.Load(cfg.CommandDirs...)
	if broken != nil {
		u.Error("Some commands cannot be used:\n" + broken.Error())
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
		line, ok := u.Ask(ctx, "What can I do for you?")
		if !ok || line == "" {
			return ctx.Err()
		}
		args = []string{line}
	}

	cmd, rest := command.Match(commands, args)
	prompt := strings.Join(rest, " ")
	if cmd == nil {
		cmd = &command.Command{Level: "normal"}
	} else if prompt, err = cmd.Fill(rest); err != nil {
		return err
	}
	providers, err := cfg.Agents(cmd.Level)
	if err != nil {
		return err
	}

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
	s.Notify = u.Status
	a := &app{UI: u, dry: dry, session: s, title: strings.Join(args, " ")}
	chain := &agent.Chain{Providers: providers}
	chain.OnSwitch = func(name string, err error) { u.Note(name + " is not available: " + assist.Printable(err.Error())) }
	chain.AllowPaid = func(name string) bool {
		line, _ := u.Ask(ctx, name+" costs money per request. Use it? [y/N]")
		return yes(line)
	}
	a.talk = &assist.Talk{Session: s, Chain: chain, ReadOnly: cmd.ReadOnly, Extra: cfg.Instructions}

	if slices.Contains(cmd.Steps, "update-inputs") {
		facts, err := a.update(ctx, cfg.Inputs)
		if err != nil || facts == "" {
			return err
		}
		prompt += "\n\n" + facts
	}
	return a.converse(ctx, prompt, len(cmd.Steps) > 0)
}

// update moves the inputs and returns the facts for the AI, or nothing if
// there is no update.
func (a *app) update(ctx context.Context, inputs []string) (string, error) {
	moved, err := a.session.UpdateInputs(ctx, inputs)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		a.Error("Fetching the updates failed: " + assist.Cause(err))
		return a.talk.Problem("Fetching the updates failed, so nothing was updated. Explain the user what is wrong and what they can do", err), nil
	}
	if moved == "" {
		a.Success("Everything is up to date.")
		return "", nil
	}
	a.Note("Found updates: " + moved)
	facts := "Updated inputs: " + moved + "\n"
	c, err := a.session.Check(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return a.talk.Problem("After the update the configuration is not valid. "+assist.Repair, err), nil
	}
	return facts + "The configuration was already checked and is valid.\n" + c.Describe(150), nil
}

// converse goes back and forth until the change is applied or dropped. With
// fixed, the steps before the prompt already did something useful without AI.
func (a *app) converse(ctx context.Context, message string, fixed bool) error {
	for failures := 0; ; {
		answer, checked, err := a.talk.Say(ctx, message)
		if errors.Is(err, agent.ErrNoProvider) && fixed {
			a.Note("No AI service is available, so here are just the facts.")
			if checked, err = a.session.Check(ctx); err == nil && len(checked.Files) == 0 {
				return errors.New("nothing was changed")
			} else if err == nil {
				answer = checked.Describe(40)
			}
		}
		if err != nil {
			return err
		}
		a.Say(answer)
		if checked == nil {
			var ok bool
			if message, ok = a.Ask(ctx, "Anything else? (Enter to finish)"); !ok || message == "" {
				return ctx.Err()
			}
			continue
		}
		next, buildErr, err := a.decide(ctx, checked)
		if err != nil {
			return err
		}
		if buildErr != nil {
			if failures++; failures > 2 {
				return fmt.Errorf("the change could not be built: %w", buildErr)
			}
			a.Note("Building it did not work. Looking for another way.")
			next = a.talk.Problem("The configuration is valid, but building it failed. "+assist.Repair, buildErr)
		}
		if next == "" {
			return nil
		}
		message = next
	}
}

// decide asks for approval while the preparation already runs. It returns the next
// message for the AI, if any.
func (a *app) decide(ctx context.Context, c *assist.Checked) (next string, buildErr, err error) {
	var names []string
	for _, f := range c.Files {
		names = append(names, f.Path)
	}
	a.Note(fmt.Sprintf("Checked and valid. Changes %s. Download: %.0f MB, to build: %d.",
		strings.Join(names, ", "), float64(c.Plan.Download)/1e6, len(c.Plan.Build)))
	if len(c.Hosts) > 0 {
		a.Note("Building it also downloads directly from: " + assist.Printable(strings.Join(c.Hosts, ", ")))
	}
	if a.dry || !a.Interactive {
		a.Note("Nothing was applied.")
		return "", nil, nil
	}
	bctx, cancel := context.WithCancel(ctx)
	defer cancel()
	tracker, prepared := nix.NewTracker(), make(chan struct{})
	go func() {
		defer close(prepared)
		_ = a.session.Prepare(bctx, c, tracker) // the build below reports what is wrong
	}()
	for {
		line, ok := a.Ask(ctx, "Apply this? [y]es, [n]o, [d]etails, or say what should be different:")
		switch {
		case !ok:
			return "", nil, errors.Join(ctx.Err())
		case line == "":
			continue
		case line == "d" || line == "details":
			a.details(c)
			continue
		case line == "n" || line == "no" || line == "nein":
			a.Note("Nothing was changed.")
			return "", nil, nil
		case !yes(line):
			return line, nil, nil
		}
		break
	}
	a.Live(func() string { return describe(tracker.Snapshot()) })
	<-prepared
	system, buildErr := a.session.Build(ctx, c, tracker)
	if ctx.Err() != nil {
		return "", nil, ctx.Err()
	}
	if buildErr != nil {
		return "", buildErr, nil
	}
	return "", nil, a.apply(ctx, c, system)
}

func describe(p nix.Progress) string {
	s := fmt.Sprintf("Preparing: %d downloaded (%.0f MB), %d built", p.Fetched, float64(p.Bytes)/1e6, p.Built)
	if len(p.Active) > 0 {
		s += ", " + p.Active[0].Verb + " " + p.Active[0].Name
	}
	return s
}

func (a *app) apply(ctx context.Context, c *assist.Checked, system string) error {
	title := []rune(strings.ReplaceAll(a.title, "\n", " "))
	commit, err := a.session.Copy.Commit(c.Files, "noa: "+string(title[:min(len(title), 60)])+"\n")
	if err != nil {
		return fmt.Errorf("nothing was changed: %w", err)
	}
	a.Status("Activating")
	var out bytes.Buffer
	// Stopping halfway would leave the system in between
	active, err := assist.Activate(context.WithoutCancel(ctx), func(ctx context.Context, name string, args ...string) error {
		cmd := exec.CommandContext(ctx, name, args...) // sudo asks on /dev/tty
		cmd.Stdout, cmd.Stderr = &out, &out
		return cmd.Run()
	}, system)
	switch {
	case err == nil:
		a.Success("Done. It is active and saved as " + commit.ID + " (not pushed).")
	case active:
		a.Error("It is active, but something did not start properly:\n" + assist.Printable(tail(out.String(), 12)))
		a.Note("Ask noa to look into it: noa fix \"...\"")
	default:
		if undo := commit.Undo(); undo != nil {
			return fmt.Errorf("activating failed, and commit %s could not be taken back: %w", commit.ID, undo)
		}
		a.Error(assist.Printable(tail(out.String(), 12)))
		return errors.New("activating failed, the change was taken back")
	}
	return nil
}

func tail(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.Join(lines[max(0, len(lines)-n):], "\n")
}

func (a *app) details(c *assist.Checked) {
	for _, f := range c.Files {
		if f.Path == "flake.lock" {
			a.Note("flake.lock: newer versions\n" + c.Describe(1000))
			continue
		}
		text, err := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{
			A: difflib.SplitLines(string(f.Before)), B: difflib.SplitLines(string(f.After)),
			FromFile: f.Path, ToFile: f.Path, Context: 3,
		})
		if err != nil {
			text = f.Path + ": " + err.Error()
		}
		a.Say(assist.Printable(text))
	}
}

func yes(s string) bool {
	return slices.Contains([]string{"y", "yes", "j", "ja"}, strings.ToLower(strings.TrimSpace(s)))
}

func usage(u *ui.UI, commands map[string]*command.Command) {
	var b strings.Builder
	b.WriteString("noa \"what you want, in your own words\"\n\nCommands\n")
	for _, c := range command.Sorted(commands) {
		fmt.Fprintf(&b, "  %-24s %s\n", c.Usage(), c.Description)
	}
	b.WriteString("\nOptions\n  --dry-run                show the result, apply nothing\n\nYour own commands go into ~/.config/noa/commands/<name>.md")
	u.Say(b.String())
}
