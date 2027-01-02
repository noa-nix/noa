package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/pmezard/go-difflib/difflib"

	"github.com/noa-nix/noa/internal/agent"
	"github.com/noa-nix/noa/internal/assist"
	"github.com/noa-nix/noa/internal/desktop"
	"github.com/noa-nix/noa/internal/lang"
	"github.com/noa-nix/noa/internal/nix"
	"github.com/noa-nix/noa/internal/repo"
	"github.com/noa-nix/noa/internal/ui"
)

// repair is what the AI found for a failed build.
type repair struct {
	log    []string // what shows why it failed
	answer string
}

type app struct {
	*ui.UI
	dry     bool
	push    bool
	session *assist.Session
	talk    *assist.Talk
	title   string // for the commit
	host    string
	times   *times
	asked   bool                                // the user saw the change while the check was running
	agreed  bool                                // and said yes
	fixing  bool                                // the AI repairs a failed build
	failed  string                              // the derivation that did not build
	log     []string                            // of the build that failed
	repair  *repair                             // the next approval is for it
	applied bool                                // a change is active
	plain   func(context.Context) (bool, error) // does the request without AI, if noa can

	mu     sync.Mutex
	doing  *ui.Stage // shows what the session reports
	screen *ui.Board
	said   time.Time // when the session last reported something
}

func (a *app) notify(what string) {
	a.mu.Lock()
	stage, screen := a.doing, a.screen
	a.mu.Unlock()
	if stage != nil {
		screen.Do(func() {
			a.said = time.Now()
			if stage.State == ui.Running {
				stage.Text = what
			}
		})
	}
}

// follow makes a stage show what the session reports.
func (a *app) follow(b *ui.Board, s *ui.Stage) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.screen, a.doing = b, s
}

// plan is the screen of an update from start to end.
type plan struct {
	*ui.Board
	find, own, check, explain, build, save, activate *ui.Stage
	began                                            time.Time
	prepared                                         bool // by noa prepare
}

// update moves the inputs, and builds and applies the result. It returns the
// message for the AI if that needs its help. With names, it moves only those.
func (a *app) update(ctx context.Context, inputs, names []string, prompt string, explains bool) (string, error) {
	p := &plan{began: time.Now(),
		find:     &ui.Stage{Name: lang.T("Find updates"), Expect: or(a.times.Find, 30*time.Second)},
		own:      &ui.Stage{Name: lang.T("Your packages"), Expect: time.Second},
		check:    &ui.Stage{Name: lang.T("Plan"), Expect: or(a.times.Plan, 50*time.Second)},
		explain:  &ui.Stage{Name: lang.T("Explain")},
		build:    &ui.Stage{Name: lang.T("Download and build"), Expect: 3 * time.Minute},
		save:     &ui.Stage{Name: lang.T("Save")},
		activate: &ui.Stage{Name: lang.T("Switch"), Expect: or(a.times.Switch, 20*time.Second)},
	}
	p.Board = &ui.Board{Title: lang.F("Updating %s", a.host), Stages: []*ui.Stage{p.find, p.own, p.check, p.explain, p.build, p.save, p.activate}}
	known := a.times.known()
	p.Right = func(left time.Duration) string {
		switch {
		case p.activate.State == ui.Done:
			return lang.F("took %s", ui.Clock(time.Since(p.began)))
		case p.Question != "" && p.build.State == ui.Done:
			return lang.T("ready, waiting for you")
		case !known || p.build.State == ui.Failed || p.check.State == ui.Failed:
			return ""
		case left > 90*time.Second:
			return lang.F("about %.0f min left, judging by past runs", left.Minutes())
		}
		return lang.T("about a minute left, judging by past runs")
	}
	if err := a.session.Copy.Committed(a.session.Repo.Lock()); err != nil {
		return "", saving(err)
	}
	p.find.Start(lang.T("Looking for updates"))
	a.said = time.Now()
	p.Refresh = func() {
		if time.Since(a.said) > 10*time.Second {
			p.find.Text = lang.T("Waiting for a source to answer, Ctrl+C stops")
		}
	}
	a.follow(p.Board, p.find)
	a.Show(p.Board)

	if len(names) == 0 {
		if r := a.ready(ctx); r != nil {
			a.follow(nil, nil)
			p.Do(func() {
				p.Refresh, p.prepared = nil, true
				p.find.End(ui.Done, lang.F("prepared %s: %s", day(r.At, time.Now()), cmp.Or(r.Moved, lang.T("nothing new"))))
				p.own.End(ui.Done, cmp.Or(strings.ReplaceAll(r.Updated, "->", "→"), lang.T("nothing new")))
			})
			if len(r.Missed) > 0 {
				a.Warn(lang.F("These gave no answer when the update was prepared, and stay as they are: %s", assist.Printable(strings.Join(r.Missed, ", "))))
			}
			return a.offer(ctx, p, prompt, r.Moved, r.Updated, explains)
		}
	}

	var own []*assist.Own
	var ownErr error
	looked := make(chan struct{})
	go func() {
		defer close(looked)
		own, ownErr = a.session.FindPackages(ctx)
	}()
	var err error
	if len(names) > 0 {
		<-looked
		if inputs, own, err = a.named(names, inputs, own); err != nil {
			return "", err
		}
	}
	var moved string
	var stale nix.Stale
	if len(names) == 0 || len(inputs) > 0 {
		moved, stale, err = a.session.UpdateInputs(ctx, inputs)
	}
	<-looked
	p.Do(func() { p.Refresh = nil })
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		p.Do(func() { p.find.End(ui.Failed, lang.T("did not work")) })
		a.Keep()
		a.Error(lang.F("Fetching the updates failed: %s", assist.Cause(err)))
		return prompt + "\n\n" + a.talk.Problem("Fetching the updates failed, so nothing was updated. Explain the user what is wrong and what they can do", err), nil
	}
	if ownErr != nil {
		return "", ownErr
	}
	for _, o := range own {
		if o.Unanswered {
			stale.Silent = append(stale.Silent, o.Name)
		}
	}
	silent := unanswered(stale, a.session.UseGH)
	if len(stale.Silent) > 0 && offline(ctx) {
		p.Do(func() {
			p.Title, p.Right, p.Stages = lang.T("No internet connection"), nil, p.Stages[:1]
			p.find.End(ui.Failed, lang.T("nothing could be reached"))
		})
		a.Keep()
		return "", errors.New(lang.T("\nThis computer has no internet connection, so noa cannot look for updates. Nothing was changed."))
	}
	local := ""
	if len(stale.Changed) > 0 {
		local = lang.F("%s stays as it is: its folder has changes that are not committed.", assist.Printable(strings.Join(stale.Changed, ", ")))
	}
	sources, err := a.session.Sources(inputs)
	if err != nil {
		return "", err
	}
	if len(names) > 0 && len(inputs) == 0 {
		sources = nil
	}
	p.Do(func() {
		text := lang.F("checked %d sources, none has anything new", len(sources))
		if len(sources) == 0 {
			text = lang.T("only your packages")
		}
		p.find.End(ui.Done, cmp.Or(moved, text))
	})
	a.follow(nil, nil)
	ownNews, updated, err := a.packages(ctx, p, own, len(names) > 0)
	if err != nil {
		return "", err
	}
	if moved == "" && updated == "" {
		if silent == "" {
			a.times.learn(&a.times.Find, time.Since(p.began))
		}
		p.Do(func() {
			p.Title, p.Right, p.Stages = lang.F("%s is up to date", a.host), nil, p.Stages[:2]
			if silent != "" {
				p.Title = lang.T("Could not check everything")
				p.find.End(ui.Failed, lang.F("%d did not answer", len(stale.Silent)+len(stale.Limited)))
			}
			p.Heading = lang.T("What you have")
			for _, s := range sources {
				p.Rows = append(p.Rows, ui.Row{Name: s.Name, Text: s.Age(time.Now())})
			}
			for _, o := range own {
				p.Rows = append(p.Rows, ui.Row{Name: o.Name, Text: o.Version + ", " + state(o)})
			}
		})
		a.Keep()
		if ownNews != "" {
			a.Warn("\n" + ownNews)
		}
		if local != "" {
			a.Warn("\n" + local)
		}
		if silent != "" {
			a.Warn("\n" + silent)
			return "", errors.New(lang.T("There may be updates that noa cannot see. Nothing was changed, try again later."))
		}
		a.Success(lang.T("\nEverything is up to date. There is nothing to build or switch to."))
		a.restart()
		return "", nil
	}
	if ownNews != "" {
		a.Warn(ownNews)
	}
	if local != "" {
		a.Warn(local)
	}
	if silent != "" {
		a.Warn(silent + lang.T("\nThey stay as they are."))
	}
	a.times.learn(&a.times.Find, p.find.Took())
	return a.offer(ctx, p, prompt, moved, updated, explains)
}

