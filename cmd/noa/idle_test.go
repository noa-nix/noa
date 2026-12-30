package main

import "testing"

func TestLoad(t *testing.T) {
	busy, total := load("cpu  10 1000 20 300 40 5 6 7 99 99\ncpu0 1 1 1 1\n")
	if busy != 10+20+5+6+7 || total != 10+1000+20+300+40+5+6+7 {
		t.Errorf("got %d of %d", busy, total)
	}
}
