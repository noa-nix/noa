package assist

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/noa-nix/noa/internal/nix"
)

func TestChosenProgramsComeFirst(t *testing.T) {
	s := session(t)
	if err := os.WriteFile(filepath.Join(s.Copy.Dir, "host.nix"), []byte("{ x = [ pkgs.zed pkgs.vlc ]; programs.gimp.enable = true; services.dbus = { }; } # akonadi\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	zed := filepath.Join(t.TempDir(), "00000000000000000000000000000000-zed-1")
	if err := os.MkdirAll(filepath.Join(zed, "share/applications/zed.desktop"), 0o700); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, c := range s.ranked([]nix.Change{{Name: "akonadi", Direct: true}, {Name: "zed", Direct: true}, {Name: "vlc", Direct: true}, {Name: "firefox"}, {Name: "dbus", Direct: true}, {Name: "gimp", Direct: true}}, []string{zed}) {
		names = append(names, c.Name)
	}
	if got := strings.Join(names, " "); got != "zed vlc gimp dbus akonadi firefox" {
		t.Error(got)
	}
}

func TestAddWithoutAI(t *testing.T) {
	for before, want := range map[string]string{
		"{\n  environment.systemPackages = with pkgs; [\n    vlc\n  ];\n}\n": "{\n  environment.systemPackages = with pkgs; [\n    a\n    b\n    vlc\n  ];\n}\n",
		"{ home.packages = [ pkgs.vlc ]; }\n":                                "{ home.packages = [ pkgs.a pkgs.b pkgs.vlc ]; }\n",
		"{ environment.systemPackages = []; }\n":                             "{ environment.systemPackages = [ pkgs.a pkgs.b ]; }\n",
		"{ environment.systemPackages =\n    with pkgs;\n    [\n    ]; }\n":  "{ environment.systemPackages =\n    with pkgs;\n    [\n  a\n  b\n    ]; }\n",
		"{\n  cli = with pkgs; [\n    vlc\n  ];\n}\n":                        "{\n  cli = with pkgs; [\n    a\n    b\n    vlc\n  ];\n}\n",
		"{ buildInputs = with pkgs; [ vlc ]; x = [ vlc ]; }\n":               "",
		"# Mine\n{ pkgs, ... }:\nwith pkgs;\n[\n  vlc\n]\n":                  "# Mine\n{ pkgs, ... }:\nwith pkgs;\n[\n  a\n  b\n  vlc\n]\n",
		"# environment.systemPackages = [ ];\n":                              "",
		"{ environment.systemPackages = lib.mkIf x [ ]; }\n":                 "",
	} {
		s := session(t)
		file := filepath.Join(s.Copy.Dir, "host.nix")
		if err := os.WriteFile(file, []byte(before), 0o600); err != nil {
			t.Fatal(err)
		}
		places, err := s.Places()
		if err != nil || (len(places) == 1) != (want != "") {
			t.Errorf("%q: %+v %v", before, places, err)
			continue
		}
		if want == "" {
			continue
		}
		if err := s.Add(t.Context(), places[0], []string{"a", "b"}); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(file); string(got) != want {
			t.Errorf("got %q\nwant %q", got, want)
		}
	}
}
