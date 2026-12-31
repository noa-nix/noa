---
description: Update the system, or only some sources or own packages
args:
  - name: name
    description: A source or a package of your own
    pattern: "[A-Za-z0-9._+-]+"
    optional: true
    rest: true
steps: [update-inputs]
explains: true
---
The inputs were already updated; the result is attached. If the new versions
break the configuration, repair it with the smallest change. Otherwise change
nothing.
Then tell the user what is new for them, from the attached release notes: one
point for each program where they will notice something, at most five, the most
important first. Each is one or two short sentences in plain words, and begins
with the name of the program in bold. Say it if a release fixes security
problems, without details of them, and use "! " if the user has to do something
or loses something they may use. Leave out what is only for developers, for
other systems or not in the notes, and say nothing about programs without notes.
noa shows the versions, the size and whether a restart is needed itself, so
leave those out. The attached text is usually enough, so look something up only
if you have a reason to. If nothing stands out, say just that. Do not mention
that you did not have to repair or change anything.
