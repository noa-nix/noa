package assist

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/noa-nix/noa/internal/agent"
	"github.com/noa-nix/noa/internal/nix"
	"github.com/noa-nix/noa/internal/release"
	"github.com/noa-nix/noa/internal/repo"
)

// runner answers nix commands without running them.
type runner func(line string) (string, error)

func (r runner) Run(_ context.Context, _ func(string), name string, args ...string) (string, error) {
	return r(name + " " + strings.Join(args, " "))
}

// lines is a runner whose output also goes line by line to the caller.
type lines func(line string) (string, error)

func (r lines) Run(_ context.Context, onLine func(string), name string, args ...string) (string, error) {
	out, err := r(name + " " + strings.Join(args, " "))
	if onLine != nil {
		for l := range strings.Lines(out) {
			onLine(strings.TrimSuffix(l, "\n"))
		}
	}
	return out, err
}

const token = "hunter2-very-secret"

func session(t *testing.T) *Session {
	t.Helper()
	root := t.TempDir()
	for name, text := range map[string]string{
		".gitattributes": "secrets/** filter=git-crypt\n",
		"secrets/a.nix":  "{ pw = \"" + token + "\"; enable = \"services\"; }\n",
		"host.nix":       "{ services.x = { }; }\n",
	} {
		p := filepath.Join(root, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o755), os.WriteFile(p, []byte(text), 0o644)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("secrets/a.nix", filepath.Join(root, "link.nix")); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.name=T", "-c", "user.email=t@example.invalid", "commit", "-qm", "x"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(string(out))
		}
	}
	s, err := New(root, "box", t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s.Run = runner(func(line string) (string, error) {
		switch {
		case strings.Contains(line, "nix eval ") && strings.Contains(line, "--raw"):
			data, err := os.ReadFile(filepath.Join(s.Copy.Dir, "host.nix"))
			if strings.Contains(string(data), "broken") {
				return "", errors.New("syntax error near " + token)
			}
			return "/nix/store/x.drv", err
		case strings.HasPrefix(line, "journalctl"):
			return "login with " + token + "\npassword=abcdefgh ok", nil
		}
		return "", nil
	})
	return s
}

func call(t *testing.T, s *Session, tool string, args map[string]string) (string, error) {
	t.Helper()
	for _, tl := range s.Tools(false) {
		if tl.Name == tool {
			return tl.Run(t.Context(), args)
		}
	}
	t.Fatal("no tool", tool)
	return "", nil
}

