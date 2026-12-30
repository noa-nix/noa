---
description: Remove one or more programs
level: fast
steps: [look-up]
args:
  - name: programs
    description: Names of the programs, as you know them
    rest: true
---
Remove from the system: {{programs}}

Remove the package or module and the settings that only served it. Leave
everything alone that something else still uses. If it is not in the
configuration but comes in through something else, explain that instead.