// offer checks the updated copy, then builds it while the user decides.
func (a *app) offer(ctx context.Context, p *plan, prompt, moved, updated string, explains bool) (string, error) {
	p.Do(func() { p.check.Start(lang.T("Working out what to download and build")) })
	c, err := a.session.Check(ctx)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	facts := prompt + "\n\nUpdated inputs: " + cmp.Or(moved, "none") + "\nUpdated packages of the configuration itself: " + cmp.Or(updated, "none") + "\n"
	if err != nil {
		p.Do(func() { p.check.End(ui.Failed, lang.T("the new versions do not fit your configuration yet")) })
		a.Keep()
		return facts + a.talk.Problem("After the update the configuration is not valid. "+assist.Repair, err), nil
	}
	p.Do(func() {
		p.check.End(ui.Done, size(c))
		p.build.Expect = or(a.times.Item, 2*time.Second) * time.Duration(max(1, items(c)))
		p.Heading, p.Rows, p.Most = lang.T("What changes"), rows(c), mostRows
	})
	if !p.prepared {
		a.times.learn(&a.times.Plan, p.check.Took())
	}
	facts += "The configuration was already checked and is valid.\n" + c.Describe(150)
	if !explains {
		p.Do(func() { p.Stages = p.Stages[:3] })
		a.Keep()
		return facts, nil
	}
	if a.Interactive && !a.dry {
		// There is time now, and the next request needs the new lists
		warming, stop := context.WithCancel(assist.Quiet(ctx))
		var warm sync.WaitGroup
		warm.Go(func() { a.session.Warm(warming) })
		defer warm.Wait()
		defer stop()
	}
	var r *remark
	if len(c.Updates) == 0 && updated == "" {
		// The AI would only see an empty list, so noa says itself what this is
		p.Do(func() {
			p.explain.End(ui.Done, lang.T("no new versions"))
			p.Note = unchanged(c)
		})
		r = &remark{message: facts, missing: true, silent: true, done: make(chan struct{}), stop: func() {}}
		close(r.done)
	} else {
		r = a.comment(ctx, p, c, facts)
	}
	next, broken, err := a.review(ctx, c, p, r)
	if broken != nil {
		next = a.broken(broken)
	}
	return next, err
}

// unchanged explains an update without new versions, which still builds things.
func unchanged(c *assist.Checked) string {
	if c.Same {
		return lang.T("This update changes nothing on this computer.\n\n- Only the dates of the sources in your configuration move on.\n- You can also say no and wait for the next update.")
	}
	const most = 3
	text := lang.T("None of your programs gets a new version.")
	if !c.Exact { // something may have been downloaded earlier
		text = lang.T("So far there is no new version of any program in this update. noa knows for sure when the build is done.")
	}
	if len(c.Again) == 0 {
		return text + lang.T("\n\n- What changes are settings and files of NixOS itself, such as its version number and its manual.\n- You can also say no and wait for the next update.")
	}
	names := strings.Join(c.Again[:min(most, len(c.Again))], ", ")
	if more := len(c.Again) - most; more > 0 {
		names += lang.F(" and %d more", more)
	}
	return assist.Printable(text + lang.F("\n\n- Made anew in the same version: %s. That happens if a part of them changed, and such a change can be a security fix.\n- The rest are settings and files of NixOS itself.", names))
}

// named picks the sources and packages with these names.
func (a *app) named(names, inputs []string, own []*assist.Own) ([]string, []*assist.Own, error) {
	sources, err := a.session.Sources(inputs)
	if err != nil {
		return nil, nil, err
	}
	var in []string
	var pkgs []*assist.Own
	for _, n := range names {
		i := slices.IndexFunc(own, func(o *assist.Own) bool { return o.Name == n })
		switch {
		case i >= 0:
			pkgs = append(pkgs, own[i])
		case slices.ContainsFunc(sources, func(s nix.Source) bool { return s.Name == n }):
			in = append(in, n)
		default:
			return nil, nil, errors.New(lang.F("%s is neither a source nor a package of your own. All other programs are updated together: noa update\nTo ask in your own words, put the sentence in quotes", n))
		}
	}
	return in, pkgs, nil
}

