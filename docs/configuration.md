# Configuration

## Overview

noa works without any settings if your configuration is in `/etc/nixos` and Claude Code is signed in. Everything else is set in one file.

## Settings

noa reads `/etc/noa/config.yaml` for all users, then `~/.config/noa/config.yaml`, which takes precedence:

```yaml
repo: /etc/nixos          # your configuration
host: <host-name>         # default: the name of the computer
inputs: [nixpkgs]         # what noa may fetch and update; default: all inputs
use-gh-login: false       # see below
push: false               # see below
language: de              # en or de; default: the one of your locale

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

With the NixOS module, `programs.noa.settings` writes the file for all users.

| Setting | Description |
|---------|-------------|
| `providers` | If one service is down or its limit is reached, the next one continues. noa asks before it uses a service with a key, because that may cost money. Set `paid: false` if it does not. Without this setting noa uses only Claude Code |
| `use-gh-login` | Lets the search for updates use the GitHub login of the `gh` program, because GitHub allows only 60 requests per hour without one. Off by default, and only you can turn it on for yourself, not `/etc/noa` |
| `language` | The language of everything noa says, the answers of the AI included. noa speaks English (`en`) and German (`de`). Without this setting it follows your locale (`LANGUAGE`, `LC_ALL`, `LC_MESSAGES`, then `LANG`), and uses English for any other language |
| `push` | Runs `git push` when a change is saved and the new system is active. This also pushes your own earlier commits on that branch. If it does not work, the change stays active and noa tells you. Off by default, and only you can turn it on for yourself, not `/etc/noa` |

Without any AI service, `update`, `search`, `history` and `rollback` still work, and `install` and `remove` do for exact names. `remove` then only touches simple lists of programs and lines like `programs.vlc.enable = true;`.

Put instructions that apply to every request, such as "explain what a change is good for", into `~/.config/noa/instructions.md`.

## Updates in the Background

`noa update` spends most of its time on searching, checking and downloading. `noa prepare` does that ahead of time, so that `noa update` can ask you almost at once. It also reads the [release notes](./how-it-works.md#from-request-to-system). It changes neither your configuration nor the running system, uses no AI and never asks for a password.

Nothing runs it unless you want that. To run it every day, turn on the timer in your NixOS configuration. This needs the [module of the noa flake](./installation.md#add-noa-to-your-flake):

```nix
programs.noa = {
  enable = true;
  prepare.enable = true;
};
```

| Option | Default | Description |
|--------|---------|-------------|
| `programs.noa.prepare.enable` | `false` | Turns on the timer. systemd starts `noa prepare` for each user who is logged in |
| `programs.noa.prepare.dates` | `"12:00"` | When it runs, as in `man systemd.time`. If the computer is off then, it runs after your next login |
| `programs.noa.prepare.onBattery` | `false` | Runs it on battery, too. Otherwise it waits until you plug the computer in |
| `programs.noa.prepare.idleBuilds` | `true` | Everything that Nix builds only gets the processor time that no other program wants. This also holds for builds that you start yourself |

The timer uses no AI, so it costs nothing of your subscription. It first waits until the computer has little to do. If that does not happen within four hours, it leaves out that run.

To see what it did last: `journalctl --user -u noa-prepare`.

`noa update` uses the result for 24 hours, as long as your configuration stays the same. Otherwise it searches again.

!!! note
    Private sources that need an SSH key from a password manager give no answer here, because nobody is there to unlock it. They stay as they are, and noa tells you. To update one of them, name it: `noa update <source>`.

## Icon in the System Tray

`noa tray` tells you about the result of `noa prepare`, so that you do not have to look for updates yourself. To start it with your desktop, turn it on in your NixOS configuration:

```nix
programs.noa = {
  enable = true;
  tray.enable = true; # also turns on prepare.enable
};
```

| Icon | Meaning | A click |
|------|---------|---------|
| None | There is nothing to do | |
| With a green dot | An update is ready | Opens `noa update` in a terminal |
| With a warning sign | The next update cannot be built. Your system stays as it is | Shows the reason in a terminal, and offers to look for a solution |

The icon changes nothing by itself. You also get one notification for each update. In the menu of the icon you can look for newer versions right away, or hide the icon until the next update.

noa opens the terminal named in the variable `TERMINAL`, or else the first common one that it finds.

!!! note
    KDE Plasma and most other desktops show the icon without further settings. GNOME needs an extension for such icons, for example AppIndicator. Without it, you only get the notification.

## AI Services

| Kind | Needs | Costs |
|------|-------|-------|
| `claude` | Claude Code, installed and signed in | Your Claude subscription |
| `codex` | Codex, installed with Nix and signed in with ChatGPT | Your ChatGPT subscription |
| `chat` | The address of a service with an OpenAI-compatible interface, and usually a key | Depends on the service; free for a model on your own computer |

A model on your own computer has to support tools, for example `gpt-oss:20b` with Ollama and the address `http://127.0.0.1:11434/v1`. It needs a fast graphics card: with only the processor of a laptop, a request takes from one to more than ten minutes.

noa uses the login of another program only if you allow it. Codex is therefore used only once you list it.

!!! warning
    What the AI reads of your configuration goes to the service you chose. Encrypted files are left out.

## See Also

- [How it works](./how-it-works.md)
