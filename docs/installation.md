# Installation

## Overview

noa works on a flake-based configuration that is kept in a Git repository. If yours is not like that yet, noa sets it up for you. Which way is yours depends on your configuration:

| Your configuration | What to do |
| --- | --- |
| Only `configuration.nix`, as after installing NixOS | [From a new NixOS](#from-a-new-nixos) |
| It has a `flake.nix` | [Add noa to your flake](#add-noa-to-your-flake) |

!!! warning
    noa is under development. It changes your configuration and commits to it.

## From a New NixOS

You need no knowledge of flakes for this. A freshly installed NixOS keeps its configuration in `/etc/nixos`, where it belongs to root, and gets its programs through channels.

### 1. Install an AI Service

By default, noa uses Claude Code with your Claude subscription. For [other services](./configuration.md), skip this step. Open your configuration:

```bash
sudo nano /etc/nixos/configuration.nix
```

Add these lines before the last `}`. If there already is a list `environment.systemPackages`, add the two programs to it instead:

```nix
  nixpkgs.config.allowUnfree = true; # Claude Code is not free software
  environment.systemPackages = with pkgs; [ git claude-code ];

  # Download the finished noa instead of building it
  nix.settings.substituters = [ "https://noa-nix.cachix.org" ];
  nix.settings.trusted-public-keys = [ "noa-nix.cachix.org-1:D82s1jbIwLAUV9c/RtssoPwbH+7PdAi9MgIgVPKkfuQ=" ];
```

The last two lines are optional, see [Binary Cache](#binary-cache).

Activate this, then start Claude Code once and sign in:

```bash
sudo nixos-rebuild switch
claude
```

### 2. Start noa

Flakes are switched off in a new NixOS, so the first command has to allow them:

```bash
nix --extra-experimental-features "nix-command flakes" run github:noa-nix/noa/release -- "install htop"
```

noa sees that your configuration has no flake yet and offers to change that. If you agree, it does the following:

1. It puts `/etc/nixos` under Git as it is, so that you can always go back to that state.
2. It adds a `flake.nix`, which uses your `configuration.nix`, keeps your version of NixOS and installs noa.
3. It checks the result. If something in your configuration does not fit a flake, such as `<home-manager/nixos>`, the AI adapts it.
4. It shows you what changes and asks again before it activates anything.

Without the [binary cache](#binary-cache), noa itself is built on your computer the first time, which takes a few minutes.

Because `/etc/nixos` belongs to root, `sudo` asks for your password when noa saves. If you say no at the end, noa removes the Git repository again.

!!! warning
    Nix copies a flake-based configuration to `/nix/store`, where all users of the computer can read it. Your configuration must not contain passwords in plain text. noa leaves out files that not everybody may read.

### 3. Use It

From now on, `noa` is installed:

```bash
noa "install htop"
```

A few things are different with a flake:

| Before | Now |
| --- | --- |
| `sudo nixos-rebuild switch --upgrade` or `nix-channel --update` | `noa update` |
| `sudo nixos-rebuild switch` | The same. It finds `flake.nix` by itself |
| `system.autoUpgrade` | Does not update a flake like this. Use `noa update` |
| New files are used right away | Nix only sees new files after `git add` |

## Add noa to Your Flake

You can try noa without installing it. With `--dry-run` it changes nothing:

```bash
nix run github:noa-nix/noa/release -- --dry-run "which programs do I have for editing photos?"
```

To install it, add it to your `flake.nix`:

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

Then rebuild the system once by hand:

```bash
sudo nixos-rebuild switch --flake /etc/nixos#<host-name>
```

For requests in plain language noa needs an AI service, by default an installed and signed-in Claude Code.

## Binary Cache

Every version of noa is also available ready-made for `x86_64-linux` and `aarch64-linux`, so that your computer does not have to build it. Add this to your configuration and rebuild once before you install noa:

```nix
nix.settings.substituters = [ "https://noa-nix.cachix.org" ];
nix.settings.trusted-public-keys = [ "noa-nix.cachix.org-1:D82s1jbIwLAUV9c/RtssoPwbH+7PdAi9MgIgVPKkfuQ=" ];
```

!!! warning
    With this key, your system accepts any program from this cache, not only noa. Leave it out if you do not want to trust the project that far. Everything works without it as well.

!!! note
    The cache does not fit if you set `inputs.noa.inputs.nixpkgs.follows`, because noa is then built with your version of Nixpkgs.

## Versions

The branch `release` always holds the latest version that passed all tests, and `noa update` moves you to the next one. What changed is in the [list of versions](https://github.com/noa-nix/noa/releases). You can choose something else in your `flake.nix`:

| Address | What you get |
| --- | --- |
| `github:noa-nix/noa/release` | The latest version. Recommended |
| `github:noa-nix/noa/v0.1.0` | Exactly this version |
| `github:noa-nix/noa` | The current state of development, which may not work |

## Where Your Configuration Is

noa looks in `/etc/nixos`, unless you [set another place](./configuration.md). It follows links and finds a flake in a subfolder of a repository, for example in your dotfiles.

| Place | What it means |
| --- | --- |
| `/etc/nixos`, owned by root | The default of NixOS. Only somebody with the password can change your configuration |
| A folder in your home directory | Easier to edit, but every program that runs as your user can change it too. Look at the changes before you rebuild |

!!! note
    Do not make `/etc/nixos` itself writable for a group. NixOS resets the permissions of that folder at every start.

## See Also

- [Using noa](./usage.md)
- [Configuration](./configuration.md)
- [How it works](./how-it-works.md)
