package emit

// Random programs that keep arrays and maps in States and change them there,
// for what the optimizer does in place: old versions of the State stay in use,
// its parts move between States, functions and closures, and a match may end
// the code between a change and the update that stores it. Every test fails with
// a text of all it has, and the optimized modules have to agree with those that
// were checked. A third of the programs hands values to tasks.
//
// go test ./internal/emit -run TestRandomStates (KELP_FUZZ_PROGRAMS and
// KELP_FUZZ_SEED widen or move the search).

import (
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"testing"
)

const statePrelude = `import Std.Array
import Std.Map (Map)
import Std.Task

// Large enough to be behind a pointer, as the State of a server is.
type Edge(Array<Int> items, Map<Int, Int> seen, Int events, String name, (Int, Int, Int) rest)

type Small(Array<Int> xs, Int n)

effect Stop {
  stop()
}

Edge edge[State<Edge>]() { State.get() }

Small small[State<Small>]() { State.get() }

Array<Int> bump(Array<Int> xs, Int n) {
  if n <= 0 { xs } else { bump(getOr(Array.set(xs, n % 4, n), xs), n - 1) }
}

Map<Int, Int> fill(Map<Int, Int> map, Int n) {
  if n <= 0 { map } else { fill(Map.insert(map, n * 5 % 7, n), n - 1) }
}

change[State<Edge>](Int n) {
  State.update((now) -> Edge(...now, items = bump(now.items, n), events = now.events + 1))
}

see[State<Edge>](Int n) {
  seen = edge().seen
  count = getOr(Map.get(seen, n), 0) + 1
  State.update((now) -> Edge(...now, seen = Map.insert(seen, n, count)))
}

often[State<Edge>](Int n) {
  if n > 0 {
    change(n)
    see(n % 3)
    often(n - 1)
  }
}

// Both States, and an old version that comes back.
Array<Int> traded[State<Edge>, State<Small>](Int n) {
  before = edge().items
  Small(xs, ...) = small()
  State.update((now) -> Edge(...now, items = xs))
  State.update((now) -> Small(xs = before, n = now.n + n))
  bump(before, n)
}

// Ends between the change and the update that would store it.
stopping[State<Edge>, Stop](Int n) {
  changed = bump(edge().items, n)
  more = fill(edge().seen, n)
  if n % 2 == 0 { Stop.stop() }
  State.update((now) -> Edge(...now, items = changed, seen = more))
}

// The same, stopped by a function that is not known where it is called.
stoppingFar[State<Edge>, Stop](Int n) {
  changed = bump(edge().items, n)
  more = fill(edge().seen, n)
  Foldable.forEach(Array.sort(Array.repeat(() -> Stop.stop(), n % 2), (_) -> 0), (act) -> act())
  State.update((now) -> Edge(...now, items = changed, seen = more))
}

failing[State<Small>, Fail<Int>](Int n) {
  changed = bump(small().xs, n)
  if n % 3 == 0 { fail(Foldable.sum(changed)) }
  State.update((now) -> Small(xs = changed, n = now.n + 1))
}

String showEdge(Edge one) {
  "${one.items} ${Map.toArray(one.seen)} ${one.events}"
}

String showSmall(Small one) { "${one.xs} ${one.n}" }

`

type stateGen struct {
	r     *rand.Rand
	n     int
	arrs  []string
	edges []string // versions of the State that are kept
	tasks bool
}

func (g *stateGen) fresh(p string) string { g.n++; return p + strconv.Itoa(g.n) }

