{
  lib,
  runCommand,
  python3,
  fetchurl,
}:
let
  # Plays the terminal recording; Apache-2.0
  player = fetchurl {
    url = "https://registry.npmjs.org/asciinema-player/-/asciinema-player-3.19.0.tgz";
    hash = "sha256-KWemssAMiszscApnj3WW2i5uxOppM2tI/haLJTGsmOU=";
  };
in
runCommand "noa-website"
  {
    src = lib.fileset.toSource {
      root = ../.;
      fileset = lib.fileset.unions [
        ../docs
        ../mkdocs.yml
        ../website
      ];
    };
    nativeBuildInputs = [ (python3.withPackages (p: [ p.mkdocs-material ])) ];
  }
  ''
    cd $src
    mkdocs build --strict --site-dir $out
    mkdir $out/assets/player
    tar -xzf ${player} -C $out/assets/player --strip-components=1 package/LICENSE
    tar -xzf ${player} -C $out/assets/player --strip-components=3 \
      package/dist/bundle/asciinema-player.css package/dist/bundle/asciinema-player.min.js
  ''
