// Package ui is the terminal: one live status line, answers and questions.
package ui

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/term"
)

const (
	bold  = "\x1b[1m"
	dim   = "\x1b[2m"
	blue  = "\x1b[34m"
	green = "\x1b[32m"
	red   = "\x1b[31m"
	reset = "\x1b[0m"
	clear = "\r\x1b[K"
)

var frames = []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")

// UI writes to a terminal, or plain text if there is none.
type UI struct {
	Interactive bool
	out         io.Writer
	lines       chan string
	mu          sync.Mutex
	status      func() string
	since       time.Time
}

// New uses the standard streams.
func New() *UI {
	u := &UI{out: os.Stdout, lines: make(chan string)}
	u.Interactive = term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
	if u.Interactive {
		go u.read(os.Stdin)
		go u.spin()
	}
	return u
}

func (u *UI) read(r io.Reader) {
	in := bufio.NewReader(r)
	for {
		s, err := in.ReadString('\n')
		if err != nil {
			close(u.lines)
			return
		}
		u.lines <- strings.TrimSpace(s)
	}
}

func (u *UI) spin() {
	for i := 0; ; i++ {
		time.Sleep(100 * time.Millisecond)
		u.mu.Lock()
		if u.status != nil {
			text := u.status()
			if d := time.Since(u.since).Round(time.Second); d >= 5*time.Second {
				text += fmt.Sprintf("  %s", d)
			}
			if w, _, err := term.GetSize(int(os.Stdout.Fd())); err == nil {
				if r := []rune(text); len(r) > w-4 && w > 4 {
					text = string(r[:w-4])
				}
			}
			fmt.Fprintf(u.out, "%s%s%c%s %s", clear, blue, frames[i%len(frames)], reset, text)
		}
		u.mu.Unlock()
	}
}

// Live shows a changing status line until Done.
func (u *UI) Live(status func() string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if !u.Interactive {
		return
	}
	u.status, u.since = status, time.Now()
}

// Status shows what is happening right now.
func (u *UI) Status(text string) { u.Live(func() string { return text }) }

// Done removes the status line.
func (u *UI) Done() {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.done()
}

func (u *UI) done() {
	if u.status != nil {
		u.status = nil
		fmt.Fprint(u.out, clear)
	}
}

func (u *UI) print(style, text string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.done()
	if !u.Interactive || style == "" {
		fmt.Fprintln(u.out, text)
		return
	}
	fmt.Fprintln(u.out, style+text+reset)
}

func (u *UI) Say(text string)     { u.print("", "\n"+text+"\n") }
func (u *UI) Note(text string)    { u.print(dim, text) }
func (u *UI) Success(text string) { u.print(green, text) }
func (u *UI) Error(text string)   { u.print(red, text) }

// Ask returns a line, or false if there is nobody to answer.
func (u *UI) Ask(ctx context.Context, question string) (string, bool) {
	if !u.Interactive {
		return "", false
	}
	u.mu.Lock()
	u.done()
	fmt.Fprintf(u.out, "%s%s%s ", bold, question, reset)
	u.mu.Unlock()
	select {
	case s, ok := <-u.lines:
		return s, ok
	case <-ctx.Done():
		return "", false
	}
}
