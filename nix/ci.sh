# Runs the checks of the flake:
#
#   ci.sh <directory> [part [key]]   checks a part, or without one everything
#   ci.sh plan <machine>...          says which parts are due to be checked, and which
#                                    results of other branches to take over
#
# A part is one of ciParts in nix/go.nix. "tools" is what checks need and only the
# pinned Go and nixpkgs change; "rest" begins with "format" and ends there when
# that fails.
#
# The directory holds a Nix binary cache for each part that CI kept from earlier
# runs. A check whose inputs did not change is in there and does not run again.
#
# A part has a key, which stands for all that its checks are made from (ciKeys in
# nix/outputs.nix). When all of them pass, CI leaves an artifact with that key,
# and where there is one the part is not checked again, on whatever branch.
#
# macOS has an old bash, which this has to run with too.
set -euo pipefail

name() { echo "kept-$1-$2-$3"; }

# passed <name>: the run that left the artifact, if any.
passed() {
  # A fork can leave artifacts too, and is not believed.
  gh api "repos/$GITHUB_REPOSITORY/actions/artifacts?name=$1&per_page=100" |
    jq -r '[.artifacts[] | select(.expired | not) | .workflow_run
      | select(.repository_id != null and .head_repository_id == .repository_id) | .id] | first // ""'
}

# plan <machine>: a line of JSON for each part.
plan() {
  local system keys tools part key by
  case $1 in
    ubuntu-latest) system=x86_64-linux ;;
    ubuntu-24.04-arm) system=aarch64-linux ;;
    macos-latest) system=aarch64-darwin ;;
    *) echo "unknown machine: $1" >&2 && exit 1 ;;
  esac
  keys=$(nix eval --json ".#ciKeys.$system")
  tools=$(jq -r .tools <<<"$keys")
  for part in $(jq -r 'keys[]' <<<"$keys"); do
    key=$(jq -r --arg part "$part" '.[$part]' <<<"$keys")
    by=$(passed "$(name "$1" "$part" "$key")") || {
      echo "GitHub does not say whether $part has passed, so it is checked." >&2
      by=""
    }
    echo "$1 $part: ${by:+passed in run }${by:-to be checked}" >&2
    jq -cn --arg os "$1" --arg part "$part" --arg key "$key" --arg by "$by" \
      --arg name "$(name "$1" "$part" "$key")" --arg tools "$(name "$1" tools "$tools")" \
      '$ARGS.named'
  done
}

if [ "$1" = plan ]; then
  shift
  plans=$(mktemp -d)
  # At the same time: each evaluates the flake for another system.
  pids=
  for machine; do
    (plan "$machine" >"$plans/$machine") &
    pids="$pids $!"
  done
  for pid in $pids; do wait "$pid"; done
  # What the caches of this branch have need not be taken over.
  here=$(gh api --paginate "repos/$GITHUB_REPOSITORY/actions/caches?ref=$GITHUB_REF&key=kept-&per_page=100" |
    jq -r '.actions_caches[].key') || here=""
  for machine; do cat "$plans/$machine"; done |
    jq -rs --arg here "$here" '($here | split("\n")) as $here
      | "due=\(map(select(.by == "")))",
        "take=\(map(select(.by != "" and (.name | IN($here[]) | not))))"'
  rm -r "$plans"
  exit
fi

dir=$(mkdir -p "$1" && cd "$1" && pwd)
part=${2:-}
system=$(nix eval --impure --raw --expr builtins.currentSystem)

# What passes here is kept under the key that the plan was made with.
if [ -n "${3:-}" ] && [ "$(nix eval --raw ".#ciKeys.$system.$part")" != "$3" ]; then
  echo "This machine has another key for $part than $3" >&2
  exit 1
fi

stores=
for info in "$dir"/*/nix-cache-info; do
  if [ -e "$info" ]; then
    # Signed by nobody: the directory is as trusted as the checkout.
    stores="$stores file://$(dirname "$info")?trusted=true&priority=10"
  fi
done

options=(--keep-going --print-build-logs --option extra-substituters "$stores")
# A suite of Go's tests keeps all processors busy by itself. Side by side they take
# longer, and on macOS each came near the time that Go gives it.
case $part in conformance | emitter | programs | steps) options+=(--max-jobs 1) ;; esac
# build <part>
build() {
  nix eval --raw ".#ciParts.$system.$1" --apply 'toString' | tr ' ' '\n' |
    sed "s/^/.#$from.$system./" |
    xargs nix build --no-link "${options[@]}"
}

status=0
from=checks
case $part in
  "") nix flake check "${options[@]}" || status=$? ;;
  tools) from=ciKeeps && build tools || status=$? ;;
  rest) { build format && build rest; } || status=$? ;;
  *) build "$part" || status=$? ;;
esac
if [ -z "$part" ]; then exit "$status"; fi

# Adds what was built to the part's cache, and removes what the part no longer
# names. Nix does not fetch the result of a check that is in the cache already, so
# what is there and still named has to stay.
kept=$dir/$part
store="file://$kept?compression=zstd&parallel-compression=true"
mkdir -p "$kept"
nix eval --raw ".#ciPaths.$system.$part" >"$dir/named"
while read -r path; do
  if nix path-info "$path" >/dev/null 2>&1; then echo "$path"; fi
done <"$dir/named" | xargs -r nix copy --no-check-sigs --to "$store"

while read -r path; do
  hash=${path#/nix/store/}
  if [ -e "$kept/${hash%%-*}.narinfo" ]; then echo "$path"; fi
done <"$dir/named" | xargs -r nix path-info -r --store "$store" |
  sed 's|^/nix/store/\([^-]*\)-.*|\1.narinfo|' >"$dir/wanted"
if ls "$kept"/*.narinfo >/dev/null 2>&1; then
  for info in "$kept"/*.narinfo; do
    grep -qxF "$(basename "$info")" "$dir/wanted" || rm -f "$info"
  done
  sed -n 's|^URL: nar/||p' "$kept"/*.narinfo >"$dir/wanted"
  for nar in "$kept"/nar/*; do
    grep -qxF "$(basename "$nar")" "$dir/wanted" || rm -f "$nar"
  done
else
  # Nothing passed.
  rm -rf "$kept"
fi
rm -f "$dir/named" "$dir/wanted"
du -sh "$dir"
exit "$status"
