# Installation

## Overview

noa works on a flake-based configuration that is kept in a Git repository. Here you add it to that configuration.

!!! warning
    noa is under development. It works on a flake-based configuration in a Git repository, and commits to it.

## Try It First

You can run noa without installing it. With `--dry-run` it changes nothing:

```bash
nix run github:noa-nix/noa -- --dry-run "which programs do I have for editing photos?"
```

## Install It

Add noa to the `flake.nix` of your configuration:

```nix
{
  inputs.noa.url = "github:noa-nix/noa";

  outputs = { nixpkgs, noa, ... }: {
    nixosConfigurations.<host-name> = nixpkgs.lib.nixosSystem {
      modules = [
        ./configuration.nix
        { environment.systemPackages = [ noa.packages.x86_64-linux.default ]; }
      ];
    };
  };
}
```

noa expects your configuration in `/etc/nixos`, unless you [set another place](./configuration.md). For requests in plain language it needs an AI service, by default an installed and signed-in Claude Code.

Your user must be able to write to that folder, because noa edits and commits there without root rights. If it belongs to root, move the configuration to your home directory and set that place, or give the folder to your user.

Then rebuild the system once by hand:

```bash
sudo nixos-rebuild switch --flake /etc/nixos#<host-name>
```

From then on `noa` shows how your computer is doing and takes requests.

## See Also

- [Using noa](./usage.md)
- [Configuration](./configuration.md)
