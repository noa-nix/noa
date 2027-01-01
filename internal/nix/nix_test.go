package nix

import (
	"context"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

const h = "/nix/store/0123456789abcdfghijklmnpqrsvwxyz-"

func TestSplitName(t *testing.T) {
	for in, want := range map[string][2]string{
		"kargo-1.12.10":                {"kargo", "1.12.10"},
		"openvpn3-indicator-1.1.0":     {"openvpn3-indicator", "1.1.0"},
		"python3-3.14.11-env":          {"python3", "3.14.11"}, // python3.withPackages
		"curl-8.24.0-bin":              {"curl", "8.24.0"},
		"linux-firmware-20261224-zstd": {"linux-firmware", "20261224"},
		"python3.14-requests-2.3":      {"python3.14-requests", "2.3"},
		"unit-sshd.service":            {"unit-sshd.service", ""},
		"etc-99-local.conf":            {"etc-99-local.conf", ""},
		"system-path":                  {"system-path", ""},
		"foo-1.0-unstable-2026-01-02":  {"foo", "1.0-unstable-2026-01-02"},
	} {
		if p, v := SplitName(in); p != want[0] || v != want[1] {
			t.Errorf("SplitName(%q) = %q, %q", in, p, v)
		}
	}
}

func TestCompareVersions(t *testing.T) {
	for _, c := range []struct{ lo, hi string }{
		{"3.9", "3.10"}, {"2.12", "2.12.2"}, {"1.13.0-rc.1", "1.13.0"}, {"1.12.10", "1.13.0-rc.1"},
		{"20261124", "20261224"}, {"1.9", "2.0.0-alpha.1"},
	} {
		if CompareVersions(c.lo, c.hi) >= 0 || CompareVersions(c.hi, c.lo) <= 0 || CompareVersions(c.lo, c.lo) != 0 {
			t.Errorf("want %s < %s", c.lo, c.hi)
		}
	}
}

func TestCompare(t *testing.T) {
	old := []string{h + "libcerf-3.9", h + "curl-8.0", h + "curl-8.0-bin", h + "glibc-2.44", h + "app-1.0", h + "nixos-system-box-26.05"}
	next := []string{h + "libcerf-3.10", h + "curl-8.0", h + "glibc-2.44", h + "app-1.1", h + "gcc-16", h + "nixos-system-box-26.11"}
	want := []Change{{Name: "app", From: "1.0", To: "1.1", Direct: true}, {Name: "libcerf", From: "3.9", To: "3.10"}}
	if got := Compare(old, next, []string{h + "app-1.0"}, false); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v", got)
	}
	// Of several versions, one that goes away is no downgrade of another
	if got := Compare([]string{h + "ssl-3.5", h + "ssl-3.6", h + "ssl-4.0"}, []string{h + "ssl-3.5.1", h + "ssl-4.0"}, nil, false); len(got) != 0 {
		t.Errorf("several versions: %+v", got)
	}
	if got := Compare([]string{h + "a-2"}, []string{h + "a-1"}, nil, false); len(got) != 1 {
		t.Errorf("a real downgrade: %+v", got)
	}
	// A partial list must not report an older build dependency as a downgrade
	if got := Compare([]string{h + "go-1.27"}, []string{h + "go-1.24.drv"}, nil, true); len(got) != 0 {
		t.Errorf("downgrade from partial list: %+v", got)
	}
}

func TestAgain(t *testing.T) {
	old := []string{h + "app-1.0", h + "curl-8.0", h + "etc", h + "dbus-1", h + "nixos-system-box-26.05"}
	next := []string{h + "dbus-1", h + "app-1.0.drv", h + "curl-8.1.drv", h + "gcc-16.drv", h + "etc.drv", h + "nixos-system-box-26.11.drv"}
	if got := Again(old, next); !reflect.DeepEqual(got, []string{"app"}) {
		t.Errorf("got %v", got)
	}
}

func TestParsePlan(t *testing.T) {
	p := ParsePlan(`warning: Git tree is dirty
these 2 derivations will be built:
  ` + h + `a-1.drv
  ` + h + `b-1.drv
these 1 paths will be fetched (1.5 GiB download, 6.0 GiB unpacked):
  ` + h + `c-1
`)
	if len(p.Build) != 2 || len(p.Fetch) != 1 || p.Download != 3<<29 {
		t.Errorf("got %+v", p)
	}
	if p := ParsePlan("this path will be fetched (12.0 KiB download, 1 MiB unpacked):\n  " + h + "c-1\n"); p.Download != 12<<10 || len(p.Fetch) != 1 {
		t.Errorf("singular form: %+v", p)
	}
}

