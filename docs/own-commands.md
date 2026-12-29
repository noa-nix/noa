# Your Own Commands

## Overview

If you ask for the same thing again and again, turn it into a command. A command is a text file with a prompt, so you need no programming for it, and it works with every AI service.

## Example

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

## Settings

| Setting | Description |
|---------|-------------|
| `description` | Appears in the list of commands |
| `read-only` | With `true` the AI can look, but not change anything |
| `level` | `fast`, `normal` or `thorough`. Use `fast` for simple lookups and `thorough` for searching for causes |
| `args` | The words after the command, in this order |

Each argument has these settings:

| Setting | Description |
|---------|-------------|
| `name` | The name for `{{name}}` in the prompt |
| `description` | Explains what is expected |
| `choices` | A list of the allowed values |
| `pattern` | A regular expression that the value has to match |
| `optional` | With `true` it can be left out |
| `rest` | With `true` it takes all remaining words |

noa checks the arguments before it asks the AI. A misspelled setting is an error, so that a restriction such as `read-only` never gets lost unnoticed.

!!! note
    `continue`, `search`, `history`, `rollback`, `help` and `version` cannot be replaced.

## See Also

- [Configuration](./configuration.md)
