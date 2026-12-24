# Measures SPEC.md section 11 item 8 and rewrites the first part of
# doc/measurements.md; what follows its first "## " heading is kept. Run
# through "nix run .#measure" from anywhere in the repository.
set -euo pipefail

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
work=$(cd "$work" && pwd -P)
repo=$PWD
cp -R examples/users "$work/users"
project="(import $repo/nix/measure-modules.nix { repo = \"$repo\"; src = $work/users; })"

# row <what> <output of the project>: the time of a build with evaluation, what
# the steps took of it, and how many there were.
row() {
  local start end
  start=$(perl -MTime::HiRes=time -e 'print time')
  nix build -L --impure --no-link --expr "$project.$2" >"$work/log" 2>&1 || { cat "$work/log" >&2; exit 1; }
  end=$(perl -MTime::HiRes=time -e 'print time')
  awk -v what="$1" -v time="$(echo "$start $end" | awk '{ print $2 - $1 }')" '
    /> step / { n++; sum += $NF }
    END { printf "| %s | %.2f s | %.2f s | %d |\n", what, time, sum / 1000000, n }' "$work/log"
}

# What all programs share is there before.
nix build --impure --no-link --expr "[ $project.program $project.check ]" 2>"$work/log" || { cat "$work/log" >&2; exit 1; }
{
  # No store has these modules yet.
  for f in "$work"/users/*.kelp; do printf '\nInt stamp = %s\n' "$(date +%s)" >>"$f"; done
  row "First build of the program" program
  row "Nothing changed" program
  sed -i.bak 's/no user with/there is no user with/' "$work/users/Users.kelp"
  if cmp -s "$work/users/Users.kelp" "$work/users/Users.kelp.bak"; then echo "measure.sh: nothing to edit" >&2; exit 1; fi
  rm "$work/users/Users.kelp.bak"
  row "The errors of all modules after a one-line edit of a body in Users.kelp" check
  row "The program after it" program
} >"$work/rows"

kept=$(sed -n '/^## /,$p' doc/measurements.md)
{
  echo "# Measurements"
  echo
  echo "Produced by \`nix run .#measure\` (nix/measure.sh): \`nix build\` of"
  echo "\`examples/users\` in a temporary copy. Wall-clock times of one run each, with"
  echo "evaluation. The steps are Kelp and Go's compiler and linker; they run beside each"
  echo "other, so all of them together can take longer than the build. What all programs"
  echo "share, such as the standard library, is built before."
  echo
  echo "Machine: $(uname -s) $(uname -m), $(getconf _NPROCESSORS_ONLN 2>/dev/null || echo '?') logical CPUs, $(nix --version)."
  echo
  echo "| Build | Time | The steps together | Steps |"
  echo "|---|---|---|---|"
  cat "$work/rows"
  if [ -n "$kept" ]; then
    printf '\n%s\n' "$kept"
  fi
} >"$work/measurements.md"
mv "$work/measurements.md" doc/measurements.md
sed '/^## /,$d' doc/measurements.md
