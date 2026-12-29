package emit

// Random programs over arrays, maps and sets, for what the optimizer does to
// them: pipelines become one loop, and arrays and maps that nobody shares are
// changed in place. Old versions of values stay in use, functions may crash
// at some items and loops may end early. The generator does not know the
// results: every test fails with a text of what it computed, or crashes, and
// the optimized modules have to agree with those that were checked.
//
// go test ./internal/emit -run TestRandomCollections (KELP_FUZZ_PROGRAMS and
// KELP_FUZZ_SEED widen or move the search).

import (
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"testing"
)

const collectionsPrelude = `import Std.Array
import Std.Map (Map)
import Std.Set (Set)
import Std.String

type Cell(Int a, String name, Int b)

// Larger than a value may be, so it is behind a pointer.
type Wide(Int a, (Int, Int, Int, Int) more, (Int, Int, Int, Int) rest, Int b)

type Box(Map<Int, Int> map, Array<Int> items, Int n)

effect Out {
  out(Int n)
}

Array<Int> noInts() { [] }

// Crashes at k.
Int risky(Int x, Int k) { 100 / (x - k) }

Int slow(Int x) { if x <= 0 || x > 1000 { 0 } else { 1 + slow(x - 3) } }

Array<Int> put(Array<Int> xs, Int i, Int x) {
  match Array.set(xs, i, x) {
    Some(ys) -> ys,
    None -> xs
  }
}

Array<Int> bump(Array<Int> xs, Int n) {
  if n <= 0 { xs } else { bump(put(xs, n % 5, n), n - 1) }
}

Array<Int> bumpAll(Array<Int> xs, Int n) {
  if n <= 0 { xs } else { bumpAll(Functor.map(xs, (x) -> x + n), n - 1) }
}

Array<Int> grow(Array<Int> xs, Int n) {
  if n <= 0 { xs } else { grow(xs ++ [n, n * n], n - 1) }
}

Array<Array<Int>> versions(Array<Int> xs, Int n, Array<Array<Int>> all) {
  if n <= 0 { all } else { versions(put(xs, n % 3, n), n - 1, all ++ [xs]) }
}

Map<Int, Int> fill(Map<Int, Int> m, Int n) {
  if n <= 0 { m } else { fill(Map.insert(m, n * 7 % 11, n), n - 1) }
}

(Map<Int, Int>, Map<Int, Int>) fork(Map<Int, Int> m, Int n) {
  (Map.insert(m, n, 1), Map.remove(m, n))
}

Box step(Box box, Int k) {
  Box(...box, map = Map.insert(box.map, k, box.n), items = put(box.items, k % 4, box.n), n = box.n + 1)
}

Array<Int> tail(Array<Int> xs) {
  match xs {
    [_, ...rest] -> rest,
    [] -> []
  }
}

Int total(Array<Int> xs) { Foldable.fold(xs, 0, (sum, x) -> sum * 3 + x) }

// The array is last named before what holds it is looked at.
Int heldByAnArray(Array<Int> xs, Int n) {
  held = [xs, []]
  changed = bump(xs, n)
  total(changed) * 100 + Foldable.fold(held, 0, (sum, ys) -> sum * 7 + total(ys))
}

// Fields of the items change in place, and not in the versions that are kept.
Array<Cell> older(Array<Cell> cells, Int n) {
  if n <= 0 { cells } else { older(Functor.map(cells, (c) -> Cell(...c, a = c.b + n, b = c.a)), n - 1) }
}

Array<Wide> widen(Array<Wide> cells, Int n) {
  if n <= 0 { cells } else { widen(Functor.map(cells, (c) -> Wide(...c, a = c.b + n, b = c.a)), n - 1) }
}

Int cellsOf(Array<Int> xs, Int n) {
  first = Functor.map(xs, (x) -> Cell(a = x, name = "c${x}", b = 1))
  changed = older(first, n)
  again = older(changed, 2)
  all = Functor.map(again, (c) -> "${c.a}${c.name}${c.b}")
  Foldable.fold(first, 0, (sum, c) -> sum * 3 + c.a + c.b) + String.length(Show.show(all)) +
    Foldable.fold(changed, 0, (sum, c) -> sum * 5 + c.a - c.b)
}

Int widesOf(Array<Int> xs, Int n) {
  first = Functor.map(xs, (x) -> Wide(a = x, more = (1, 2, 3, x), rest = (x, 0, 0, 0), b = 1))
  one = getOr(Array.last(first), Wide(a = 0, more = (0, 0, 0, 0), rest = (0, 0, 0, 0), b = 0))
  changed = widen(widen(first, n), 1)
  Foldable.fold(changed, 0, (sum, c) -> sum * 3 + c.a - c.b) + one.a * 7 + one.b
}

Int heldByAFunction(Array<Int> xs, Int n) {
  later = () -> total(xs)
  changed = bump(xs, n)
  total(changed) * 100 + later()
}

Int heldByAState(Array<Int> xs, Map<Int, Int> m, Int n) {
  ((sum, other), (ys, k)) = runState((xs, m), () -> {
    changed = bump(xs, n)
    more = fill(m, n)
    (old, _) = State.get()
    State.update((both) -> {
      (_, k) = both
      (changed, k)
    })
    (total(old), Foldable.sum(more))
  })
  sum * 100 + other * 10 + total(ys) + Foldable.sum(k)
}

Int heldByAMap(Array<Int> xs, Int n) {
  held = Map.insert(Map.fromArray([(1, [2])]), 2, xs)
  changed = bump(xs, n)
  total(changed) * 100 + total(getOr(Map.get(held, 2), []))
}

String showMap(Map<Int, Int> m) { Show.show(Map.toArray(m)) }

`

