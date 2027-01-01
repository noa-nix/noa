package ui

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

func sample() *Board {
	now := time.Now()
	return &Board{
		Title: "Updating box",
		Right: func(d time.Duration) string { return "about " + d.Round(time.Minute).String() },
		Stages: []*Stage{
			{Name: "Find updates", Text: "nixpkgs +4 days", State: Done, Expect: 10 * time.Second, took: 62 * time.Second},
			{Name: "Download and build", Text: "3 of 6 done", State: Running, Expect: time.Minute, Fill: 0.5, start: now,
				Subs: [][2]string{{"qemu-11.1", "downloading 0:04"}}},
			{Name: "Switch", Text: "waits for your answer"},
		},
		Heading:  "What changes",
		Rows:     []Row{{"firefox", "0.4.3", "0.4.5", ""}, {"linux", "7.3", "7.4", "loads at the next restart"}, {Name: "New file", Text: "x.nix"}, {"a", "1", "2", ""}, {"b", "1", "2", ""}},
		Question: "Switch when the build is done?",
		Options:  []Option{{'y', "yes, switch"}, {'n', "no"}},
	}
}

func plain(lines []string) string { return escapes.ReplaceAllString(strings.Join(lines, "\n"), "") }

func TestBoard(t *testing.T) {
	out := plain(sample().render(100, 40, time.Now()))
	for _, want := range []string{
		"✓   Find updates         nixpkgs +4 days", "1:02",
		"qemu-11.1", "firefox                 0.4.3             0.4.5",
		"loads at the next restart", " y  yes, switch    n  no ", "·   Switch",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	bar := strings.Split(out, "\n")[1]
	if strings.Count(bar, " ") != 1 || length(bar) != 100 {
		t.Errorf("bar: %d %q", length(bar), bar)
	}
}

func TestBoardQuotesTheLog(t *testing.T) {
	b := &Board{Log: []string{"FileNotFoundError: [Errno 2] No such file or directory: 'tools/static/search_scorer.js'"},
		Heading: "The repair", Rows: []Row{{Name: "Changed file", Text: "packages/common.nix"}}, Note: "The manual could not be built."}
	want := "From the log\n   FileNotFoundError: [Errno 2] No such file or\n   directory: 'tools/static/search_scorer.js'\n\nThe repair\n"
	if out := plain(b.render(50, 40, time.Now())); !strings.HasPrefix(out, want) {
		t.Errorf("got\n%s\nwant it to start with\n%s", out, want)
	}
}

func TestBoardFitsTheTerminal(t *testing.T) {
	for _, height := range []int{5, 12, 16, 18} {
		for _, width := range []int{20, 45, 80, 300} {
			lines := sample().render(width, height, time.Now())
			if len(lines) > height {
				t.Errorf("%d lines in a height of %d", len(lines), height)
			}
			for _, l := range lines {
				if n := length(escapes.ReplaceAllString(l, "")); n > max(width, 32) {
					t.Errorf("width %d: %d in %q", width, n, l)
				}
			}
			if out := plain(lines); !strings.Contains(out, "n  no") {
				t.Errorf("%dx%d lost the question:\n%s", width, height, out)
			}
		}
	}
	if out := plain(sample().render(80, 16, time.Now())); !strings.Contains(out, "and 2 more") && !strings.Contains(out, "and 3 more") {
		t.Error("the table must say that it was shortened:\n" + out)
	}
}

func TestOnlyChangedLinesAreDrawnAgain(t *testing.T) {
	var out bytes.Buffer
	u := &UI{out: &out, Interactive: true, size: func() (int, int) { return 80, 24 }}
	u.paint([]string{"one", "two"})
	out.Reset()
	u.paint([]string{"one", "two"})
	if out.Len() != 0 {
		t.Errorf("nothing changed, but %q was written", out.String())
	}
	u.paint([]string{"one", "2"})
	if s := out.String(); strings.Contains(s, "one") || !strings.Contains(s, "\x1b[K2") || !strings.Contains(s, "\x1b[2A") {
		t.Errorf("%q", s)
	}
}

func TestWithoutATerminalThereAreNoEscapes(t *testing.T) {
	var out bytes.Buffer
	u := &UI{out: &out, size: func() (int, int) { return 80, 24 }}
	u.Show(sample())
	u.Error("bad")
	u.Keep()
	if s := out.String(); strings.Contains(s, "\x1b") || !strings.Contains(s, "Find updates") {
		t.Errorf("%q", s)
	}
}

func TestAbortedBoardStaysVisible(t *testing.T) {
	var out bytes.Buffer
	u := &UI{out: &out, size: func() (int, int) { return 80, 24 }}
	u.Abort(Failed, "did not work") // nothing is shown, nothing happens
	if out.Len() != 0 {
		t.Errorf("%q", out.String())
	}
	u.Show(sample())
	u.Abort(Waiting, "stopped")
	s := out.String()
	if !strings.Contains(s, "✓   Find updates") || !strings.Contains(s, "Download and build   stopped") || strings.Contains(s, "Switch when") {
		t.Errorf("%q", s)
	}
}

func TestAnimationKeepsTheText(t *testing.T) {
	seen := map[string]bool{}
	for ms := range int64(3000) {
		now := time.UnixMilli(ms)
		if s := escapes.ReplaceAllString(glow("Find updates", "", now), ""); s != "Find updates" {
			t.Fatalf("%d: %q", ms, s)
		}
		w := wave(now)
		if length(w) != 3 {
			t.Fatalf("%d: %q", ms, w)
		}
		seen[escapes.ReplaceAllString(w, "")] = true
	}
	if len(seen) < 12 {
		t.Errorf("only %d different pictures", len(seen))
	}
}

func TestLongMessagesBreakBetweenWords(t *testing.T) {
	u := &UI{size: func() (int, int) { return 30, 24 }}
	if got := u.fold("\nshort\n   a note that is too long for this line"); got != "\nshort\n   a note that is too long for\n   this line" {
		t.Errorf("%q", got)
	}
}

func TestEdit(t *testing.T) {
	for keys, want := range map[string]string{
		"abc\x7f\x7fd": "ad", "grün\x7f\x7fo": "gro", "one two \x17x": "one x", "abc\x15d": "d", "a\tb\x01": "a b", "\x7f": "",
	} {
		if got, _, done, _ := edit(nil, []byte(keys)); string(got) != want || done {
			t.Errorf("%q: %q %t", keys, got, done)
		}
	}
	line, rest, _, _ := edit(nil, []byte("f\xc3"))
	line, rest, done, ok := edit(line, append(rest, "\xbcr\n"...))
	if string(line) != "für" || len(rest) != 0 || !done || !ok {
		t.Errorf("%q %q %t %t", line, rest, done, ok)
	}
	if line, _, _, _ := edit([]byte("a"), []byte("\x1b[D")); string(line) != "a" {
		t.Errorf("an arrow wrote %q", line)
	}
	if _, _, done, ok := edit(nil, []byte{4}); !done || ok {
		t.Error("Ctrl+D leaves")
	}
}

func TestANotificationCanAnswer(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	u := &UI{Interactive: true, out: &bytes.Buffer{}, in: int(r.Fd()), press: make(chan rune, 1), size: func() (int, int) { return 80, 24 }}
	time.AfterFunc(50*time.Millisecond, func() { u.Press('y') })
	if k, ok := u.Key(t.Context()); !ok || k != 'y' {
		t.Errorf("%q %t", k, ok)
	}
	if _, err := w.WriteString("N"); err != nil {
		t.Fatal(err)
	}
	if k, ok := u.Key(t.Context()); !ok || k != 'n' {
		t.Errorf("%q %t", k, ok)
	}
	u.Press('y')
	u.Forget() // it was meant for an earlier question
	ctx, stop := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer stop()
	if k, ok := u.Key(ctx); ok {
		t.Errorf("an old answer came back: %q", k)
	}
}
