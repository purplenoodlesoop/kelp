{ pkgs, ... }:
let
  # The tree is not always a git checkout, so the root is found by walking up
  # to flake.nix instead of asking git.
  toRoot = ''
    root=$PWD
    while [ ! -e "$root/flake.nix" ]; do
      [ "$root" = / ] && { echo "flake.nix not found above $PWD" >&2; exit 1; }
      root=$(dirname "$root")
    done
    cd "$root"
  '';
in
{
  tasks = {
    fmt = {
      description = "Format Nix and Go sources";
      body = ''
        set -euo pipefail
        ${toRoot}
        ${pkgs.nixfmt}/bin/nixfmt flake.nix nix/*.nix
        ${pkgs.go}/bin/gofmt -w .
      '';
    };

    test = {
      description = "Vet and test every Go package";
      body = ''
        set -euo pipefail
        ${toRoot}
        ${pkgs.go}/bin/go vet ./...
        ${pkgs.go}/bin/go test ./...
      '';
    };
  };
}
