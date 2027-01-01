package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/noa-nix/noa/internal/assist"
	"github.com/noa-nix/noa/internal/lang"
	"github.com/noa-nix/noa/internal/nix"
	"github.com/noa-nix/noa/internal/repo"
	"github.com/noa-nix/noa/internal/ui"
)

const running, booted = "/run/current-system", "/run/booted-system"

// applied is what noa remembers of a system that it activated.
type applied struct {
	Path   string // to notice if the number means another system by now
	Title  string
	Commit string // empty if the configuration stayed as it was
}

func stateDir() string {
	dir := os.Getenv("XDG_STATE_HOME")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(dir, "noa")
}

func stateFile() string { return filepath.Join(stateDir(), "applied.json") }

func remembered() map[int]applied {
	out := map[int]applied{}
	if data, err := os.ReadFile(stateFile()); err == nil {
		_ = json.Unmarshal(data, &out)
	}
	return out
}

// remember notes which commit belongs to the system that was just activated.
// Without the note, going back later leaves the configuration alone.
func remember(system, title string, commit *repo.Commit) {
	all, err := nix.Generations(nix.Profile)
	if err != nil {
		return
	}
	system, _ = filepath.EvalSymlinks(system)
	now := at(all, system)
	if now < 0 {
		return
	}
	known := remembered()
	note := applied{Path: system, Title: title}
	if commit != nil {
		note.Commit = commit.Hash.String()
	}
	known[all[now].Number] = note
	if data, err := json.Marshal(known); err == nil {
		file := stateFile()
		_ = os.MkdirAll(filepath.Dir(file), 0o700)
		_ = os.WriteFile(file, data, 0o600)
	}
}

// at finds the latest generation with this path, or -1.
func at(all []nix.Generation, path string) int {
	for i := len(all) - 1; i >= 0; i-- {
		if all[i].Path == path {
			return i
		}
	}
	return -1
}

// takeBack returns the commits, newest first, that made the systems after the
// target what they are. It fails if noa did not make all of them.
func takeBack(all []nix.Generation, known map[int]applied, target, now int) (commits, titles []string, err error) {
	for i := now; i > target; i-- {
		note, ok := known[all[i].Number]
		if !ok || note.Path != all[i].Path {
			return nil, nil, errors.New(lang.F("noa has no record of what made system %d", all[i].Number))
		}
		if note.Commit != "" {
			commits, titles = append(commits, note.Commit), append(titles, note.Title)
		}
	}
	return commits, titles, nil
}

// day writes a time the way people talk about it.
func day(t, now time.Time) string {
	date := func(t time.Time) string { return t.Format(time.DateOnly) }
	switch date(t) {
	case date(now):
		return lang.F("today %s", t.Format("15:04"))
	case date(now.AddDate(0, 0, -1)):
		return lang.F("yesterday %s", t.Format("15:04"))
	}
	if t.Year() != now.Year() {
		return t.Format(lang.T("2 Jan 2006"))
	}
	return t.Format(lang.T("2 Jan 15:04"))
}

// brief names the most noticeable changes.
func brief(changes []nix.Change) string {
	if len(changes) == 0 {
		return lang.T("settings only")
	}
	const most = 2
	slices.SortStableFunc(changes, func(a, b nix.Change) int {
		x, y := restarts(a.Name), restarts(b.Name)
		switch {
		case x == y:
			return 0
		case x:
			return -1
		}
		return 1
	})
	var out []string
	for _, c := range changes[:min(most, len(changes))] {
		out = append(out, c.Name+" "+c.To)
	}
	if more := len(changes) - most; more > 0 {
		out = append(out, lang.F("%d more", more))
	}
	return strings.Join(out, ", ")
}

func changeRows(changes []nix.Change) []ui.Row {
	return rows(&assist.Checked{Updates: changes})
}

func pick(all []nix.Generation, number string) (int, error) {
	n, err := strconv.Atoi(number)
	i := slices.IndexFunc(all, func(g nix.Generation) bool { return g.Number == n })
	if err != nil || i < 0 {
		return 0, errors.New(lang.F("there is no system %s. To see all of them: noa history all", number))
	}
	return i, nil
}

func (a *app) generations() (all []nix.Generation, now int, err error) {
	if all, err = nix.Generations(nix.Profile); err != nil {
		return nil, 0, err
	}
	path, err := filepath.EvalSymlinks(running)
	if err != nil {
		return nil, 0, err
	}
	if now = at(all, path); now < 0 {
		return nil, 0, errors.New(lang.T("the running system is not in the history, for example because it was only started as a test"))
	}
	return all, now, nil
}