type collGen struct {
	r           *rand.Rand
	n           int
	arrs        []string
	maps        []string
	sets        []string
	ints        []string
	depth, fine int
}

func (g *collGen) pick(xs []string) string {
	if g.r.Intn(3) > 0 { // mostly a recent one, sometimes an old version
		return xs[len(xs)-1]
	}
	return xs[g.r.Intn(len(xs))]
}

func (g *collGen) k() string { return strconv.Itoa(g.r.Intn(12) - 1) }

// scalar is a number made of x and what is in scope.
func (g *collGen) scalar(x string) string {
	switch g.r.Intn(g.fine) {
	case 0:
		return "risky(" + x + ", " + g.k() + ")"
	case 1:
		return "slow(" + x + ")"
	case 2:
		return x + " + Array.length(" + g.pick(g.arrs) + ")"
	case 3:
		return x + " + " + g.pick(g.ints)
	case 4:
		return "getOr(Map.get(" + g.pick(g.maps) + ", " + x + "), " + g.k() + ")"
	case 5:
		return "getOr(Array.get(" + g.pick(g.arrs) + ", " + x + "), 0) + " + x
	case 6, 7:
		return x + " * " + g.k()
	case 8, 9:
		return x + " / 2"
	default:
		return x + " + " + g.k()
	}
}

func (g *collGen) test(x string) string {
	if g.r.Intn(g.fine) == 0 {
		return "risky(" + x + ", " + g.k() + ") > 9"
	}
	return []string{x + " % 2 == 0", x + " < " + g.k(), x + " != " + g.k(), x + " % 3 != 1"}[g.r.Intn(4)]
}

// arr is an array expression.
func (g *collGen) arr() string {
	g.depth++
	defer func() { g.depth-- }()
	if g.depth > 5 {
		return g.pick(g.arrs)
	}
	switch g.r.Intn(24) {
	case 0, 1:
		return g.pick(g.arrs)
	case 2, 3, 4, 5:
		return "Functor.map(" + g.arr() + ", (x) -> " + g.scalar("x") + ")"
	case 6, 7:
		return "Array.filter(" + g.arr() + ", (x) -> " + g.test("x") + ")"
	case 8, 9:
		return "Array.filterMap(" + g.arr() + ", (x) -> if " + g.test("x") + " { Some(" + g.scalar("x") + ") } else { None })"
	case 10, 11:
		return "Monad.flatMap(" + g.arr() + ", (x) -> if " + g.test("x") + " { [" + []string{"", "x", "x, " + g.scalar("x"), "x, x, x"}[g.r.Intn(4)] + "] } else { " +
			[]string{"noInts()", "[" + g.scalar("x") + "]", g.pick(g.arrs), "Array.range(0, 3)", "Functor.map([x, 2], (y) -> x + y)"}[g.r.Intn(5)] + " })"
	case 12:
		return "Array.range(" + g.k() + ", " + g.k() + ")"
	case 13:
		return "Functor.map(Array.zip(" + g.arr() + ", " + g.arr() + "), ((p, q)) -> p - q)"
	case 14:
		return "Functor.map(Array.indexed(" + g.arr() + "), ((i, x)) -> i * 10 + x)"
	case 15:
		return "Array.reverse(" + g.arr() + ")"
	case 16:
		return "put(" + g.arr() + ", " + g.k() + ", " + g.k() + ")"
	case 17:
		return "bump(" + g.arr() + ", " + g.k() + ")"
	case 18:
		return "bumpAll(" + g.arr() + ", " + g.k() + ")"
	case 19:
		return "grow(" + g.arr() + ", " + strconv.Itoa(g.r.Intn(4)) + ")"
	case 20:
		return "tail(" + g.arr() + ")"
	case 21:
		return g.arr() + " ++ " + g.arr()
	case 22:
		return "Array.sort(" + g.arr() + ", (x) -> " + g.scalar("x") + ")"
	default:
		return "Array.slice(" + g.arr() + ", 1, " + g.k() + ")"
	}
}