// packages updates those packages of the configuration itself that have a newer
// release and no note against it, unless the user named them. It returns what
// the user should know, and what was updated.
func (a *app) packages(ctx context.Context, p *plan, own []*assist.Own, named bool) (news, updated string, err error) {
	var todo []*assist.Own
	for _, o := range own {
		if o.New != "" && (named || o.Note == "" && !o.Unused) {
			todo = append(todo, o)
		}
	}
	p.Do(func() { p.own.Start(lang.T("Looking for newer versions")) })
	if len(todo) > 0 {
		var mu sync.Mutex
		trackers := map[string]*nix.Tracker{}
		p.Do(func() {
			p.own.Expect = 2 * time.Minute
			p.Refresh = func() {
				mu.Lock()
				defer mu.Unlock()
				p.own.Subs = nil
				for _, name := range slices.Sorted(maps.Keys(trackers)) {
					if x := trackers[name].Snapshot().Active; len(x) > 0 && len(p.own.Subs) < 3 {
						p.own.Subs = append(p.own.Subs, [2]string{x[0].Name, x[0].Verb + " " + ui.Clock(time.Since(x[0].Start))})
					}
				}
			}
		})
		a.follow(p.Board, p.own)
		err = a.session.UpdatePackages(ctx, todo, func(o *assist.Own) *nix.Tracker {
			mu.Lock()
			defer mu.Unlock()
			trackers[o.Name] = nix.NewTracker()
			return trackers[o.Name]
		})
		a.follow(nil, nil)
		p.Do(func() { p.Refresh = nil })
		if err != nil {
			return "", "", err
		}
	}
	var lines, done []string
	for _, o := range own {
		switch {
		case o.Updated:
			done = append(done, o.Name+" "+o.Version+" -> "+o.New)
		case o.Failed != "":
			lines = append(lines, lang.F("%s stays at %s. There is a %s, but %s.", o.Name, o.Version, o.New, o.Failed))
		case o.Held():
			lines = append(lines, lang.F("%s %s is out. It stays at %s, because a note in its file says:\n   %s\n   To update it anyway: noa update %s", o.Name, o.New, o.Version, o.Note, o.Name))
		}
	}
	news, updated = assist.Printable(strings.Join(lines, "\n")), strings.Join(done, ", ")
	p.Do(func() {
		switch {
		case updated != "":
			p.own.End(ui.Done, strings.ReplaceAll(updated, "->", "→"))
		case news != "":
			p.own.End(ui.Done, lang.T("nothing updated, see the notes"))
		default:
			p.own.End(ui.Done, lang.F("checked %d, none has a newer version", len(own)))
		}
	})
	return news, updated, nil
}

// state describes a package that was not updated.
func state(o *assist.Own) string {
	switch {
	case o.Why != "":
		return lang.F("not checked: %s", o.Why)
	case o.Unused:
		return lang.T("not on this computer")
	case o.New != "":
		return lang.F("%s is out", o.New)
	}
	return lang.T("the newest version")
}

// unanswered explains why sources could not be checked, or is empty.
func unanswered(s nix.Stale, gh bool) string {
	var out []string
	if len(s.Limited) > 0 {
		text := lang.F("GitHub allows only so many requests per hour, and they are used up. Not checked:\n   %s", strings.Join(s.Limited, "\n   "))
		if !gh {
			text += lang.T("\nIf you use the gh program, noa can sign in to GitHub with its login, which allows many more.\nTo permit that, put this into ~/.config/noa/config.yaml: use-gh-login: true")
		}
		out = append(out, text)
	}
	if len(s.Silent) > 0 {
		out = append(out, lang.F("No answer, because of the connection or a missing sign-in:\n   %s", strings.Join(s.Silent, "\n   ")))
	}
	return assist.Printable(strings.Join(out, "\n"))
}

// remark is a comment of the AI that arrives when it is ready.
type remark struct {
	message string // to the AI
	missing bool   // there was no answer
	silent  bool   // noa explains it itself
	done    chan struct{}
	stop    context.CancelFunc
}

func (r *remark) end() {
	if r != nil {
		r.stop()
		<-r.done
	}
}

// comment reads the release notes and has the AI explain the update, both in
// the background.
func (a *app) comment(ctx context.Context, p *plan, c *assist.Checked, message string) *remark {
	ctx, stop := context.WithCancel(ctx)
	r := &remark{message: message, done: make(chan struct{}), stop: stop}
	p.Do(func() { p.explain.Start(lang.T("Reading what is new")) })
	a.follow(p.Board, p.explain)
	updates := slices.Clone(c.Updates) // the build replaces them
	readOnly := a.talk.ReadOnly
	a.talk.ReadOnly, a.talk.Chain.FreeOnly = true, true
	go func() {
		defer close(r.done)
		notes, err := a.session.Notes(ctx, updates)
		if err != nil && os.Getenv("NOA_DEBUG") != "" {
			fmt.Fprintln(os.Stderr, "\n[debug] "+assist.Printable(err.Error()))
		}
		p.Do(func() { c.Notes = notes })
		r.message += a.session.ForAI(notes)
		answer, _, err := a.talk.Say(ctx, r.message)
		a.talk.ReadOnly, a.talk.Chain.FreeOnly = readOnly, false
		r.missing = err != nil
		p.Do(func() {
			switch {
			case err == nil:
				p.explain.End(ui.Done, lang.T("see below"))
				p.Note = answer
			case ctx.Err() != nil:
				p.explain.End(ui.Waiting, lang.T("skipped"))
			default:
				p.explain.End(ui.Waiting, lang.T("no AI service is available, so here are just the facts"))
				p.Note = pages(notes)
			}
		})
	}()
	return r
}

// pages lists where to read about an update.
func pages(notes []assist.Note) string {
	if len(notes) == 0 {
		return ""
	}
	text := lang.T("What is new, in the words of the projects:\n")
	for _, n := range notes {
		text += "\n- " + n.Title() + ": " + assist.Printable(n.Page)
	}
	return text
}