func TestTracker(t *testing.T) {
	tr := NewTracker()
	for l := range strings.Lines(`@nix {"action":"start","id":1,"type":104}
@nix {"action":"start","id":2,"type":103}
@nix {"action":"start","id":3,"type":105,"fields":["` + h + `x-1.2.drv","",1,1]}
@nix {"action":"start","id":4,"type":100,"fields":["` + h + `y-3","https://c","local"]}
@nix {"action":"start","id":5,"type":101,"fields":["https://c/nar/abc.nar.xz"]}
@nix {"action":"start","id":6,"type":101,"fields":["https://c/abc.narinfo"]}
@nix {"action":"result","id":5,"type":105,"fields":[100,400,0,0]}
@nix {"action":"result","id":1,"type":105,"fields":[7,9,1,0]}
@nix {"action":"result","id":3,"type":101,"fields":["\u001b[31mboom\u001b[0m"]}
not json
`) {
		tr.Line(strings.TrimRight(l, "\n"))
	}
	p := tr.Snapshot()
	if p.Built != 7 || p.Bytes != 100 || len(p.Active) != 2 {
		t.Fatalf("got %+v", p)
	}
	tr.Line(`@nix {"action":"stop","id":5}`)
	if got := tr.Snapshot().Bytes; got != 100 {
		t.Errorf("finished downloads must still count, got %d", got)
	}
	tr.Line(`@nix {"action":"msg","level":0,"msg":"error: Cannot build '` + h + `x-1.2.drv'.\n       Reason: builder failed with exit code 3."}`)
	tr.Line(`@nix {"action":"msg","level":0,"msg":"error: Cannot build '` + h + `top-1.drv'.\n       Reason: 1 dependency failed.\n"}`)
	if len(tr.Failures) != 1 || tr.Failures[0].Log[0] != "boom" {
		t.Errorf("failures: %+v", tr.Failures)
	}
	tr.Line(`@nix {"action":"msg","level":0,"msg":"error: hash mismatch in fixed-output derivation '` + h + `x-go-modules.drv':\n  specified: sha256-AAA=\n     got:    sha256-BBB="}`)
	if f := tr.Failures[len(tr.Failures)-1]; f.Hash == nil || f.Hash.Got != "sha256-BBB=" {
		t.Errorf("mismatch: %+v", f)
	}
}

func TestCompareLocks(t *testing.T) {
	lock := func(rev string, at string) []byte {
		return []byte(`{"root":"root","nodes":{"root":{"inputs":{"nixpkgs":"n","hm":"h","f":["nixpkgs"]}},
"n":{"locked":{"rev":"` + rev + `","lastModified":` + at + `}},"h":{"locked":{"rev":"same","lastModified":1}}}}`)
	}
	c, total, err := CompareLocks(lock("a", "0"), lock("b", "345600"))
	if err != nil || total != 2 || len(c) != 1 || c[0].String() != "nixpkgs +4 days" {
		t.Errorf("got %v %d %v", c, total, err)
	}
}

func TestTrackerNoticesUnansweredSources(t *testing.T) {
	tr := NewTracker()
	for _, msg := range []string{
		"\\u001b[35;1mwarning:\\u001b[0m unable to download '\\u001b[35;1mhttps://api.github.com/repos/NixOS/nixpkgs/commits/nixos-unstable\\u001b[0m': Could not connect to server; retrying in 55 ms (attempt 1/5)",
		"warning: unable to download 'https://api.github.com/repos/NixOS/nixpkgs/commits/nixos-unstable': Could not connect to server; using cached version",
		"warning: unable to download 'https://api.github.com/repos/NixOS/nixpkgs/commits/nixos-26.11': Could not connect to server; using cached version",
		"warning: could not update local clone of Git repository 'https://example.org/a/b/applet.git'; continuing with the most recent version",
	} {
		tr.Line(`@nix {"action":"msg","level":1,"msg":"` + msg + `"}`)
	}
	if strings.Join(tr.Stale.Silent, " ") != "nixpkgs applet" || len(tr.Stale.Limited) > 0 || len(tr.Messages) != 0 {
		t.Errorf("got %+v, errors %q", tr.Stale, tr.Messages)
	}
	tr.Line(`@nix {"action":"msg","level":1,"msg":"warning: unable to download 'https://api.github.com/repos/nix-community/disko/commits/HEAD': HTTP error 403\n\nresponse body:\n\n{\"message\":\"API rate limit exceeded for 192.0.2.1. (But here's the good news: ...)\"}; using cached version"}`)
	tr.Line(`@nix {"action":"msg","level":1,"msg":"warning: could not get HEAD ref for repository 'https://example.org/a/b/other.git'; using expired cached ref 'refs/heads/main'"}`)
	if strings.Join(tr.Stale.Silent, " ") != "nixpkgs applet other" || strings.Join(tr.Stale.Limited, " ") != "disko" {
		t.Errorf("got %+v", tr.Stale)
	}
}

