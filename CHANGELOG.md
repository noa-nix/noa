# Changelog

## 0.1.0

The first version.

- Say what you want in your own words. noa changes your NixOS configuration, checks it, shows you the result and applies it after you agree.
- `noa install`, `remove`, `update`, `fix`, `history` and `rollback`, and your own commands as text files.
- If activating a change fails, noa takes it back.
- noa turns a configuration with channels into a flake, if you want that.
- Claude Code or Codex with your subscription, or a service with an OpenAI-compatible interface. If one is not available, the next one continues. The latter has only been tested with a simulated service.
- Updates, history and rollback also work without AI.
- noa can push each change, if you turn that on.