// think asks the AI and shows what it is doing meanwhile.
func (a *app) think(ctx context.Context, name, message string) (string, *assist.Checked, error) {
	s := &ui.Stage{Name: name}
	s.Start(lang.T("Thinking"))
	b := &ui.Board{Stages: []*ui.Stage{s}}
	a.follow(b, s)
	defer a.follow(nil, nil)
	a.Show(b)
	// The check takes much longer than reading the answer
	checking, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	end := func() {}
	a.talk.Drafted = func(answer string, files []repo.Change) {
		end()
		a.asked, a.agreed, end = false, false, func() {}
		heading, log := lang.T("What changes"), []string(nil)
		if a.fixing && answer != "" {
			heading = lang.T("The repair")
			answer, log = a.explained(answer)
		}
		b.Do(func() {
			b.Heading, b.Rows, b.Note, b.Log = heading, rows(&assist.Checked{Files: files}), answer, log
			b.Question, b.Stages = "", b.Stages[:1]
		})
		if answer != "" && a.Interactive && !a.dry {
			a.asked = true
			end = a.askEarly(checking, cancel, b, files)
		}
	}
	defer func() { a.talk.Drafted = nil }()
	if a.fixing {
		a.talk.Accept = a.repairs
		defer func() { a.talk.Accept = nil }()
	}
	answer, checked, err := a.talk.Say(checking, message)
	end()
	if ctx.Err() == nil { // otherwise it stays visible what was stopped
		a.Done()
	}
	if err != nil && errors.Is(context.Cause(checking), errDeclined) {
		a.Say(answer)
		return "", nil, errDeclined
	}
	return answer, checked, err
}

var errDeclined = errors.New("the user said no")

// askEarly asks for the approval while the check is still running. The user
// sees the same files as later. The returned function ends the question.
func (a *app) askEarly(checking context.Context, cancel context.CancelCauseFunc, b *ui.Board, files []repo.Change) (end func()) {
	ctx, stop := context.WithCancel(checking)
	a.Forget()
	b.Do(func() {
		b.Question = lang.T("Apply this if the check finds no problem?")
		b.Options = []ui.Option{{Key: 'y', Label: lang.T("yes")}, {Key: 'd', Label: lang.T("details")}, {Key: 'n', Label: lang.T("no")}}
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			key, ok := a.Key(ctx)
			switch {
			case !ok:
				return
			case key == 'd':
				a.Page(checking, lang.T("Details"), detailed(&assist.Checked{Files: files})) // stays open if the check ends
			case key == 'n':
				cancel(errDeclined)
				return
			case key == 'y':
				a.agreed = true
				yes := &ui.Stage{Name: lang.T("Apply"), Text: lang.T("when the check is done, as you agreed")}
				b.Do(func() { b.Question, b.Stages = "", append(b.Stages, yes) })
				return
			}
		}
	}()
	return func() {
		stop()
		<-done
	}
}

// lookUp collects what the AI needs to know about these programs.
func (a *app) lookUp(ctx context.Context, words []string) string {
	s := &ui.Stage{Name: lang.T("Looking it up")}
	s.Start("")
	b := &ui.Board{Stages: []*ui.Stage{s}}
	a.follow(b, s)
	defer a.follow(nil, nil)
	a.Show(b)
	found := a.session.LookUp(ctx, words)
	if ctx.Err() == nil {
		a.Done()
	}
	return found
}

// converse goes back and forth until the change is applied or dropped. With
// fixed, the steps before the prompt already did something useful without AI.
func (a *app) converse(ctx context.Context, message string, fixed bool) error {
	for failures := 0; ; {
		name := lang.T("Working it out")
		if a.fixing {
			name = lang.T("Looking for a fix")
		}
		var answer string
		var checked *assist.Checked
		var err error
		if message == "" { // noa itself has prepared something
			if checked, err = a.session.Check(ctx); err != nil && ctx.Err() == nil {
				return errors.New(lang.F("Nothing was changed, because the configuration would not be valid:\n%s", assist.Cause(err)))
			}
		} else {
			answer, checked, err = a.think(ctx, name, message)
		}
		var log []string
		if a.fixing {
			answer, log = a.explained(answer)
			if checked == nil && ctx.Err() == nil && !errors.Is(err, errDeclined) {
				a.quote(log) // there is no approval to show it
			}
		}
		if errors.Is(err, errDeclined) {
			a.Note(lang.T("Nothing was changed."))
			return nil
		}
		if errors.Is(err, agent.ErrNoProvider) && fixed {
			a.Note(lang.T("No AI service is available, so here are just the facts."))
			if checked, err = a.session.Check(ctx); err == nil && len(checked.Files) == 0 {
				return errors.New(lang.T("nothing was changed"))
			}
		}
		if errors.Is(err, agent.ErrNoProvider) && !fixed {
			if a.plain == nil {
				return errors.New(lang.T(withoutAI))
			}
			a.Note(lang.T("No AI service is available, so noa does it by itself, and only with exact names."))
			change, err := a.plain(ctx)
			if a.plain = nil; err != nil || !change {
				return err
			}
			message = ""
			continue
		}
		if err != nil {
			return err
		}
		if a.fixing && checked != nil {
			a.repair = &repair{log: log, answer: answer}
		} else if answer != "" {
			a.Say(answer)
		}
		a.fixing = false
		if checked == nil {
			var ok bool
			if message, ok = a.Ask(ctx, lang.T("Anything else? (Enter to finish)")); !ok || message == "" {
				return ctx.Err()
			}
			continue
		}
		next, broken, err := a.review(ctx, checked, nil, nil)
		if err != nil {
			return err
		}
		if broken != nil {
			if failures++; failures > 2 {
				a.quote(reason(a.log, ""))
				return fmt.Errorf(lang.T("the change could not be built: %w"), broken)
			}
			next = a.broken(broken)
		}
		if next == "" {
			return nil
		}
		message = next
	}
}

func (a *app) broken(err error) string {
	a.fixing = true
	return a.talk.Problem("The configuration is valid, but building it failed. "+assist.RepairBuild, err)
}

// job is a build in the background.
type job struct {
	tracker *nix.Tracker
	done    chan struct{}
	stop    context.CancelFunc
	system  string
	err     error
}

func start(ctx context.Context, work func(context.Context, *nix.Tracker) (string, error), after func(*job)) *job {
	ctx, stop := context.WithCancel(ctx)
	j := &job{tracker: nix.NewTracker(), done: make(chan struct{}), stop: stop}
	go func() {
		defer close(j.done)
		j.system, j.err = work(ctx, j.tracker)
		if ctx.Err() == nil && after != nil {
			after(j)
		}
	}()
	return j
}

func (j *job) end() {
	j.stop()
	<-j.done
}

// away is after how long somebody may have stopped looking at the terminal.
const away = 20 * time.Second

