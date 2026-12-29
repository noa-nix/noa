package assist

import (
	"strings"
	"testing"
)

func TestInputsFor(t *testing.T) {
	texts := []string{`{ imports = [ <home-manager/nixos> <nixpkgs/nixos/modules/x.nix> ]; }
# <nixos-hardware/old>
let u = import <unstable> { }; a = <agenix/modules/age.nix>;`,
		`builtins.fetchTarball "https://github.com/nix-community/home-manager/archive/master.tar.gz"; x = a <b && c> d;`}
	for version, want := range map[string]string{
		"26.11.4711.c0e0185d28c3":     "nixpkgs=github:NixOS/nixpkgs/nixos-26.11 home-manager=github:nix-community/home-manager/release-26.11 unstable=github:NixOS/nixpkgs/nixos-unstable",
		"27.05pre1152040.dc6ea0273c3": "nixpkgs=github:NixOS/nixpkgs/nixos-unstable home-manager=github:nix-community/home-manager unstable=github:NixOS/nixpkgs/nixos-unstable",
	} {
		inputs, unknown := inputsFor(texts, version)
		var got []string
		for _, i := range inputs {
			got = append(got, i.name+"="+i.url)
		}
		if strings.Join(got, " ") != want || strings.Join(unknown, " ") != "agenix" {
			t.Errorf("%s: %v %v", version, got, unknown)
		}
	}
}

func TestFlakeInstallsNoa(t *testing.T) {
	base := []input{{name: "nixpkgs", url: "x"}}
	if got := flakeFor("box", "x86_64-linux", base); strings.Contains(got, "noa") || strings.Contains(got, "specialArgs") {
		t.Error(got)
	}
	got := flakeFor("box", "x86_64-linux", append(base, itself))
	if !strings.Contains(got, "inputs.noa.packages.x86_64-linux.default") || strings.Contains(got, "specialArgs") {
		t.Error(got)
	}
	if got := flakeFor("box", "x86_64-linux", append(base, input{name: "home-manager"})); !strings.Contains(got, "specialArgs") {
		t.Error(got)
	}
}

func TestPinKeepsTheRunningVersion(t *testing.T) {
	lock := `{"nodes":{"nixpkgs":{"locked":{"rev":"new"},"original":{"ref":"nixos-26.11"}},"root":{"inputs":{"nixpkgs":"nixpkgs"}}},"root":"root","version":7}`
	got, err := pin([]byte(lock), []byte(`{"locked":{"__final":true,"rev":"running","narHash":"x"}}`))
	if err != nil || !strings.Contains(string(got), `"running"`) || strings.Contains(string(got), "__final") || !strings.Contains(string(got), "nixos-26.11") {
		t.Errorf("%s %v", got, err)
	}
	if _, err := pin([]byte(`{}`), []byte(`{"locked":{"rev":"x"}}`)); err == nil {
		t.Error("accepted a lock file without nixpkgs")
	}
}
