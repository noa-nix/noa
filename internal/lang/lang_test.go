package lang

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestPick(t *testing.T) {
	for _, c := range []struct {
		setting string
		env     map[string]string
		want    *Language
	}{
		{"", map[string]string{"LANG": "de_DE.UTF-8"}, German},
		{"", map[string]string{"LANG": "de_AT.UTF-8", "LC_MESSAGES": "en_US.UTF-8"}, English},
		{"", map[string]string{"LANG": "en_US.UTF-8", "LC_ALL": "de_CH.UTF-8"}, German},
		{"", map[string]string{"LANGUAGE": "de:en", "LANG": "en_US.UTF-8"}, German},
		{"", map[string]string{"LC_ALL": "C", "LANG": "de_DE.UTF-8"}, German},
		{"", map[string]string{}, English},
		{"en", map[string]string{"LANG": "de_DE.UTF-8"}, English},
		{"de", map[string]string{}, German},
	} {
		if got, err := Pick(c.setting, func(k string) string { return c.env[k] }); err != nil || got != c.want {
			t.Errorf("Pick(%q, %v) = %v, %v", c.setting, c.env, got.Code, err)
		}
	}
	if _, err := Pick("fr", os.Getenv); err == nil {
		t.Error("an unknown language is accepted")
	}
}

var verb = regexp.MustCompile(`%[-+# 0]*[0-9]*(\.[0-9]+)?[a-zA-Z%]`)

// The source is the list of what must be translated: every text given to T
// or F has a German one with the same place holders, and the catalog holds
// nothing else.
func TestEverythingIsTranslated(t *testing.T) {
	used := map[string]string{} // where each text is
	fs := token.NewFileSet()
	err := filepath.WalkDir("../..", func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() && (d.Name() == "website" || strings.HasPrefix(d.Name(), ".")) && p != "../.." {
			if err == nil {
				return filepath.SkipDir
			}
			return err
		}
		if d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") || filepath.Dir(p) == "." {
			return nil
		}
		f, err := parser.ParseFile(fs, p, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if x, ok := sel.X.(*ast.Ident); !ok || x.Name != "lang" || !slices.Contains([]string{"T", "F", "N"}, sel.Sel.Name) {
				return true
			}
			lit, ok := call.Args[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				if sel.Sel.Name != "T" {
					t.Errorf("%s: lang.%s needs a literal text", fs.Position(call.Pos()), sel.Sel.Name)
				}
				return true // marked with N where the text comes from
			}
			s, _ := strconv.Unquote(lit.Value)
			used[s] = fs.Position(lit.Pos()).String()
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// The descriptions of the commands that come with noa
	files, _ := filepath.Glob("../command/builtin/*.md")
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		head, _, _ := strings.Cut(strings.TrimPrefix(string(data), "---\n"), "\n---")
		for _, m := range regexp.MustCompile(`(?m)^\s*description: (.+)$`).FindAllStringSubmatch(head, -1) {
			used[m[1]] = f
		}
	}
	if len(files) == 0 {
		t.Error("no commands found")
	}
	for s, at := range used {
		de, ok := German.text[s]
		switch {
		case !ok:
			t.Errorf("%s: no German for %q", at, s)
		case !slices.Equal(verb.FindAllString(s, -1), verb.FindAllString(de, -1)):
			t.Errorf("%s: the place holders differ: %q and %q", at, s, de)
		case strings.Count(s, "\n") != strings.Count(de, "\n") && !strings.Contains(s, "\n\n"):
			t.Errorf("%s: the lines differ: %q and %q", at, s, de)
		}
	}
	for s := range German.text {
		if _, ok := used[s]; !ok {
			t.Errorf("not used any more: %q", s)
		}
	}
	seen := map[string]string{}
	for _, part := range []map[string]string{deScreen, deCommands, deInternal} {
		for en, de := range part {
			if other, ok := seen[en]; ok && other != de {
				t.Errorf("two translations of %q: %q and %q", en, other, de)
			}
			seen[en] = de
		}
	}
}
