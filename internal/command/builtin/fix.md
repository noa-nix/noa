---
description: Find and repair a problem
level: thorough
args:
  - name: problem
    description: What is wrong, in your own words
    rest: true
---
The user has this problem: {{problem}}

Find the actual cause first: look at failed services, logs and the
configuration. Only change something if the evidence supports it. If the cause
lies outside the configuration, say what the user can do.
