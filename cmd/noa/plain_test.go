package main

import (
	"testing"

	"github.com/noa-nix/noa/internal/command"
)

func TestMeant(t *testing.T) {
	all, err := command.Load()
	if err != nil {
		t.Fatal(err)
	}
	for typed, want := range map[string]string{
		"updaet": "update", "instal": "install", "isntall": "install", "remvoe": "remove", "serach": "search", "historyy": "", "rolback": "rollback",
		"update": "", "updates": "", "removed": "", "find": "", "fox": "", "hello": "", "please": "", "upgrade": "",
	} {
		if got := meant(typed, all); got != want {
			t.Errorf("%s: got %q, want %q", typed, got, want)
		}
	}
}
