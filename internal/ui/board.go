package ui

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/noa-nix/noa/internal/lang"
)

const (
	bold   = "\x1b[1m"
	dim    = "\x1b[2m"
	red    = "\x1b[31m"
	green  = "\x1b[32m"
	yellow = "\x1b[1;33m"
	blue   = "\x1b[34m"
	reset  = "\x1b[0m"
	first  = "\x1b[1;30;103m"      // the suggested answer
	other  = "\x1b[97;48;5;238m"   // the other answers
	empty  = "\x1b[38;5;240m"      // the unfilled part of the bar
	maxW   = 104                   // wider lines are hard to follow
	tick   = 60 * time.Millisecond // between two drawings
)

// Terminals draw block elements themselves, so these neither depend on the
// font nor jump, unlike the usual braille dots.
var levels = []rune("▁▂▃▄▅▆▇█")

// shades go from the resting blue to the brightest light. All of them are
// readable on dark and on light backgrounds.
var shades = []string{blue, "\x1b[38;5;33m", "\x1b[38;5;39m", "\x1b[38;5;45m"}

// wave is the sign of a running stage: bars that rise and fall one after the
// other.
func wave(now time.Time) string {
	const period = 1200
	var b strings.Builder
	for i := range 3 {
		at := 2 * math.Pi * (float64(now.UnixMilli()%period)/period - float64(i)/3)
		high := (1 + math.Sin(at)) / 2
		b.WriteString(pick(shades, high) + string(pick(levels, high)))
	}
	return b.String() + reset
}

func pick[T any](from []T, at float64) T {
	return from[min(len(from)-1, max(0, int(at*float64(len(from)))))]
}

// glow lets a light run over the text. rest is the style where it is not.
func glow(text, rest string, now time.Time) string {
	const wide = 4.0
	r := []rune(text)
	if len(r) == 0 {
		return ""
	}
	// The same speed for any length, and a pause between two runs
	run := int64(len(r)*30 + 1200)
	at := float64(now.UnixMilli()%run)/30 - wide
	var b strings.Builder
	last := ""
	for i, c := range r {
		style := rest
		if near := 1 - math.Abs(float64(i)-at)/wide; near > 0 {
			style = pick(shades[1:], near)
		}
		if style != last {
			b.WriteString(reset + style)
			last = style
		}
		b.WriteRune(c)
	}
	return b.String() + reset
}

// State is how far a stage is.
type State int

// The states of a stage.
const (
	Waiting State = iota
	Running
	Done
	Failed
	Notice // done, but worth a look
)

// Stage is one step of the work.
type Stage struct {
	Name, Text string
	State      State
	Quiet      bool          // without a clock
	Subs       [][2]string   // what is going on inside it
	Expect     time.Duration // its share of the bar; without it, it has none
	Fill       float64       // 0 to 1; without it, the time tells
	start      time.Time
	took       time.Duration
}

// Start begins the stage.
func (s *Stage) Start(text string) {
	s.State, s.Text, s.start = Running, text, time.Now()
}

// End finishes the stage.
func (s *Stage) End(state State, text string) {
	s.State, s.Text, s.Subs = state, text, nil
	if !s.start.IsZero() {
		s.took = time.Since(s.start)
	}
}

// Took is how long the finished stage ran.
func (s *Stage) Took() time.Duration { return s.took }

func (s *Stage) fraction(now time.Time) float64 {
	switch {
	case s.State == Done:
		return 1
	case s.State != Running:
		return 0
	case s.Fill > 0:
		return min(s.Fill, 1)
	}
	return min(0.95, float64(now.Sub(s.start))/float64(max(s.Expect, 1)))
}

// Row is a line of the table: a version change, or just a text.
type Row struct{ Name, From, To, Text string }

// Option is an answer given with one key.
type Option struct {
	Key   rune
	Label string
}

