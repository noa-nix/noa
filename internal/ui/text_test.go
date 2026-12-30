package ui

import (
	"bytes"
	"slices"
	"strings"
	"testing"
)

func TestFormat(t *testing.T) {
	text := "Your system now cleans up every week.\n\n\n- Versions of the **last 30 days** stay, so that you can go back\n! A deleted version is gone. Type `noa history all` to see them.\n1. ünd"
	got := format(text, 40, true)
	var plain []string
	for _, l := range got {
		if length(l) > 40 {
			t.Errorf("too wide: %q", l)
		}
		plain = append(plain, escapes.ReplaceAllString(l, ""))
	}
	want := []string{
		"Your system now cleans up every week.", "",
		"  • Versions of the last 30 days stay,", "    so that you can go back",
		"  ! A deleted version is gone. Type noa", "    history all to see them.",
		"  1. ünd",
	}
	if !slices.Equal(plain, want) {
		t.Errorf("%q", plain)
	}
	if !strings.HasPrefix(got[0], bold) || !strings.Contains(got[2], bold+"last"+reset) || !strings.HasPrefix(got[4], yellow) || !strings.Contains(got[5], code+"all"+reset) {
		t.Errorf("%q", got)
	}
}

func TestFormatLeavesOrdinaryTextAlone(t *testing.T) {
	for _, text := range []string{"2 ** 3 is 8", "one ` tick", "a *b* c", "just one line", "3.5 GB"} {
		if got := format(text, 80, true); len(got) != 1 || got[0] != text {
			t.Errorf("%q: %q", text, got)
		}
	}
}

func TestSayWithoutTerminalKeepsTheMarks(t *testing.T) {
	var out bytes.Buffer
	u := &UI{out: &out, size: func() (int, int) { return 80, 24 }}
	u.Say("Done.\n- type `cowsay hello`")
	if got := out.String(); got != "\nDone.\n- type `cowsay hello`\n\n" {
		t.Errorf("%q", got)
	}
}

func TestFormatMakesTheResultStandOut(t *testing.T) {
	got := format("Cowsay is ready. Type `cowsay hi` to try it.\n- a point", 80, true)
	if len(got) != 4 || !strings.HasPrefix(got[0], bold) || got[1] != "" || !strings.HasPrefix(got[2], "Type "+code) {
		t.Errorf("%q", got)
	}
	if got := format("It needs 3.5 GB, e.g. for games.", 80, true); len(got) != 1 {
		t.Errorf("%q", got)
	}
}

func TestCommandsStayInOnePiece(t *testing.T) {
	long := "echo " + strings.Repeat("word ", 30) + "end"
	for _, text := range []string{"Run this:\n`" + long + "`", "Run this:\n```\n" + long + "\n```"} {
		if got := format(text, 40, true); len(got) != 2 || got[1] != code+long+reset {
			t.Errorf("%q", got)
		}
	}
	if got := format("- ! careful", 40, false); len(got) != 1 || got[0] != yellow+"  ! "+reset+"careful" {
		t.Errorf("%q", got)
	}
}
