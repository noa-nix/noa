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
      });
      checks = each (system: {
        activation = nixpkgs.legacyPackages.${system}.callPackage ./nix/test.nix {
          noa = self.packages.${system}.default;
        };
      });
    };
}