// review shows a valid change and asks for approval. A plain update is already
// built meanwhile, for anything else only the downloads start. It returns the
// next message for the AI, or why the build failed.
func (a *app) review(ctx context.Context, c *assist.Checked, p *plan, r *remark) (next string, broken, err error) {
	defer func() { r.end() }()
	var paths []string
	for _, f := range c.Files {
		paths = append(paths, f.Path)
	}
	if err := a.session.Copy.Committed(paths...); err != nil {
		a.Keep()
		return "", nil, saving(err)
	}
	if len(c.Hosts) > 0 {
		a.Note(lang.F("Building it also downloads directly from: %s", assist.Printable(strings.Join(c.Hosts, ", "))))
	}
	if c.Same && p == nil {
		a.Warn(lang.T("This changes only files of the configuration, and nothing on this computer."))
	}
	board := &ui.Board{Heading: lang.T("What changes"), Rows: rows(c), Most: mostRows}
	if r := a.repair; r != nil {
		a.repair = nil
		board.Heading, board.Log, board.Note = lang.T("The repair"), r.log, r.answer
	}
	if p != nil {
		board = p.Board
	}
	if a.dry || !a.Interactive {
		if r != nil {
			<-r.done
		}
		if p != nil {
			p.Do(func() { p.Stages = p.Stages[:4] })
		}
		a.Show(board)
		a.Keep()
		a.Note(lang.F("\nChecked and valid: %s. Nothing was applied.", size(c)))
		return "", nil, ctx.Err()
	}

	asking, failed := context.WithCancel(ctx)
	asked := time.Now()
	var offers sync.WaitGroup // notifications, which must not outlive the question
	defer offers.Wait()
	defer failed()
	question := lang.T("Apply this?")
	var j *job
	early := p != nil && c.ByNOA
	if early {
		question = lang.T("Switch when the build is done?")
		p.Do(func() { p.build.Start("") })
		j = start(ctx, func(ctx context.Context, t *nix.Tracker) (string, error) { return a.session.Build(ctx, c, t) }, func(j *job) {
			if a.built(p, c, j); j.err != nil {
				failed()
				return
			}
			updates, again, err := a.session.Difference(ctx, j.system)
			p.Do(func() {
				if err == nil {
					c.Updates, c.Again, c.Exact = updates, again, true
					p.Heading, p.Rows = lang.T("What changes"), rows(c)
					if r != nil && r.silent {
						if p.Note = ""; len(updates) == 0 {
							p.Note = unchanged(c)
						}
					}
				}
				if p.Question != "" {
					p.Question = lang.T("The build is done. Switch now?")
					if time.Since(asked) > away {
						offers.Go(func() {
							desktop.Offer(asking, lang.F("%s: the update is ready", a.host), lang.F("What changes: %s", brief(slices.Clone(c.Updates))), lang.T("Switch now"), func() { a.Press('y') })
						})
					}
				}
			})
		})
		tracker, plan := j.tracker, c
		p.Do(func() { p.Refresh = func() { progress(p.build, plan, tracker.Snapshot()) } })
	} else {
		// What goes wrong here shows up again in the build
		j = start(ctx, func(ctx context.Context, t *nix.Tracker) (string, error) { return "", a.session.Prepare(ctx, c, t) }, nil)
	}
	defer func() { j.end() }()

	news := len(c.Hosts)+len(c.Updates) > 0 // which the check found
	seen, agreed := a.asked && !news, a.agreed && !news
	if a.agreed && news {
		a.Note(lang.T("The check found more than you saw when you agreed, so please look again."))
	}
	a.asked, a.agreed = false, false
	board.Do(func() {
		if agreed {
			return
		}
		board.Question = question
		board.Options = []ui.Option{{Key: 'y', Label: lang.T("yes")}, {Key: 'd', Label: lang.T("details")}, {Key: 'i', Label: lang.T("ask or change something")}, {Key: 'n', Label: lang.T("no")}}
		if p != nil {
			board.Options[0].Label = lang.T("yes, switch")
			p.activate.Text = lang.T("waits for your answer")
		}
	})
	if !seen { // otherwise a key may have come just as the check ended
		a.Forget()
	}
	a.Show(board)
	for answered := agreed; !answered; {
		key, ok := a.Key(asking)
		switch {
		case ctx.Err() != nil:
			return "", nil, ctx.Err()
		case !ok && asking.Err() != nil: // the build failed before the answer
			r.end()
			return "", a.failure(p, c, j), nil
		case !ok:
			a.Done()
			return "", nil, nil
		case key == 'd':
			var lines []ui.Line
			board.Do(func() { lines = detailed(c) }) // the end of the build changes the lists
			a.Page(ctx, lang.T("Details"), lines)
		case key == 'n':
			j.end()
			r.end()
			board.Do(func() {
				board.Question = ""
				if p != nil {
					p.Title, p.Right, p.Note, p.Refresh = lang.T("Update cancelled"), nil, "", nil
					for _, s := range []*ui.Stage{p.build, p.activate} {
						if s.State != ui.Done {
							s.End(ui.Waiting, lang.T("cancelled"))
						}
					}
				}
			})
			a.Keep()
			a.Note(lang.T("\nNothing was changed."))
			return "", nil, nil
		case key == 'i':
			text, ok := a.Ask(ctx, lang.T("What do you want to know or change?"))
			if !ok || text == "" {
				continue
			}
			if r.end(); r != nil && r.missing { // the AI does not know about the update yet
				text, r.missing = r.message+"\n\nThe user now says: "+text, false
			}
			answer, changed, err := a.think(ctx, lang.T("Working it out"), text)
			if errors.Is(err, errDeclined) {
				a.Note(lang.T("Nothing was changed."))
				return "", nil, nil
			}
			if err != nil {
				if ctx.Err() != nil {
					return "", nil, ctx.Err()
				}
				a.Error(assist.Cause(err))
			} else {
				a.Say(answer)
				if changed == nil {
					a.Note(lang.T("Nothing is left to apply."))
					return "", nil, nil
				}
				if changed.Drv != c.Drv {
					j.end()
					// The button of a notification must not approve this change
					failed()
					offers.Wait()
					return a.review(ctx, changed, nil, nil)
				}
				c, a.asked, a.agreed = changed, false, false
			}
			board.Do(func() { board.Most = 2 }) // the answer should stay in view
			a.Show(board)
		case key == 'y':
			answered = true
		}
	}

	failed() // takes the notification away
	answeredAt := time.Now()
	board.Do(func() { board.Question = "" })
	if p == nil {
		a.Keep()
		p = &plan{Board: &ui.Board{}, build: &ui.Stage{Name: lang.T("Download and build")}, save: &ui.Stage{Name: lang.T("Save")}, activate: &ui.Stage{Name: lang.T("Switch")}}
		p.Stages = []*ui.Stage{p.build, p.save, p.activate}
	}
	p.Do(func() { p.activate.Text = lang.T("starts when the build is done") })
	if !early {
		p.Do(func() { p.build.Start("") })
		downloads := j
		j = start(ctx, func(ctx context.Context, t *nix.Tracker) (string, error) {
			select {
			case <-downloads.done:
			case <-ctx.Done():
			}
			return a.session.Build(ctx, c, t)
		}, func(j *job) { a.built(p, c, j) })
		p.Do(func() {
			p.Refresh = func() { progress(p.build, c, downloads.tracker.Snapshot(), j.tracker.Snapshot()) }
		})
		a.Raw("")
	}
	a.Show(p.Board)
	<-j.done
	if ctx.Err() != nil {
		return "", nil, ctx.Err()
	}
	if j.err != nil {
		r.end()
		return "", a.failure(p, c, j), nil
	}
	err = a.apply(ctx, c, p, r, j.system)
	if time.Since(answeredAt) > away {
		title, text := lang.F("%s: done", a.host), lang.F("What changed: %s", brief(slices.Clone(c.Updates)))
		if err != nil {
			title, text = lang.F("%s: it did not work", a.host), lang.T("The previous system is still running. The terminal shows why.")
		}
		desktop.Tell(title, text)
	}
	return "", nil, err
}

