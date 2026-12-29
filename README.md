# noa

## Overview

noa, the NixOS Agent, looks after a NixOS computer in plain language. You say what you want, and noa changes your configuration, checks it, shows you the result and applies it after you agree. You do not need to know Nix for that.

noa is an independent community project. It is not affiliated with the NixOS Foundation.

!!! warning
    noa is under development. It works on a flake-based configuration in a Git repository, and commits to it.

## Installation

You can try noa without installing it. With `--dry-run` it changes nothing:

```bash
nix run github:noa-nix/noa -- --dry-run "which programs do I have for editing photos?"
```

To install it, add it to the `flake.nix` of your configuration:

```nix
{
  inputs.noa.url = "github:noa-nix/noa";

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

noa expects your configuration in `/etc/nixos`, unless you [set another place](#configuration). For requests in plain language it needs an AI service, by default an installed and signed-in Claude Code.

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
| `noa history [number]` | Lists earlier systems, or everything that changed since one |
| `noa rollback [number]` | Goes back to the previous system, or to a certain one |

Add `--dry-run` to see the result without applying anything.

## How a Change Is Applied

1. noa works on a private copy of your configuration.
2. It evaluates the result. What an AI wrote is evaluated without network access, because evaluating a configuration can read all of its files.
3. You see what changes and decide. Updates that involve no AI are already being built meanwhile.
4. noa commits its own changes locally and activates the system. If activating fails, it takes both back.

noa never pushes, and it neither shows encrypted files (Git filters such as git-crypt) to an AI nor changes them.

## Your Own Packages

`noa update` also updates packages defined in your configuration if they have one `fetchFromGitHub` source with a version tag. It fills in the checksums and builds every package before you decide. A package that cannot be built keeps its version.

If a comment in the file ties the version to something else, for example "pinned to the reviewed commit" or "bump both together", noa only tells you about the new version. Name the package to update it anyway:

```bash
noa update <package>
```

## Configuration

noa reads `/etc/noa/config.yaml` for all users, then `~/.config/noa/config.yaml`, which takes precedence:

```yaml
repo: /etc/nixos          # your configuration
host: <host-name>         # default: the name of the computer
inputs: [nixpkgs]         # what "noa update" may touch; default: all inputs
use-gh-login: false       # see below

# The AI services in the order in which they are tried
providers:
  - kind: claude          # the installed Claude Code with your subscription
  - kind: codex           # the installed Codex with your ChatGPT subscription
  - kind: chat            # any service with an OpenAI-compatible interface
    name: <service-name>
    url: https://<service>/v1
    key-file: /home/<user>/.config/noa/<service>.key
    models:
      normal: <model>
```

| Setting | Description |
|---------|-------------|
| `providers` | If one service is down or its limit is reached, the next one continues. noa asks before it uses a service with a key, because that may cost money. Set `paid: false` if it does not. Without this setting noa uses only Claude Code |
| `use-gh-login` | Lets the search for updates use the GitHub login of the `gh` program, because GitHub allows only 60 requests per hour without one. Off by default, and only you can turn it on for yourself, not `/etc/noa` |

Without any AI service, `update`, `history` and `rollback` still work.

Put instructions that apply to every request, such as "answer in German", into `~/.config/noa/instructions.md`.

### Your Own Commands

A Markdown file in `~/.config/noa/commands/` is a command. A file with the name of a built-in command, such as `install.md`, replaces it. This is `~/.config/noa/commands/quiet.md`:

```markdown
---
description: Find out what makes the computer loud
read-only: true           # the AI may look, but not change anything
level: fast               # fast, normal or thorough
args:
  - name: when
    description: When it is loud
    optional: true
    rest: true            # takes all remaining words
---
Find out why the fan is running and explain it in two sentences.
The user says about it: {{when}}
```

You then run it with `noa quiet since this morning`.

## Development

```bash
nix build                                           # builds noa and runs the unit tests
nix build .#checks.x86_64-linux.activation -L       # activates, fails and goes back in a virtual machine
nix build .#checks.x86_64-linux.secrets -L          # tries to get secrets out before the approval
```

## License

[MIT](LICENSE)