func TestToolsLeaveUncommittedFilesAlone(t *testing.T) {
	s := session(t)
	if err := os.WriteFile(filepath.Join(s.Repo.Root, "host.nix"), []byte("{ mine = 1; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := New(s.Repo.Root, "box", t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for tool, args := range map[string]map[string]string{
		"write_file":  {"path": "./host.nix", "content": "x"},
		"edit_file":   {"path": "host.nix", "old_text": "1", "new_text": "2"},
		"delete_file": {"path": "host.nix"},
	} {
		if _, err := call(t, s, tool, args); err == nil || !strings.Contains(err.Error(), "not committed") {
			t.Error(tool, err)
		}
	}
	if _, err := call(t, s, "read_file", map[string]string{"path": "host.nix"}); err != nil {
		t.Error(err)
	}
	if files, err := s.Copy.Changes(); err != nil || len(files) > 0 {
		t.Error(files, err)
	}
}

func TestToolsStayInside(t *testing.T) {
	s := session(t)
	for _, p := range []string{"../x", "/etc/passwd", "secrets/a.nix", "./secrets/../secrets/a.nix", "link.nix", "."} {
		if out, err := call(t, s, "read_file", map[string]string{"path": p}); err == nil {
			t.Errorf("read %s: %s", p, out)
		}
	}
	for _, p := range []string{"flake.lock", ".gitattributes", "sub/.gitattributes", ".git/config", "secrets/new.nix", "../x", "link.nix"} {
		if _, err := call(t, s, "write_file", map[string]string{"path": p, "content": "x"}); err == nil {
			t.Error("wrote", p)
		}
	}
	for _, tool := range []string{"list_files", "search_files"} {
		if out, _ := call(t, s, tool, map[string]string{"text": "e"}); strings.Contains(out, "secrets/a") || strings.Contains(out, token) {
			t.Error(tool, "shows encrypted files:", out)
		}
	}
	if _, err := call(t, s, "read_log", map[string]string{"unit": "--root=/x"}); err == nil {
		t.Error("an option was accepted as a service")
	}
	if _, err := call(t, s, "option_value", map[string]string{"option": "a; b"}); err == nil {
		t.Error("an expression was accepted as an option")
	}
}

func TestSecretsAreHidden(t *testing.T) {
	s := session(t)
	out, err := call(t, s, "read_log", map[string]string{"unit": "x.service"})
	if err != nil || strings.Contains(out, token) || strings.Contains(out, "abcdefgh") || !strings.Contains(out, "ok") {
		t.Error(out, err)
	}
	// Words that are also public must stay readable
	if s.redact("services") != "services" {
		t.Error("too much is hidden")
	}
}

func TestReadOnlyHasNoWritingTools(t *testing.T) {
	for _, tl := range session(t).Tools(true) {
		if strings.HasPrefix(tl.Name, "write") || strings.HasPrefix(tl.Name, "edit") || strings.HasPrefix(tl.Name, "delete") {
			t.Error(tl.Name)
		}
	}
}

// scripted plays one step per answer.
type scripted struct {
	t     *testing.T
	steps []func(r agent.Request) string
	n     int
}

func (*scripted) Name() string { return "scripted" }
func (*scripted) Paid() bool   { return false }
func (p *scripted) Answer(_ context.Context, r agent.Request) (string, error) {
	p.n++
	return p.steps[p.n-1](r), nil
}

func TestErrorsAreRepairedBeforeTheUserSeesThem(t *testing.T) {
	s := session(t)
	write := func(text string) func(agent.Request) string {
		return func(agent.Request) string {
			if _, err := call(t, s, "write_file", map[string]string{"path": "host.nix", "content": text}); err != nil {
				t.Error(err)
			}
			return "answer \x1b[31m" + text
		}
	}
	p := &scripted{t: t, steps: []func(agent.Request) string{write("broken"), func(r agent.Request) string {
		last := r.History[len(r.History)-1].Text
		if !strings.Contains(last, "syntax error") || strings.Contains(last, token) {
			t.Error("message to the AI:", last)
		}
		return write("fine")(r)
	}}}
	talk := &Talk{Session: s, Chain: &agent.Chain{Providers: []agent.Provider{p}}}
	answer, checked, err := talk.Say(t.Context(), "do it")
	if err != nil || checked == nil || answer != "answer [31mfine" || p.n != 2 {
		t.Errorf("%q %v %v %d", answer, checked, err, p.n)
	}
}

func TestAChangeThatDoesNotRepairTheBuildGoesBackToTheAI(t *testing.T) {
	s := session(t)
	write := func(text string) func(agent.Request) string {
		return func(agent.Request) string {
			if _, err := call(t, s, "write_file", map[string]string{"path": "host.nix", "content": text}); err != nil {
				t.Error(err)
			}
			return "answer " + text
		}
	}
	p := &scripted{t: t, steps: []func(agent.Request) string{write("same"), func(r agent.Request) string {
		if last := r.History[len(r.History)-1].Text; !strings.Contains(last, "still builds doc") {
			t.Error("message to the AI:", last)
		}
		return write("fine")(r)
	}}}
	talk := &Talk{Session: s, Chain: &agent.Chain{Providers: []agent.Provider{p}}}
	talk.Accept = func(c *Checked) error {
		if strings.Contains(string(c.Files[0].After), "same") {
			return errors.New("it still builds doc")
		}
		return nil
	}
	answer, checked, err := talk.Say(t.Context(), "repair it")
	if err != nil || checked == nil || answer != "answer fine" || p.n != 2 {
		t.Errorf("%q %v %v %d", answer, checked, err, p.n)
	}
	// It gives up like with an invalid configuration
	p = &scripted{t: t, steps: []func(agent.Request) string{write("same"), write("same "), write("same  ")}}
	talk.Chain = &agent.Chain{Providers: []agent.Provider{p}}
	if _, checked, err = talk.Say(t.Context(), "repair it"); err == nil || !strings.Contains(err.Error(), "still builds doc") || checked != nil || p.n != 3 {
		t.Errorf("%v %v %d", checked, err, p.n)
	}
}

func TestRank(t *testing.T) {
	names := []string{"syncthing-tray", "gnome-syncthing", "syncthing", "other"}
	got := best(names, 3, func(n string) int { return rank(n, "", "syncthing") })
	if strings.Join(got, " ") != "syncthing syncthing-tray gnome-syncthing" {
		t.Error(got)
	}
}

func TestCause(t *testing.T) {
	err := errors.New("nix eval: error:\n  … while evaluating\n  error: attribute 'x' missing")
	if got := Cause(err); got != "attribute 'x' missing" {
		t.Error(got)
	}
	if got := Cause(errors.New("a: error: b")); got != "a: error: b" {
		t.Error(got)
	}
}

func TestIsolatedHasNoNetwork(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	connect := []string{"bash", "-c", "exec 3<>/dev/tcp/127.0.0.1/" + port}
	if out, err := exec.Command(connect[0], connect[1:]...).CombinedOutput(); err != nil {
		t.Fatalf("the test itself cannot connect: %s", out)
	}
	works, err := isolated("true")
	if err != nil {
		t.Skip(err)
	}
	if out, err := exec.Command(works[0], works[1:]...).CombinedOutput(); err != nil {
		t.Skipf("bubblewrap does not work here: %s", out)
	}
	args, _ := isolated(connect...)
	if exec.Command(args[0], args[1:]...).Run() == nil {
		t.Error("there is a network")
	}
	args, _ = isolated("bash", "-c", "ls -A /run/nscd /run/systemd/resolve 2>/dev/null | grep -v :$ | grep .")
	if out, err := exec.Command(args[0], args[1:]...).Output(); err == nil {
		t.Errorf("names can be looked up through %s", out)
	}
}

func TestOnlyWhatTheAIWroteIsIsolated(t *testing.T) {
	s := session(t)
	var lines []string
	s.Run = runner(func(line string) (string, error) { lines = append(lines, line); return "", nil })
	for _, path := range []string{"flake.lock", "host.nix"} {
		lines = nil
		if _, err := s.eval(t.Context(), []repo.Change{{Path: path}}, "x"); err != nil {
			t.Skip(err)
		}
		last := lines[len(lines)-1]
		if got := strings.Contains(last, "--unshare-net") && strings.Contains(last, "allow-import-from-derivation false"); got != (path == "host.nix") {
			t.Error(path, last)
		}
	}
}

func TestDownloadsMustNotCarrySecrets(t *testing.T) {
	s := session(t)
	drv := func(text string) []string {
		p := filepath.Join(t.TempDir(), "x.drv")
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return []string{p}
	}
	if hosts, err := s.directDownloads(drv(`("outputHash","x"),("url","https://example.org/a")`)); err != nil || strings.Join(hosts, "") != "example.org" {
		t.Error(hosts, err)
	}
	if _, err := s.directDownloads(drv(`("outputHash","x"),("url","https://example.org/` + token + `")`)); err == nil {
		t.Error("a download with a secret was accepted")
	}
	if hosts, err := s.directDownloads(drv(`("pw","` + token + `")`)); err != nil || hosts != nil {
		t.Error("ordinary builds may use secrets:", hosts, err)
	}
}

type envRunner func(env []string, line string) (string, error)

func (r envRunner) Run(ctx context.Context, _ func(string), name string, args ...string) (string, error) {
	return r(nix.Env(ctx), name+" "+strings.Join(args, " "))
}

func TestTheGHLoginIsOnlyUsedIfAllowed(t *testing.T) {
	t.Setenv("NIX_CONFIG", "cores = 2")
	for _, allowed := range []bool{false, true} {
		s := session(t)
		if err := os.WriteFile(filepath.Join(s.Copy.Dir, "flake.lock"), []byte(`{"root":"r","nodes":{"r":{}}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		s.UseGH = allowed
		asked := false
		s.Run = envRunner(func(env []string, line string) (string, error) {
			all := strings.Join(env, " ")
			switch {
			case strings.HasPrefix(line, "gh "):
				asked = true
				return "tok\n", nil
			case strings.Contains(line, "tok"):
				t.Error("other users can see arguments: " + line)
			case strings.HasPrefix(line, "nix flake update"):
				if want := "NIX_CONFIG=cores = 2\nextra-access-tokens = github.com=tok"; allowed != (all == want) {
					t.Errorf("allowed %t: %q", allowed, all)
				}
			case all != "":
				t.Errorf("%s must not get %q", line, all)
			}
			return "", nil
		})
		if _, _, err := s.UpdateInputs(t.Context(), nil); err != nil {
			t.Fatal(err)
		}
		_, _ = s.Check(t.Context())
		if asked != allowed {
			t.Errorf("allowed %t, but gh was asked: %t", allowed, asked)
		}
	}
}

type lineRunner func(onLine func(string), args []string) error

func (r lineRunner) Run(_ context.Context, onLine func(string), _ string, args ...string) (string, error) {
	return "", r(onLine, args)
}

// Nix throws the whole update away if one source is a folder with changes.
func TestAFolderWithChangesDoesNotHideOtherUpdates(t *testing.T) {
	s := session(t)
	lock := func(rev string) []byte {
		return []byte(`{"root":"r","nodes":{"r":{"inputs":{"app":"a","nixpkgs":"n"}},
"a":{"original":{"type":"git","url":"file:///src/app"},"locked":{"rev":"1"}},"n":{"locked":{"rev":"` + rev + `"}}}}`)
	}
	file := filepath.Join(s.Copy.Dir, "flake.lock")
	if err := os.WriteFile(file, lock("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.Run = lineRunner(func(onLine func(string), args []string) error {
		if !slices.Contains(args, "--warn-dirty") {
			t.Error("the user may have turned the warning off")
		}
		if slices.Contains(args, "nixpkgs") && !slices.Contains(args, "app") {
			return os.WriteFile(file, lock("new"), 0o600)
		}
		onLine(`@nix {"action":"msg","level":1,"msg":"warning: not writing lock file of flake 'path:/x' because it has an unlocked input ('git+file:///src/app')"}`)
		return nil
	})
	moved, stale, err := s.UpdateInputs(t.Context(), nil)
	if err != nil || !strings.Contains(moved, "nixpkgs") || !slices.Equal(stale.Changed, []string{"app"}) {
		t.Errorf("%q %+v %v", moved, stale, err)
	}
}

const ownFile = `{ pkgs }: pkgs.buildGoModule rec {
  pname = "NAME";
  version = "1.0.0";
  src = pkgs.fetchFromGitHub {
    owner = "o";
    repo = "NAME";
    rev = "v${version}";
    hash = "sha256-kZvPtUuh2cRsQOOaUcC/ju3EcFsXFoM+BSmsNy6tC/g=";
  };
  vendorHash = "sha256-Rhu0Xa8K3X5oy7E8yx04+TJmGxGOQz1Y+yly0KsO6U0=";
}
`

// good builds, bad does not, and other is only on another computer.
func TestUpdatePackages(t *testing.T) {
	s := session(t)
	var all []*Own
	read := func(name string) string {
		data, err := os.ReadFile(filepath.Join(s.Copy.Dir, name+".nix"))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	for _, name := range []string{"good", "bad", "other"} {
		text := strings.ReplaceAll(ownFile, "NAME", name)
		if err := os.WriteFile(filepath.Join(s.Copy.Dir, name+".nix"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		all = append(all, &Own{Package: release.Parse(name+".nix", []byte(text)), New: "2.0.0"})
	}
	const real = "sha256-dbKK/HDwEtrFBoiLEeZd9eAIE4icrVGAhg7owDGlKQI="
	fake := regexp.MustCompile("vendorHash = \"(.*)\"")
	s.Run = ownRunner(func(onLine func(string), line string) (string, error) {
		switch {
		case strings.HasPrefix(line, "nix store prefetch-file"):
			return `{"hash":"` + real + `"}`, nil
		case strings.HasPrefix(line, "nix eval"):
			return "/nix/store/x.drv", nil
		case strings.HasPrefix(line, "nix-store -qR"):
			return "/nix/store/00000000000000000000000000000000-good-2.0.0.drv\n/nix/store/00000000000000000000000000000000-bad-2.0.0.drv\n", nil
		case strings.HasPrefix(line, "nix build"):
			name := "good"
			if strings.Contains(line, "bad") {
				name = "bad"
			}
			if h := fake.FindStringSubmatch(read(name))[1]; h != real {
				onLine(`@nix {"action":"msg","level":0,"msg":"error: hash mismatch in fixed-output derivation '/nix/store/x.drv':\n  specified: ` + h + `\n  got: ` + real + `"}`)
				return "", errors.New("mismatch")
			}
			if name == "bad" {
				return "", errors.New("does not compile")
			}
		}
		return "", nil
	})
	if err := s.UpdatePackages(t.Context(), all, func(*Own) *nix.Tracker { return nix.NewTracker() }); err != nil {
		t.Fatal(err)
	}
	if !all[0].Updated || all[1].Updated || all[1].Failed == "" || !all[2].Unused {
		t.Errorf("%+v %+v %+v", all[0], all[1], all[2])
	}
	if g := read("good"); !strings.Contains(g, "2.0.0") || strings.Count(g, real) != 2 {
		t.Error(g)
	}
	for _, name := range []string{"bad", "other"} {
		if read(name) != strings.ReplaceAll(ownFile, "NAME", name) {
			t.Errorf("%s was not put back:\n%s", name, read(name))
		}
	}
	change := []repo.Change{{Path: "good.nix", After: []byte(read("good"))}}
	if !s.byNOA(change) {
		t.Error("noa made this change itself")
	}
	change[0].After = append(change[0].After, '#')
	if s.byNOA(change) {
		t.Error("somebody else changed the file afterwards")
	}
}

type ownRunner func(onLine func(string), line string) (string, error)

func (r ownRunner) Run(_ context.Context, onLine func(string), name string, args ...string) (string, error) {
	return r(onLine, name+" "+strings.Join(args, " "))
}

func TestTheListOfSettingsIsMadeOnce(t *testing.T) {
	out := t.TempDir()
	dir := filepath.Join(out, "share/doc/nixos")
	list := `{"nix.gc.automatic":{"type":"boolean","description":"Clean up automatically.","default":{"text":"false"}}}`
	if err := errors.Join(os.MkdirAll(dir, 0o700), os.WriteFile(filepath.Join(dir, "options.json"), []byte(list), 0o600)); err != nil {
		t.Fatal(err)
	}
	cache, builds := t.TempDir(), 0
	search := func(lock string) string {
		s := session(t)
		s.Cache = cache
		s.Run = runner(func(string) (string, error) { builds++; return out, nil })
		if err := os.WriteFile(filepath.Join(s.base, "flake.lock"), []byte(lock), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := s.searchOptions(context.Background(), map[string]string{"query": "nix.gc.automatic"})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	first := search("one")
	if second := search("one"); second != first || builds != 1 || !strings.Contains(first, "Clean up") {
		t.Errorf("%d builds, %q, %q", builds, first, second)
	}
	if search("two"); builds != 2 {
		t.Errorf("%d builds after an update", builds)
	}
}

// Some inputs may only be reachable from another computer with the same flake.
func TestOnlyTheChosenInputsAreFetched(t *testing.T) {
	if _, err := exec.LookPath("nix"); err != nil {
		t.Skip("needs Nix")
	}
	dir := t.TempDir()
	put := func(name, text string) {
		p := filepath.Join(dir, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o700), os.WriteFile(p, []byte(text), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	put("deep/flake.nix", `{ outputs = _: { }; }`)
	put("good/flake.nix", `{ inputs.deep.url = "path:`+dir+`/deep"; outputs = _: { }; }`)
	put("gone/flake.nix", `{ outputs = _: { }; }`)
	put("main/flake.nix", `{ inputs.good.url = "path:`+dir+`/good"; inputs.gone.url = "path:`+dir+`/gone"; outputs = _: { }; }`)
	flake := "path:" + dir + "/main"
	if _, err := (nix.Exec{}).Run(t.Context(), nil, "nix", "flake", "lock", flake); err != nil {
		t.Skip("Nix does not work here: ", err)
	}
	put("gone/flake.nix", `{ outputs = _: { changed = true; }; }`) // no longer what the lock says
	eval := func(inputs ...string) (string, error) {
		return nix.Exec{}.Run(t.Context(), nil, "nix", "eval", "--json", "--impure", "--expr", fetchExpr(flake, inputs))
	}
	if out, err := eval("good"); err != nil || strings.Count(out, "/nix/store/") != 2 {
		t.Errorf("%s %v", out, err)
	}
}

func TestOnlyCredentialsAreHidden(t *testing.T) {
	s := &Session{}
	for text, want := range map[string]string{
		"If your password contains `y`, a token expires or the secret service fails": "",
		`password = "abcdef"`:             `password = "[hidden]"`,
		"api_key:abcdef":                  "api_key:[hidden]",
		"login with password hunter22 ok": "login with password [hidden] ok",
		"the password token=abcdef":       "the password token=[hidden]",
		"Authorization: Bearer abcdefgh":  "Authorization: Bearer [hidden]",
	} {
		if want == "" {
			want = text
		}
		if got := s.redact(text); got != want {
			t.Errorf("%q: %q", text, got)
		}
	}
}

func TestFindPrograms(t *testing.T) {
	s := session(t)
	s.Run = runner(func(line string) (string, error) {
		return `{"legacyPackages.x.vlc":{"version":"3","description":"Media player"},"legacyPackages.x.mpv":{"version":"1","description":"Another media player"},"legacyPackages.x.htop":{"version":"2","description":"Process viewer"}}`, nil
	})
	if err := os.WriteFile(filepath.Join(s.base, "flake.lock"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	found, total, err := s.FindPrograms(t.Context(), "Media Player", 1)
	if err != nil || total != 2 || len(found) != 1 || found[0].Name != "mpv" || found[0].Installed {
		t.Errorf("%+v %d %v", found, total, err)
	}
	if _, total, err := s.FindPrograms(t.Context(), "nothing like it", 5); err != nil || total != 0 {
		t.Error(total, err)
	}
}

func TestProgramsThatPeopleUseComeFirst(t *testing.T) {
	all := []pkg{
		{Attr: "aaa-player", Description: "Video player"},
		{Attr: "gparted", Description: "Graphical disk partitioning tool"},
		{Attr: "haskellPackages.vlc", Description: "Media player"},
		{Attr: "kdePackages.k3b", Description: "CD/DVD burning application"},
		{Attr: "libvlc", Description: "Media player library"},
		{Attr: "vlc", Description: "Cross-platform media player and streaming server"},
		{Attr: "vlc-bin", Description: "Cross-platform media player and streaming server"},
	}
	for words, want := range map[string]string{
		"video player":             "vlc aaa-player vlc-bin libvlc haskellPackages.vlc",
		"VLC":                      "vlc vlc-bin haskellPackages.vlc libvlc",
		"haskell vlc":              "haskellPackages.vlc",
		"player library":           "libvlc",
		"partition editor":         "gparted", // without "editor"
		"a program to burn cds":    "kdePackages.k3b",
		"a program":                "",
		"":                         "",
		"video player for haskell": "haskellPackages.vlc",
	} {
		var got []string
		for _, p := range fitting(all, 10, words) {
			got = append(got, p.Attr)
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%q: %v", words, got)
		}
	}
	if len(popular()) < 3000 || popular()["vlc"] < 10 {
		t.Error("popular.txt was not read")
	}
}

// waiting is a runner whose evaluations take until they are allowed to end.
type waiting struct {
	runner
	started chan string
	finish  chan struct{}
}

func (w waiting) Run(ctx context.Context, onLine func(string), name string, args ...string) (string, error) {
	line := strings.Join(args, " ")
	if !strings.Contains(line, "toplevel.drvPath") {
		return w.runner.Run(ctx, onLine, name, args...)
	}
	w.started <- line
	select {
	case <-w.finish:
		return "/nix/store/x.drv", nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func TestTheCheckStartsWithTheEdit(t *testing.T) {
	s := session(t)
	w := waiting{s.Run.(runner), make(chan string, 9), make(chan struct{})}
	s.Run = w
	write := func(text string) {
		if _, err := call(t, s, "write_file", map[string]string{"path": "host.nix", "content": text}); err != nil {
			t.Fatal(err)
		}
	}
	write("one")
	first := <-w.started
	if !strings.Contains(first, "--unshare-net") {
		t.Error("the AI's files are evaluated with a network:", first)
	}
	write("two") // ends the first one, or this would hang
	<-w.started
	close(w.finish)
	c, err := s.Check(t.Context())
	if err != nil || c.Drv != "/nix/store/x.drv" || string(c.Files[0].After) != "two" {
		t.Errorf("%+v %v", c, err)
	}
	if n := len(w.started); n != 0 {
		t.Errorf("evaluated %d times more than needed", n)
	}
	w.finish = make(chan struct{})
	s.Run = w
	write("three")
	<-w.started
	s.Close() // must not wait for the evaluation
}

// What an update brings must not depend on whether it was downloaded before.
func TestAFinishedSystemIsComparedCompletely(t *testing.T) {
	s := session(t)
	const h = "/nix/store/00000000000000000000000000000000-"
	eval := s.Run
	s.Run = runner(func(line string) (string, error) {
		switch line {
		case "nix-store -qR /run/current-system":
			return h + "firefox-1.0\n" + h + "vlc-3.0", nil
		case "nix-store -q --outputs /nix/store/x.drv":
			return h + "next\n", nil
		case "nix-store -qR " + h + "next":
			return h + "firefox-2.0\n" + strings.Replace(h, "0", "1", 1) + "vlc-3.0", nil
		}
		return eval.(runner)(line)
	})
	if _, err := call(t, s, "write_file", map[string]string{"path": "host.nix", "content": "new"}); err != nil {
		t.Fatal(err)
	}
	c, err := s.Check(t.Context())
	if err != nil || !c.Exact || len(c.Updates) != 1 || c.Updates[0].To != "2.0" || strings.Join(c.Again, " ") != "vlc" {
		t.Errorf("%+v %v", c, err)
	}
}

// A repair after a failed build must not hide what the update brings, which
// is downloaded by then and so no longer in the plan.
func TestARepairKeepsWhatWasDownloaded(t *testing.T) {
	s := session(t)
	const h = "/nix/store/00000000000000000000000000000000-"
	fetch := "these paths will be fetched (1.0 MiB download, 2.0 MiB unpacked):\n  "
	plan := fetch + h + "firefox-2.0\n  " + h + "vlc-4.0\n  " + h + "python3-3.14.11-doc\n"
	eval := s.Run
	s.Run = lines(func(line string) (string, error) {
		switch {
		case line == "nix-store -qR /run/current-system":
			return h + "firefox-1.0\n" + h + "vlc-3.0\n" + h + "python3-3.14.10-doc", nil
		case strings.HasPrefix(line, "nix build --dry-run"):
			return plan, nil
		}
		return eval.(runner)(line)
	})
	check := func(content string) []nix.Change {
		t.Helper()
		if _, err := call(t, s, "write_file", map[string]string{"path": "host.nix", "content": content}); err != nil {
			t.Fatal(err)
		}
		c, err := s.Check(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return c.Updates
	}
	if u := check("update"); len(u) != 3 {
		t.Fatalf("%+v", u)
	}
	// firefox and vlc came before the build failed; the repair drops the manual of Python
	plan = fetch + h + "python3-3.14.11\n"
	u := check("repaired")
	var names []string
	for _, c := range u {
		names = append(names, c.Name+" "+c.To)
	}
	slices.Sort(names)
	if strings.Join(names, ", ") != "firefox 2.0, python3 3.14.11, vlc 4.0" {
		t.Error(names)
	}
}

func TestLookUp(t *testing.T) {
	s := session(t)
	s.index = []pkg{{Attr: "vlc", Description: "Media player " + token}, {Attr: "htop", Description: "Process viewer"}}
	s.options = map[string]option{"programs.vlc.enable": {Description: "VLC"}, "programs.vlc.package": {}, "services.x.enable": {}}
	out := s.LookUp(t.Context(), []string{"and", "vlc", "x", "services"})
	for _, want := range []string{"Packages for vlc", "programs.vlc.enable", "host.nix:1"} {
		if !strings.Contains(out, want) {
			t.Error("missing:", want)
		}
	}
	for _, not := range []string{token, "htop", "secrets/", "programs.vlc.package", "for and"} {
		if strings.Contains(out, not) {
			t.Error("contains", not)
		}
	}
}

func TestAReportSurvivesOneFailure(t *testing.T) {
	s := session(t)
	s.Run = runner(func(line string) (string, error) {
		if strings.HasPrefix(line, "df") { // it fails if it cannot read one of the disks
			return "/boot 100%", errors.New("df: /mnt: denied")
		}
		return "", errors.New("lsblk: broken")
	})
	out, err := call(t, s, "system_report", map[string]string{"topic": "disks"})
	if err != nil || !strings.Contains(out, "/boot 100%") || !strings.Contains(out, "/mnt: denied") || !strings.Contains(out, "lsblk: broken") {
		t.Errorf("%q %v", out, err)
	}
	if out, err := call(t, s, "system_report", map[string]string{"topic": "memory"}); err == nil {
		t.Errorf("nothing could be read: %q", out)
	}
}
