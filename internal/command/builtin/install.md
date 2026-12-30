---
description: Install one or more programs
level: fast
steps: [look-up]
args:
  - name: programs
    description: Names of the programs, as you know them
    rest: true
---
Install for the user: {{programs}}

Find the right package or, if there is one, the NixOS module; a module is
better when the program needs a service, permissions or drivers. If a name fits
several very different programs, ask which one is meant instead of guessing.
If it is already installed, say so and change nothing.