// history lists the systems, or what changed since one of them.
func (a *app) history(ctx context.Context, number string) error {
	all, now, err := a.generations()
	if err != nil {
		return err
	}
	if number != "" && number != "all" {
		i, err := pick(all, number)
		if err != nil {
			return err
		}
		changes, err := a.session.Compare(ctx, all[i].Path, all[now].Path)
		if err != nil {
			return err
		}
		list := changeRows(changes[0])
		for i := range list {
			list[i].Text = "" // whether a restart is needed is old news
		}
		title := lang.F("From %d (%s) to %d, which is running", all[i].Number, day(all[i].Time, time.Now()), all[now].Number)
		if most := 30; a.Interactive && len(list) > most {
			a.Page(ctx, title, versionLines(changes[0]))
			return ctx.Err()
		}
		a.Show(&ui.Board{Heading: title, Rows: list})
		a.Keep()
		if len(list) == 0 {
			a.Note(lang.T("All programs have the same versions, so only settings can differ."))
		}
		return nil
	}

	first := 0
	if number == "" {
		first = max(0, len(all)-12)
	}
	start, _ := filepath.EvalSymlinks(booted)
	from := max(0, first-1)
	var paths []string
	for _, g := range all[from:] {
		paths = append(paths, g.Path)
	}
	changes, err := a.session.Compare(ctx, paths...)
	if err != nil {
		return err
	}
	known := remembered()
	b := &ui.Board{Heading: lang.T("Your systems, the newest first")}
	for i := len(all) - 1; i >= first; i-- {
		g, mark := all[i], "○"
		var text string
		if old := at(all[:i], g.Path); i == 0 {
			text = lang.T("the oldest one that is left")
		} else if old >= 0 {
			text = lang.F("the same as %d", all[old].Number)
		} else {
			text = brief(changes[i-from-1])
		}
		if note := known[g.Number]; note.Path == g.Path && note.Title != "" {
			text = assist.Printable(note.Title) + ": " + text
		}
		if g.Path == start && i == at(all, start) {
			text = lang.F("(started with this) %s", text)
		}
		if i == now {
			mark, text = "●", lang.F("(running) %s", text)
		}
		b.Rows = append(b.Rows, ui.Row{Name: fmt.Sprintf("%s %-4d %s", mark, g.Number, day(g.Time, time.Now())), Text: text})
	}
	a.Show(b)
	a.Keep()
	if first > 0 {
		a.Note(lang.F("    and %d older: noa history all", first))
	}
	a.Note(lang.T("\nWhat changed since then: noa history <number>. To go back: noa rollback, or noa rollback <number>"))
	return nil
}

// rollback activates an earlier system, and offers to take the changes of the
// configuration back with it. Otherwise the next update would bring them back.
func (a *app) rollback(ctx context.Context, number string) error {
	all, now, err := a.generations()
	if err != nil {
		return err
	}
	target := now - 1
	if number != "" {
		if target, err = pick(all, number); err != nil {
			return err
		}
	}
	if target < 0 {
		return errors.New(lang.T("there is no earlier system to go back to"))
	}
	if all[target].Path == all[now].Path {
		return errors.New(lang.F("system %d is the one that is running", all[target].Number))
	}
	changes, err := a.session.Compare(ctx, all[now].Path, all[target].Path)
	if err != nil {
		return err
	}
	name := fmt.Sprintf("%d (%s)", all[target].Number, day(all[target].Time, time.Now()))
	b := &ui.Board{Heading: lang.T("What changes"), Rows: changeRows(changes[0]), Most: mostRows,
		Question: lang.F("Go back from %d to %s?", all[now].Number, name)}
	if len(changes[0]) == 0 {
		b.Rows = []ui.Row{{Name: lang.T("Only settings"), Text: lang.T("all programs keep their versions")}}
	}

	var files []repo.Change
	commits, titles, why := takeBack(all, remembered(), target, now)
	if target > now {
		commits, titles, why = nil, nil, errors.New(lang.T("it is newer than the running one"))
	}
	if why == nil && len(commits) > 0 {
		files, why = a.session.Repo.Revert(commits)
	}
	stays := lang.T("Only the running system goes back. Your configuration stays as it is, so the next update or change brings everything back.")
	only := []ui.Option{{Key: 'y', Label: lang.T("yes")}, {Key: 'n', Label: lang.T("no")}}
	switch {
	case why != nil:
		b.Note, b.Options = lang.F("%s It cannot go back with it: %s.", stays, assist.Printable(why.Error())), only
	case len(files) == 0:
		b.Note, b.Options = lang.T("Your configuration stays as it is."), only
	default:
		b.Note = lang.F("This also takes back in your configuration: %s. Nothing is lost, it stays in the Git history.", assist.Printable(strings.Join(titles, ", ")))
		b.Options = []ui.Option{{Key: 'y', Label: lang.T("yes, the configuration too")}, {Key: 's', Label: lang.T("only the system")}, {Key: 'n', Label: lang.T("no")}}
	}
	if a.dry || !a.Interactive {
		b.Question = ""
		a.Show(b)
		a.Keep()
		a.Note(lang.T("Nothing was changed."))
		return nil
	}
	a.Forget()
	a.Show(b)
	for {
		key, ok := a.Key(ctx)
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case !ok || key == 'n':
			b.Do(func() { b.Question, b.Note = "", "" })
			a.Keep()
			a.Note(lang.T("\nNothing was changed."))
			return nil
		case key == 's' && len(files) > 0:
			files = nil
		case key != 'y':
			continue
		}
		break
	}
	b.Do(func() {
		if b.Question, b.Note = "", ""; len(files) == 0 {
			b.Note = stays
		}
	})
	a.Keep()
	a.Raw("")
	a.title = "back to " + strconv.Itoa(all[target].Number)
	if len(files) > 0 {
		a.title = "undo " + strings.Join(titles, ", ")
	}
	p := &plan{Board: &ui.Board{}, save: &ui.Stage{Name: lang.T("Save")}, activate: &ui.Stage{Name: lang.T("Switch")}}
	p.Stages = []*ui.Stage{p.save, p.activate}
	a.Show(p.Board)
	return a.apply(ctx, &assist.Checked{Files: files}, p, nil, all[target].Path)
}
