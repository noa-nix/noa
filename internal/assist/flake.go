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
	"runtime"
	"slices"
	"strings"

	"github.com/noa-nix/noa/internal/lang"
)

// channel matches what configurations without a flake use: <name/path>, and
// downloads of whole repositories without a checksum.
var channel = regexp.MustCompile(`<([A-Za-z][A-Za-z0-9_.+-]*)(?:/[A-Za-z0-9_.+/-]*)?>|github\.com/[A-Za-z0-9_.-]+/([A-Za-z0-9_.-]+)/(?:archive|tarball)/`)

var numbered = regexp.MustCompile(`^\d\d\.\d\d`)

type input struct{ name, url, follows string }

// itself is not tied to the nixpkgs of the user, which may be too old for it.
var itself = input{name: "noa", url: "github:noa-nix/noa/release"}

// inputsFor translates the channels in the configuration into flake inputs.
// It also returns the names it does not know.
func inputsFor(texts []string, version string) (inputs []input, unknown []string) {
	branch, number := "nixos-unstable", numbered.FindString(version)
	stable := number != "" && !strings.HasPrefix(version[len(number):], "pre")
	if stable {
		branch = "nixos-" + number
	}
	inputs = []input{{name: "nixpkgs", url: "github:NixOS/nixpkgs/" + branch}}
	home := "github:nix-community/home-manager"
	if stable {
		home += "/release-" + number
	}
	const unstable = "github:NixOS/nixpkgs/nixos-unstable"
	known := map[string]input{
		"home-manager":   {"home-manager", home, "nixpkgs"},
		"nixos-hardware": {"nixos-hardware", "github:NixOS/nixos-hardware", ""},
		"nixos-unstable": {"nixos-unstable", unstable, ""},
		"unstable":       {"unstable", unstable, ""},
	}
	for _, text := range texts {
		for l := range strings.Lines(text) {
			if strings.HasPrefix(strings.TrimSpace(l), "#") {
				continue
			}
			for _, m := range channel.FindAllStringSubmatch(l, -1) {
				name := cmp.Or(m[1], m[2])
				i, ok := known[name]
				switch {
				case name == "nixpkgs" || name == "nixos-config":
				case !ok:
					unknown = append(unknown, name)
				case !slices.Contains(inputs, i):
					inputs = append(inputs, i)
				}
			}
		}
	}
	slices.Sort(unknown)
	return inputs, slices.Compact(unknown)
}

// flakeFor writes a flake.nix. If noa is among the inputs, it gets installed.
func flakeFor(host, system string, inputs []input) string {
	var b strings.Builder
	b.WriteString("{\n  inputs = {\n")
	for _, i := range inputs {
		fmt.Fprintf(&b, "    %s.url = %q;\n", i.name, i.url)
		if i.follows != "" {
			fmt.Fprintf(&b, "    %s.inputs.nixpkgs.follows = %q;\n", i.name, i.follows)
		}
	}
	args, modules := "", "[ ./configuration.nix ]"
	others := len(inputs) - 1
	if slices.Contains(inputs, itself) {
		others--
		modules = `[
        ./configuration.nix
        inputs.noa.nixosModules.default
        { programs.noa.enable = true; }
      ]`
	}
	if others > 0 {
		args = "\n      # Lets the other files use the inputs\n      specialArgs = { inherit inputs; };"
	}
	fmt.Fprintf(&b, `  };

  outputs = inputs: {
    nixosConfigurations.%q = inputs.nixpkgs.lib.nixosSystem {
      system = %q;%s
      modules = %s;
    };
  };
}
`, host, system, args, modules)
	return b.String()
}