func (g *collGen) mapping() string {
	switch g.r.Intn(8) {
	case 0:
		return "Map.fromArray(Functor.map(" + g.arr() + ", (x) -> (x, " + g.scalar("x") + ")))"
	case 1, 2:
		return "Map.insert(" + g.pick(g.maps) + ", " + g.k() + ", " + g.pick(g.ints) + ")"
	case 3:
		return "Map.remove(" + g.pick(g.maps) + ", " + g.k() + ")"
	case 4:
		return "fill(" + g.pick(g.maps) + ", " + strconv.Itoa(g.r.Intn(20)) + ")"
	case 5:
		return "Foldable.fold(" + g.arr() + ", " + g.pick(g.maps) + ", (m, x) -> Map.insert(m, x, " + g.scalar("x") + "))"
	case 6:
		return "Foldable.fold(" + g.arr() + ", " + g.pick(g.maps) + ", (m, x) -> Map.update(m, x % 4, (old) -> Some(getOr(old, 0) + x)))"
	default:
		return "Foldable.fold(" + g.arr() + ", " + g.pick(g.maps) + ", (m, x) -> if " + g.test("x") + " { Map.remove(m, x) } else { m })"
	}
}

func (g *collGen) number() string {
	a := g.arr()
	switch g.r.Intn(18) {
	case 14:
		return "cellsOf(" + a + ", " + g.k() + ")"
	case 15:
		return "widesOf(" + a + ", " + g.k() + ")"
	case 10:
		return "heldByAnArray(" + a + ", " + g.k() + ")"
	case 11:
		return "heldByAFunction(" + a + ", " + g.k() + ")"
	case 12:
		return "heldByAState(" + a + ", " + g.pick(g.maps) + ", " + g.k() + ")"
	case 13:
		return "heldByAMap(" + a + ", " + g.k() + ")"
	case 0:
		return "Array.length(" + a + ")"
	case 1:
		return "getOr(Foldable.find(" + a + ", (x) -> " + g.test("x") + "), 7)"
	case 2:
		return "if Foldable.any(" + a + ", (x) -> " + g.test("x") + ") { 1 } else { 2 }"
	case 3:
		return "Foldable.fold(" + a + ", 1, (n, x) -> " + g.scalar("n") + " + x)"
	case 4:
		return "Foldable.sum(" + a + ")"
	case 5:
		return "Array.count(" + a + ", (x) -> " + g.test("x") + ")"
	case 6:
		return "Foldable.sum(" + g.pick(g.maps) + ")"
	case 7:
		return "getOr(Array.maximum(" + a + ", (x) -> " + g.scalar("x") + "), 0)"
	case 8:
		return "match " + a + " {\n    [] -> 0,\n    [x] -> x,\n    [x, y, ...rest] -> x - y + total(rest)\n  }"
	case 9:
		return "match Foldable.forEach(" + a + ", (x) -> if " + g.test("x") + " { Out.out(x) }) {\n    Out.out(n) -> if n > 5 { abort n },\n    else -> -5\n  }"
	default:
		return "total(" + a + ")"
	}
}

func (g *collGen) fresh(p string) string { g.n++; return p + strconv.Itoa(g.n) }

