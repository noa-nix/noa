package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/noa-nix/noa/internal/assist"
	"github.com/noa-nix/noa/internal/desktop"
	"github.com/noa-nix/noa/internal/lang"
	"github.com/noa-nix/noa/internal/ui"
)

const (
	// fromTray is the hidden command that the icon opens in a terminal.
	fromTray = "opened-from-tray"
	// atOnce is a variable for noa prepare if somebody waits for the result.
	atOnce = "NOA_PREPARE_AT_ONCE"
)

// seen is what the user knows already, also after the next login.
type seen struct {
	Told   string // the news with a notification
	Hidden string // the news that the user does not want to see again
}

func seenFile() string { return filepath.Join(stateDir(), "tray.json") }

// tray shows an icon as long as there are news from noa prepare. It never
// changes anything itself.
func tray(ctx context.Context, u *ui.UI) error {
	alone, err := desktop.Alone(ctx, "io.github.noa_nix.Tray")
	if err != nil {
		return errors.New(lang.F("noa tray needs a desktop: %s", err.Error()))
	}
	if !alone {
		u.Note(lang.T("noa tray is running already."))
		return nil
	}
	if err := os.MkdirAll(stateDir(), 0o700); err != nil {
		return err
	}
	changed, err := changes(ctx, stateDir(), filepath.Dir(running))
	if err != nil {
		return err
	}
	t := &trayIcon{ctx: ctx, u: u, do: make(chan func())}
	if data, err := os.ReadFile(seenFile()); err == nil {
		_ = json.Unmarshal(data, &t.seen)
	}
	defer t.hide()
	for {
		t.refresh()
		select {
		case <-ctx.Done():
			return nil // the end of the session is no failure
		case <-changed:
		case f := <-t.do:
			f()
		}
	}
}

type trayIcon struct {
	ctx      context.Context
	u        *ui.UI
	do       chan func() // what the user chose, for the loop above
	seen     seen
	checking bool // the user asked for it

	icon   *desktop.Icon
	shown  news
	forget context.CancelFunc // takes the notification away
}

// later has the loop call a function.
func (t *trayIcon) later(f func()) func() {
	return func() {
		select {
		case t.do <- f:
		case <-t.ctx.Done():
		}
	}
}

func (t *trayIcon) hide() {
	if t.icon != nil {
		t.forget()
		t.icon.Close()
		t.icon, t.shown = nil, news{}
	}
}

// refresh makes the icon show the current news, if there are any.
func (t *trayIcon) refresh() {
	n := readNews()
	if n == nil || n.ID == t.seen.Hidden {
		t.hide()
		return
	}
	if t.icon != nil && t.shown.ID == n.ID {
		t.icon.Set(t.look(*n))
		return
	}
	t.hide()
	icon, err := desktop.Show(t.look(*n))
	if err != nil {
		t.u.Error(lang.F("The icon cannot be shown: %s", err.Error()))
		return
	}
	ctx, stop := context.WithCancel(t.ctx)
	t.icon, t.shown, t.forget = icon, *n, stop
	if t.seen.Told != n.ID {
		t.seen.Told = n.ID
		t.remember()
		go desktop.Offer(ctx, n.Title, n.Text, button(*n), t.later(t.open))
	}
}

func (t *trayIcon) remember() {
	if err := writeFile(seenFile(), t.seen); err != nil {
		t.u.Error(err.Error())
	}
}

func button(n news) string {
	if n.Problem != "" {
		return lang.T("Show the problem")
	}
	return lang.T("Update now")
}

func (t *trayIcon) look(n news) desktop.Look {
	l := desktop.Look{Icon: "ready", Title: n.Title, Text: n.Text, Click: t.later(t.open)}
	if n.Problem != "" {
		l.Icon = "problem"
	}
	check := desktop.Entry{Label: lang.T("Check again"), Do: t.later(t.check)}
	if t.checking {
		l.Text = lang.T("Checking for newer versions ...")
		check = desktop.Entry{Label: lang.T("Checking ...")}
	}
	l.Menu = []desktop.Entry{
		{Label: button(n), Do: t.later(t.open)},
		check,
		{Label: lang.T("Hide until the next update"), Do: t.later(func() {
			t.seen.Hidden = n.ID
			t.remember()
		})},
	}
	return l
}

// itself is the noa of the current system, because an update may have replaced
// the one that is running.
func itself() (string, error) {
	if path, err := exec.LookPath("noa"); err == nil {
		return path, nil
	}
	return os.Executable()
}

// open starts noa in a terminal, where the user decides.
func (t *trayIcon) open() {
	noa, err := itself()
	if err == nil {
		token := ""
		if t.icon != nil {
			token = t.icon.Token()
		}
		err = desktop.OpenTerminal(t.ctx, token, noa, fromTray)
	}
	if err != nil {
		t.u.Error(err.Error())
		desktop.Tell(lang.T("noa could not open a terminal"), assist.Printable(err.Error()))
	}
}

// check looks for updates right away, in the background.
func (t *trayIcon) check() {
	if t.checking {
		return
	}
	noa, err := itself()
	if err != nil {
		t.u.Error(err.Error())
		return
	}
	t.checking = true
	before := t.shown.ID
	go func() {
		cmd := exec.CommandContext(t.ctx, noa, "prepare")
		cmd.Env = append(os.Environ(), atOnce+"=1")
		out, err := cmd.CombinedOutput()
		t.later(func() {
			t.checking = false
			text := strings.TrimSpace(string(out))
			t.u.Note(text)
			// Other news come with their own notification
			if n := readNews(); err != nil || n == nil || n.ID == before {
				first, _, _ := strings.Cut(text, "\n")
				go desktop.Tell(lang.T("noa has looked for updates"), cmp.Or(first, lang.T("That did not work.")))
			}
		})()
	}()
}

// changes reports when the news or the running system become others.
func changes(ctx context.Context, state, system string) (<-chan struct{}, error) {
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), "inotify")
	for _, dir := range []string{state, system} {
		if _, err := unix.InotifyAddWatch(fd, dir, unix.IN_CREATE|unix.IN_MOVED_TO|unix.IN_DELETE); err != nil {
			f.Close()
			return nil, err
		}
	}
	context.AfterFunc(ctx, func() { f.Close() })
	out := make(chan struct{}, 1)
	go func() {
		buf := make([]byte, 64<<10)
		for {
			n, err := f.Read(buf)
			if err != nil {
				return
			}
			for _, name := range []string{filepath.Base(newsFile()), filepath.Base(running)} {
				if bytes.Contains(buf[:n], append([]byte(name), 0)) {
					select {
					case out <- struct{}{}:
					default: // one is waiting already
					}
				}
			}
		}
	}()
	return out, nil
}

// openedFromTray is what the terminal shows after a click on the icon. It stays
// open until the user has read the result.
func openedFromTray(ctx context.Context, u *ui.UI) error {
	if n := readNews(); n != nil && n.Problem != "" {
		u.Raw(n.Title + "\n")
		u.Error(n.Problem)
		u.Raw("\n" + n.Text)
		line, ok := u.Ask(ctx, lang.T("Look for a solution now? [y/N]"))
		if !ok || !yes(line) {
			return ctx.Err()
		}
	}
	noa, err := itself()
	if err != nil {
		return err
	}
	cmd := exec.Command(noa, "update")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	var failed *exec.ExitError
	if err := cmd.Run(); err != nil && !errors.As(err, &failed) {
		return err
	}
	u.Ask(ctx, lang.T("\nPress Enter to close this window."))
	return nil
}