// AddFlake turns a configuration that uses channels into a flake, in the copy.
// It keeps the version of NixOS that is running. hint tells the AI what it
// needs to know if the result does not work yet.
func (s *Session) AddFlake(ctx context.Context) (hint string, err error) {
	s.Notify(lang.T("Writing flake.nix"))
	files, err := s.Repo.Files()
	if err != nil {
		return "", err
	}
	var texts []string
	for _, f := range files {
		if data, err := os.ReadFile(filepath.Join(s.Copy.Dir, f)); err == nil && filepath.Ext(f) == ".nix" && !s.Repo.Protected(f) {
			texts = append(texts, string(data))
		}
	}
	out, err := s.Run.Run(ctx, nil, "nixos-version", "--json")
	if err != nil {
		return "", err
	}
	var now struct{ NixosVersion, NixpkgsRevision string }
	if err := json.Unmarshal([]byte(out), &now); err != nil {
		return "", err
	}
	arch := map[string]string{"amd64": "x86_64-linux", "arm64": "aarch64-linux"}[runtime.GOARCH]
	if arch == "" {
		return "", errors.New(lang.T("noa does not know this kind of processor"))
	}
	inputs, unknown := inputsFor(texts, now.NixosVersion)
	hint = ""
	for _, i := range inputs[1:] {
		hint += i.name + ", "
	}
	if _, err := os.Stat("/run/current-system/sw/bin/noa"); err != nil {
		inputs = append(inputs, itself)
	}
	name := filepath.Join(s.Repo.Sub, "flake.nix")
	text := []byte(flakeFor(s.Host, arch, inputs))
	if err := s.both(name, text); err != nil {
		return "", err
	}
	s.own[name] = text
	if err := s.lock(ctx, now.NixpkgsRevision); err != nil {
		return "", err
	}
	names := strings.TrimSuffix(hint, ", ")
	hint = "noa has just turned this configuration, which used channels, into a flake (" + name + "). "
	if names != "" {
		hint += "These inputs exist, and every module can take the argument inputs: " + names + ". "
	}
	if len(unknown) > 0 {
		hint += "For these channels there is no input, and you cannot add one: " + strings.Join(unknown, ", ") + ". If they are needed, tell the user. "
	}
	return hint + "Replace lookups such as <home-manager/nixos> by \"${inputs.home-manager}/nixos\" and <nixpkgs/nixos/modules/...> by \"${modulesPath}/...\". Everything else must stay as it is", nil
}

// both writes a file of noa into the copy and into the unchanged one.
func (s *Session) both(name string, data []byte) error {
	return errors.Join(os.WriteFile(filepath.Join(s.Copy.Dir, name), data, 0o600), os.WriteFile(filepath.Join(s.base, name), data, 0o600))
}

// EnsureLock writes flake.lock if there is none yet.
func (s *Session) EnsureLock(ctx context.Context) error {
	if _, err := os.Stat(filepath.Join(s.Copy.Dir, s.Repo.Lock())); err == nil {
		return nil
	}
	return s.lock(ctx, "")
}

// lock writes a new flake.lock, with nixpkgs at the given revision if it is known.
func (s *Session) lock(ctx context.Context, revision string) error {
	s.Notify(lang.T("Looking up the sources"))
	file := filepath.Join(s.Copy.Dir, s.Repo.Lock())
	if _, err := s.Run.Run(ctx, nil, "nix", "flake", "lock", s.Repo.Flake(s.Copy.Dir)); err != nil {
		return err
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	if revision != "" {
		out, err := s.Run.Run(ctx, nil, "nix", "flake", "metadata", "--json", "github:NixOS/nixpkgs/"+revision)
		if err != nil {
			return err
		}
		if data, err = pin(data, []byte(out)); err != nil {
			return err
		}
	}
	return s.both(s.Repo.Lock(), data)
}

// pin sets the version of nixpkgs in a lock file.
func pin(lock, metadata []byte) ([]byte, error) {
	var l map[string]any
	var m struct{ Locked map[string]any }
	if err := errors.Join(json.Unmarshal(lock, &l), json.Unmarshal(metadata, &m)); err != nil {
		return nil, err
	}
	nodes, _ := l["nodes"].(map[string]any)
	node, _ := nodes["nixpkgs"].(map[string]any)
	if node == nil || m.Locked["rev"] == nil {
		return nil, errors.New(lang.T("flake.lock looks different than expected"))
	}
	delete(m.Locked, "__final")
	node["locked"] = m.Locked
	out, err := json.MarshalIndent(l, "", "  ")
	return append(out, '\n'), err
}

// UpdatesItself reports whether NixOS updates this system on its own.
func (s *Session) UpdatesItself(ctx context.Context) bool {
	files, err := s.Copy.Changes()
	if err != nil {
		return false
	}
	out, err := s.eval(ctx, files, s.attr(s.Copy.Dir, "system.autoUpgrade.enable"), "--json")
	return err == nil && strings.TrimSpace(out) == "true"
}
