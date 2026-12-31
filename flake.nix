{
  description = "NOA, a plain-language assistant for NixOS";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs =
    { self, nixpkgs }:
    let
      each = nixpkgs.lib.genAttrs [
        "x86_64-linux"
        "aarch64-linux"
      ];
    in
    {
      packages = each (system: {
        default = nixpkgs.legacyPackages.${system}.callPackage ./nix/package.nix { };
        website = nixpkgs.legacyPackages.${system}.callPackage ./nix/website.nix { };
      });
      nixosModules.default = import ./nix/module.nix self;
      checks = each (
        system:
        nixpkgs.lib.genAttrs [ "activation" "password" "secrets" "without" ] (
          part:
          nixpkgs.legacyPackages.${system}.callPackage ./nix/test.nix {
            inherit part;
            module = self.nixosModules.default;
            noa = self.packages.${system}.default;
          }
        )
      );
    };
}