func (g *stateGen) stmt(b *strings.Builder, in string, depth int) {
	k := strconv.Itoa(g.r.Intn(9))
	arr, line := pickOf(g.r, g.arrs), func(f string, args ...any) { fmt.Fprintf(b, in+f+"\n", args...) }
	switch g.r.Intn(20) {
	case 0, 1:
		line("change(%s)", k)
	case 2, 3:
		line("see(%s)", k)
	case 4:
		line("often(%s)", k)
	case 5, 6:
		e := g.fresh("e")
		line("%s = edge()", e)
		g.edges = append(g.edges, e)
	case 7:
		x := g.fresh("a")
		line("%s = traded(%s)", x, k)
		g.arrs = append(g.arrs, x)
	case 8:
		line("State.update((Edge now) -> Edge(...now, items = %s))", arr)
	case 9:
		x := g.fresh("a")
		line("Array<Int> %s = State.modify((Edge now) -> (now.items, Edge(...now, items = bump(now.items, %s))))", x, k)
		g.arrs = append(g.arrs, x)
	case 10:
		line("State.update((Small now) -> Small(xs = now.xs ++ %s, n = now.n))", arr)
	case 11:
		x := g.fresh("a")
		line("%s = bump(%s, %s)", x, arr, k)
		g.arrs = append(g.arrs, x)
	case 12, 13:
		line("match %s(%s) {", pickOf(g.r, []string{"stopping", "stoppingFar"}), k)
		line("  Stop.stop() -> abort ()")
		line("}")
	case 14:
		x := g.fresh("f")
		line("%s = match try(() -> failing(%s)) {", x, k)
		line("  Ok(_) -> 0,")
		line("  Err(n) -> n")
		line("}")
		line("State.update((Edge now) -> Edge(...now, events = now.events + %s))", x)
	case 15:
		// A function that has an old version, called after changes.
		f, e := g.fresh("f"), g.fresh("e")
		line("%s = edge()", e)
		line("%s = () -> showEdge(%s)", f, e)
		line("change(%s)", k)
		line("Test.assert(String.length(%s()) > 0)", f)
		g.edges = append(g.edges, e)
	case 16:
		// The function is not known where it is called, so its handlers are real.
		line("Foldable.forEach([() -> change(%s), () -> see(%s)], (act) -> act())", k, k)
	case 17:
		if g.tasks {
			t, e := g.fresh("t"), g.fresh("e")
			line("%s = edge()", e)
			line("%s = Task.spawn(() -> Foldable.sum(%s.items) + Foldable.sum(%s.seen))", t, e, e)
			line("often(%s)", k)
			line("Test.assertEqual(Foldable.sum(%s.items) + Foldable.sum(%s.seen), Task.await(%s))", e, e, t)
			g.edges = append(g.edges, e)
			return
		}
		line("change(%s)", k)
	case 18:
		if depth > 0 {
			line("if Array.length(%s) > %s {", arr, k)
			g.block(b, in+"  ", depth-1)
			line("}")
			return
		}
		line("see(%s)", k)
	default:
		// The last use of the array, unless it is shown at the end.
		x := g.fresh("a")
		line("%s = edge().items", x)
		line("State.update((Edge now) -> Edge(...now, items = bump(%s, %s)))", x, k)
	}
}

func (g *stateGen) block(b *strings.Builder, in string, depth int) {
	arrs, edges := len(g.arrs), len(g.edges)
	for range 1 + g.r.Intn(4) {
		g.stmt(b, in, depth)
	}
	b.WriteString(in + "()\n")
	g.arrs, g.edges = g.arrs[:arrs], g.edges[:edges]
}

func genStates(seed int64, n int) string {
	g := &stateGen{r: rand.New(rand.NewSource(seed)), tasks: seed%3 == 0}
	requires := "Test"
	if g.tasks {
		requires += ", Async"
	}
	var b strings.Builder
	b.WriteString(strings.Replace(statePrelude, "import Std.Task\n", "import Std.String\nimport Std.Task\n", 1))
	for i := range n {
		g.arrs, g.edges = []string{"a0"}, nil
		var body strings.Builder
		for range 3 + g.r.Intn(8) {
			g.stmt(&body, "    ", 2)
		}
		var shown []string
		for _, a := range g.arrs[1:] {
			if g.r.Intn(2) == 0 {
				shown = append(shown, "Show.show("+a+")")
			}
		}
		for _, e := range g.edges {
			if g.r.Intn(3) > 0 {
				shown = append(shown, "showEdge("+e+")")
			}
		}
		fmt.Fprintf(&b, "t%d[%s]() {\n  a0 = [3, 1, 4, 1, 5]\n  first = Edge(items = bump(a0, %d), seen = fill(Empty.empty(), %d), events = 0, name = \"n\", rest = (1, 2, 3))\n", i, requires, g.r.Intn(4), g.r.Intn(6))
		fmt.Fprintf(&b, "  ((texts, second), last) = runState(first, () -> runState(Small(xs = [7, 8], n = 0), () -> {\n%s    Array<String> shown = [%s]\n    shown\n  }))\n", body.String(), strings.Join(shown, ", "))
		first := ""
		if g.r.Intn(3) == 0 {
			first = ", showEdge(first)"
		}
		fmt.Fprintf(&b, "  Test.assertEqual([], texts ++ [showSmall(second), showEdge(last), Show.show(a0)%s])\n}\n\n", first)
	}
	return b.String()
}

func TestRandomStates(t *testing.T) {
	goTool(t)
	programs, seed := 4, int64(1)
	if s := os.Getenv("KELP_FUZZ_PROGRAMS"); s != "" {
		programs, _ = strconv.Atoi(s)
	}
	if s := os.Getenv("KELP_FUZZ_SEED"); s != "" {
		seed, _ = strconv.ParseInt(s, 10, 64)
	}
	const tests = 30
	for i := range programs {
		s := seed + int64(i)
		t.Run(fmt.Sprintf("seed%d", s), func(t *testing.T) {
			t.Parallel()
			src := genStates(s, tests)
			res, stderr := runKelpTestsBoth(t, compileKelp(t, map[string]string{"Main": src}))
			if len(res) != tests || t.Failed() {
				t.Fatalf("got %d results\n%s\n%s", len(res), stderr, src)
			}
			for _, r := range res {
				if !strings.Contains(r.Message, "[") {
					t.Errorf("%s did not come to its end: %s", r.Test, r.Message)
				}
			}
		})
	}
}
