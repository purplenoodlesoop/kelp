# "nix run .#deps" in a Kelp project, for after an import of a new Go package.
#
# go mod tidy does the work. What it cannot know is what Kelp code imports, and
# which versions the wrapper libraries and packages were written for; Nix has
# read both from the sources. go.sum pins the modules, but its hashes are of
# another kind than Nix's, which has to know its own before it fetches
# anything, so vendor.hash is computed here.
{ pkgs, deps }:
let
  requirements = pkgs.writeText "requirements" (
    pkgs.lib.concatMapStrings (file: "${file}\n") deps.requirements
  );
in
pkgs.writeShellApplication {
  name = "deps";
  runtimeInputs = [
    pkgs.go
    pkgs.git
    pkgs.jq
  ];
  text = ''
    while [ ! -e go.mod ]; do
      [ "$PWD" != / ] || { echo "no go.mod here or above" >&2; exit 1; }
      cd ..
    done
    work=$(mktemp -d)
    trap 'rm -rf "$work"' EXIT
    cp go.mod "$work/go.mod"
    ${deps.shellOverlay}

    # Of two requirements of one module Go takes the newer, and tidy keeps one.
    xargs -r -n 1 go mod edit -json <${requirements} |
      jq -r '.Require[]? | select(.Indirect | not) | "require \(.Path) \(.Version)"' >"$work/requirements"
    if [ -s "$work/requirements" ]; then
      { echo; cat "$work/requirements"; } >>go.mod
    fi
    if ! go mod tidy -overlay "$overlay"; then
      cp "$work/go.mod" go.mod
      exit 1
    fi

    if [ -d vendor ]; then
      go mod vendor -overlay "$overlay"
      exit
    fi
    rm -f vendor.hash
    go mod vendor -overlay "$overlay" -o "$work/vendor"
    if [ -d "$work/vendor" ]; then
      nix --extra-experimental-features nix-command hash path "$work/vendor" >vendor.hash
      echo "vendor.hash: $(cat vendor.hash)"
      # Nix sees no file of a repository that git does not know.
      if git rev-parse --git-dir >/dev/null 2>&1; then
        git add --intent-to-add go.sum vendor.hash
      fi
    fi
  '';
}
