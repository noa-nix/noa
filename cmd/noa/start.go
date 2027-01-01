package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/noa-nix/noa/internal/assist"
	"github.com/noa-nix/noa/internal/command"
	"github.com/noa-nix/noa/internal/config"
	"github.com/noa-nix/noa/internal/lang"
	"github.com/noa-nix/noa/internal/nix"
	"github.com/noa-nix/noa/internal/repo"
	"github.com/noa-nix/noa/internal/ui"
)

// waiting is what the last search for updates found. It is kept for an hour.
type waiting struct {
	Key  string // the state of the configuration it belongs to
	At   time.Time
	News []string
	Held []string // newer, but a note speaks against it
}

func (w waiting) String() string {
	const most = 3
	news := slices.Clone(w.News)
	if len(news) > most {
		news = append(news[:most:most], lang.F("%d more", len(w.News)-most))
	}
	text := cmp.Or(strings.Join(news, ", "), lang.T("none"))
	if len(w.Held) > 0 {
		text = lang.F("%s (held back by a note: %s)", text, strings.Join(w.Held, ", "))
	}
	return assist.Printable(text)
}

// search finds out what an update would bring, without changing anything.
// complete is false if some sources did not answer.
func search(ctx context.Context, cfg *config.Config, cache string) (w waiting, complete bool, err error) {
	r, err := repo.Open(cfg.Repo)
	if err != nil {
		return w, false, err
	}
	head, err := r.Head()
	if err != nil {
		return w, false, err
	}
	lock, err := os.ReadFile(filepath.Join(r.Root, r.Lock()))
	if err != nil {
		return w, false, err
	}
	key := fmt.Sprintf("%s %x %q", head, sha256.Sum256(lock), cfg.Inputs)
	file := filepath.Join(cache, "waiting.json")
	if data, err := os.ReadFile(file); err == nil && json.Unmarshal(data, &w) == nil && w.Key == key && time.Since(w.At) < time.Hour {
		return w, true, nil
	}
	w = waiting{Key: key, At: time.Now()}
	tmp, err := os.MkdirTemp("", "noa-")
	if err != nil {
		return w, false, err
	}
	defer os.RemoveAll(tmp)
	s, err := assist.New(cfg.Repo, cfg.Host, tmp, cache)
	if err != nil {
		return w, false, err
	}
	s.UseGH = cfg.UseGHLogin
	var own []*assist.Own
	var ownErr error
	var wg sync.WaitGroup
	wg.Go(func() { own, ownErr = s.FindPackages(ctx) })
	moved, stale, err := s.UpdateInputs(ctx, cfg.Inputs)
	wg.Wait()
	if err := cmp.Or(err, ownErr, ctx.Err()); err != nil {
		return w, false, err
	}
	if moved != "" {
		w.News = strings.Split(moved, ", ")
	}
	complete = len(stale.Silent)+len(stale.Limited) == 0
	for _, o := range own {
		complete = complete && !o.Unanswered
		switch {
		case o.New == "" || o.Unused:
		case o.Note != "":
			w.Held = append(w.Held, o.Name+" "+o.New)
		default:
			w.News = append(w.News, o.Name+" "+o.New)
		}
	}
	if data, err := json.Marshal(w); err == nil && complete {
		_ = os.MkdirAll(cache, 0o700)
		_ = os.WriteFile(file, data, 0o600)
	}
	return w, complete, nil
}

// failedServices lists the services that do not run although they should.
func failedServices(ctx context.Context) (names []string, err error) {
	for _, scope := range []string{"--system", "--user"} {
		out, e := nix.Exec{}.Run(ctx, nil, "systemctl", scope, "--failed", "--plain", "--no-legend", "--no-pager")
		if e != nil {
			err = e
		}
		for l := range strings.Lines(out) {
			if f := strings.Fields(l); len(f) > 0 {
				names = append(names, strings.TrimSuffix(f[0], ".service"))
			}
		}
	}
	return names, err
}

// saved describes the state of the configuration repository.
func saved(root string) (text string, fine bool) {
	r, err := repo.Open(root)
	if err != nil {
		return err.Error(), false
	}
	changed, ahead, err := r.State()
	if err != nil {
		return err.Error(), false
	}
	var out []string
	switch n := len(changed); {
	case n == 1:
		out = append(out, lang.T("1 file with changes that are not committed"))
	case n > 1:
		out = append(out, lang.F("%d files with changes that are not committed", n))
	}
	switch {
	case ahead == 1:
		out = append(out, lang.T("1 commit not pushed"))
	case ahead > 1:
		out = append(out, lang.F("%d commits not pushed", ahead))
	}
	if len(out) == 0 {
		return lang.T("everything is saved"), true
	}
	return strings.Join(out, ", "), false
}

