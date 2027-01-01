package main

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/noa-nix/noa/internal/lang"
)

// The computer counts as idle if programs used less than this part of the
// processor in each of the last few windows.
const (
	calm      = 0.2
	window    = 5 * time.Second
	windows   = 3
	givingUp  = 4 * time.Hour
	statsFile = "/proc/stat"
)

var errBusy = errors.New(lang.N("The computer was busy all the time, so nothing was prepared."))

// load reads how long all processors worked, and how much time passed on them.
// Work that is marked as unimportant (nice) does not count.
func load(stat string) (busy, total uint64) {
	line, _, _ := strings.Cut(stat, "\n")
	for i, f := range strings.Fields(line) {
		n, err := strconv.ParseUint(f, 10, 64)
		if err != nil || i > 8 { // the name; guests are part of user already
			continue
		}
		total += n
		switch i {
		case 1, 3, 6, 7, 8: // user, system, interrupts, stolen by another system
			busy += n
		}
	}
	return busy, total
}

// untilIdle waits until the computer has little to do.
func untilIdle(ctx context.Context) error {
	read := func() (uint64, uint64) {
		data, _ := os.ReadFile(statsFile)
		return load(string(data))
	}
	busy, total := read()
	for end, quiet := time.Now().Add(givingUp), 0; quiet < windows; {
		if time.Now().After(end) {
			return errBusy
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(window):
		}
		b, t := read()
		if t > total && float64(b-busy) < calm*float64(t-total) {
			quiet++
		} else {
			quiet = 0
		}
		busy, total = b, t
	}
	return nil
}
