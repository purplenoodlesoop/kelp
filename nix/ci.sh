# Runs the checks of the flake:  ci.sh <directory> [part]
#
# A part is one of ciParts in nix/go.nix; "rest" begins with "format" and ends
# there when that fails. Without a part, all checks are run.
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

options=(--keep-going --print-build-logs --option extra-substituters "${stores[*]}")
# build <part>
build() {
  nix eval --raw ".#ciParts.$system.$1" --apply 'toString' | tr ' ' '\n' |
    sed "s/^/.#checks.$system./" |
    xargs nix build --no-link "${options[@]}" ".#devShells.$system.default"
}

status=0
case ${2:-} in
  "") nix flake check "${options[@]}" || status=$? ;;
  rest) { build format && build rest; } || status=$? ;;
  *) build "$2" || status=$? ;;
esac

# keep <part> <flake output>: adds what was built to the part, and removes what
# the output no longer names. Nix does not fetch the result of a check that is
# already in the part, so what is there and still named has to stay.
keep() {
  local store="file://$dir/$1?compression=zstd&parallel-compression=true"
  mkdir -p "$dir/$1"
  nix eval --raw ".#$2.$system" \
    --apply 'all: toString (map (c: "${c.outPath}\n") (builtins.attrValues all))' |
    tr -d ' ' >"$dir/named"
  while read -r path; do
    if nix path-info "$path" >/dev/null 2>&1; then echo "$path"; fi
  done <"$dir/named" | xargs -r nix copy --no-check-sigs --to "$store"

  while read -r path; do
    hash=${path#/nix/store/}
    if [ -e "$dir/$1/${hash%%-*}.narinfo" ]; then echo "$path"; fi
  done <"$dir/named" | xargs -r nix path-info -r --store "$store" |
    sed 's|^/nix/store/\([^-]*\)-.*|\1.narinfo|' >"$dir/wanted"
  # Nothing was built when every check was in the other part already. Then
  # nothing is kept either, rather than an empty part under this key.
  if ! ls "$dir/$1"/*.narinfo >/dev/null 2>&1; then
    rm -rf "${dir:?}/$1" "$dir/named" "$dir/wanted"
    return
  fi
  for info in "$dir/$1"/*.narinfo; do
    grep -qxF "$(basename "$info")" "$dir/wanted" || rm -f "$info"
  done
  sed -n 's|^URL: nar/||p' "$dir/$1"/*.narinfo >"$dir/wanted"
  for nar in "$dir/$1"/nar/*; do
    grep -qxF "$(basename "$nar")" "$dir/wanted" || rm -f "$nar"
  done
  rm -f "$dir/named" "$dir/wanted"
}
keep checks checks
if [ ! -e "$dir/tools/nix-cache-info" ]; then
  keep tools ciKeeps
fi
du -sh "$dir"
exit "$status"
