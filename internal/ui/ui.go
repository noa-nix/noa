// Package ui is the terminal: the live screen of a task, answers and questions.
package ui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// UI writes to a terminal, or plain text if there is none.
type UI struct {
	Interactive bool
	out         io.Writer
	in          int
	size        func() (width, height int)

	mu     sync.Mutex
	board  *Board
	drawn  []string // what is on screen of the board
	cooked *unix.Termios
	press  chan rune // keys that come from elsewhere, such as a notification
}

// New uses the standard streams.
func New() *UI {
	u := &UI{out: os.Stdout, in: int(os.Stdin.Fd()), press: make(chan rune, 1)}
	u.size = func() (int, int) {
		if w, h, err := term.GetSize(int(os.Stdout.Fd())); err == nil && w > 0 && h > 0 {
			return w, h
		}
		return 100, 40
	}
	u.Interactive = term.IsTerminal(u.in) && term.IsTerminal(int(os.Stdout.Fd()))
	if u.Interactive {
		go func() {
			for range time.Tick(tick) {
				u.mu.Lock()
				u.draw()
				u.mu.Unlock()
			}
		}()
	}
	return u
}

// keys makes single keys readable and stops the terminal from showing them.
func (u *UI) keys(on bool) {
	if !u.Interactive || on == (u.cooked != nil) {
		return
	}
	if !on {
		_ = unix.IoctlSetTermios(u.in, unix.TCSETS, u.cooked)
		u.cooked = nil
		fmt.Fprint(u.out, "\x1b[?25h")
		return
	}
	old, err := unix.IoctlGetTermios(u.in, unix.TCGETS)
	if err != nil {
		return
	}
	mode := *old
	mode.Lflag &^= unix.ICANON | unix.ECHO
	mode.Cc[unix.VMIN], mode.Cc[unix.VTIME] = 1, 0
	if unix.IoctlSetTermios(u.in, unix.TCSETS, &mode) == nil {
		u.cooked = old
		fmt.Fprint(u.out, "\x1b[?25l")
	}
}

// draw rewrites only the lines that changed, so nothing flickers.
func (u *UI) draw() {
	if u.board == nil || !u.Interactive {
		return
	}
	width, height := u.size()
	u.paint(u.board.render(width, height-1, time.Now()))
}

func (u *UI) paint(lines []string) {
	same := len(lines) == len(u.drawn)
	for i := 0; same && i < len(lines); i++ {
		same = lines[i] == u.drawn[i]
	}
	if same {
		return
	}
	var b strings.Builder
	// All at once if the terminal can, and without wrapping long lines
	b.WriteString("\x1b[?2026h\x1b[?7l")
	if n := len(u.drawn); n > 0 {
		fmt.Fprintf(&b, "\x1b[%dA\r", n)
	}
	for i, l := range lines {
		if i >= len(u.drawn) || u.drawn[i] != l {
			b.WriteString("\x1b[K" + l) // clearing afterwards would eat the last column
		}
		b.WriteString("\r\n")
	}
	b.WriteString("\x1b[J\x1b[?7h\x1b[?2026l")
	fmt.Fprint(u.out, b.String())
	u.drawn = lines
}

// Show puts a board on the screen and keeps it up to date.
func (u *UI) Show(b *Board) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.paint(nil)
	u.board = b
	u.keys(true)
	u.draw()
}

var escapes = regexp.MustCompile("\x1b\\[[0-9;?]*[a-zA-Z]")

// Keep takes the board off, but leaves its last state in the terminal.
func (u *UI) Keep() {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.board == nil {
		return
	}
	width, _ := u.size()
	lines := u.board.render(width, 0, time.Now())
	if u.Interactive {
		u.paint(nil)
		fmt.Fprintln(u.out, strings.Join(lines, "\n"))
	} else {
		fmt.Fprintln(u.out, escapes.ReplaceAllString(strings.Join(lines, "\n"), ""))
	}
	u.board = nil
	u.keys(false)
}

// Abort leaves a board that did not get to its end in the terminal, so that
// one can see how far it got. Without a board it does nothing.
func (u *UI) Abort(state State, why string) {
	u.mu.Lock()
	b := u.board
	u.mu.Unlock()
	if b == nil {
		return
	}
	b.Do(func() {
		b.Question, b.Right, b.Refresh = "", nil, nil
		for _, s := range b.Stages {
			if s.State == Running {
				s.End(state, why)
			}
		}
	})
	u.Keep()
}

// Done removes the board.
func (u *UI) Done() {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.paint(nil)
	u.board = nil
	u.keys(false)
}

// Pause hands the terminal to something else, such as sudo asking for the
// password, and returns how to get it back.
func (u *UI) Pause() (resume func()) {
	u.mu.Lock()
	defer u.mu.Unlock()
	b := u.board
	u.paint(nil)
	u.board = nil
	u.keys(false)
	return func() {
		if b != nil {
			u.Show(b)
		}
	}
}

// print writes above the board.
func (u *UI) print(style, text string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.paint(nil)
	if u.Interactive && style != "" {
		text = style + text + reset
	}
	fmt.Fprintln(u.out, text)
	u.draw()
}

