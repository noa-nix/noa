package main

import (
	"encoding/json"
	"os"
	"time"
)

// times remembers how long the steps took, to estimate the next run.
type times struct {
	Find, Plan, Item, Switch time.Duration // Item is one download or build
	path                     string
}

func loadTimes(path string) *times {
	t := &times{path: path}
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, t)
	}
	return t
}

// known reports whether there is a past run to judge by.
func (t *times) known() bool { return t.Find > 0 && t.Plan > 0 && t.Item > 0 && t.Switch > 0 }

// learn moves an estimate towards what was just measured.
func (t *times) learn(estimate *time.Duration, measured time.Duration) {
	if *estimate == 0 {
		*estimate = measured
	}
	*estimate = (*estimate + measured) / 2
	if data, err := json.Marshal(t); err == nil {
		_ = os.WriteFile(t.path, data, 0o600) // only an estimate is lost
	}
}

// or returns the estimate, or a guess if there is none yet.
func or(estimate, guess time.Duration) time.Duration {
	if estimate > 0 {
		return estimate
	}
	return guess
}