// Board is the screen of a running task.
type Board struct {
	Title    string
	Right    func(left time.Duration) string // next to the title
	Stages   []*Stage
	Log      []string // lines of a log, which show why, above the table
	Heading  string
	Rows     []Row
	Most     int // rows to show, 0 for all
	Note     string
	Question string
	Options  []Option
	Prompt   string // asks for a line, which Typed holds
	Typed    string
	Refresh  func() // called before each drawing

	mu sync.Mutex
}

// Do changes the board while it may be on screen.
func (b *Board) Do(change func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	change()
}

// render draws the board. If it does not fit into the height, the table is
// shortened first.
func (b *Board) render(width, height int, now time.Time) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.Refresh != nil {
		b.Refresh()
	}
	width = max(20, min(width, maxW))
	rows := len(b.Rows)
	if b.Most > 0 && rows > b.Most {
		rows = b.Most
	}
	out := b.lines(width, rows, now)
	if over := len(out) - height; height > 0 && over > 0 {
		out = b.lines(width, max(2, rows-over-1), now)
		out = out[max(0, len(out)-height):]
	}
	return out
}

func (b *Board) lines(width, rows int, now time.Time) []string {
	var parts [][]string
	if b.Title != "" {
		right := ""
		if b.Right != nil {
			right = b.Right(b.left(now))
		}
		head := []string{join(width, cell{bold, b.Title, max(0, width-length(right))}, cell{dim, right, 0})}
		if bar := b.bar(width, now); bar != "" {
			head = append(head, bar)
		}
		parts = append(parts, head)
	}
	if len(b.Stages) > 0 {
		var part []string
		for _, s := range b.Stages {
			part = append(part, stage(s, width, now)...)
		}
		parts = append(parts, part)
	}
	if len(b.Log) > 0 {
		part := []string{bold + lang.T("From the log") + reset}
		for _, l := range b.Log {
			for _, w := range wrap(l, width-3) {
				part = append(part, red+"   "+w+reset)
			}
		}
		parts = append(parts, part)
	}
	if len(b.Rows) > 0 {
		name := 24
		if !slices.ContainsFunc(b.Rows, func(r Row) bool { return r.From != "" }) {
			name = 21 // in line with the stages
			for _, r := range b.Rows {
				name = min(32, max(name, length(r.Name)+3))
			}
		}
		part := []string{bold + b.Heading + reset}
		for _, r := range b.Rows[:min(rows, len(b.Rows))] {
			if r.From == "" {
				part = append(part, join(width, cell{"", "", 4}, cell{"", r.Name, name}, cell{dim, r.Text, 0}))
				continue
			}
			part = append(part, join(width, cell{"", "", 4}, cell{"", r.Name, name}, cell{dim, r.From, 18}, cell{green, r.To, 18}, cell{dim, r.Text, 0}))
		}
		if more := len(b.Rows) - rows; more > 0 {
			part = append(part, join(width, cell{"", "", 4}, cell{dim, lang.F("and %d more", more), 0}))
		}
		parts = append(parts, part)
	}
	if b.Note != "" {
		parts = append(parts, format(b.Note, width, false))
	}
	if b.Question != "" {
		parts = append(parts, append([]string{yellow + cut(b.Question, width) + reset}, options(b.Options, width)...))
	}
	if b.Prompt != "" {
		typed := []rune(b.Typed)
		typed = typed[max(0, len(typed)-(width-3)):]
		parts = append(parts, []string{yellow + cut(b.Prompt, width) + reset, blue + "> " + reset + string(typed) + "█"})
	}
	var out []string
	for i, p := range parts {
		if i > 0 {
			out = append(out, "")
		}
		out = append(out, p...)
	}
	return out
}

func stage(s *Stage, width int, now time.Time) []string {
	icon, name, text, took := cell{dim, "·", 4}, dim, dim, ""
	title := func(s string) string { return s }
	switch s.State {
	case Running:
		icon = cell{"", wave(now), 4}
		title = func(s string) string { return glow(s, "", now) }
		name, text, took = "", "", Clock(now.Sub(s.start))
	case Done:
		icon, name, took = cell{green, "✓", 4}, "", Clock(s.took)
	case Failed:
		icon, name, text, took = cell{red, "✗", 4}, "", "", Clock(s.took)
	case Notice:
		icon, name, text = cell{yellow, "!", 4}, "", ""
	}
	if s.Quiet {
		took = ""
	}
	out := []string{join(width, icon, cell{name, title(s.Name), 21}, cell{text, s.Text, width - 30}, cell{dim, fmt.Sprintf("%5s", took), 5})}
	for _, sub := range s.Subs {
		out = append(out, join(width, cell{"", "", 25}, cell{dim, sub[0], 40}, cell{dim, sub[1], 0}))
	}
	return out
}

