package assist

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"crypto/sha256"

	"github.com/noa-nix/noa/internal/agent"
	"github.com/noa-nix/noa/internal/lang"
	"github.com/noa-nix/noa/internal/repo"
)

const maxOutput = 24 << 10

func clip(s string) string {
	if len(s) <= maxOutput {
		return s
	}
	return strings.ToValidUTF8(s[:maxOutput/2], "") + "\n[... shortened ...]\n" + strings.ToValidUTF8(s[len(s)-maxOutput/2:], "")
}

// Tools returns what the AI may do. There is no shell and no network access.
func (s *Session) Tools(readOnly bool) []agent.Tool {
	path := agent.Param{Name: "path", Description: "File path relative to the configuration, such as hosts/common/default.nix"}
	query := agent.Param{Name: "query", Description: "One to three English words; all of them must match"}
	tools := []agent.Tool{
		{Name: "list_files", Description: "List the files of the configuration.", Run: s.listFiles},
		{Name: "read_file", Description: "Read a file of the configuration.", Params: []agent.Param{path}, Run: s.readFile},
		{Name: "search_files", Description: "Find lines in the configuration that contain a text, ignoring case.",
			Params: []agent.Param{{Name: "text", Description: "Text to look for"}}, Run: s.searchFiles},
		{Name: "search_packages", Description: "Search the packages available to this system by name and description.", Params: []agent.Param{query}, Run: s.searchPackages},
		{Name: "search_options", Description: "Search NixOS options. An exact option name returns its full description.", Params: []agent.Param{query}, Run: s.searchOptions},
		{Name: "option_value", Description: "Read the current value of an option in this configuration.",
			Params: []agent.Param{{Name: "option", Description: "Such as services.openssh.enable"}}, Run: s.optionValue},
		{Name: "system_report", Description: "Look at the running system.",
			Params: []agent.Param{{Name: "topic", Description: "One of: " + strings.Join(topics(), ", ")}}, Run: s.report},
		{Name: "read_log", Description: "Read the latest log lines of a service since boot.",
			Params: []agent.Param{{Name: "unit", Description: "Such as sshd.service, or user:pipewire.service for a user service"}}, Run: s.readLog},
	}
	if !readOnly {
		tools = append(tools,
			agent.Tool{Name: "edit_file", Description: "Replace a text that occurs exactly once in a file.",
				Params: []agent.Param{path, {Name: "old_text", Description: "Exact text to replace"}, {Name: "new_text", Description: "New text"}}, Run: s.editFile},
			agent.Tool{Name: "write_file", Description: "Create a file or replace it completely.",
				Params: []agent.Param{path, {Name: "content", Description: "The whole content"}}, Run: s.writeFile},
			agent.Tool{Name: "delete_file", Description: "Delete a file.", Params: []agent.Param{path}, Run: s.deleteFile},
			agent.Tool{Name: "check", Description: "See what the changed configuration would build and update. noa checks every change itself after your answer, so call this only if your answer depends on the result. Can take a minute.", Run: s.checkTool},
		)
	}
	for i := range tools {
		run := tools[i].Run
		tools[i].Run = func(ctx context.Context, a map[string]string) (string, error) {
			out, err := run(ctx, a)
			if err != nil {
				return "", errors.New(clip(s.redact(err.Error())))
			}
			return clip(s.redact(cmp.Or(out, "(nothing)"))), nil
		}
	}
	return tools
}

// resolve turns a path from the AI into a path in the copy.
func (s *Session) resolve(path string, change bool) (string, error) {
	path = filepath.Clean(path)
	if !filepath.IsLocal(path) || path == "." {
		return "", errors.New("the path must stay inside the configuration")
	}
	if s.Repo.Protected(path) {
		return "", fmt.Errorf("%s is encrypted; you can neither read nor change it", path)
	}
	if change && (path == s.Repo.Lock() || filepath.Base(path) == ".gitattributes" || strings.HasPrefix(path, ".git/")) {
		return "", fmt.Errorf("%s cannot be changed", path)
	}
	// A link could lead to an encrypted file or out of the copy
	p := s.Copy.Dir
	for part := range strings.SplitSeq(path, "/") {
		p = filepath.Join(p, part)
		if info, err := os.Lstat(p); err == nil && info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("%s is a link", path)
		}
	}
	return p, nil
}

