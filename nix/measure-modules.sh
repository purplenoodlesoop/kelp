# Measures per-module builds on a synthetic codebase (SPEC.md section 12,
# stage 7) and prints a section for doc/measurements.md. Run through
# "nix run .#measure-modules -- [modules]"; JOBS sets --max-jobs, which is one
# for each processor otherwise. With SHAPE=island it builds the programs of
# kelp-island (the tag kelp-island-history of island) and edits declarations there. REVISION names a commit whose
# library and compiler are measured instead of the checkout's.
set -euo pipefail
count=${1:-2000}
jobs=${JOBS:-$(nproc)}
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
# Nix resolves the path; so must the script, to edit the same files.
work=$(cd "$work" && pwd -P)
repo=$PWD

# The processor time that the whole machine has spent, in seconds, where the
# kernel tells: Nix builds in processes that are not ours.
spent() {
  if [ -r /proc/stat ]; then
    awk '/^cpu / { printf "%.2f", ($2 + $3 + $4 + $7 + $8) / 100 }' /proc/stat
  else
    echo 0
  fi
}
# seconds <command>: "<time> | <processor time>"
seconds() {
  local start end before after
  before=$(spent)
  start=$(date +%s.%N)
  "$@" >"$work/log" 2>&1 || { tail -40 "$work/log" >&2; touch "$work/failed"; return 1; }
  end=$(date +%s.%N)
  after=$(spent)
  awk -v a="$start" -v b="$end" -v c="$before" -v d="$after" 'BEGIN { printf "%.1f s | %.1f s", b - a, d - c }'
}
main='"Main"'
if [ "${SHAPE:-}" = island ]; then main='{ island-coordinator = "Coordinator"; island-agent = "HomeAgent"; }'; fi
project() { echo "(import $repo/nix/measure-modules.nix { repo = \"$repo\"; revision = \"${REVISION:-}\"; src = $1; main = $2; })"; }
expr=$(project "$work/src" "$main").program
evaluate() { nix eval --impure --raw --expr "($expr).drvPath"; }
build() { nix build -L --impure --no-link --max-jobs "$jobs" --expr "$expr"; }
checks() { nix build -L --impure --no-link --max-jobs "$jobs" --expr "$(project "$work/src" "$main").checks"; }
built() { grep -c "^building '" "$work/log" || true; }

# The library and the Go standard library are built once for all programs.
mkdir -p "$work/small"
printf 'module example.org/synthetic\n\ngo 1.23\n' >"$work/small/go.mod"
printf 'import go "fmt" as Fmt\n\nmain[Go]() {\n  _ = try(() -> Fmt.Println(1))\n  ()\n}\n' >"$work/small/Main.kelp"
shared=$(seconds nix build --impure --no-link --max-jobs "$jobs" --expr "$(project "$work/small" '"Main"').program")

row() {
  if [ -e "$work/failed" ]; then exit 1; fi
  echo "| $1 | $2 | $3 |"
}

if [ "${SHAPE:-}" = island ]; then
  git clone --quiet https://github.com/purplenoodlesoop/island "$work/src"
  git -C "$work/src" checkout --quiet cb92331
  cd "$work/src"
  # This commit was written against a name of Lib.Http that changed before both
  # revisions in doc/measurements.md, bfd7aa5 and 34b0cec.
  sed -i 's/ClientLimits(body/ClientOptions(...Http.clientDefaults, body/; s/ClientLimits/ClientOptions/g' HomeAgent.kelp
  # Which Go modules there are depends on the wrapper libraries that are measured.
  nix run --impure --expr "$(project "$work/src" "$main").deps" >&2
  # renamed <name>: a declaration of all modules gets another name, with its uses.
  renamed() { grep -rlw --include='*.kelp' "$1" . | xargs sed -i "s/\b$1\b/$1Again/g"; }
  echo "| kelp-island | Time | Processor time | Derivations built |"
  echo "|---|---|---|---|"
  row "What all programs share, with a program of one module" "$shared" ""
  row "Evaluation" "$(seconds evaluate)" ""
  row "Cold build" "$(seconds build)" "$(built)"
  row "Build, nothing changed" "$(seconds build)" "$(built)"
  sed -i '/^Bool _isNext(/!s/\b_isNext(/_isNext(0, /g; s/^Bool _isNext(/&Int _unused, /' Island/Roster.kelp
  row "A private function's signature in a module that 30 import (Roster._isNext)" "$(seconds build)" "$(built)"
  renamed usableSighting
  row "The name of a function that one module uses (Candidates.usableSighting)" "$(seconds build)" "$(built)"
  printf '\nInt another = 1\n' >>Island/Roster.kelp
  row "A new constant in a module that 30 import (Roster)" "$(seconds build)" "$(built)"
  exit
