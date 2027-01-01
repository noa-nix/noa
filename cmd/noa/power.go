package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/noa-nix/noa/internal/lang"
	"github.com/noa-nix/noa/internal/ui"
)

const (
	// needsPower is a variable for noa prepare that makes it wait on battery.
	needsPower = "NOA_PREPARE_NEEDS_POWER"
	powerDir   = "/sys/class/power_supply"
	powerCheck = 30 * time.Second
)

// owedFile exists while noa prepare waits for power. If the user logs out
// meanwhile, systemd starts it again after the next login because of this file.
func owedFile() string { return filepath.Join(stateDir(), "owed") }

// onBattery reports whether the computer runs on its battery.
func onBattery(dir string) bool {
	supplies, _ := os.ReadDir(dir)
	battery, unplugged := false, false
	for _, s := range supplies {
		read := func(name string) string {
			data, _ := os.ReadFile(filepath.Join(dir, s.Name(), name))
			return strings.TrimSpace(string(data))
		}
		switch {
		case read("scope") == "Device": // such as a wireless mouse
		case read("type") == "Battery":
			battery = true
			unplugged = unplugged || read("status") == "Discharging"
		case read("online") == "0":
			unplugged = true
		case read("online") != "":
			return false
		}
	}
	return battery && unplugged
}

// untilPowered waits until the computer is plugged in.
func untilPowered(ctx context.Context, u *ui.UI, dir string) error {
	if onBattery(dir) {
		if err := errors.Join(os.MkdirAll(stateDir(), 0o700), os.WriteFile(owedFile(), nil, 0o600)); err != nil {
			return err
		}
		u.Note(lang.T("The computer runs on battery, so this waits until it is plugged in."))
	}
	for onBattery(dir) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(powerCheck):
		}
	}
	if err := os.Remove(owedFile()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
