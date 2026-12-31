# How It Works

## Overview

An AI makes mistakes. noa is therefore built so that a mistake costs you a "no" and not your system: the AI can only prepare changes, and noa itself checks, builds and applies them.

## From Request to System

1. noa works on a private copy of your configuration.
2. It evaluates the result. What an AI wrote is evaluated without network access, because evaluating a configuration can read all of its files.
3. You see what changes and decide. Updates that involve no AI are already being built meanwhile.
4. noa commits its own changes locally and activates the system. If activating fails, it takes both back.

For an update, noa reads the release notes of up to 14 programs that get a new version, on the websites of their projects. Nixpkgs names most of the addresses. These websites see your IP address, as with any visit, but nothing about your configuration. noa gives the notes to the AI only as information.

noa only pushes if you [turn that on](./configuration.md#settings), and the AI cannot do it. noa neither shows encrypted files (Git filters such as git-crypt) to an AI nor changes them.

## Root Rights

Run noa as your normal user, not with `sudo`. Preparing, checking and building a change need no root rights. noa calls `sudo` only after you agreed, for these steps:

- to save and commit a change, if your configuration belongs to root. If not, noa saves it as your user.
- to switch to the new system with `nixos-rebuild switch`, and back if activating fails

`sudo` asks for your password as usual. The AI cannot call it.

!!! warning
    If you allow `nixos-rebuild` without a password, every program that runs as your user can activate any system and so become root. noa then switches right after your yes.

## What the AI Can Do

The AI has no shell. It gets a fixed set of tools from noa, such as reading and changing files in the copy of the configuration, searching packages and options, and reading logs and the state of services. Programs like Claude Code run with their own tools turned off. Codex cannot turn off all of its tools, so noa runs it in a sandbox that contains only Codex and its login.

## Limits

!!! warning
    noa checks that a change is valid and shows you what it does. It cannot know whether it is what you want, so read the summary before you agree.

- Logs can contain private details, and the AI reads them if you ask about a problem.
- If a service fails after a change, the change stays, and noa tells you. Only a failed activation is taken back.

## See Also

- [Using noa](./usage.md)
- [Source code](https://github.com/noa-nix/noa)
