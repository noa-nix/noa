# Using noa

## Overview

You talk to noa in your own words. For common tasks there are short commands. Updating, searching, going back, and installing or removing programs by their exact name also work when no AI service can be reached.

## Requests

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
| `noa prepare` | Gets the next update ready without switching to it, for a timer |
| `noa tray` | Shows an icon while an update is ready, see [Icon in the system tray](./configuration.md#icon-in-the-system-tray) |
| `noa history [number]` | Lists earlier systems, or everything that changed since one |
| `noa rollback [number]` | Goes back to the previous system, or to a certain one |

Add `--dry-run` to see the result without applying anything.

Before anything is applied, noa shows what changes and asks. You can also answer with a wish, and noa changes its proposal.

The question may appear while noa still checks the change. If you agree at that point, noa applies it once the check has passed. If the check finds something you have not seen yet, such as other programs that change as well, noa asks again.

## Finding Programs

`noa search` looks for programs by name or by what they do, in English:

```bash
noa search video player
```

Programs that many people use come first. noa takes this from the [Arch Linux package statistics](https://pkgstats.archlinux.de), which are part of noa, so your search stays on your computer.

## Going On

noa remembers the last conversation, also if you said no at the end:

```bash
noa continue "but keep more of the old versions"
```

Without a message, noa shows its last answer and asks. For this, it keeps the text of that one conversation in `~/.local/state/noa`, where only you can read it.

## Your Own Packages

`noa update` also updates packages defined in your configuration if they have one `fetchFromGitHub` source with a version tag. It fills in the checksums and builds every package before you decide. A package that cannot be built keeps its version.

If a comment in the file ties the version to something else, for example "pinned to the reviewed commit" or "bump both together", noa only tells you about the new version. Name the package to update it anyway:

```bash
noa update <package>
```

## Going Back

`noa history` lists the earlier systems and what each one changed. `noa rollback` returns to the previous one, `noa rollback <number>` to a certain one. For systems that noa activated, it can take the configuration back as well, so that the next update does not bring the change back.

!!! note
    A rollback does not restore data of your programs, such as databases or documents.

## See Also

- [Your own commands](./own-commands.md)
- [How it works](./how-it-works.md)
