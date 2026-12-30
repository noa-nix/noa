<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/noa-dark.svg">
    <img src="docs/assets/noa.svg" alt="noa" width="320">
  </picture>
</p>

# noa

## Overview

noa, the NixOS Agent, looks after a NixOS computer in plain language. You say what you want, and noa changes your configuration, checks it, shows you the result and applies it after you agree. You do not need to know Nix for that.

noa is an independent community project. It is not affiliated with the NixOS Foundation.

!!! warning
    noa is under development. It changes your configuration and commits to it.

## Installation

You can try noa without installing it. With `--dry-run` it changes nothing:

```bash
nix run github:noa-nix/noa/release -- --dry-run "which programs do I have for editing photos?"
```

If your configuration has no `flake.nix` yet, noa [sets that up for you](./docs/installation.md#from-a-new-nixos). Otherwise add it to the `flake.nix` of your configuration:

```nix
{
  inputs.noa.url = "github:noa-nix/noa/release";

  outputs = { nixpkgs, noa, ... }: {
    nixosConfigurations.<host-name> = nixpkgs.lib.nixosSystem {
      modules = [
        ./configuration.nix
        { environment.systemPackages = [ noa.packages.x86_64-linux.default ]; }
      ];
    };
  };
}
```

noa expects your configuration in `/etc/nixos`, unless you [set another place](docs/configuration.md). For requests in plain language it needs an AI service, by default an installed and signed-in Claude Code.

## Usage

Run `noa` without arguments to see how your computer is doing and to type a request. You can also give the request directly:

```bash
noa "why is my fan so loud?"
noa "make the font in the terminal bigger"
```

For common tasks there are commands:

| Command | What it does |
|---------|--------------|
| `noa update [name...]` | Updates the flake inputs and the packages that your configuration defines itself, or only the named ones |
| `noa install <programs...>` | Installs programs |
| `noa remove <programs...>` | Removes programs |
| `noa fix <problem...>` | Finds and repairs a problem |
| `noa continue [message...]` | Goes on with the last conversation |
| `noa search <words...>` | Searches for programs, without AI |
| `noa history [number]` | Lists earlier systems, or everything that changed since one |
| `noa rollback [number]` | Goes back to the previous system, or to a certain one |

Add `--dry-run` to see the result without applying anything.

## Documentation

- [Installation](docs/installation.md)
- [Using noa](docs/usage.md)
- [Your own commands](docs/own-commands.md)
- [Configuration](docs/configuration.md)
- [How it works](docs/how-it-works.md)

## Development

```bash
nix build                                           # builds noa and runs the unit tests
nix build .#checks.x86_64-linux.activation -L       # activates, fails and goes back in a virtual machine
nix build .#checks.x86_64-linux.secrets -L          # tries to get secrets out before the approval
nix build .#website                                 # builds the website from docs/
```

## License

[MIT](LICENSE)

`internal/assist/popular.txt` is based on the [Arch Linux package statistics](https://pkgstats.archlinux.de) and licensed under [CC BY-SA 4.0](https://creativecommons.org/licenses/by-sa/4.0/).
