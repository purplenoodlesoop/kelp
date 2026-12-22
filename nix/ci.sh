# Runs every check of the flake:  ci.sh <directory>
#
# The directory holds two Nix binary caches that CI keeps between runs:
# "tools", which changes with the pinned Go and nixpkgs, and "checks", with the
# compiler and the results of the checks that passed. A check whose inputs did
# not change is in there and does not run again.
set -euo pipefail
dir=$(mkdir -p "$1" && cd "$1" && pwd)
system=$(nix eval --impure --raw --expr builtins.currentSystem)

stores=()
for part in tools checks; do
  if [ -e "$dir/$part/nix-cache-info" ]; then
    # Signed by nobody: the directory is as trusted as the checkout.
    stores+=("file://$dir/$part?trusted=true&priority=10")
  fi
done

status=0
nix flake check --keep-going --print-build-logs --option extra-substituters "${stores[*]}" || status=$?

# keep <part> <flake output>: stores what was built, without what it refers to,
# which is in the public cache or built here too.
keep() {
  nix eval --json ".#$2.$system" --apply 'builtins.mapAttrs (_: c: c.outPath)' |
    tr ',' '\n' | sed -n 's/.*"\(\/nix\/store\/[^"]*\)".*/\1/p' |
    while read -r path; do
      if nix path-info "$path" >/dev/null 2>&1; then echo "$path"; fi
    done >"$dir/paths"
  rm -rf "$dir/$1.new"
  xargs nix copy --no-recursive --no-check-sigs --to "file://$dir/$1.new?compression=zstd&parallel-compression=true" <"$dir/paths"
  rm -rf "${dir:?}/$1"
  mv "$dir/$1.new" "$dir/$1"
}
keep checks checks
if [ ! -e "$dir/tools/nix-cache-info" ]; then
  keep tools ciKeeps
fi
rm -f "$dir/paths"
du -sh "$dir"/*
exit "$status"