func TestSources(t *testing.T) {
	now := time.Date(2026, 12, 29, 1, 0, 0, 0, time.Local)
	at := func(d time.Duration) string { return strconv.FormatInt(now.Add(-d).Unix(), 10) }
	lock := []byte(`{"root":"root","nodes":{"root":{"inputs":{"nixpkgs":"n","hm":"h","f":["nixpkgs"]}},
"n":{"locked":{"lastModified":` + at(2*time.Hour) + `}},"h":{"locked":{"lastModified":` + at(72*time.Hour) + `}}}}`)
	all, err := Sources(lock, nil)
	if err != nil || len(all) != 2 {
		t.Fatalf("got %v %v", all, err)
	}
	if a, b := all[0].Age(now), all[1].Age(now); a != "from 26 Dec 2026, 3 days ago" || b != "from 28 Dec 2026, yesterday" {
		t.Errorf("got %q and %q", a, b)
	}
	if some, _ := Sources(lock, []string{"hm"}); len(some) != 1 || some[0].Name != "hm" {
		t.Errorf("got %v", some)
	}
}

func TestExecReportsStderrAndCancels(t *testing.T) {
	var lines []string
	_, err := Exec{}.Run(t.Context(), func(l string) { lines = append(lines, l) }, "sh", "-c", "echo one >&2; echo two >&2; exit 4")
	if err == nil || !strings.Contains(err.Error(), "two") || len(lines) != 2 {
		t.Errorf("err %v lines %v", err, lines)
	}
	ctx, cancel := context.WithCancel(t.Context())
	marker := t.TempDir() + "/started"
	go func() {
		for {
			if _, err := os.Stat(marker); err == nil {
				cancel()
				return
			}
		}
	}()
	if _, err := (Exec{}).Run(ctx, nil, "sh", "-c", "touch "+marker+"; sleep 30"); err != context.Canceled {
		t.Errorf("cancel: %v", err)
	}
}

func TestTrackerNamesTheInputsItLooksAt(t *testing.T) {
	var got []string
	tr := NewTracker()
	tr.OnSource = func(n string) { got = append(got, n) }
	for _, text := range []string{
		"downloading 'https://api.github.com/repos/NixOS/nixpkgs/commits/nixos-unstable'",
		"downloading 'https://example.org/x.tar.gz'",
		"fetching Git repository 'https://example.org/a/b/applet.git'",
	} {
		tr.Line(`@nix {"action":"start","id":1,"type":101,"fields":["x"],"text":"` + text + `"}`)
	}
	if strings.Join(got, " ") != "nixpkgs applet" {
		t.Error(got)
	}
}

func TestGenerations(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"9", "10", "11"} {
		if err := os.Mkdir(dir+"/s"+n, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("s"+n, dir+"/system-"+n+"-link"); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.Symlink("system-10-link", dir+"/system")
	_ = os.Symlink("s9", dir+"/system-x-link")
	if err := os.Remove(dir + "/s11"); err != nil {
		t.Fatal(err)
	}
	g, err := Generations(dir + "/system")
	if err != nil || len(g) != 2 || g[0].Number != 9 || g[1].Number != 10 || !strings.HasSuffix(g[1].Path, "/s10") {
		t.Errorf("%+v %v", g, err)
	}
}

func TestFlakesAreTurnedOn(t *testing.T) {
	t.Setenv("NIX_CONFIG", "cores = 2")
	out, err := Exec{}.Run(WithEnv(t.Context(), "NIX_CONFIG=cores = 3"), nil, "sh", "-c", "echo \"$NIX_CONFIG\"")
	if want := "cores = 3\nextra-experimental-features = nix-command flakes\n"; err != nil || out != want {
		t.Errorf("%q %v", out, err)
	}
}
