# "nix run .#deps" in a Kelp project: whatever has to be fetched and written
# down after an import of a new Go package.
#
# go.sum pins the modules, but its hashes are of another kind than Nix's, which
# has to know its own before it fetches anything. So one is computed from the
# modules that go.sum names, and nobody copies a hash from an error message.
{
  pkgs,
  kelp,
  shellVariables,
}:
let
  inherit (pkgs) lib;
in
pkgs.writeShellApplication {
  name = "kelp-deps";
  runtimeInputs = [
    kelp
    pkgs.go
    pkgs.git
    pkgs.jq
  ];
  text = ''
    ${lib.concatStrings (
      lib.mapAttrsToList (n: v: "export ${n}=${lib.escapeShellArg v}\n") shellVariables
    )}
    while [ ! -e go.mod ]; do
      [ "$PWD" != / ] || { echo "no go.mod here or above" >&2; exit 1; }
      cd ..
    done
    # kelp deps edits go.mod and names the go command that fetches the rest.
    plan=$(kelp deps --json) || { kelp deps || exit 1; }
    jq -r 'select(.action == "run").command' <<<"$plan" | while read -r fetch; do
      echo "$fetch"
      sh -c "$fetch"
    done
    if [ -d vendor ]; then
      exit
    fi
    work=$(mktemp -d)
    trap 'rm -rf "$work"' EXIT
    if [ -e go.sum ]; then
      go mod download
      go mod vendor -o "$work/vendor"
    fi
    if [ -d "$work/vendor" ]; then
      nix --extra-experimental-features nix-command hash path "$work/vendor" >vendor.hash
      echo "vendor.hash: $(cat vendor.hash)"
    else
      rm -f vendor.hash
    fi
  '';
}
