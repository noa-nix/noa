package main

import (
	"slices"
	"testing"
)

var sphinx = []string{
	`      File "/nix/store/psswpibz56cczwdyag8d0azw7718z584-python3.14-sphinx-9.1.0/lib/python3.14/site-packages/sphinx/search/__init__.py", line 313, in __init__`,
	"        with open(scoring, 'rb') as fp:",
	"             ~~~~^^^^^^^^^^^^^^^",
	"    FileNotFoundError: [Errno 2] No such file or directory: 'tools/static/search_scorer.js'",
	"",
	"",
	"The full traceback has been saved in:",
	"/build/sphinx-err-5ufx_lb0.log",
	"",
	"To report this error to the developers, please open an issue at <https://github.com/sphinx-doc/sphinx/issues/>. Thanks!",
	"Please also report this if it was a user error, so that a better error message can be provided next time.",
}

func TestExcerpt(t *testing.T) {
	gcc := []string{"gcc -c main.c", "main.c:3:1: error: expected ';' before '}' token", "make: *** [Makefile:2: main.o] Error 1"}
	for _, c := range []struct{ log, want []string }{
		// the marks under the code say nothing without the code
		{sphinx, []string{sphinx[0], sphinx[1], sphinx[3]}},
		{gcc, []string{"gcc -c main.c", "main.c:3:1: error: expected ';' before '}' token"}},
		{[]string{"a", "b", "c", "d", ""}, []string{"b", "c", "d"}},
		{nil, nil},
	} {
		if got := excerpt(c.log); !slices.Equal(got, c.want) {
			t.Errorf("excerpt(%q) = %q, want %q", c.log, got, c.want)
		}
	}
}

func TestCited(t *testing.T) {
	for _, c := range []struct{ answer, text, line string }{
		{"It failed.\n\n- One.\n\nLog: FileNotFoundError: x", "It failed.\n\n- One.", "FileNotFoundError: x"},
		{"It failed.\nLog: `> error: y`\n- One.", "It failed.\n- One.", "> error: y"},
		{"It failed.", "It failed.", ""},
	} {
		if text, line := cited(c.answer); text != c.text || line != c.line {
			t.Errorf("cited(%q) = %q, %q, want %q, %q", c.answer, text, line, c.text, c.line)
		}
	}
}

func TestReason(t *testing.T) {
	error := "FileNotFoundError: [Errno 2] No such file or directory: 'tools/static/search_scorer.js'"
	for _, c := range []struct {
		log  []string
		line string
		want []string
	}{
		{sphinx, error, []string{error}},
		// as Nix quotes the log in its message
		{sphinx, "> " + error, []string{error}},
		{sphinx, "No such file or directory: 'tools/static/search_scorer.js'", []string{error}},
		// the AI cannot make up a line
		{sphinx, "error: the disk is full", excerpt(sphinx)},
		{sphinx, "", excerpt(sphinx)},
		{sphinx, "Error", excerpt(sphinx)},
		{nil, error, nil},
	} {
		if got := reason(c.log, c.line); !slices.Equal(got, c.want) {
			t.Errorf("reason(%q) = %q, want %q", c.line, got, c.want)
		}
	}
}
