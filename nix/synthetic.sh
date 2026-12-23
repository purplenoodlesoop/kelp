# Writes a Kelp project of many modules:  synthetic.sh <directory> <modules>
#
# Modules lie in layers of 50, and each imports four of the layer before it,
# as programs do that grew over time: a few hubs, most modules used by few.
# Every second module has tests, as in the programs that Kelp has.
# With SHAPE=flat each imports four of the lowest layer instead, and Main all: as
# many modules, with next to nothing below each.
set -euo pipefail
dir=$1 count=$2 width=50
mkdir -p "$dir"
printf 'module example.org/synthetic\n\ngo 1.23\n' >"$dir/go.mod"

module() { printf 'L%d.M%d' $(($1 / width)) "$1"; }

for ((i = 0; i < count; i++)); do
  layer=$((i / width))
  mkdir -p "$dir/L$layer"
  calls=""
  {
    if ((layer > 0)); then
      for k in 0 7 19 31; do
        j=$(((layer - 1) * width + (i + k) % width))
        if [ "${SHAPE:-}" = flat ]; then j=$((j % width)); fi
        echo "import $(module $j)"
        calls+=" + M$j.total(n - 1)"
      done
      echo
    fi
    cat <<EOF
type Item$i(Int id, String label, Array<Int> parts)

type State$i =
  | Empty$i
  | Loading$i(Int progress)
  | Ready$i(Item$i item)

/// The item with the given number.
Item$i make(Int id) {
  Item$i(id, label = "item " ++ Show.show(id), parts = [id, id + 1, id + 2])
}

Int limit = 10 + $i

/// Work on this layer, then on the four modules below.
Int total(Int n) {
  if n <= 0 { weight(make(n)) } else { weight(make(n))$calls }
}

Int weight(Item$i item) {
  Foldable.fold(item.parts, 0, (sum, part) -> sum + part % limit)
}

String describe(State$i state) {
  match state {
    Empty$i -> "nothing yet",
    Loading$i(progress) -> "loading " ++ Show.show(progress),
    Ready$i(item) -> item.label
  }
}

State$i next(State$i state) {
  match state {
    Empty$i -> Loading$i(progress = 0),
    Loading$i(progress) -> if progress < limit {
      Loading$i(progress = progress + 1)
    } else {
      Ready$i(item = make(progress))
    },
    Ready$i(item) -> Ready$i(item)
  }
}
EOF
    # Tests in every second module, and one with effects in one of eight.
    if ((i % 2 == 0)); then
      printf '\nfreshIsEmpty%d[Test]() {\n  Test.assertEqual("nothing yet", describe(Empty%d))\n}\n' "$i" "$i"
      printf '\nmakesThree%d[Test]() {\n  Test.assertEqual(3, Foldable.fold(make(1).parts, 0, (n, _) -> n + 1))\n}\n' "$i"
    fi
    if ((i % 8 == 0)); then
      printf '\nweighs%d[Test, Go]() {\n  Test.assert(weight(make(1)) >= 0)\n}\n' "$i"
    fi
    # A generic function in one module of five.
    if ((i % 5 == 0)); then
      cat <<EOF

Option<b> under$i(Option<a> value, b fn(a) change) {
  Functor.map(value, change)
}
EOF
    fi
  } >"$dir/L$layer/M$i.kelp"
done

last=$(((count - 1) / width))
if [ "${SHAPE:-}" = flat ]; then last=0; fi
{
  echo 'import go "fmt" as Fmt'
  for ((i = last * width; i < count; i++)); do echo "import $(module $i)"; done
  echo
  echo 'main[Go]() {'
  echo '  _ = try(() -> Fmt.Println(sum()))'
  echo '  ()'
  echo '}'
  echo
  echo 'Int sum() {'
  printf '  0'
  for ((i = last * width; i < count; i++)); do printf ' + M%d.total(2)' "$i"; done
  printf '\n}\n'
} >"$dir/Main.kelp"