fi

bash nix/synthetic.sh "$work/src" "$count"
kelp -C "$work/src" fmt . >/dev/null

# Another run's modules in the store would make this one's cold build warm.
stamp=$(date +%s)
for f in "$work"/src/L*/*.kelp; do printf '\nInt stamp = %s\n' "$stamp" >>"$f"; done

echo "| Step on $count modules | Time | Processor time | Derivations built, or modules checked |"
echo "|---|---|---|---|"
row "What all programs share, with a program of one module" "$shared" "$(built)"
row "First evaluation, which writes the derivations" "$(seconds evaluate)" ""
row "Evaluation again" "$(seconds evaluate)" ""
row "Cold build" "$(seconds build)" "$(built)"
steps=$(sed -n 's/.*> step //p' "$work/log" | awk -v jobs="$jobs" '
  { n[$1]++; t[$1] += $2; all += $2 }
  END { for (s in n) printf "%s: %d steps, %.0f ms each; ", s, n[s], t[s] / n[s] / 1000
        printf "all of them %.1f s on %d jobs", all / 1000000 / jobs, jobs }')
row "Build, nothing changed" "$(seconds build)" "$(built)"
row "All checks after it" "$(seconds checks)" "$(built)"
sed -i.bak 's/sum + part % limit/sum + part % limit + 1/' "$work/src/L0/M0.kelp"
rm "$work/src/L0/M0.kelp.bak"
row "One-line edit of a body in a module of the lowest layer" "$(seconds build)" "$(built)"
row "All checks after it" "$(seconds checks)" "$(built)"
printf '\nInt more = 1\n' >>"$work/src/L$(((count - 1) / 50))/M$((count - 1)).kelp"
row "A new constant in a module of the highest layer" "$(seconds build)" "$(built)"
mid=$((count / 2))
midfile=$work/src/L$((mid / 50))/M$mid.kelp
# Only the module itself uses the function whose signature changes.
sed -i.bak "s/^Int weight(Item$mid item)/Int weight(Item$mid item, Int extra)/; s/weight(make(n))/weight(make(n), 0)/g" "$midfile"
rm "$midfile.bak"
row "A changed signature in a module of the middle layer" "$(seconds build)" "$(built)"
cd "$work/src"
kelpBuild() { kelp build --timings -o "$work/bin" Main.kelp; }
checkedModules() { sed -n 's/^modules: .*checked \([0-9]*\),.*/\1/p' "$work/log"; }
row "kelp build, cold" "$(seconds kelpBuild)" "$(checkedModules)"
row "kelp build, nothing changed" "$(seconds kelpBuild)" "$(checkedModules)"
sed -i.bak 's/sum + part % limit/sum + part % limit + 2/' L0/M0.kelp
rm L0/M0.kelp.bak
row "kelp build, a body in a module of the lowest layer" "$(seconds kelpBuild)" "$(checkedModules)"
cp "$work/log" "$work/bodylog"
sed -i.bak "s/, Int extra)/, Int extra, Int more)/; s/weight(make(n), 0)/weight(make(n), 0, 0)/g" "$midfile"
rm "$midfile.bak"
row "kelp build, a changed signature in a module of the middle layer" "$(seconds kelpBuild)" "$(checkedModules)"
echo
echo "Phases of kelp build after the edit of a body:"
sed -n 's/^  //p' "$work/bodylog"
echo
echo "The steps of the cold build themselves: $steps."
