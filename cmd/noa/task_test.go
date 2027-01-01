package main

import (
	"slices"
	"testing"
)

func TestExcerpt(t *testing.T) {
	sphinx := []string{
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
	gcc := []string{"gcc -c main.c", "main.c:3:1: error: expected ';' before '}' token", "make: *** [Makefile:2: main.o] Error 1"}
	for _, c := range []struct{ log, want []string }{
		{sphinx, []string{"        with open(scoring, 'rb') as fp:", "             ~~~~^^^^^^^^^^^^^^^", "    FileNotFoundError: [Errno 2] No such file or directory: 'tools/static/search_scorer.js'"}},
		{gcc, []string{"gcc -c main.c", "main.c:3:1: error: expected ';' before '}' token"}},
		{[]string{"a", "b", "c", "d", ""}, []string{"b", "c", "d"}},
		{nil, nil},
	} {
		if got := excerpt(c.log); !slices.Equal(got, c.want) {
			t.Errorf("excerpt(%q) = %q, want %q", c.log, got, c.want)
		}
	}
}
