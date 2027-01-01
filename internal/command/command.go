// Package command loads subcommands. A command is a Markdown file: settings on
// top, then the prompt. Later directories override earlier ones by file name.
package command

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/noa-nix/noa/internal/lang"
)

//go:embed builtin/*.md
var builtin embed.FS

// Arg is a positional argument.
type Arg struct {
	Name        string   `yaml:"name"`
	Description string   `yaml:"description"`
	Pattern     string   `yaml:"pattern"`
	Choices     []string `yaml:"choices"`
	Optional    bool     `yaml:"optional"`
	Rest        bool     `yaml:"rest"` // takes all remaining words
	re          *regexp.Regexp
}

// Command is one subcommand.
type Command struct {
	Name        string   `yaml:"-"`
	Source      string   `yaml:"-"`
	Description string   `yaml:"description"`
	Args        []Arg    `yaml:"args"`
	Steps       []string `yaml:"steps"`     // run before the prompt, without AI
	Explains    bool     `yaml:"explains"`  // the AI only comments on what the steps did, so noa does not wait for it
	ReadOnly    bool     `yaml:"read-only"` // the AI may look but not change
	Level       string   `yaml:"level"`     // fast, normal or thorough
	Prompt      string   `yaml:"-"`
}

// Steps lists the fixed steps a command can ask for.
var Steps = []string{"update-inputs", "look-up"}

// Fixed commands have no prompt, so files cannot replace them.
var Fixed = []*Command{
	{Name: "continue", Description: lang.N("Go on with the last conversation"), Args: []Arg{{Name: "message", Optional: true, Rest: true}}},
	{Name: "search", Description: lang.N("Search for programs, without AI"), Args: []Arg{{Name: "words", Rest: true}}},
	{Name: "prepare", Description: lang.N("Build the next update without switching, for a timer")},
	{Name: "tray", Description: lang.N("Show an icon while an update is ready, for the desktop")},
	{Name: "history", Description: lang.N("Show earlier systems, or everything that changed since one"), Args: []Arg{{Name: "number", Optional: true}}},
	{Name: "rollback", Description: lang.N("Go back to the previous system, or to one from the history"), Args: []Arg{{Name: "number", Optional: true}}},
}

// Reserved names cannot be commands.
var Reserved = []string{"help", "version", "continue", "search", "prepare", "tray", "history", "rollback"}

var (
	validName   = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	placeholder = regexp.MustCompile(`\{\{\s*([^{}]*?)\s*\}\}`)
)

func parse(name, source string, data []byte) (*Command, error) {
	c := &Command{Name: name, Source: source, Level: "normal"}
	fail := func(format string, a ...any) (*Command, error) {
		return nil, fmt.Errorf("%s: %s", source, fmt.Sprintf(lang.T(format), a...))
	}
	if !validName.MatchString(name) || slices.Contains(Reserved, name) {
		return fail(lang.N("%q cannot be the name of a command"), name)
	}
	rest, ok := strings.CutPrefix(strings.ReplaceAll(string(data), "\r\n", "\n"), "---\n")
	head, body, ok2 := strings.Cut(rest, "\n---\n")
	if !ok || !ok2 {
		return fail(lang.N("the file must start with settings between two lines of ---"))
	}
	dec := yaml.NewDecoder(bytes.NewReader([]byte(head)))
	dec.KnownFields(true) // a typo must not silently drop a restriction
	if err := dec.Decode(c); err != nil {
		return fail("%v", err)
	}
	c.Prompt = strings.TrimSpace(body)
	if c.Description == "" || c.Prompt == "" {
		return fail(lang.N("a description and a prompt are required"))
	}
	if !slices.Contains([]string{"fast", "normal", "thorough"}, c.Level) {
		return fail(lang.N("level must be fast, normal or thorough"))
	}
	for _, s := range c.Steps {
		if !slices.Contains(Steps, s) {
			return fail(lang.N("unknown step %q (known: %s)"), s, strings.Join(Steps, ", "))
		}
	}
	if c.ReadOnly && len(c.Steps) > 0 {
		return fail(lang.N("a read-only command cannot have steps"))
	}
	if c.Explains && len(c.Steps) == 0 {
		return fail(lang.N("explains needs steps that can be explained"))
	}
	known := map[string]bool{}
	for i := range c.Args {
		a := &c.Args[i]
		if !validName.MatchString(a.Name) || known[a.Name] {
			return fail(lang.N("argument %d needs a name of its own"), i+1)
		}
		known[a.Name] = true
		if a.Rest && i != len(c.Args)-1 {
			return fail(lang.N("only the last argument can be rest"))
		}
		if i > 0 && c.Args[i-1].Optional && !a.Optional {
			return fail(lang.N("%s follows an optional argument, so it must be optional too"), a.Name)
		}
		if a.Pattern != "" {
			re, err := regexp.Compile(`^(?:` + a.Pattern + `)$`)
			if err != nil {
				return fail(lang.N("pattern of %s: %v"), a.Name, err)
			}
			a.re = re
		}
	}
	for _, m := range placeholder.FindAllStringSubmatch(c.Prompt, -1) {
		if !known[m[1]] {
			return fail(lang.N("the prompt uses {{%s}}, which is not an argument"), m[1])
		}
	}
	return c, nil
}

