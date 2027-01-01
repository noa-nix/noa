package main

import (
	"cmp"
	"context"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/noa-nix/noa/internal/assist"
	"github.com/noa-nix/noa/internal/lang"
	"github.com/noa-nix/noa/internal/repo"
	"github.com/noa-nix/noa/internal/ui"
)

// place is where the configuration is, and how to leave it as it was.
type place struct {
	*repo.Place
	cleanUp func()
}

// prepare looks at how the configuration is kept before any AI is asked. If
// noa cannot work with that yet, it offers to set up what is missing.
func prepare(ctx context.Context, u *ui.UI, dir string, dry bool) (*place, error) {
	found, err := repo.Look(dir)
	if err != nil {
		return nil, err
	}
	p := &place{Place: found, cleanUp: func() {}}
	if found.Kind == repo.Ready {
		return p, tracked(found.Dir)
	}
	if dry || !u.Interactive {
		missing := lang.T("a Git repository")
		if found.Kind == repo.NoFlake {
			missing = lang.T("a flake")
			if !found.InGit {
				missing = lang.T("a flake, and a Git repository")
			}
		}
		return nil, errors.New(lang.F("noa needs your configuration as %s. Start noa in a terminal without --dry-run, and it offers to set that up", missing))
	}
	if _, err := repo.NeedsRoot(found.Dir); err != nil {
		return nil, err
	}
	var files, private []string
	if !found.InGit {
		if files, private, err = repo.Candidates(found.Dir); err != nil {
			return nil, err
		}
	}

	text := lang.T("noa can work with your configuration after one preparation.\n\n")
	if found.Kind == repo.NoFlake {
		text += lang.T("- It gets a **flake.nix**, which records the exact versions of everything. Your version of NixOS stays the same, and noa gets installed.\n")
	}
	if !found.InGit {
		text += lang.F("- Its folder %s becomes a **Git repository**, so that every change can be taken back. Nothing leaves this computer.\n", found.Dir)
	}
	if found.Kind == repo.NoFlake {
		text += lang.T("- You see the result and decide again before anything is activated.\n")
	}
	text += lang.T("! Nix copies such a configuration to a place that all users of this computer can read. It must not contain passwords in plain text.\n")
	if len(private) > 0 {
		text += lang.F("! Left out, because not everybody may read them: %s\n", strings.Join(private, ", "))
	}
	u.Say(assist.Printable(text))
	if line, ok := u.Ask(ctx, lang.T("Set this up? [y/N]")); !ok || !yes(line) {
		return nil, cmp.Or(ctx.Err(), errors.New(lang.T("nothing was changed. noa cannot work without this")))
	}
	if found.InGit {
		return p, nil
	}
	w := writer(ctx, u)
	if err := w.Init(found.Dir, files); err != nil {
		return nil, err
	}
	if found.Kind == repo.NoFlake {
		p.cleanUp = func() {
			// Without the flake, the repository is of no use
			if now, err := repo.Look(found.Dir); err == nil && now.Kind == repo.NoFlake {
				if err := w.Forget(found.Dir); err != nil {
					u.Error(lang.F("The Git repository in %s is still there: %s", found.Dir, err.Error()))
				}
			}
		}
	}
	return p, nil
}

// tracked makes sure that Nix sees the flake, which is only so if Git knows it.
func tracked(dir string) error {
	r, err := repo.Open(dir)
	if err != nil {
		return err
	}
	name := strings.TrimSuffix(r.Lock(), "lock") + "nix"
	if ok, err := r.Tracks(name); err != nil || ok {
		return err
	}
	return errors.New(lang.F("%s is not in the Git repository %s yet. Add and commit it first: git add, git commit", name, r.Root))
}

// convert turns a configuration with channels into a flake.
func (a *app) convert(ctx context.Context, p *place, request string) error {
	a.title = "use a flake instead of channels"
	s := &ui.Stage{Name: lang.T("Preparing")}
	s.Start(lang.T("Looking at your configuration"))
	b := &ui.Board{Stages: []*ui.Stage{s}}
	a.follow(b, s)
	a.Show(b)
	hint, err := a.session.AddFlake(ctx)
	var problem error
	if err == nil {
		_, problem = a.session.Check(ctx)
	}
	if ctx.Err() == nil {
		a.Done()
	}
	a.follow(nil, nil)
	if err := cmp.Or(ctx.Err(), err); err != nil {
		return err
	}
	if problem != nil {
		a.Note(lang.T("Some parts have to be adapted to the flake."))
		err = a.converse(ctx, a.talk.Problem(hint+". The configuration is not valid yet. "+assist.Repair, problem), false)
	} else {
		a.Say(lang.T("Your configuration works as a flake, and nothing in it had to change."))
		err = a.converse(ctx, "", true)
	}
	if err != nil {
		return err
	}
	if now, err := repo.Look(p.Dir); err == nil && now.Kind == repo.Ready && request != "" {
		if a.session.UpdatesItself(ctx) {
			a.Warn(lang.T("The automatic updates of NixOS do not work with a flake like this. Use noa update instead."))
		}
		a.Note(lang.F("noa is ready. Now ask again: noa %s", request))
	}
	return nil
}

// carryOutOrder runs as root: it saves what the user approved, and nothing else.
func carryOutOrder() error {
	if os.Geteuid() != 0 {
		return errors.New(lang.T("this command is only for noa itself"))
	}
	order, err := io.ReadAll(os.Stdin)
	if err != nil {
		return err
	}
	answer, err := repo.Execute(order)
	if err != nil {
		return err
	}
	_, err = os.Stdout.Write(answer)
	return err
}