// built records the end of a build.
func (a *app) built(p *plan, c *assist.Checked, j *job) {
	p.Do(func() {
		p.Refresh = nil
		if j.err == nil {
			text := lang.F("%d of %d done", items(c), items(c))
			if items(c) == 0 {
				text = lang.T("nothing left to do")
			}
			p.build.End(ui.Done, text)
			return
		}
		text := lang.T("did not work")
		if f := j.tracker.Failures; len(f) > 0 {
			text = lang.F("%s could not be built", nix.Name(f[0].Drv))
		}
		p.build.End(ui.Failed, assist.Printable(text))
		p.activate.End(ui.Waiting, lang.T("waits for a fix"))
	})
	if n := items(c); j.err == nil && n > 0 {
		a.times.learn(&a.times.Item, p.build.Took()/time.Duration(n))
	}
}

// failure leaves the failed build on the screen. Its log comes later, with
// the answer of the AI, which knows the line that matters.
func (a *app) failure(p *plan, c *assist.Checked, j *job) error {
	a.failed, a.log = c.Drv, nil
	if f := j.tracker.Failures; len(f) > 0 {
		a.failed, a.log = f[0].Drv, f[0].Log
	}
	p.Do(func() { p.Question, p.Note = "", "" })
	a.Keep()
	a.Raw("")
	go desktop.Tell(lang.F("%s: something could not be built", a.host), lang.T("noa is looking for a fix."))
	return j.err
}

// repairs tells if a change can repair the failed build: a build that
// failed fails again, so it must not be in the plan any more.
func (a *app) repairs(c *assist.Checked) error {
	if c.Drv == a.failed || slices.Contains(c.Plan.Build, a.failed) {
		return errors.New(lang.F("it still builds %s, which failed", assist.Printable(nix.Name(a.failed))))
	}
	return nil
}

// quote shows the lines of a log.
func (a *app) quote(log []string) {
	if len(log) == 0 {
		return
	}
	a.Raw("")
	a.Raw(lang.T("From the log"))
	for _, l := range log {
		a.Error("   " + l)
	}
}

// explained splits the answer of the AI about a failed build into the text
// for the user and what shows the reason in the log.
func (a *app) explained(answer string) (string, []string) {
	text, line := cited(answer)
	return text, reason(a.log, line)
}

// cited takes the line of the log that the AI quotes off its answer.
func cited(answer string) (text, line string) {
	lines := strings.Split(answer, "\n")
	for i, l := range slices.Backward(lines) {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(l), "Log:"); ok {
			text = strings.TrimSpace(strings.Join(slices.Delete(lines, i, i+1), "\n"))
			return text, strings.Trim(strings.TrimSpace(rest), "`")
		}
	}
	return answer, ""
}

// shortestQuote keeps a word such as "error" from matching any line.
const shortestQuote = 12

// reason picks what shows why a build failed: the line of its log that the AI
// quotes, else what excerpt finds. The AI sees the log as Nix quotes it.
func reason(log []string, quote string) []string {
	if quote = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(quote), ">")); len(quote) >= shortestQuote {
		for _, l := range slices.Backward(log) {
			if strings.Contains(l, quote) {
				return []string{assist.Printable(strings.TrimSpace(l))}
			}
		}
	}
	out := excerpt(log)
	for i := range out {
		out[i] = assist.Printable(out[i])
	}
	return out
}

// errorLine is how compilers and interpreters start the line with the reason.
var errorLine = regexp.MustCompile(`^\s*(\w+(Error|Exception)|error|fatal error|Error|ERROR)\b|: (fatal )?error\b`)

// marks is an empty line, or one that marks a part of the code above it.
var marks = regexp.MustCompile(`^[\s~^]*$`)

// excerpt picks the lines of a build log that show why it failed: those up to
// the last error line, because tools add advice after it, else the last ones.
func excerpt(log []string) []string {
	end := len(log)
	for end > 0 && strings.TrimSpace(log[end-1]) == "" {
		end--
	}
	for i := end - 1; i >= 0; i-- {
		if errorLine.MatchString(log[i]) {
			end = i + 1
			break
		}
	}
	var out []string
	for i := end - 1; i >= 0 && len(out) < 3; i-- {
		if !marks.MatchString(log[i]) {
			out = append(out, log[i])
		}
	}
	slices.Reverse(out)
	return out
}

// saving explains why a change cannot be saved.
func saving(err error) error { return fmt.Errorf(lang.T("\nNothing was changed.\n\n%w"), err) }

