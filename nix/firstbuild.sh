# Times what finding the errors of a project costs, five times each: the step
# that looks at its Go packages, which runs when it imports a new one, and the
# check itself. Arguments: project directories. Prints the medians in
# milliseconds.
set -eu
repo=$(cd "$(dirname "$0")/.." && pwd -P)
again() { # what nix calls the derivation
  for i in 1 2 3 4 5; do
    nix build -L --no-link --rebuild "$1^*" 2>&1 | sed -n 's/.*> step [a-z-]* //p'
  done | sort -n | awk 'NR == 3 { printf "%d ms", $1 / 1000 }'
}
for p in "$@"; do
  project="(import $repo/nix/measure-modules.nix { repo = \"$repo\"; src = $(cd "$p" && pwd -P); })"
  nix build --impure --no-link --expr "$project.check"
  check=$(nix eval --impure --raw --expr "$project.check.drvPath")
  packages=$(nix-store --query --references "$check" | grep -- '-kelp-go-packages.drv$' || true)
  echo "$p: its Go packages $(if [ -n "$packages" ]; then again "$packages"; else echo none; fi), the check $(again "$check")"
done