// Say prints an answer of the AI.
func (u *UI) Say(text string) {
	width, _ := u.size()
	width = min(width, maxW)
	lines := wrap(text, width) // the marks mean something without colours, too
	if u.Interactive {
		lines = format(text, width, true)
	}
	u.print("", "\n"+strings.Join(lines, "\n")+"\n")
}
func (u *UI) Raw(text string)     { u.print("", text) }
func (u *UI) Note(text string)    { u.print(dim, text) }
func (u *UI) Success(text string) { u.print(green, text) }
func (u *UI) Warn(text string)    { u.print(yellow, u.fold(text)) }
func (u *UI) Error(text string)   { u.print(red, u.fold(text)) }

// fold breaks lines that are too long between words and keeps their indent.
func (u *UI) fold(text string) string {
	width, _ := u.size()
	var out []string
	for l := range strings.SplitSeq(text, "\n") {
		if length(l) <= width {
			out = append(out, l)
			continue
		}
		indent := l[:len(l)-len(strings.TrimLeft(l, " "))]
		for _, part := range wrap(l, max(20, min(width, maxW)-len(indent))) {
			out = append(out, indent+part)
		}
	}
	return strings.Join(out, "\n")
}

// read waits for input. It never reads while nobody asks, so that programs
// like sudo get what is typed for them.
func (u *UI) read(ctx context.Context, buf []byte) (int, error) {
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		fds := []unix.PollFd{{Fd: int32(u.in), Events: unix.POLLIN}}
		n, err := unix.Poll(fds, 50)
		if n <= 0 || errors.Is(err, unix.EINTR) {
			continue
		}
		n, err = unix.Read(u.in, buf)
		if errors.Is(err, unix.EINTR) || errors.Is(err, unix.EAGAIN) {
			continue
		}
		if err == nil && n == 0 {
			err = io.EOF
		}
		return n, err
	}
}

// Press acts like a key for the question that is open.
func (u *UI) Press(key rune) {
	select {
	case u.press <- key:
	default:
	}
}

// Forget drops what was typed before a question was visible.
func (u *UI) Forget() {
	select {
	case <-u.press:
	default:
	}
	if u.Interactive {
		_ = unix.IoctlSetInt(u.in, unix.TCFLSH, unix.TCIFLUSH)
	}
}

// Key waits for a key while a board is shown. It is false if there is nobody
// to press one.
func (u *UI) Key(ctx context.Context) (rune, bool) {
	if !u.Interactive {
		return 0, false
	}
	buf := make([]byte, 64)
	for {
		waiting, stop := context.WithCancelCause(ctx)
		over := make(chan struct{})
		var pressed rune
		go func() {
			defer close(over)
			select {
			case pressed = <-u.press:
				stop(nil)
			case <-waiting.Done():
			}
		}()
		_, err := u.read(waiting, buf)
		stop(nil)
		<-over
		if pressed != 0 {
			return pressed, true
		}
		if err != nil {
			return 0, false
		}
		if buf[0] < ' ' || buf[0] > '~' {
			continue // arrows and the like
		}
		key := unicode.ToLower(rune(buf[0]))
		if key == 'j' { // ja, which German answers show instead of y
			key = 'y'
		}
		return key, true
	}
}

// Line lets the user type a line into the board that is shown. It is false if
// they leave instead.
func (u *UI) Line(ctx context.Context) (string, bool) {
	u.mu.Lock()
	b := u.board
	u.mu.Unlock()
	if !u.Interactive || b == nil {
		return "", false
	}
	buf := make([]byte, 4096)
	var line, rest []byte
	for {
		n, err := u.read(ctx, buf)
		if err != nil {
			return "", false
		}
		var done, ok bool
		line, rest, done, ok = edit(line, append(rest, buf[:n]...))
		b.Do(func() { b.Typed = string(line) })
		if done {
			return strings.TrimSpace(string(line)), ok
		}
	}
}

// edit applies keys to a line. rest is the start of a character of which the
// remaining bytes are still to come.
func edit(line, keys []byte) (out, rest []byte, done, ok bool) {
	if len(keys) > 0 && keys[0] == 0x1b {
		return line, nil, false, false // arrows and the like
	}
	for len(keys) > 0 {
		if !utf8.FullRune(keys) {
			return line, keys, false, false
		}
		r, n := utf8.DecodeRune(keys)
		key := keys[:n]
		keys = keys[n:]
		switch {
		case r == '\n' || r == '\r':
			return line, nil, true, true
		case r == 4 && len(line) == 0: // Ctrl+D
			return line, nil, true, false
		case r == 0x7f || r == 8:
			_, n := utf8.DecodeLastRune(line)
			line = line[:len(line)-n]
		case r == 0x15: // Ctrl+U
			line = nil
		case r == 0x17: // Ctrl+W
			line = bytes.TrimRight(line, " ")
			line = line[:bytes.LastIndexByte(line, ' ')+1]
		case r == '\t':
			line = append(line, ' ')
		case unicode.IsPrint(r) && r != utf8.RuneError:
			line = append(line, key...)
		}
	}
	return line, nil, false, false
}

// Ask returns a line, or false if there is nobody to answer.
func (u *UI) Ask(ctx context.Context, question string) (string, bool) {
	if !u.Interactive {
		return "", false
	}
	defer u.Pause()()
	fmt.Fprintf(u.out, "%s%s%s ", yellow, question, reset)
	var line []byte
	buf := make([]byte, 4096)
	for {
		n, err := u.read(ctx, buf)
		if err != nil {
			fmt.Fprintln(u.out)
			return "", false
		}
		line = append(line, buf[:n]...)
		if line[len(line)-1] == '\n' {
			return strings.TrimSpace(string(line)), true
		}
	}
}