func (a *app) apply(ctx context.Context, c *assist.Checked, p *plan, r *remark, system string) error {
	p.Do(func() { p.save.Start("") })
	title := []rune(strings.ReplaceAll(a.title, "\n", " "))
	title = title[:min(len(title), 60)]
	var commit *repo.Commit
	var err error
	if len(c.Files) > 0 {
		commit, err = a.session.Copy.Commit(a.writer(ctx), c.Files, "noa: "+string(title)+"\n")
	}
	if err != nil {
		p.Do(func() {
			p.save.End(ui.Failed, lang.T("did not work"))
			p.activate.End(ui.Waiting, lang.T("not started, your system stays as it is"))
		})
		a.Keep()
		return saving(err)
	}
	push := &ui.Stage{Name: lang.T("Push"), Text: lang.T("when the new system is active")}
	p.Do(func() {
		if commit != nil {
			text := lang.F("%s, not pushed", commit.ID)
			if a.push {
				text = commit.ID
				p.Stages = append(p.Stages, push)
			}
			p.save.End(ui.Done, text)
		} else {
			p.save.End(ui.Done, lang.T("your configuration stays as it is"))
		}
		p.activate.Start(lang.T("activating"))
	})
	var out bytes.Buffer
	// Stopping halfway would leave the system in between
	active, err := assist.Activate(context.WithoutCancel(ctx), func(ctx context.Context, name string, args ...string) error {
		return a.sudo(ctx, &out, name, args...)
	}, system)
	r.end()
	p.Do(func() {
		switch {
		case err == nil:
			p.activate.End(ui.Done, lang.T("running, no failed services"))
			if p.Title != "" {
				p.Title = lang.F("%s is up to date", a.host)
			}
		case active:
			p.activate.End(ui.Done, lang.T("running, but with a problem"))
		default:
			p.activate.End(ui.Failed, lang.T("did not work"))
			push.End(ui.Waiting, lang.T("nothing to push"))
		}
	})
	var unpushed error
	if active && commit != nil && a.push {
		unpushed = a.pushTo(ctx, p, push)
	}
	a.Keep()
	a.Raw("")
	if active {
		a.applied = true
		remember(system, string(title), commit)
	}
	switch {
	case err == nil:
		a.times.learn(&a.times.Switch, p.activate.Took())
		a.Success(lang.T("Done. It is active."))
	case active:
		a.Error(lang.F("It is active, but something did not start properly:\n%s", assist.Printable(tail(out.String(), 12))))
		a.Note(lang.T("Ask noa to look into it: noa fix \"...\""))
	default:
		if commit == nil {
			a.Error(assist.Printable(tail(out.String(), 12)))
			return errors.New(lang.T("activating failed, the system stays as it was"))
		}
		if undo := commit.Undo(); undo != nil {
			return fmt.Errorf(lang.T("activating failed, and commit %s could not be taken back: %w"), commit.ID, undo)
		}
		a.Error(assist.Printable(tail(out.String(), 12)))
		return errors.New(lang.T("activating failed, the change was taken back"))
	}
	if unpushed != nil {
		a.Warn(lang.F("Your change is saved, but only on this computer, because pushing it did not work:\n%s\nTo push it yourself: git %s",
			assist.Printable(tail(unpushed.Error(), 6)), strings.Join(pushArgs(a.session.Repo.Root), " ")))
	}
	a.restart()
	a.Note(lang.T("To go back to the previous system: noa rollback"))
	return nil
}

// pushArgs are for git, which otherwise refuses a repository of another user.
func pushArgs(root string) []string {
	args := []string{"-C", root, "push"}
	if theirs, err := repo.NeedsRoot(root); err == nil && theirs {
		args = append([]string{"-c", "safe.directory=" + root}, args...)
	}
	return args
}

// pushTo runs git push, which knows the keys and the settings of the user.
func (a *app) pushTo(ctx context.Context, p *plan, s *ui.Stage) error {
	p.Do(func() { s.Start("") })
	// Long enough to approve the use of a key
	ctx, stop := context.WithTimeout(ctx, 2*time.Minute)
	defer stop()
	_, err := nix.Exec{}.Run(ctx, nil, "git", pushArgs(a.session.Repo.Root)...)
	var said *nix.Error
	switch {
	case err == nil:
		// Only the start screen needs this, so it is no reason to complain
		_ = a.writer(ctx).Pushed(a.session.Repo)
	case errors.As(err, &said) && strings.TrimSpace(said.Stderr) != "":
		err = errors.New(strings.TrimSpace(said.Stderr))
	case errors.Is(err, context.DeadlineExceeded):
		err = errors.New(lang.T("there was no answer for two minutes"))
	case errors.Is(err, context.Canceled):
		err = errors.New(lang.T("you stopped it"))
	}
	p.Do(func() {
		if err != nil {
			s.End(ui.Failed, lang.T("did not work"))
			return
		}
		s.End(ui.Done, lang.T("done"))
	})
	return err
}

// restart tells if the active system is not completely running yet.
func (a *app) restart() {
	if len(assist.RestartFor()) > 0 {
		a.Warn(lang.T("Restart when it suits you: a new kernel or firmware only loads then."))
	}
}

// sudo runs a command as root and collects what it says.
func (a *app) sudo(ctx context.Context, out *bytes.Buffer, name string, args ...string) error {
	return asRoot(ctx, a.UI, nil, out, out, name, args...)
}