func (s *Session) files() ([]string, error) {
	var out []string
	err := filepath.WalkDir(s.Copy.Dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		rel, err := filepath.Rel(s.Copy.Dir, p)
		if err == nil && !s.Repo.Protected(rel) {
			out = append(out, rel)
		}
		return err
	})
	return out, err
}

func (s *Session) listFiles(context.Context, map[string]string) (string, error) {
	s.Notify(lang.T("Looking at your configuration"))
	f, err := s.files()
	return strings.Join(f, "\n"), err
}

func (s *Session) readFile(_ context.Context, a map[string]string) (string, error) {
	p, err := s.resolve(a["path"], false)
	if err != nil {
		return "", err
	}
	s.Notify(lang.F("Reading %s", a["path"]))
	data, err := os.ReadFile(p)
	if err != nil {
		return "", fmt.Errorf("%s does not exist or cannot be read", a["path"])
	}
	return string(data), nil
}

func (s *Session) searchFiles(_ context.Context, a map[string]string) (string, error) {
	s.Notify(lang.T("Looking at your configuration"))
	names, err := s.files()
	if err != nil {
		return "", err
	}
	var out []string
	for _, n := range names {
		data, err := os.ReadFile(filepath.Join(s.Copy.Dir, n))
		if err != nil {
			return "", err
		}
		i := 0
		for line := range strings.Lines(string(data)) {
			i++
			if strings.Contains(strings.ToLower(line), strings.ToLower(a["text"])) {
				out = append(out, fmt.Sprintf("%s:%d: %.200s", n, i, strings.TrimSpace(line)))
			}
		}
	}
	return strings.Join(out[:min(len(out), 100)], "\n"), nil
}

// editable resolves a file that the AI wants to change. It hears right away if
// noa could not save the result.
func (s *Session) editable(path string) (string, error) {
	p, err := s.resolve(path, true)
	if err != nil {
		return "", err
	}
	var mine *repo.Uncommitted
	if err := s.Copy.Committed(filepath.Clean(path)); errors.As(err, &mine) {
		return "", fmt.Errorf("%s has changes of the user that are not committed in Git, so noa cannot save a change to it. "+
			"Use another file that fits. If only this one does, or if these changes are what breaks the configuration, change nothing and tell the user in one sentence which file they have to commit or correct first", path)
	} else if err != nil {
		return "", err
	}
	return p, nil
}

func (s *Session) editFile(ctx context.Context, a map[string]string) (string, error) {
	p, err := s.editable(a["path"])
	if err != nil {
		return "", err
	}
	return "done", s.change(ctx, func() error {
		data, err := os.ReadFile(p)
		if err != nil {
			return fmt.Errorf("%s does not exist", a["path"])
		}
		if n := strings.Count(string(data), a["old_text"]); a["old_text"] == "" || n != 1 {
			return fmt.Errorf("old_text occurs %d times, it must occur exactly once", n)
		}
		s.Notify(lang.F("Changing %s", a["path"]))
		return os.WriteFile(p, []byte(strings.Replace(string(data), a["old_text"], a["new_text"], 1)), 0o600)
	})
}

func (s *Session) writeFile(ctx context.Context, a map[string]string) (string, error) {
	p, err := s.editable(a["path"])
	if err != nil {
		return "", err
	}
	s.Notify(lang.F("Writing %s", a["path"]))
	return "done", s.change(ctx, func() error {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			return err
		}
		return os.WriteFile(p, []byte(a["content"]), 0o600)
	})
}

