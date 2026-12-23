package emit

import (
	"io/fs"
	"strings"
	"testing"

	"kelp"
)

// TestSortedMapStaysBalanced compiles Std.SortedMap as a module of a program,
// together with tests that look at its trees: the sizes are right, the keys in
// order, and no subtree more than three times as large as its neighbour.
func TestSortedMapStaysBalanced(t *testing.T) {
	goTool(t)
	data, err := fs.ReadFile(kelp.StdFS, "std/Std/SortedMap.kelp")
	if err != nil {
		t.Fatal(err)
	}
	// A program has no natives: _list gets a body.
	src, native, ok := strings.Cut(string(data), "\nArray<b> _list(")
	_, rest, ok2 := strings.Cut(native, ")\n")
	if !ok || !ok2 {
		t.Fatal("the native _list is not where this test expects it")
	}
	src += `
Array<b> _list(
  t tree,
  Int count,
  Bool fn(t) isLeaf,
  t fn(t) left,
  t fn(t) right,
  b fn(t) item
) {
  if isLeaf(tree) {
    []
  } else {
    _list(left(tree), 0, isLeaf, left, right, item) ++ [item(tree)] ++
      _list(right(tree), 0, isLeaf, left, right, item)
  }
}
` + rest + balanceTests
	res, stderr := runKelpTests(t, compileKelp(t, map[string]string{"SortedMap": src}))
	if len(res) != 3 {
		t.Fatalf("%d tests ran\n%s", len(res), stderr)
	}
	for _, r := range res {
		if r.Status != "pass" {
			t.Errorf("%s, line %d: %s", r.Test, r.Span.Start.Line, r.Message)
		}
	}
}

const balanceTests = `
Bool _isSound(_Tree<Int, Int> tree) {
  match tree {
    _Leaf -> True,
    _Node(size, key, left, right, ...) -> {
      l = _size(left)
      r = _size(right)
      size == l + r + 1 && (l + r <= 1 || l <= 3 * r && r <= 3 * l) &&
        _isBelow(left, key) && _isAbove(right, key) && _isSound(left) && _isSound(right)
    }
  }
}

Bool _isBelow(_Tree<Int, Int> tree, Int limit) {
  match _lastOf(tree) {
    Some((key, _)) -> key < limit,
    None -> True
  }
}

Bool _isAbove(_Tree<Int, Int> tree, Int limit) {
  match _firstOf(tree) {
    Some((key, _)) -> key > limit,
    None -> True
  }
}

_check[Test](SortedMap<Int, Int> map) {
  SortedMap(tree) = map
  Test.assert(_isSound(tree))
}

Int _next(Int state) {
  (state * 1103515245 + 12345) % 2147483648
}

randomOperations[Test]() {
  Foldable.forEach([50, 1000], (keys) -> {
    (last, _) = Foldable.fold(Array.range(0, 6000), (Empty.empty(), 1), (state, step) -> {
      (map, seed) = state
      n = seed / 65536
      key = n / 8 % keys
      newer = if n % 8 < (if step % 2000 < 1000 { 6 } else { 2 }) {
        insert(map, key, step)
      } else {
        remove(map, key)
      }
      _check(newer)
      (newer, _next(seed))
    })
    _check(last)
  })
}

ascendingAndDescending[Test]() {
  up = Foldable.fold(Array.range(0, 600), Empty.empty(), (map, n) -> {
    _check(map)
    insert(map, n, n)
  })
  none = Foldable.fold(Array.range(0, 600), up, (map, n) -> {
    _check(map)
    remove(map, n)
  })
  _check(none)
  down = Foldable.fold(Array.range(0, 600), Empty.empty(), (map, n) -> {
    _check(map)
    insert(map, -n, n)
  })
  _check(down)
}

slicesAndUnions[Test]() {
  Foldable.forEach(Array.range(0, 80), (n) -> {
    map = fromArray(Functor.map(Array.range(0, n * 3), (i) -> (i * 2, i)))
    _check(map)
    _check(slice(map, n, n * 4))
    _check(slice(map, n * 2, n * 2 + 3))
    other = fromArray(Functor.map(Array.range(0, 40), (i) -> (i * n - 50, i)))
    _check(map ++ other)
    _check(other ++ map)
    _check(map ++ slice(other, 0, 100))
  })
}
`
