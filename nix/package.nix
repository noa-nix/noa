{
  lib,
  buildGoModule,
  makeWrapper,
  bubblewrap,
  dbus,
  gitMinimal,
}:
buildGoModule {
  pname = "noa";
  version = "0.1.0-dev";
  src = lib.fileset.toSource {
    root = ../.;
    fileset = lib.fileset.unions [
      ../go.mod
      ../go.sum
      ../cmd
      ../internal
    ];
  };
  vendorHash = "sha256-0iWRkuMowWpXvZdc386wbUNwa87vzYjwlKYBuOCH4xc=";
  env.CGO_ENABLED = 0;
  ldflags = [ "-X main.version=0.1.0-dev" ];
  nativeBuildInputs = [ makeWrapper ];
  nativeCheckInputs = [
    bubblewrap
    dbus
    gitMinimal
  ];
  # Nix, sudo and the AI clients come from the system
  postFixup = "wrapProgram $out/bin/noa --suffix PATH : ${lib.makeBinPath [ bubblewrap ]}";
  meta = {
    description = "Plain-language assistant for NixOS";
    homepage = "https://github.com/noa-nix/noa";
    license = lib.licenses.mit;
    mainProgram = "noa";
    platforms = lib.platforms.linux;
  };
}