func (g *collGen) stmt(b *strings.Builder) {
	switch g.r.Intn(16) {
	case 0, 1, 2, 3, 4, 5:
		x := g.fresh("a")
		fmt.Fprintf(b, "  Array<Int> %s = %s\n", x, g.arr())
		g.arrs = append(g.arrs, x)
	case 6, 7, 8:
		x := g.fresh("m")
		fmt.Fprintf(b, "  %s = %s\n", x, g.mapping())
		g.maps = append(g.maps, x)
	case 9, 10, 11:
		x := g.fresh("n")
		fmt.Fprintf(b, "  %s = %s\n", x, g.number())
		g.ints = append(g.ints, x)
	case 12:
		x := g.fresh("s")
		if g.r.Intn(2) == 0 {
			fmt.Fprintf(b, "  %s = Set.fromArray(%s)\n", x, g.arr())
		} else {
			fmt.Fprintf(b, "  %s = Foldable.fold(%s, %s, (s, x) -> Set.insert(s, x))\n", x, g.arr(), g.pick(g.sets))
		}
		g.sets = append(g.sets, x)
	case 13:
		x := g.fresh("b")
		fmt.Fprintf(b, "  %s = Foldable.fold(%s, Box(map = %s, items = %s, n = %s), step)\n", x, g.arr(), g.pick(g.maps), g.pick(g.arrs), g.pick(g.ints))
		g.arrs, g.maps = append(g.arrs, x+".items"), append(g.maps, x+".map")
	case 14:
		x, y := g.fresh("m"), g.fresh("m")
		fmt.Fprintf(b, "  (%s, %s) = fork(%s, %s)\n", x, y, g.pick(g.maps), g.k())
		g.maps = append(g.maps, x, y)
	default:
		if g.r.Intn(2) == 0 {
			fmt.Fprintf(b, "  Foldable.forEach(%s, (x) -> Test.assert(x != %d))\n", g.arr(), g.r.Intn(12)+5)
			return
		}
		x := g.fresh("v")
		fmt.Fprintf(b, "  %s = versions(%s, %d, [])\n", x, g.pick(g.arrs), g.r.Intn(5))
		y := g.fresh("a")
		fmt.Fprintf(b, "  Array<Int> %s = Monad.flatMap(%s, (x) -> x)\n", y, x)
		g.arrs = append(g.arrs, y)
	}
}

func genCollections(seed int64, n int) string {
	g := &collGen{r: rand.New(rand.NewSource(seed))}
	var b strings.Builder
	b.WriteString(collectionsPrelude)
	for i := range n {
		// Some tests hardly ever crash, others often do.
		g.fine = []int{10, 14, 40}[g.r.Intn(3)]
		g.arrs, g.maps, g.sets, g.ints = []string{"a0"}, []string{"m0"}, []string{"s0"}, []string{"n0"}
		fmt.Fprintf(&b, "t%d[Test]() {\n  a0 = [3, 1, 4, 1, 5, 9]\n  Map<Int, Int> m0 = Map.fromArray([(1, 2), (3, 4)])\n  Set<Int> s0 = Set.fromArray([5, 2])\n  n0 = 3\n", i)
		for range 2 + g.r.Intn(6) {
			g.stmt(&b)
		}
		var parts []string
		for _, x := range g.arrs {
			if g.r.Intn(3) > 0 {
				parts = append(parts, "Show.show("+x+")")
			}
		}
		for _, x := range g.maps {
			if g.r.Intn(3) > 0 {
				parts = append(parts, "showMap("+x+")")
			}
		}
		for _, x := range g.sets {
			parts = append(parts, "Show.show(Set.toArray("+x+"))")
		}
		for _, x := range g.ints {
			parts = append(parts, "Show.show("+x+")")
		}
		fmt.Fprintf(&b, "  Test.assertEqual([], [\n    %s\n  ])\n}\n\n", strings.Join(parts, ",\n    "))
	}
	return b.String()
}

func TestRandomCollections(t *testing.T) {
	goTool(t)
	programs, seed := 4, int64(1)
	if s := os.Getenv("KELP_FUZZ_PROGRAMS"); s != "" {
		programs, _ = strconv.Atoi(s)
	}
	if s := os.Getenv("KELP_FUZZ_SEED"); s != "" {
		seed, _ = strconv.ParseInt(s, 10, 64)
	}
	const tests = 40
	for i := range programs {
		s := seed + int64(i)
		t.Run(fmt.Sprintf("seed%d", s), func(t *testing.T) {
			t.Parallel()
			src := genCollections(s, tests)
			res, stderr := runKelpTestsBoth(t, compileKelp(t, map[string]string{"Main": src}))
			crashed := 0
			for _, r := range res {
				if !strings.Contains(r.Message, "assert") && !strings.Contains(r.Message, "[") {
					crashed++
				}
			}
			t.Logf("%d of %d crashed", crashed, len(res))
			if len(res) != tests || t.Failed() {
				t.Fatalf("got %d results\n%s\n%s", len(res), stderr, src)
			}
		})
	}
}
