package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/noa-nix/noa/internal/assist"
	"github.com/noa-nix/noa/internal/lang"
	"github.com/noa-nix/noa/internal/nix"
	"github.com/noa-nix/noa/internal/ui"
)

// prepared is an update that is built and only waits for an answer.
type prepared struct {
	State   string // the configuration it was made for
	At      time.Time
	Moved   string
	Updated string
	Missed  []string // sources that did not answer
	Files   map[string][]byte
	Drv     string
}

// patience is how long noa waits for a connection, and retry the pause between
// two attempts.
const patience, retry = 5 * time.Minute, 10 * time.Second

// fresh is how long a prepared update is offered.
const fresh = 24 * time.Hour

func preparedFile() string { return filepath.Join(stateDir(), "prepared.json") }
func preparedLink() string { return filepath.Join(stateDir(), "prepared") }

func forgetPrepared() error {
	for _, f := range []string{preparedFile(), preparedLink()} {
		if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// prepareUpdate gets the next update ready, usually from a timer. It neither
// changes the configuration nor the running system, never asks
// anything and uses no AI.
func (a *app) prepareUpdate(ctx context.Context, inputs []string) error {
	for name, value := range map[string]string{"GIT_TERMINAL_PROMPT": "0", "GIT_SSH_COMMAND": "ssh -o BatchMode=yes -o IdentityAgent=none"} {
		if os.Getenv(name) == "" {
			if err := os.Setenv(name, value); err != nil {
				return err
			}
		}
	}
	s := a.session
	if err := s.EnsureLock(ctx); err != nil {
		return err
	}
	state, err := s.State()
	if err != nil {
		return err
	}
	if old, _ := readPrepared(); old != nil && old.State != state {
		if err := forgetPrepared(); err != nil {
			return err
		}
	}
	var own []*assist.Own
	var moved string
	var missed []string
	for end := time.Now().Add(patience); ; {
		if own, err = s.FindPackages(ctx); err != nil {
			return err
		}
		var stale nix.Stale
		if moved, stale, err = s.UpdateInputs(ctx, inputs); err != nil {
			return err
		}
		missed = slices.Concat(stale.Silent, stale.Limited)
		for _, o := range own {
			if o.Unanswered {
				missed = append(missed, o.Name)
			}
		}
		if moved != "" || len(missed) == 0 || !offline(ctx) {
			break
		}
		// After a login or a sleep, the network needs a moment
		if time.Now().After(end) {
			a.Note(lang.T("There is no internet connection, so nothing was prepared."))
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(retry):
		}
	}
	p := &plan{Board: &ui.Board{}, own: &ui.Stage{}}
	_, updated, err := a.packages(ctx, p, own, false)
	if err != nil {
		return err
	}
	if moved == "" && updated == "" {
		if len(missed) > 0 {
			a.Note(lang.F("Nothing new, but there was no answer from: %s", assist.Printable(strings.Join(missed, ", "))))
			return nil
		}
		a.Note(lang.T("There is nothing new."))
		return errors.Join(forgetPrepared(), publish(nil))
	}
	// Only searching is light work. Somebody who types the command wants it now.
	wait := func() error {
		if a.Interactive || os.Getenv(atOnce) != "" {
			return nil
		}
		return untilIdle(ctx)
	}
	if err := wait(); err != nil {
		return a.postponed(err)
	}
	c, err := s.Check(ctx)
	if err != nil {
		return a.unfit(ctx, err)
	}
	if err := os.MkdirAll(stateDir(), 0o700); err != nil {
		return err
	}
	if items(c) > 0 {
		if err := wait(); err != nil {
			return a.postponed(err)
		}
	}
	system, err := s.BuildAndKeep(ctx, c, preparedLink())
	if err != nil {
		return a.unfit(ctx, err)
	}
	out := prepared{State: state, At: time.Now(), Moved: moved, Updated: updated, Missed: missed, Files: map[string][]byte{}, Drv: c.Drv}
	for _, f := range c.Files {
		out.Files[f.Path] = f.After
	}
	if err := writeFile(preparedFile(), out); err != nil {
		return err
	}
	if err := a.announce(ctx, system); err != nil {
		return err
	}
	a.Note(lang.T("The update is ready: noa update"))
	return nil
}

// postponed ends without a failure if the computer never had time.
func (a *app) postponed(err error) error {
	if errors.Is(err, errBusy) {
		a.Note(lang.T(err.Error()))
		return nil
	}
	return err
}

// unfit notes why an update cannot be prepared. That is no failure of the timer,
// which would show up as a broken service.
func (a *app) unfit(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if offline(ctx) { // says nothing about the update
		a.Note(lang.T("The internet connection was lost, so nothing was prepared."))
		return forgetPrepared()
	}
	cause := assist.Cause(err)
	a.Note(lang.F("The update needs a repair, which noa update can do with you:\n%s", cause))
	return errors.Join(forgetPrepared(), publish(broken(a.host, cause)))
}

func readPrepared() (*prepared, error) {
	data, err := os.ReadFile(preparedFile())
	if err != nil {
		return nil, err
	}
	var p prepared
	return &p, json.Unmarshal(data, &p)
}

// ready returns the prepared update and repeats it in the copy, or nil if there
// is none for this configuration.
func (a *app) ready(ctx context.Context) *prepared {
	p, err := readPrepared()
	if err != nil || time.Since(p.At) > fresh || p.At.After(time.Now()) {
		return nil
	}
	if state, err := a.session.State(); err != nil || state != p.State {
		return nil
	}
	if a.session.Restore(ctx, p.Files, p.Drv) != nil {
		return nil
	}
	return p
}