// overview is the start screen: how the computer is doing, and what to say.
// It returns what the user typed.
func overview(ctx context.Context, u *ui.UI, cfg *config.Config, commands map[string]*command.Command, cache string) (string, bool) {
	ctx, stop := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer wg.Wait()
	defer stop()

	updates, restart := &ui.Stage{Name: lang.T("Updates"), Quiet: true}, &ui.Stage{Name: lang.T("Restart"), Quiet: true}
	services, config := &ui.Stage{Name: lang.T("Services"), Quiet: true}, &ui.Stage{Name: lang.T("Configuration"), Quiet: true}
	system := &ui.Stage{Name: lang.T("System"), Quiet: true}
	updates.Start(lang.T("looking"))
	services.Start(lang.T("looking"))

	system.End(ui.Done, lang.T("unknown"))
	if all, err := nix.Generations(nix.Profile); err == nil {
		path, _ := filepath.EvalSymlinks(running)
		if now := at(all, path); now >= 0 {
			system.End(ui.Done, lang.F("number %d, since %s", all[now].Number, day(all[now].Time, time.Now())))
		}
	}
	if parts := assist.RestartFor(); len(parts) > 0 {
		restart.End(ui.Notice, lang.F("when it suits you, for a newer %s", strings.Join(parts, lang.T(" and "))))
	} else {
		restart.End(ui.Done, lang.T("not needed"))
	}
	if place, err := repo.Look(cfg.Repo); err == nil && place.Kind != repo.Ready {
		config.End(ui.Notice, lang.T("noa has to set up something first, and asks at your first request"))
	} else if text, fine := saved(cfg.Repo); fine {
		config.End(ui.Done, text)
	} else {
		config.End(ui.Notice, assist.Printable(text))
	}

	version, _ := os.ReadFile(running + "/nixos-version")
	parts := strings.SplitN(strings.TrimSpace(string(version)), ".", 3)
	kernel, _ := os.ReadFile("/proc/sys/kernel/osrelease")
	about := "NixOS " + strings.Join(parts[:min(2, len(parts))], ".") + ", Linux " + strings.TrimSpace(string(kernel))
	b := &ui.Board{Title: cfg.Host, Right: func(time.Duration) string { return about },
		Stages: []*ui.Stage{updates, restart, services, config, system}, Heading: lang.T("Commands")}
	for _, c := range append(command.Sorted(commands), command.Fixed...) {
		b.Rows = append(b.Rows, ui.Row{Name: c.Usage(), Text: c.Description})
	}

	look := func(s *ui.Stage, find func() (ui.State, string)) {
		wg.Go(func() {
			state, text := find()
			b.Do(func() { s.End(state, assist.Printable(text)) })
		})
	}
	look(services, func() (ui.State, string) {
		names, err := failedServices(ctx)
		switch {
		case len(names) > 0:
			return ui.Failed, lang.F("not running: %s", strings.Join(names, ", "))
		case err != nil:
			return ui.Notice, lang.T("could not be checked")
		}
		return ui.Done, lang.T("all fine")
	})
	look(updates, func() (ui.State, string) {
		w, complete, err := search(ctx, cfg, cache)
		switch {
		case err != nil:
			return ui.Notice, lang.T("could not be checked")
		case !complete:
			return ui.Notice, lang.F("%s, but not everything could be checked", w.String())
		case len(w.News) > 0:
			return ui.Notice, w.String()
		}
		return ui.Done, w.String()
	})
	if !u.Interactive {
		wg.Wait()
		u.Show(b)
		u.Keep()
		return "", false
	}
	b.Prompt = lang.T("What can I do for you? In your own words, or a command (Enter to leave)")
	u.Show(b)
	line, ok := u.Line(ctx)
	b.Do(func() { b.Prompt, b.Rows = "", nil })
	u.Abort(ui.Waiting, lang.T("skipped"))
	return line, ok && line != ""
}

// split turns what was typed at the start screen into arguments. A command
// needs no quotes there, and neither does a sentence that starts like one.
func split(line string, commands map[string]*command.Command) []string {
	words := strings.Fields(line)
	if len(words) == 0 {
		return nil
	}
	c := commands[words[0]]
	if words[0] == "continue" {
		return words
	}
	fixed := slices.ContainsFunc(command.Fixed, func(c *command.Command) bool { return c.Name == words[0] }) || slices.Contains([]string{"help", "version"}, words[0])
	if (fixed || c != nil && slices.Contains(c.Steps, "update-inputs")) && len(words) > 2 {
		return []string{line} // such as "update my notes about the printer"
	}
	if fixed || c != nil {
		return words
	}
	return []string{line}
}