// Load reads the built-in commands, then those in dirs. Broken files are
// reported together and leave the other commands usable.
func Load(dirs ...string) (map[string]*Command, error) {
	out := map[string]*Command{}
	sub, err := fs.Sub(builtin, "builtin")
	if err != nil {
		return nil, err
	}
	errs := []error{load(out, sub, "built-in")}
	// The descriptions of noa's own commands are shown in the language in
	// use; those of the user stay as they wrote them.
	for _, c := range slices.Concat(slices.Collect(maps.Values(out)), Fixed) {
		c.Description = lang.T(c.Description)
		for i := range c.Args {
			c.Args[i].Description = lang.T(c.Args[i].Description)
		}
	}
	for _, d := range dirs {
		if _, err := os.Stat(d); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		errs = append(errs, load(out, os.DirFS(d), d))
	}
	return out, errors.Join(errs...)
}

func load(into map[string]*Command, dir fs.FS, label string) error {
	files, err := fs.Glob(dir, "*.md")
	if err != nil {
		return err
	}
	var errs []error
	for _, f := range files {
		name := strings.TrimSuffix(f, ".md")
		data, err := fs.ReadFile(dir, f)
		if err == nil {
			var c *Command
			if c, err = parse(name, path.Join(label, f), data); err == nil {
				into[name] = c
				continue
			}
		}
		// Falling back to the overridden command could drop a restriction
		delete(into, name)
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// Sorted returns the commands by name.
func Sorted(all map[string]*Command) []*Command {
	var out []*Command
	for _, n := range slices.Sorted(maps.Keys(all)) {
		out = append(out, all[n])
	}
	return out
}

// Usage is the command line, such as "install <program>".
func (c *Command) Usage() string {
	s := c.Name
	for _, a := range c.Args {
		n := a.Name
		if a.Rest {
			n += "..."
		}
		if a.Optional {
			s += " [" + n + "]"
		} else {
			s += " <" + n + ">"
		}
	}
	return s
}

// Fill checks the words and puts them into the prompt.
func (c *Command) Fill(words []string) (string, error) {
	values := map[string]string{}
	for _, a := range c.Args {
		if len(words) == 0 {
			if !a.Optional {
				return "", errors.New(lang.F("%s is missing. Usage: noa %s", a.Name, c.Usage()))
			}
			values[a.Name] = ""
			continue
		}
		take := words[:1]
		if a.Rest {
			take = words
		}
		words = words[len(take):]
		for _, w := range take {
			if a.re != nil && !a.re.MatchString(w) {
				return "", errors.New(lang.F("%q is not a valid %s. Usage: noa %s", w, a.Name, c.Usage()))
			}
			if len(a.Choices) > 0 && !slices.Contains(a.Choices, w) {
				return "", errors.New(lang.F("%s must be one of: %s", a.Name, strings.Join(a.Choices, ", ")))
			}
		}
		values[a.Name] = strings.Join(take, " ")
	}
	if len(words) > 0 {
		return "", errors.New(lang.F("%q is too much. Usage: noa %s\nTo ask in your own words, put the sentence in quotes", strings.Join(words, " "), c.Usage()))
	}
	return placeholder.ReplaceAllStringFunc(c.Prompt, func(m string) string {
		return values[placeholder.FindStringSubmatch(m)[1]]
	}), nil
}

// Match decides whether the words call a command. A quoted sentence, or words
// that start with no command, are a request in the user's own words.
func Match(all map[string]*Command, words []string) (*Command, []string) {
	if len(words) == 0 {
		return nil, nil
	}
	if c := all[words[0]]; c != nil {
		return c, words[1:]
	}
	return nil, words
}