// asRoot runs a command with sudo. The screen stays unless a password is needed.
func asRoot(ctx context.Context, u *ui.UI, in []byte, stdout, stderr *bytes.Buffer, sudo string, args ...string) error {
	run := func(args ...string) (string, error) {
		var o, e bytes.Buffer
		cmd := exec.CommandContext(ctx, sudo, args...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(in), &o, &e
		if stdout == stderr {
			cmd.Stderr = &o // in the order in which it was said
		}
		cmd.Env = append(cmd.Environ(), "LC_ALL=C")
		err := cmd.Run()
		text := o.String() + e.String()
		if err == nil || !refused(text) {
			stdout.Write(o.Bytes())
			stderr.Write(e.Bytes())
		}
		return text, err
	}
	text, err := run(append([]string{"-n"}, args...)...)
	if err != nil && refused(text) {
		resume := u.Pause()
		_, err = run(args...) // asks on the terminal
		resume()
		if err != nil && stderr.Len()+stdout.Len() == 0 {
			err = errors.New(lang.T("sudo did not accept the password"))
		}
	}
	return err
}

func refused(text string) bool {
	return strings.HasPrefix(text, "sudo: ") && strings.Contains(text, "required")
}

// writer saves in the configuration, as root if it belongs to root.
func (a *app) writer(ctx context.Context) repo.Writer { return writer(ctx, a.UI) }

func writer(ctx context.Context, u *ui.UI) repo.Writer {
	return repo.Writer{AsRoot: func(order []byte) ([]byte, error) {
		self, err := os.Executable()
		if err != nil {
			return nil, err
		}
		var out, problem bytes.Buffer
		// Stopping halfway would leave it half saved
		if err := asRoot(context.WithoutCancel(ctx), u, order, &out, &problem, "sudo", self, carryOut); err != nil {
			return nil, errors.New(cmp.Or(strings.TrimSpace(problem.String()), err.Error()))
		}
		return out.Bytes(), nil
	}}
}

// carryOut is the hidden command with which noa saves as root.
const carryOut = "carry-out-as-root"

func items(c *assist.Checked) int { return len(c.Plan.Fetch) + len(c.Plan.Build) }

func size(c *assist.Checked) string {
	if items(c) == 0 {
		return lang.T("everything is already on this computer")
	}
	build := lang.F("%d to build", len(c.Plan.Build))
	if len(c.Plan.Fetch) == 0 {
		return build
	}
	return lang.F("%d to download (%.0f MB), %s", len(c.Plan.Fetch), float64(c.Plan.Download)/1e6, build)
}

func progress(s *ui.Stage, c *assist.Checked, all ...nix.Progress) {
	if s.State != ui.Running {
		return
	}
	done, bytes := 0, int64(0)
	s.Subs = nil
	for _, p := range all {
		done, bytes = done+p.Built+p.Fetched, bytes+p.Bytes
		for _, x := range p.Active[:min(3, len(p.Active))] {
			s.Subs = append(s.Subs, [2]string{x.Name, x.Verb + " " + ui.Clock(time.Since(x.Start))})
		}
	}
	total := max(items(c), 1)
	done = min(done, total)
	s.Text = lang.F("%d of %d done", done, total)
	if c.Plan.Download > 0 {
		s.Text += lang.F(", %.0f of %.0f MB", float64(min(bytes, c.Plan.Download))/1e6, float64(c.Plan.Download)/1e6)
	}
	s.Fill = float64(done) / float64(total)
}

const mostRows = 10 // the details show all

// rows lists the changed files and versions, the ones worth noticing first.
func rows(c *assist.Checked) []ui.Row {
	var out, later []ui.Row
	for _, f := range c.Files {
		what := lang.T("Changed file")
		switch {
		case filepath.Base(f.Path) == "flake.lock" || c.ByNOA && f.Before != nil:
			continue
		case f.Before == nil:
			what = lang.T("New file")
		case f.After == nil:
			what = lang.T("Removed file")
		}
		out = append(out, ui.Row{Name: what, Text: assist.Printable(f.Path)})
	}
	for _, u := range c.Updates {
		row := ui.Row{Name: u.Name, From: u.From, To: u.To}
		if restarts(u.Name) {
			row.Text = lang.T("loads at the next restart")
			out = append(out, row)
			continue
		}
		later = append(later, row)
	}
	return append(out, later...)
}

func restarts(name string) bool {
	return slices.Contains([]string{"linux", "linux-firmware", "microcode-intel", "microcode-amd", "nvidia-x11"}, name)
}

func tail(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.Join(lines[max(0, len(lines)-n):], "\n")
}

// detailed lists everything that is known about a change.
func detailed(c *assist.Checked) []ui.Line {
	var out []ui.Line
	part := func(title string, lines ...ui.Line) {
		if len(lines) == 0 {
			return
		}
		if len(out) > 0 {
			out = append(out, ui.Line{})
		}
		out = append(append(out, ui.Line{Kind: ui.Head, Text: title}), lines...)
	}
	names := func(paths []string) []ui.Line {
		var all []string
		for _, p := range paths {
			all = append(all, strings.TrimSuffix(nix.Name(p), ".drv"))
		}
		slices.Sort(all)
		var lines []ui.Line
		for _, n := range slices.Compact(all) {
			lines = append(lines, ui.Line{Text: "    " + assist.Printable(n)})
		}
		return lines
	}

	var sources []ui.Line
	out = versionLines(c.Updates)
	if c.ByNOA && len(c.Updates) == 0 {
		text := lang.T("    none")
		if !c.Exact {
			text = lang.T("    none so far, noa knows for sure when the build is done")
		}
		part(lang.T("Programs that get a new version"), ui.Line{Text: text})
	}
	var read []ui.Line
	for _, n := range c.Notes {
		read = append(read, ui.Line{Text: "    " + n.Title()}, ui.Line{Kind: ui.Minor, Text: "      " + assist.Printable(n.Page)})
	}
	part(lang.T("Release notes"), read...)
	for _, f := range c.Files {
		if filepath.Base(f.Path) == "flake.lock" {
			moved, _, _ := nix.CompareLocks(f.Before, f.After) // the diff would be unreadable
			for _, m := range moved {
				sources = append(sources, ui.Line{Text: "    " + assist.Printable(m.String())})
			}
			continue
		}
		text, err := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{
			A: difflib.SplitLines(string(f.Before)), B: difflib.SplitLines(string(f.After)), Context: 3,
		})
		if err != nil {
			text = err.Error()
		}
		var lines []ui.Line
		for l := range strings.SplitSeq(strings.TrimRight(assist.Printable(text), "\n"), "\n") {
			kind := ui.Plain
			switch {
			case strings.HasPrefix(l, "+++") || strings.HasPrefix(l, "---"):
				continue // the title names the file
			case strings.HasPrefix(l, "+"):
				kind = ui.Added
			case strings.HasPrefix(l, "-"):
				kind = ui.Removed
			case strings.HasPrefix(l, "@@"):
				kind = ui.Minor
			}
			lines = append(lines, ui.Line{Kind: kind, Text: "    " + l})
		}
		part(assist.Printable(f.Path), lines...)
	}
	part(lang.T("Newer sources"), sources...)
	var again []ui.Line
	for _, n := range c.Again {
		again = append(again, ui.Line{Text: "    " + assist.Printable(n)})
	}
	part(lang.F("Made anew in the same version (%d)", len(again)), again...)
	part(lang.F("Downloads (%d, %.0f MB)", len(c.Plan.Fetch), float64(c.Plan.Download)/1e6), names(c.Plan.Fetch)...)
	part(lang.F("Built on this computer (%d)", len(c.Plan.Build)), names(c.Plan.Build)...)
	return out
}

// versionLines lists new versions in groups, each in the order of the alphabet.
func versionLines(changes []nix.Change) []ui.Line {
	var groups [3][]ui.Line
	for _, u := range changes {
		i := 2
		switch {
		case u.Chosen:
			i = 0
		case u.Direct:
			i = 1
		}
		groups[i] = append(groups[i], ui.Line{Text: assist.Printable(fmt.Sprintf("    %-32s %s → %s", u.Name, u.From, u.To))})
	}
	var out []ui.Line
	for i, title := range []string{
		lang.N("Programs named in your configuration, in a new version (%d)"),
		lang.N("Other programs of your system, in a new version (%d)"),
		lang.N("Parts that these programs use, in a new version (%d)"),
	} {
		if len(groups[i]) == 0 {
			continue
		}
		slices.SortFunc(groups[i], func(a, b ui.Line) int { return strings.Compare(strings.ToLower(a.Text), strings.ToLower(b.Text)) })
		if len(out) > 0 {
			out = append(out, ui.Line{})
		}
		out = append(append(out, ui.Line{Kind: ui.Head, Text: fmt.Sprintf(lang.T(title), len(groups[i]))}), groups[i]...)
	}
	return out
}
