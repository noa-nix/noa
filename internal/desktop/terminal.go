package desktop

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/noa-nix/noa/internal/lang"
)

// terminals lists programs and what they need before the command.
var terminals = [][]string{
	{"xdg-terminal-exec"},
	{"konsole", "-e"},
	{"ptyxis", "--"},
	{"kgx", "--"},
	{"gnome-terminal", "--"},
	{"cosmic-term", "--"},
	{"xfce4-terminal", "-x"},
	{"ghostty", "-e"},
	{"kitty"},
	{"alacritty", "-e"},
	{"foot"},
	{"wezterm", "start", "--"},
	{"xterm", "-e"},
}

// terminal puts the command into a terminal, first of all into $TERMINAL.
func terminal(command []string) ([]string, error) {
	choices := terminals
	if name := os.Getenv("TERMINAL"); name != "" {
		own := []string{name, "-e"}
		for _, t := range terminals {
			if t[0] == filepath.Base(name) {
				own = append([]string{name}, t[1:]...)
			}
		}
		choices = append([][]string{own}, terminals...)
	}
	for _, t := range choices {
		if path, err := exec.LookPath(t[0]); err == nil {
			return append(append([]string{path}, t[1:]...), command...), nil
		}
	}
	return nil, errors.New(lang.T("no terminal was found. Set the variable TERMINAL to the one you use"))
}

// OpenTerminal runs a command in a new terminal. systemd starts it, so that it
// stays open whatever happens to this program.
func OpenTerminal(ctx context.Context, token string, command ...string) error {
	args, err := terminal(command)
	if err != nil {
		return err
	}
	ctx, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	conn, err := dbus.ConnectSessionBus(dbus.WithContext(ctx))
	if err != nil {
		return err
	}
	defer conn.Close()
	type property struct {
		Name  string
		Value dbus.Variant
	}
	type run struct {
		Path          string
		Args          []string
		IgnoreFailure bool
	}
	type auxiliary struct {
		Name       string
		Properties []property
	}
	unit := []property{
		{"Description", dbus.MakeVariant("noa in a terminal")},
		{"CollectMode", dbus.MakeVariant("inactive-or-failed")},
		{"Slice", dbus.MakeVariant("app.slice")},
		{"ExecStart", dbus.MakeVariant([]run{{args[0], args, false}})},
	}
	if token != "" {
		unit = append(unit, property{"Environment", dbus.MakeVariant([]string{"XDG_ACTIVATION_TOKEN=" + token})})
	}
	return conn.Object("org.freedesktop.systemd1", "/org/freedesktop/systemd1").CallWithContext(ctx, "org.freedesktop.systemd1.Manager.StartTransientUnit", 0,
		fmt.Sprintf("app-noa-%d.service", time.Now().UnixNano()), "fail", unit, []auxiliary{}).Err
}
