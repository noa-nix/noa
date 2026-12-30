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
Then tell the user in at most four short lines what is worth knowing, such as
what is new for them in an important program or what may need their attention.
noa shows the versions, the size and whether a restart is needed itself, so
leave those out. The attached list is usually enough, so look something up only
if you have a reason to. If nothing stands out, say just that. Do not mention
that you did not have to repair or change anything.
