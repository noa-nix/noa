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

func TestRemoveWithoutAI(t *testing.T) {
	for _, c := range []struct{ before, want string }{
		{"{\n  x = with pkgs; [\n    a\n    vlc  # plays ]\n    b\n  ];\n}\n", "{\n  x = with pkgs; [\n    a\n    b\n  ];\n}\n"},
		{"{ home.packages = [ pkgs.vlc ]; }\n", "{ home.packages = [ ]; }\n"},
		{"{ home.packages = [pkgs.a pkgs.VLC]; }\n", "{ home.packages = [pkgs.a]; }\n"},
		{"{ home.packages = with pkgs; [ kdePackages.vlc b ]; }\n", "{ home.packages = with pkgs; [ b ]; }\n"},
		{"{ home.packages = with pkgs; [ (f { x = [ vlc ]; }) \"${g \"]\"} vlc\" ''vlc ]'' /* vlc ] */ vlc ]; }\n", "{ home.packages = with pkgs; [ (f { x = [ vlc ]; }) \"${g \"]\"} vlc\" ''vlc ]'' /* vlc ] */ ]; }\n"},
		{"{\n  a = 1;\n\n  # VLC media player\n  programs.vlc.enable = true;\n\n  b = 1;\n}\n", "{\n  a = 1;\n\n  b = 1;\n}\n"},
		{"{\n  a = 1;\n\n  # VLC media player\n  programs.vlc.enable = true; # nice\n}\n", "{\n  a = 1;\n}\n"},
		// The comment may be about more than this program
		{"{\n  x = with pkgs; [\n    # vlc and mpv\n    vlc\n    mpv\n  ];\n}\n", "{\n  x = with pkgs; [\n    # vlc and mpv\n    mpv\n  ];\n}\n"},
		{"{\n  x = with pkgs; [\n    # gimp\n    vlc\n  ];\n}\n", "{\n  x = with pkgs; [\n    # gimp\n  ];\n}\n"},
		// Not that simple
		{"{ programs.vlc = { enable = true; }; }\n", ""},
		{"{ programs.vlc.enable = lib.mkIf x true; }\n", ""},
		{"{ buildInputs = with pkgs; [ vlc ]; }\n", ""},
		{"{ home.packages = with pkgs; [ vlc-bin (vlc.override { }) ]; }\n", ""},
		{"{ home.packages = with pkgs; [\n # vlc\n ]; }\n", ""},
	} {
		s := session(t)
		file := filepath.Join(s.Copy.Dir, "host.nix")
		if err := os.WriteFile(file, []byte(c.before), 0o600); err != nil {
			t.Fatal(err)
		}
		found, err := s.Entries("vlc")
		if err != nil || (len(found) == 1) != (c.want != "") {
			t.Errorf("%q: %+v %v", c.before, found, err)
			continue
		}
		if c.want == "" {
			continue
		}
		if err := s.Remove(t.Context(), found); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(file); string(got) != c.want {
			t.Errorf("got %q\nwant %q", got, c.want)
		}
	}
}

func TestRemoveSeveralWithoutAI(t *testing.T) {
	s := session(t)
	file := filepath.Join(s.Copy.Dir, "host.nix")
	text := "{\n  programs.git.enable = true;\n  x = with pkgs; [\n    a\n    git # used by b\n    b c\n  ];\n  y = \"b.desktop\"; # b\n  z = lib-b;\n}\n"
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	var all []Entry
	for name, want := range map[string]int{"a": 1, "git": 2, "b": 1} {
		found, err := s.Entries(name)
		if err != nil || len(found) != want {
			t.Fatal(name, found, err)
		}
		all = append(all, found...)
	}
	if err := s.Remove(t.Context(), all); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(file); string(got) != "{\n  x = with pkgs; [\n    c\n  ];\n  y = \"b.desktop\"; # b\n  z = lib-b;\n}\n" {
		t.Errorf("%q", got)
	}
	if left, err := s.Mentions("b"); err != nil || len(left) != 1 || left[0].Path != "host.nix" || left[0].Line != 5 {
		t.Error(left, err)
	}
}
