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
// changes the configuration nor the running system, and never asks anything.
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
	own, err := s.FindPackages(ctx)
	if err != nil {
		return err
	}
	moved, stale, err := s.UpdateInputs(ctx, inputs)
	if err != nil {
		return err
	}
	missed := slices.Concat(stale.Silent, stale.Limited)
	for _, o := range own {
		if o.Unanswered {
			missed = append(missed, o.Name)
		}
	}
	p := &plan{Board: &ui.Board{}, own: &ui.Stage{}}
	_, updated, err := a.packages(ctx, p, own, false)
	if err != nil {
		return err
	}
	if moved == "" && updated == "" {
		if len(missed) > 0 {
			return errors.New("Not checked, because there was no answer: " + assist.Printable(strings.Join(missed, ", ")))
		}
		a.Note("There is nothing new.")
		return forgetPrepared()
	}
	c, err := s.Check(ctx)
	if err != nil {
		if ctx.Err() == nil {
			a.Note("The update needs a repair, which noa update can do with you.")
		}
		return err
	}
	if err := os.MkdirAll(stateDir(), 0o700); err != nil {
		return err
	}
	if _, err := s.BuildAndKeep(ctx, c, preparedLink()); err != nil {
		return err
	}
	out := prepared{State: state, At: time.Now(), Moved: moved, Updated: updated, Missed: missed, Files: map[string][]byte{}, Drv: c.Drv}
	for _, f := range c.Files {
		out.Files[f.Path] = f.After
	}
	data, err := json.Marshal(out)
	if err != nil {
		return err
	}
	if err := os.WriteFile(preparedFile(), data, 0o600); err != nil {
		return err
	}
	a.Note("The update is ready: noa update")
	return nil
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