func (s *Session) deleteFile(ctx context.Context, a map[string]string) (string, error) {
	p, err := s.editable(a["path"])
	if err != nil {
		return "", err
	}
	s.Notify(lang.F("Removing %s", a["path"]))
	return "done", s.change(ctx, func() error { return os.Remove(p) })
}

func (s *Session) checkTool(ctx context.Context, _ map[string]string) (string, error) {
	c, err := s.Check(ctx)
	if err != nil {
		return "", err
	}
	return "The configuration is valid.\n" + c.Describe(60), nil
}

// Describe lists the facts of a checked configuration.
func (c *Checked) Describe(limit int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d files changed, %d packages to build, %d to download (%.0f MB)\n",
		len(c.Files), len(c.Plan.Build), len(c.Plan.Fetch), float64(c.Plan.Download)/1e6)
	for i, u := range c.Updates {
		if i == limit {
			fmt.Fprintf(&b, "and %d more updates\n", len(c.Updates)-limit)
			break
		}
		fmt.Fprintf(&b, "%s %s -> %s\n", u.Name, u.From, u.To)
	}
	return b.String()
}

type pkg struct {
	Attr        string `json:"attr"`
	Version     string `json:"version"`
	Description string `json:"description"`
}

// kept reads a list that belongs to the versions in flake.lock from the cache,
// or makes it, which takes a while.
func kept[T any](ctx context.Context, s *Session, name, what string, make func() (T, error)) (T, error) {
	var list T
	lock, err := os.ReadFile(filepath.Join(s.base, s.Repo.Lock()))
	if err != nil {
		return list, err
	}
	file := filepath.Join(s.Cache, fmt.Sprintf("%s-%x.json", name, sha256.Sum256(lock)))
	if data, err := os.ReadFile(file); err == nil && json.Unmarshal(data, &list) == nil {
		return list, nil
	}
	if ctx.Value(quiet{}) == nil {
		s.Notify(lang.F("Listing all available %s (once after each update)", lang.T(what)))
	}
	if list, err = make(); err != nil {
		return list, err
	}
	data, err := json.Marshal(list)
	if err != nil {
		return list, err
	}
	old, _ := filepath.Glob(filepath.Join(s.Cache, name+"-*.json"))
	if err := errors.Join(os.MkdirAll(s.Cache, 0o700), os.WriteFile(file, data, 0o600)); err != nil {
		return list, nil // only the next search is slower
	}
	for _, f := range old {
		_ = os.Remove(f)
	}
	return list, nil
}

// packages returns the package index. Building it takes most of a minute, so
// it is kept until the inputs change.
func (s *Session) packages(ctx context.Context) ([]pkg, error) {
	s.listing.index.Lock()
	defer s.listing.index.Unlock()
	if s.index != nil {
		return s.index, nil
	}
	index, err := kept(ctx, s, "packages", lang.N("programs"), func() ([]pkg, error) {
		out, err := s.Run.Run(ctx, nil, "nix", "search", "--json", "--inputs-from", s.Repo.Flake(s.base), "nixpkgs", "^")
		if err != nil {
			return nil, err
		}
		raw := map[string]pkg{}
		if err := json.Unmarshal([]byte(out), &raw); err != nil {
			return nil, err
		}
		var index []pkg
		for attr, p := range raw {
			if parts := strings.SplitN(attr, ".", 3); len(parts) == 3 {
				p.Attr = parts[2]
				index = append(index, p)
			}
		}
		slices.SortFunc(index, func(a, b pkg) int { return strings.Compare(a.Attr, b.Attr) })
		return index, nil
	})
	if err == nil {
		s.index = index
	}
	return index, err
}