// left estimates the remaining time of all stages.
func (b *Board) left(now time.Time) time.Duration {
	var d time.Duration
	for _, s := range b.Stages {
		d += time.Duration(float64(s.Expect) * (1 - s.fraction(now)))
	}
	return d
}

func (b *Board) bar(width int, now time.Time) string {
	var total time.Duration
	n := 0
	for _, s := range b.Stages {
		if s.Expect > 0 {
			total += s.Expect
			n++
		}
	}
	if n < 2 {
		return ""
	}
	const least = 3 // so that a short stage stays visible
	space := width - (n - 1) - least*n
	if space < 0 {
		return ""
	}
	var out strings.Builder
	used, sum := 0, time.Duration(0)
	for _, s := range b.Stages {
		if s.Expect == 0 {
			continue
		}
		if sum > 0 {
			out.WriteString(" ")
		}
		sum += s.Expect
		end := int(float64(space) * float64(sum) / float64(total))
		w := end - used + least
		used = end
		full := int(s.fraction(now) * float64(w))
		done := strings.Repeat("━", full)
		switch s.State {
		case Done:
			done = green + done
		case Running:
			done = glow(done, blue, now)
		default:
			done = blue + done
		}
		out.WriteString(done + empty + strings.Repeat("━", w-full) + reset)
	}
	return out.String()
}

func options(all []Option, width int) []string {
	var out []string
	line, used := "", 0
	for i, o := range all {
		key := o.Key
		if key == 'y' && lang.Current() == lang.German {
			key = 'j'
		}
		text, style := fmt.Sprintf(" %c  %s ", key, o.Label), other
		if i == 0 {
			style = first
		}
		if used > 0 && used+2+length(text) > width {
			out, line, used = append(out, line), "", 0
		}
		if used > 0 {
			line, used = line+"  ", used+2
		}
		line, used = line+style+text+reset, used+length(text)
	}
	return append(out, line)
}

// cell is a text in a column. Width 0 takes the rest of the line.
type cell struct {
	style, text string
	width       int
}

func join(width int, cells ...cell) string {
	var b strings.Builder
	used := 0
	for i, c := range cells {
		w := c.width
		if w <= 0 || used+w > width {
			w = width - used
		}
		if w <= 0 {
			break
		}
		room := w
		if i < len(cells)-1 && w > 1 {
			room-- // keep the columns apart
		}
		text := cut(c.text, room)
		if c.style != "" && text != "" {
			b.WriteString(c.style + text + reset)
		} else {
			b.WriteString(text)
		}
		b.WriteString(strings.Repeat(" ", w-length(text)))
		used += w
	}
	return strings.TrimRight(b.String(), " ")
}

func length(s string) int { return len([]rune(escapes.ReplaceAllString(s, ""))) }

func cut(s string, width int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if length(s) <= width {
		return s
	}
	r := []rune(escapes.ReplaceAllString(s, "")) // a cut one loses its colours
	return string(r[:max(0, width-1)]) + "…"
}

func wrap(text string, width int) []string {
	var out []string
	for para := range strings.SplitSeq(strings.TrimSpace(text), "\n") {
		line := ""
		for _, word := range strings.Fields(para) {
			if line != "" && length(line)+1+length(word) > width {
				out, line = append(out, line), ""
			}
			if line != "" {
				line += " "
			}
			line += word
		}
		out = append(out, line)
	}
	return out
}

// Clock formats a duration as minutes and seconds.
func Clock(d time.Duration) string {
	s := int(d.Seconds())
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}
