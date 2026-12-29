package release

import (
	"slices"
	"strings"
	"testing"
)

const kargo = `# kargo: Kargo CLI. nixpkgs ships an older release; the CLI should match the
# version of the server (charts/kargo), so bump both together
{ pkgs }:
# Needs a newer Go
pkgs.kargo.overrideAttrs (finalAttrs: old: {
  version = "1.12.10";
  src = pkgs.fetchFromGitHub {
    owner = "akuity";
    repo = "kargo";
    tag = "v${finalAttrs.version}";
    hash = "sha256-dbKK/HDwEtrFBoiLEeZd9eAIE4icrVGAhg7owDGlKQI=";
  };
  vendorHash = "sha256-kZvPtUuh2cRsQOOaUcC/ju3EcFsXFoM+BSmsNy6tC/g=";
})
`

func TestParse(t *testing.T) {
	p := Parse("packages/kargo.nix", []byte(kargo))
	if p == nil || p.Name != "kargo" || p.Version != "1.12.10" || p.Repo != "https://github.com/akuity/kargo" || p.Why != "" {
		t.Fatalf("%+v", p)
	}
	if want := "the CLI should match the version of the server (charts/kargo), so bump both together"; !strings.Contains(p.Note, want) || strings.Contains(p.Note, "newer Go") {
		t.Errorf("note: %q", p.Note)
	}
	free := Parse("a.nix", []byte(strings.Replace(kargo[strings.Index(kargo, "{ pkgs"):], "version =", "pname = \"cli\";\n  version =", 1)))
	if free.Note != "" || free.Name != "cli" {
		t.Errorf("%+v", free)
	}
}

func TestParseLeavesAloneWhatItDoesNotUnderstand(t *testing.T) {
	for name, text := range map[string]string{
		"pinned commit":  strings.Replace(kargo, `tag = "v${finalAttrs.version}"`, `rev = "e4c976378834b41377c6247c38ff43fc395bee5c"`, 1),
		"other download": strings.Replace(kargo, "fetchFromGitHub", "fetchurl", 1),
		"two downloads":  kargo + "x = fetchurl { };",
		"submodules":     strings.Replace(kargo, "owner =", "fetchSubmodules = true; owner =", 1),
		"more hashes":    kargo + `other = "sha256-kZvPtUuh2cRsQOOaUcC/ju3EcFsXFoM+BSmsNy6tC/g=";`,
	} {
		if p := Parse("x.nix", []byte(text)); p == nil || p.Why == "" {
			t.Errorf("%s: %+v", name, p)
		}
	}
	for _, text := range []string{"{ pkgs, fetchurl }: { }", `{ version = "1"; }`} {
		if p := Parse("x.nix", []byte(text)); p != nil {
			t.Errorf("%q is no package: %+v", text, p)
		}
	}
}

func TestNewest(t *testing.T) {
	p := Parse("k.nix", []byte(kargo))
	for want, tags := range map[string][]string{
		"1.13.2": {"v1.9.0", "v1.13.2", "v1.13.0", "v1.14.0-rc.1", "v2", "chart-3.0.0", "vnext", `v9.9"; x = "`},
		"":       {"v1.12.10", "v1.12.9", "1.99.0"},
	} {
		if got := p.Newest(tags); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestUpdate(t *testing.T) {
	p := Parse("k.nix", []byte(kargo))
	text, fakes := p.Update("1.13.0", "sha256-SRC=")
	if len(fakes) != 1 || !strings.Contains(string(text), `version = "1.13.0"`) || !strings.Contains(string(text), `    hash = "sha256-SRC="`) ||
		!strings.Contains(string(text), `vendorHash = "`+fakes[0]+`"`) || strings.Contains(string(text), "kZvPt") {
		t.Errorf("%v\n%s", fakes, text)
	}
	if other, _ := Parse("other.nix", []byte(kargo)).Update("1.13.0", "x"); slices.Equal(other, text) {
		t.Error("the placeholders of two packages must differ")
	}
	if p.Archive("1.13.0") != "https://github.com/akuity/kargo/archive/refs/tags/v1.13.0.tar.gz" {
		t.Error(p.Archive("1.13.0"))
	}
}
