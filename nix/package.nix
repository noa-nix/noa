{
  lib,
  buildGoModule,
  makeWrapper,
  bubblewrap,
  dbus,
  gitMinimal,
}:
buildGoModule (final: {
  pname = "noa";
  version = "0.8.0";
  src = lib.fileset.toSource {
    root = ../.;
    fileset = lib.fileset.unions [
      ../go.mod
      ../go.sum
      ../cmd
      ../internal
    ];
  };
  vendorHash = "sha256-YeCp/4296G59YRF5xvR4zqNCjmbdVcodqsLHXPmteUM=";
  env.CGO_ENABLED = 0;
  ldflags = [ "-X main.version=${final.version}" ];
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
    license = [
      lib.licenses.mit
      lib.licenses.cc-by-sa-40 # internal/assist/popular.txt
    ];
    mainProgram = "noa";
    platforms = lib.platforms.linux;
  };
})
