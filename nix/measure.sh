# Measures SPEC.md section 11 item 8 and rewrites the first part of
# doc/measurements.md; what follows its first "## " heading is kept. Run
# through "nix run .#measure" from anywhere in the repository.
set -euo pipefail

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
go build -o "$work/kelp" ./cmd/kelp
cp -R examples/users "$work/users"
rm -rf "$work/users/_kelp"
cd "$work/users"

# Kelp's own time and go build's time, from the --timings report.
split() {
  sed -n 's/^  total *\([0-9.]*ms\)  (kelp \([0-9.]*ms\), go \([0-9.]*ms\))$/| \2 | \3 | \1 |/p' "$1"
}
modules() {
  sed -n 's/^modules: \(.*\)$/\1/p' "$1"
}

# 1. Cold: no _kelp directory and an empty Go build cache.
GOCACHE="$work/gocache" "$work/kelp" build --timings Main.kelp 2>"$work/cold"
# 2. Cold Kelp cache, warm Go cache: what a fresh checkout costs on a
#    machine that has built Go code before.
rm -rf _kelp
GOCACHE="$work/gocache" "$work/kelp" build --timings Main.kelp 2>"$work/warmgo"
# 3. Unchanged rebuild.
GOCACHE="$work/gocache" "$work/kelp" build --timings Main.kelp 2>"$work/noop"
# 4. One-line edit of a function body in Users.kelp, a module every other
#    module imports.
sed -i.bak 's/"no user with id "/"there is no user with id "/' Users.kelp
rm -f Users.kelp.bak
GOCACHE="$work/gocache" "$work/kelp" build --timings Main.kelp 2>"$work/edit"

cd - >/dev/null
kept=$(sed -n '/^## /,$p' doc/measurements.md)
{
  echo "# Measurements"
  echo
  echo "Produced by \`nix run .#measure\` (nix/measure.sh): \`kelp build --timings\` of"
  echo "\`examples/users\` in a temporary copy. Wall-clock times of one run each;"
  echo "\"kelp\" is the compiler's own time (discover, parse, interface, check, emit,"
  echo "write), \"go build\" is the go command compiling and linking the generated code."
  echo
  echo "Machine: $(uname -s) $(uname -m), $(getconf _NPROCESSORS_ONLN 2>/dev/null || echo '?') logical CPUs, $(go version | cut -d' ' -f3)."
  echo
  echo "| Build | Kelp | go build | Total |"
  echo "|---|---|---|---|"
  echo "$(split "$work/cold" | sed 's/^/| Cold: no _kelp, empty Go cache /')"
  echo "$(split "$work/warmgo" | sed 's/^/| No _kelp, warm Go cache /')"
  echo "$(split "$work/noop" | sed 's/^/| Rebuild, nothing changed /')"
  echo "$(split "$work/edit" | sed 's/^/| Rebuild after a one-line body edit of Users.kelp /')"
  echo
  echo "Modules per build (checked = recompiled, cached = taken from the incremental cache):"
  echo
  echo "- cold: $(modules "$work/cold")"
  echo "- no _kelp, warm Go cache: $(modules "$work/warmgo")"
  echo "- nothing changed: $(modules "$work/noop")"
  echo "- one-line edit: $(modules "$work/edit")"
  echo
  echo "Phase times of the cold build (its \"discover\" includes hashing the compiler"
  echo "executable once for the cache key; \"go import\" is go/packages loading the"
  echo "type information of the Go packages the example imports):"
  echo
  echo '```'
  sed -n '/^timings/,/^  total/p' "$work/cold"
  echo '```'
  echo
  echo "Phase times of the one-line-edit rebuild:"
  echo
  echo '```'
  sed -n '/^timings/,/^  total/p' "$work/edit"
  echo '```'
  if [ -n "$kept" ]; then
    printf '\n%s\n' "$kept"
  fi
} >doc/measurements.md
cat doc/measurements.md
