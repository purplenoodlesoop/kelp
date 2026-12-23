# What Nix installs along with a program: only what it needs to run.
{
  pkgs,
  kelp,
  project,
}:
let
  inherit (pkgs) lib;
  inherit (pkgs.stdenv.hostPlatform) system;

  programs =
    lib.concatMapAttrs
      (
        name: settings:
        let
          built = (project ({ main = "Main"; } // settings)).packages.${system};
        in
        {
          ${name} = built.release;
          "${name}-development" = built.default;
        }
      )
      {
        hello.src = ../template;
        http.src = ../examples/http;
        cgo = {
          src = ../tests/nix_cgo;
          cgoInputs = pkgs: [ pkgs.zlib ];
        };
      };
in
pkgs.runCommandLocal "installed-programs" { } ''
  look() {
    echo "$1: $(xargs du -scm <"$2" | tail -n 1 | cut -f 1) MB"
    sed 's|^/nix/store/[^-]*-|  |' "$2"
    if grep -xF -e ${pkgs.go} -e ${kelp} -e ${pkgs.stdenv.cc} -e ${pkgs.stdenv.cc.cc} "$2"; then
      echo "$1 brings along what it was built with"
      exit 1
    fi
  }
  ${lib.concatLines (
    lib.mapAttrsToList (
      name: program: "look ${name} ${pkgs.closureInfo { rootPaths = [ program ]; }}/store-paths"
    ) programs
  )}
  touch "$out"
''
