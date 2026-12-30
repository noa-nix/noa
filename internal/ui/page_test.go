package ui

import (
	"fmt"
	"strings"
	"testing"
)

func TestPage(t *testing.T) {
	all := []Line{{Head, "Versions"}, {Plain, strings.Repeat("x", 25)}, {Plain, ""}, {Added, "+ new"}}
	for i := range 20 {
		all = append(all, Line{Plain, fmt.Sprint("line ", i)})
	}
	lines := folded(all, 10)
	if len(lines) != 26 || lines[3] != "xxxxx" || lines[5] != green+"+ new"+reset {
		t.Fatalf("%d %q", len(lines), lines)
	}
	top := 0
	for _, c := range []struct {
		key  string
		want int
	}{{"\x1b[A", 0}, {"\x1b[B", 1}, {" ", 10}, {"\x1b[6~", 16}, {"j", 16}, {"k", 15}, {"b", 6}, {"G", 16}, {"g", 0}, {"x", 0}} {
		var open bool
		if top, open = turn(c.key, top, 10, len(lines)); top != c.want || !open {
			t.Errorf("%q: %d %v, want %d", c.key, top, open, c.want)
		}
	}
	if _, open := turn("\x1b", 0, 10, 26); open {
		t.Error("Esc does not close it")
	}
	for _, room := range []int{1, 10, 40} {
		if out := page("Details", lines, 0, room, 60); strings.Count(out, "\r\n") != room+3 || !strings.Contains(out, "close") {
			t.Errorf("room %d: %q", room, out)
		}
	}
}
