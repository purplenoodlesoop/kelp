# Measures per-module builds on a synthetic codebase (SPEC.md section 12,
# stage 7) and prints a section for doc/measurements.md. Run through
# "nix run .#measure-modules -- [modules]"; JOBS sets --max-jobs, which is one
# for each processor otherwise.
set -euo pipefail
count=${1:-2000}
jobs=${JOBS:-$(nproc)}
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
# Nix resolves the path; so must the script, to edit the same files.
work=$(cd "$work" && pwd -P)
repo=$PWD

bash nix/synthetic.sh "$work/src" "$count"
kelp -C "$work/src" fmt . >/dev/null

# Another run's modules in the store would make this one's cold build warm.
stamp=$(date +%s)
for f in "$work"/src/L*/*.kelp; do printf '\nInt stamp = %s\n' "$stamp" >>"$f"; done

seconds() {
  local start end
  start=$(date +%s.%N)
  "$@" >"$work/log" 2>&1 || { tail -40 "$work/log" >&2; exit 1; }
  end=$(date +%s.%N)
  awk -v a="$start" -v b="$end" 'BEGIN { printf "%.1f s", b - a }'
}
expr="import $repo/nix/measure-modules.nix { repo = \"$repo\"; src = $work/src; }"
evaluate() { nix eval --impure --raw --expr "($expr).drvPath"; }
build() { nix build -L --impure --no-link --max-jobs "$jobs" --expr "$expr"; }
built() { grep -c "^building '" "$work/log" || true; }

# The library and the Go standard library are built once for all programs.
mkdir -p "$work/small"
cp "$work/src/go.mod" "$work/small/"
printf 'import go "fmt" as Fmt\n\nmain[Go]() {\n  _ = try(() -> Fmt.Println(1))\n  ()\n}\n' >"$work/small/Main.kelp"
shared=$(seconds nix build --impure --no-link --max-jobs "$jobs" --expr "${expr/$work\/src/$work/small}")

row() { echo "| $1 | $2 | $3 |"; }
echo "| Step on $count modules | Time | Derivations built |"
echo "|---|---|---|"
row "What all programs share, with a program of one module" "$shared" "$(built)"
row "First evaluation, which writes the derivations" "$(seconds evaluate)" ""
row "Evaluation again" "$(seconds evaluate)" ""
row "Cold build" "$(seconds build)" "$(built)"
steps=$(sed -n 's/.*> step //p' "$work/log" | awk -v jobs="$jobs" '
  { n[$1]++; t[$1] += $2; all += $2 }
  END { for (s in n) printf "%s: %d steps, %.0f ms each; ", s, n[s], t[s] / n[s] / 1000
        printf "all of them %.1f s on %d jobs", all / 1000000 / jobs, jobs }')
row "Build, nothing changed" "$(seconds build)" "$(built)"
sed -i.bak 's/sum + part % limit/sum + part % limit + 1/' "$work/src/L0/M0.kelp"
rm "$work/src/L0/M0.kelp.bak"
row "One-line edit of a body in a module of the lowest layer" "$(seconds build)" "$(built)"
printf '\nInt more = 1\n' >>"$work/src/L$(((count - 1) / 50))/M$((count - 1)).kelp"
row "A new constant in a module of the highest layer" "$(seconds build)" "$(built)"
mid=$((count / 2))
sed -i.bak "s/^Int weight(Item$mid item)/Int weight(Item$mid item, Int extra)/; s/weight(make(n))/weight(make(n), 0)/g" "$work/src/L$((mid / 50))/M$mid.kelp"
rm "$work/src/L$((mid / 50))/M$mid.kelp.bak"
row "A changed signature in a module of the middle layer" "$(seconds build)" "$(built)"
cd "$work/src"
row "kelp build, cold" "$(seconds kelp build -o "$work/bin" Main.kelp)" ""
sed -i.bak 's/sum + part % limit/sum + part % limit + 2/' L0/M0.kelp
rm L0/M0.kelp.bak
row "kelp build, the same one-line edit" "$(seconds kelp build -o "$work/bin" Main.kelp)" ""
echo
echo "The steps of the cold build themselves: $steps."
