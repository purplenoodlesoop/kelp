# Times "kelp check" without Kelp's own cache, five times each: cold, with an
# empty import cache, and warm. Arguments: the kelp binary, then project
# directories. Prints the median of the total in milliseconds.
set -eu
kelp=$1; shift
: "${GOCACHE:=$(go env GOCACHE)}"; export GOCACHE
work=$(mktemp -d)
run() { # cache directory, project
  XDG_CACHE_HOME=$1 KELP_GOIMPORT_CACHE=$1/goimport HOME=$1 GOMODCACHE=$mods "$kelp" -C "$2" check --no-cache --timings Main.kelp 2>&1 |
    sed -n 's/^  total *\([0-9.]*\)ms.*/\1/p'
}
mods=$(go env GOMODCACHE)
median() { sort -n | sed -n 3p; }
for p in "$@"; do
  cold=$(for i in 1 2 3 4 5; do mkdir "$work/$(basename "$p")$i"; run "$work/$(basename "$p")$i" "$p"; done | median)
  warm=$(for i in 1 2 3 4 5; do run "$work/$(basename "$p")1" "$p"; done | median)
  echo "$p: cold $cold ms, warm $warm ms"
done