// rank scores a match, lower is better; -1 means no match.
func rank(name, description, query string) int {
	name, description, query = strings.ToLower(name), strings.ToLower(description), strings.ToLower(strings.TrimSpace(query))
	words := strings.Fields(query)
	inName := true
	for _, w := range words {
		if !strings.Contains(name, w) {
			inName = false
			if !strings.Contains(description, w) {
				return -1
			}
		}
	}
	switch {
	case len(words) == 0:
		return -1
	case name == query:
		return 0
	case strings.HasPrefix(name, words[0]) && inName:
		return 1000 + len(name)
	case inName:
		return 2000 + len(name)
	}
	return 3000 + len(name)
}

// best returns the best matches in order.
func best[T any](items []T, limit int, score func(T) int) []T {
	type hit struct {
		item  T
		score int
	}
	var hits []hit
	for _, it := range items {
		if r := score(it); r >= 0 {
			hits = append(hits, hit{it, r})
		}
	}
	slices.SortStableFunc(hits, func(a, b hit) int { return cmp.Compare(a.score, b.score) })
	var out []T
	for _, h := range hits[:min(len(hits), limit)] {
		out = append(out, h.item)
	}
	return out
}

type option struct {
	Name        string          `json:"-"`
	Type        string          `json:"type"`
	Description string          `json:"description"`
	Default     json.RawMessage `json:"default"`
	Example     json.RawMessage `json:"example"`
}

// allOptions returns the settings of NixOS by name.
func (s *Session) allOptions(ctx context.Context) (map[string]option, error) {
	s.listing.options.Lock()
	defer s.listing.options.Unlock()
	if s.options != nil {
		return s.options, nil
	}
	options, err := kept(ctx, s, "options", lang.N("settings"), func() (map[string]option, error) {
		out, err := s.Run.Run(ctx, nil, "nix", "build", "--no-link", "--print-out-paths", "--no-write-lock-file", s.attr(s.base, "system.build.manual.optionsJSON"))
		if err != nil {
			return nil, err
		}
		data, err := os.ReadFile(filepath.Join(strings.TrimSpace(out), "share/doc/nixos/options.json"))
		if err != nil {
			return nil, err
		}
		all := map[string]option{}
		err = json.Unmarshal(data, &all)
		return all, err
	})
	if err == nil {
		s.options = options
	}
	return options, err
}

func (s *Session) searchOptions(ctx context.Context, a map[string]string) (string, error) {
	s.Notify(lang.F("Searching settings: %s", a["query"]))
	all, err := s.allOptions(ctx)
	if err != nil {
		return "", err
	}
	s.Notify(lang.F("Searching settings: %s", a["query"]))
	if o, ok := all[strings.TrimSpace(a["query"])]; ok {
		return fmt.Sprintf("%s\ntype: %s\ndefault: %s\nexample: %s\n%s", a["query"], o.Type, o.Default, o.Example, o.Description), nil
	}
	var list []option
	for n, o := range all {
		o.Name = n
		list = append(list, o)
	}
	slices.SortFunc(list, func(a, b option) int { return strings.Compare(a.Name, b.Name) })
	var b strings.Builder
	for _, o := range best(list, 30, func(o option) int { return rank(o.Name, o.Description, a["query"]) }) {
		fmt.Fprintf(&b, "%s (%s): %.150s\n", o.Name, o.Type, strings.ReplaceAll(o.Description, "\n", " "))
	}
	return b.String(), nil
}

var optionName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_'-]*(\.([A-Za-z0-9_][A-Za-z0-9_'-]*|"[A-Za-z0-9_@:/. -]+"))*$`)

func (s *Session) optionValue(ctx context.Context, a map[string]string) (string, error) {
	if !optionName.MatchString(a["option"]) {
		return "", errors.New("that is not an option name")
	}
	s.Notify(lang.T("Looking at your configuration"))
	files, err := s.Copy.Changes()
	if err != nil {
		return "", err
	}
	return s.eval(ctx, files, s.attr(s.Copy.Dir, a["option"]), "--json")
}
