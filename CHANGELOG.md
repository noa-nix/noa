# Changelog

## Unreleased

- noa speaks German if your locale is German, and the AI answers in the same language as the rest of the screen. The new setting `language` chooses it yourself.
- If the AI finds no repair for a failed build, noa no longer builds the same thing again, and the AI no longer repeats what it said before.
- A repair that would build the part that failed again goes back to the AI before anything is built, instead of failing the same way after a long build.
- After a failed build, the AI says what broke, whether your configuration or a new version is at fault, and what its repair costs you. The repair has a board of its own, with the line of the log that shows the reason instead of the last lines. The list of what changes stays complete after a repair, and shows versions like `3.14.11-env` as `3.14.11`.

## 0.8.0

- `noa update` tells you what is new in your programs, from the release notes of the projects, and points out security fixes. The details link to the release notes, and without an AI service you get the links instead.

## 0.7.0

- `noa remove` also works without an AI service, for exact names in a simple list or a line like `programs.vlc.enable = true;`. Otherwise it says where your configuration mentions the program.
- The timer for the next update no longer skips a run on battery. It waits until you plug the computer in, also if you log out in the meantime.

## 0.6.1

- If your configuration changes while noa works on it, noa makes the plan again and asks once more, instead of giving up.
- noa leaves files alone that have changes you have not committed, and uses another one if possible. Otherwise it tells you before it builds anything, with the commands that help.
- The AI no longer mentions commands that noa does not have.

## 0.6.0

- `noa tray` shows an icon in the system tray while an update is ready, or if the next one cannot be built. A click opens noa in a terminal, where you decide as before. `programs.noa.tray.enable` starts it with your desktop and turns on the timer that finds the updates.

## 0.5.1

- The timer checks and builds an update only once the computer is idle, and gives way to all other programs. This includes what Nix builds; `programs.noa.prepare.idleBuilds = false` leaves that as it was.

## 0.5.0

- The flake offers a NixOS module, `nixosModules.default`. `programs.noa.enable` installs noa, and `programs.noa.prepare.enable` gets updates ready every day. The timer is off unless you turn it on.

## 0.4.0

- `noa prepare` searches, downloads and builds the next update without switching to it. With a timer, `noa update` then asks almost at once. See the documentation for how to set that up.

## 0.3.3

- Lists of new versions start with the programs that your configuration names, and well-known ones first.
- Long comparisons in `noa history <number>` open on a page that you can scroll.
- `noa install` also works without an AI service, for exact names.
- noa asks if you mistype a command, such as `noa updaet`.
- Without an internet connection, `noa update` says so right away.
- Long commands in answers stay in one piece, so that you can copy them.

## 0.3.2

- If an update brings no new versions, noa says so and explains what it still builds.
- The details open on a page of their own, which you can scroll. For updates it also lists everything that is downloaded and built.

## 0.3.1

- noa also removes its private copy of your configuration if you close the terminal while it works.

## 0.3.0

- noa asks as soon as the AI has its answer, instead of only after the check, which can take most of a minute. If you say yes early, noa applies the change once the check has passed. It asks again if the check finds anything that you have not seen.
- `noa install` and `noa remove` look up the programs before they ask the AI, so it needs fewer steps.
- After an update, noa prepares the lists for searching while it builds, so the next request no longer waits for them.
- The AI asks back less often and says what it chose instead.

## 0.2.2

- noa is available from a binary cache, so that it no longer has to be built. See [Binary Cache](https://noa-nix.github.io/installation/#binary-cache).

## 0.2.1

- `noa search` lists programs that many people use first, understands similar words ("video player" also finds a "media player"), and is faster. The AI uses the same search.

## 0.2.0

- `noa continue` goes on with the last conversation.
- `noa search` finds programs, also without AI. The names `continue` and `search` can no longer be used for your own commands.
- `noa fix` still sees the rest if one of its looks at the system fails, for example at a disk that cannot be read.

## 0.1.0

The first version.

- Say what you want in your own words. noa changes your NixOS configuration, checks it, shows you the result and applies it after you agree.
- `noa install`, `remove`, `update`, `fix`, `history` and `rollback`, and your own commands as text files.
- If activating a change fails, noa takes it back.
- noa turns a configuration with channels into a flake, if you want that.
- Claude Code or Codex with your subscription, or a service with an OpenAI-compatible interface. If one is not available, the next one continues. The latter has only been tested with a simulated service.
- Updates, history and rollback also work without AI.
- noa can push each change, if you turn that on.
