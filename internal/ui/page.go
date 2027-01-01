package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/noa-nix/noa/internal/lang"
)

// Kind says what a line of a page is.
type Kind int

// The kinds of lines.
const (
	Plain Kind = iota
	Head
	Added
	Removed
	Minor
)

var kinds = map[Kind]string{Head: bold, Added: green, Removed: red, Minor: dim}

// Line is a line of a page.
type Line struct {
	Kind Kind
	Text string
}

// Page shows more than fits next to the board, on a screen of its own. Closing
// it brings back what was there before.
func (u *UI) Page(ctx context.Context, title string, all []Line) {
	if !u.Interactive {
		return
	}
	u.mu.Lock()
	b, raw := u.board, u.cooked != nil
	u.board = nil // stays on the other screen as it is
	u.keys(true)
	fmt.Fprint(u.out, "\x1b[?1049h")
	u.mu.Unlock()
	defer func() {
		u.mu.Lock()
		defer u.mu.Unlock()
		fmt.Fprint(u.out, "\x1b[?1049l")
		if !raw {
			u.keys(false)
		}
		u.board = b
		u.draw()
	}()

	top, width, height := 0, 0, 0
	var lines []string
	buf := make([]byte, 64)
	for {
		if w, h := u.size(); w != width || h != height {
			width, height = w, h
			lines = folded(all, width)
		}
		room := max(1, height-4)
		top = max(0, min(top, len(lines)-room))
		fmt.Fprint(u.out, page(title, lines, top, room, width))

		// Look now and then whether the window has another size
		waiting, stop := context.WithTimeout(ctx, 300*time.Millisecond)
		n, err := u.read(waiting, buf)
		over := waiting.Err() != nil
		stop()
		if ctx.Err() != nil || (err != nil && !over) {
			return
		}
		if err != nil {
			continue
		}
		var open bool
		if top, open = turn(string(buf[:n]), top, room, len(lines)); !open {
			return
		}
	}
}

// turn moves the page for a key. It is false if the key closes the page.
func turn(key string, top, room, total int) (int, bool) {
	switch key {
	case "q", "d", "\r", "\n", "\x1b":
		return top, false
	case "\x1b[A", "\x1bOA", "k":
		top--
	case "\x1b[B", "\x1bOB", "j":
		top++
	case "\x1b[5~", "b":
		top -= room - 1
	case "\x1b[6~", " ":
		top += room - 1
	case "\x1b[H", "\x1b[1~", "g":
		top = 0
	case "\x1b[F", "\x1b[4~", "G":
		top = total
	}
	return max(0, min(top, total-room)), true
}

func page(title string, lines []string, top, room, width int) string {
	end := min(len(lines), top+room)
	where := lang.T("all of it")
	if len(lines) > room {
		where = lang.F("lines %d to %d of %d", top+1, end, len(lines))
	}
	out := []string{join(width, cell{bold + blue, title, max(0, width-length(where))}, cell{dim, where, 0}), ""}
	out = append(out, lines[top:end]...)
	for range room - (end - top) {
		out = append(out, "")
	}
	keys := []Option{{'q', lang.T("close")}}
	if len(lines) > room {
		keys = append(keys, Option{'↓', lang.T("down")}, Option{'↑', lang.T("up")}, Option{'␣', lang.T("next page")})
	}
	out = append(out, "", options(keys, width)[0])
	return "\x1b[?2026h\x1b[H\x1b[?7l\x1b[K" + strings.Join(out, "\r\n\x1b[K") + "\x1b[J\x1b[?7h\x1b[?2026l"
}

// folded breaks long lines, and colours each part.
func folded(all []Line, width int) []string {
	var out []string
	for _, l := range all {
		r := []rune(strings.ReplaceAll(l.Text, "\t", "    "))
		for first := true; first || len(r) > 0; first = false {
			n := min(len(r), max(1, width))
			text := string(r[:n])
			if style := kinds[l.Kind]; style != "" && text != "" {
				text = style + text + reset
			}
			out, r = append(out, text), r[n:]
		}
	}
	return out
}
