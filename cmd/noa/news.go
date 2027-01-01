package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/noa-nix/noa/internal/assist"
	"github.com/noa-nix/noa/internal/lang"
	"github.com/noa-nix/noa/internal/nix"
)

// news is what noa prepare found out, for the icon in the system tray.
type news struct {
	ID          string // stays the same as long as there is nothing new to say
	Running     string // the system it was compared with
	Title, Text string
	Problem     string // why the update cannot be built, or empty
}

func newsFile() string { return filepath.Join(stateDir(), "news.json") }

// writeFile replaces a file in the state folder in one step, because the icon
// may read it at any time.
func writeFile(path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-")
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}

// publish replaces the news, or removes them.
func publish(n *news) error {
	if n == nil {
		if err := os.Remove(newsFile()); !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	n.Running, _ = filepath.EvalSymlinks(running)
	return writeFile(newsFile(), n)
}

// readNews returns the news, or nil if there are none for the running system.
func readNews() *news {
	data, err := os.ReadFile(newsFile())
	var n news
	if err != nil || json.Unmarshal(data, &n) != nil || n.ID == "" {
		return nil
	}
	if now, _ := filepath.EvalSymlinks(running); now != n.Running {
		return nil
	}
	return &n
}

// announce publishes the update that was just built. An update that would not
// change this computer is no news.
func (a *app) announce(ctx context.Context, system string) error {
	if now, _ := filepath.EvalSymlinks(running); now == system {
		return publish(nil)
	}
	updates, _, err := a.session.Difference(ctx, system)
	if err != nil {
		return err
	}
	// So that noa update has them at once. Without them, it tries again
	_, _ = a.session.Notes(ctx, updates)
	return publish(&news{ID: system, Title: lang.F("An update for %s is ready", a.host), Text: summary(updates)})
}

func broken(host, cause string) *news {
	return &news{ID: fmt.Sprintf("%x", sha256.Sum256([]byte(cause))), Title: lang.F("The next update for %s needs a repair", host),
		Text: lang.T("Your system stays as it is. noa update can look for a solution with you."), Problem: cause}
}

func summary(updates []nix.Change) string {
	switch len(updates) {
	case 0:
		return lang.T("No new versions, only parts of the system that were made anew")
	case 1:
		return assist.Printable(lang.F("A new version: %s", brief(slices.Clone(updates))))
	}
	return assist.Printable(lang.F("%d new versions: %s", len(updates), brief(slices.Clone(updates))))
}
