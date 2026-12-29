package emit

// Random programs with tasks, channels, callbacks that Go runs on goroutines of
// its own, and handlers around all of them whose arms use a State or perform the
// next effect. What the tasks do adds up to the same result in any order, so
// the modules must give the same optimized and as they were checked, and Go's race
// detector must find nothing in either.
//
// go test ./internal/emit -run TestRandomConcurrency (KELP_FUZZ_PROGRAMS and
// KELP_FUZZ_SEED widen or move the search).

import (
	"fmt"
	"math/rand"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"kelp/internal/core"
)

const concurrencyPrelude = `import Std.Array
import Std.Chan
import Std.Go
import Std.Map (Map)
import Std.Task
import go "example.org/t/help" as Help

effect Count {
  Int count(Int n)
}

effect Note {
  note(Int key, Int n)
}

effect Item {
  item(Int n)
}

Map<Int, Int> addTo(Map<Int, Int> map, Int key, Int n) {
  Map.update(map, key, (old) -> Some(getOr(old, 0) + n))
}

Map<Int, Int> fill(Map<Int, Int> map, Int n) {
  if n <= 0 { map } else { fill(Map.insert(map, n % 7, n), n - 1) }
}

Array<Int> bump(Array<Int> xs, Int n) {
  if n <= 0 { xs } else { bump(getOr(Array.set(xs, n % 3, n), xs), n - 1) }
}

// Calls itself at ever larger types, so its requirements stay a variable
// when they are optimized.
deeper[Go, r](a value, Int depth, Int n, fn[Go, r](Int) action) {
  if depth == 0 { Help.Each(n, action) } else { deeper((value, value), depth - 1, n, action) }
}

Array<(Int, Int)> sorted(Map<Int, Int> map) { Array.sort(Map.toArray(map), ((key, _)) -> key) }

`

type concGen struct {
	r *rand.Rand
	n int
	// What the code being written may perform or use.
	effects []string
	arrs    []string
	maps    []string
	// by is how the program comes to other goroutines.
	by crossing
}

type crossing int

// A program without Async has them from Go alone, and then every callback
// takes the same way: one that is seen would hide one that is not.
const (
	byTasks crossing = iota
	byDeeper
	bySlice
)

func (g *concGen) fresh(p string) string { g.n++; return p + strconv.Itoa(g.n) }

func (g *concGen) has(e string) bool { return slices.Contains(g.effects, e) }

func pickOf(r *rand.Rand, xs []string) string { return xs[r.Intn(len(xs))] }

// step is something a task may do any number of times, with a number x at hand.
func (g *concGen) step(x string) string {
	k := strconv.Itoa(1 + g.r.Intn(5))
	v := g.fresh("v")
	var out []string
	if g.has("count") {
		out = append(out, "_ = Count.count("+x+" % "+k+")")
	}
	if g.has("note") {
		out = append(out, "Note.note("+x+" % "+k+", "+k+")")
	}
	if g.has("item") {
		out = append(out, "Item.item("+x+" + "+k+")")
	}
	if g.has("int") {
		out = append(out, "State.update((Int "+v+") -> "+v+" + "+k+")", "_ = State.modify((Int "+v+") -> ("+v+", "+v+" + "+x+"))")
	}
	if g.has("map") {
		out = append(out, "State.update((Map<Int, Int> "+v+") -> addTo("+v+", "+x+" % "+k+", 1))")
	}
	if g.has("array") {
		out = append(out, "State.update((Array<Int> "+v+") -> "+v+" ++ ["+x+", "+k+"])")
	}
	// Local work on values that other tasks may hold too.
	if g.has("count") {
		out = append(out, "_ = Count.count(Array.length(bump("+pickOf(g.r, g.arrs)+", "+x+" % 5)))", "_ = Count.count(Foldable.sum(fill("+pickOf(g.r, g.maps)+", 5)))",
			"_ = Count.count(Foldable.sum(Functor.map("+pickOf(g.r, g.arrs)+", ("+v+") -> "+v+" + "+x+")))")
	}
	if len(out) == 0 {
		return "()"
	}
	return pickOf(g.r, out)
}

func (g *concGen) steps(x, indent string) string {
	var b strings.Builder
	for range 1 + g.r.Intn(3) {
		b.WriteString(indent + g.step(x) + "\n")
	}
	b.WriteString(indent + "()\n")
	return b.String()
}

// work writes statements that run steps on several goroutines.
func (g *concGen) work(indent string) string {
	var b strings.Builder
	line := func(f string, args ...any) { fmt.Fprintf(&b, indent+f+"\n", args...) }
	for range 1 + g.r.Intn(3) {
		n := 2 + g.r.Intn(4)
		switch g.by {
		case byDeeper:
			line("deeper(1, 2, %d, (i) -> Foldable.forEach(Array.range(0, 99), (x) -> {", n)
			b.WriteString(g.steps("x", indent+"  "))
			line("}))")
			continue
		case bySlice:
			line("Help.RunAllAtOnce(Go.arrayToSlice(Array.repeat(() -> Foldable.forEach(Array.range(0, 99), (x) -> {")
			b.WriteString(g.steps("x", indent+"  "))
			line("}), %d)))", n)
			continue
		}
		switch g.r.Intn(7) {
		case 0, 1:
			line("_ = Task.all(Array.range(0, %d), %d, (x) -> {", n*8, n)
			b.WriteString(g.steps("x", indent+"  "))
			line("})")
		case 2:
			line("Task.scope(() -> {")
			for range n {
				line("  Task.start(() -> Foldable.forEach(Array.range(0, 9), (x) -> {")
				b.WriteString(g.steps("x", indent+"    "))
				line("  }))")
			}
			b.WriteString(g.steps("4", indent+"  "))
			line("})")
		case 3:
			line("Help.Each(%d, (i) -> Foldable.forEach(Array.range(0, 9), (x) -> {", n)
			b.WriteString(g.steps("x", indent+"  "))
			line("}))")
		case 4:
			// A channel of arrays, which the receivers change for themselves.
			c := g.fresh("c")
			line("%s = Chan.make(2)", c)
			line("Task.scope(() -> {")
			line("  Task.start(() -> {")
			line("    Foldable.forEach(Array.range(0, 12), (x) -> {")
			line("      Chan.send(%s, bump(%s, x))", c, pickOf(g.r, g.arrs))
			line("      ()")
			line("    })")
			line("    Chan.close(%s)", c)
			line("  })")
			line("  Foldable.forEach(Array.range(0, %d), (_) -> {", n)
			line("    Task.start(() -> {")
			line("      drain = () -> match Chan.receive(%s) {", c)
			line("        Some(xs) -> {")
			line("          x = Foldable.sum(bump(xs, 4))")
			b.WriteString(strings.ReplaceAll(g.steps("x", indent+"          "), "()\n", "drain()\n"))
			line("        },")
			line("        None -> ()")
			line("      }")
			line("      drain()")
			line("    })")
			line("    ()")
			line("  })")
			line("})")
		case 5:
			// New versions here while tasks may read the old ones.
			a, m, t := g.fresh("a"), g.fresh("m"), g.fresh("t")
			a0, m0 := pickOf(g.r, g.arrs), pickOf(g.r, g.maps)
			line("%s = Task.spawn(() -> Foldable.sum(%s) + Foldable.sum(%s))", t, a0, m0)
			line("%s = bump(%s, %d)", a, a0, n)
			line("%s = fill(%s, %d)", m, m0, n*2)
			line("Test.assertEqual(Foldable.sum(%s) + Foldable.sum(%s), Task.await(%s))", a0, m0, t)
			g.arrs, g.maps = append(g.arrs, a), append(g.maps, m)
		default:
			b.WriteString(g.steps("3", indent))
		}
	}
	return b.String()
}

// layer writes the computation under one more handler or State, as an
// expression whose value lists what the States ended with, and at the end
// the work.
func (g *concGen) layer(depth int, indent string) string {
	saved, arrs, maps := slices.Clone(g.effects), slices.Clone(g.arrs), slices.Clone(g.maps)
	defer func() { g.effects, g.arrs, g.maps = saved, arrs, maps }()
	in := indent + "  "
	state := func(name, initial, show string) string {
		g.effects = append(g.effects, name)
		body := g.layer(depth-1, in)
		r, s := g.fresh("r"), g.fresh("s")
		return "{\n" + in + "(" + r + ", " + s + ") = runState(" + initial + ", () -> " + body + ")\n" + in + r + " ++ [" + fmt.Sprintf(show, s) + "]\n" + indent + "}"
	}
	if depth == 0 {
		return "{\n" + g.work(in) + in + "noTexts()\n" + indent + "}"
	}
	var kinds []string
	for _, s := range []string{"int", "map", "array"} {
		if !g.has(s) {
			kinds = append(kinds, s, s)
		}
	}
	// An arm that changes what is there around it.
	arm := func() string {
		if s := g.step("n"); s != "()" {
			return s
		}
		return ""
	}
	outer := arm()
	if outer != "" {
		for _, e := range []string{"count", "note", "item"} {
			if !g.has(e) {
				kinds = append(kinds, e, e)
			}
		}
	}
	if len(kinds) == 0 {
		return g.layer(0, indent)
	}
	switch kind := pickOf(g.r, kinds); kind {
	case "int":
		return state("int", "zero()", "Show.show(%s)")
	case "map":
		return state("map", "fill(Empty.empty(), 3)", "Show.show(sorted(%s))")
	case "array":
		return state("array", "noItems()", "Show.show(Array.sort(%s, (x) -> x))")
	default:
		more := outer
		if g.r.Intn(3) == 0 {
			more += "\n" + in + "  " + arm()
		}
		g.effects = append(g.effects, kind)
		body := g.layer(depth-1, in)
		op := map[string]string{"count": "Count.count(n)", "note": "Note.note(key, n)", "item": "Item.item(n)"}[kind]
		result := map[string]string{"count": "n + 1", "note": "()", "item": "()"}[kind]
		return "match " + body + " {\n" + in + op + " -> {\n" + in + "  " + more + "\n" + in + "  " + result + "\n" + in + "}\n" + indent + "}"
	}
}

func genConcurrency(seed int64, n int) string {
	g := &concGen{r: rand.New(rand.NewSource(seed))}
	g.by = []crossing{byTasks, byTasks, byDeeper, bySlice}[seed%4]
	requires := "Test, Go"
	if g.by == byTasks {
		requires += ", Async"
	}
	var b strings.Builder
	b.WriteString(concurrencyPrelude + "Array<String> noTexts() { [] }\n\nArray<Int> noItems() { [] }\n\nInt zero() { 0 }\n\n")
	for i := range n {
		g.effects, g.arrs, g.maps = nil, []string{"a0"}, []string{"m0"}
		fmt.Fprintf(&b, "t%d[%s]() {\n  a0 = Functor.map([3, 1, 4, 1], (x) -> x + %d)\n  m0 = fill(Empty.empty(), %d)\n", i, requires, i, 3+i)
		fmt.Fprintf(&b, "  texts = %s\n", g.layer(1+g.r.Intn(5), "  "))
		b.WriteString("  Test.assertEqual([], texts ++ [Show.show(a0), Show.show(sorted(m0))])\n}\n\n")
	}
	return b.String()
}

func TestRandomConcurrency(t *testing.T) {
	goTool(t)
	programs, seed := 4, int64(1)
	if s := os.Getenv("KELP_FUZZ_PROGRAMS"); s != "" {
		programs, _ = strconv.Atoi(s)
	}
	if s := os.Getenv("KELP_FUZZ_SEED"); s != "" {
		seed, _ = strconv.ParseInt(s, 10, 64)
	}
	for i := range programs {
		s := seed + int64(i)
		t.Run(fmt.Sprintf("seed%d", s), func(t *testing.T) {
			t.Parallel()
			src := genConcurrency(s, 20)
			var dev []corpusResult
			for _, optimized := range []bool{false, true} {
				dir, mods := concurrentBuild(t, map[string]string{"Main": src}, optimized)
				main, err := TestMain(slices.DeleteFunc(slices.Clone(mods), func(m *core.Module) bool { return len(m.Tests) == 0 }), opts())
				if err != nil {
					t.Fatal(err)
				}
				writeFile(t, dir+"/"+testFile, main.Content)
				bothBuilds(t, dir, testPkg, func(t *testing.T, bin string) {
					r := run(t, bin)
					res := testResults(t, r)
					if dev == nil {
						dev = res
					}
					if len(res) != 20 || !slices.Equal(res, dev) || strings.Contains(r.stderr, "DATA RACE") {
						for i := range min(len(res), len(dev)) {
							if res[i] != dev[i] {
								t.Errorf("optimized %v: %+v\nat first: %+v", optimized, res[i], dev[i])
							}
						}
						t.Fatalf("optimized %v: %d results\n%.5000s\n%s", optimized, len(res), r.stderr, src)
					}
				})
			}
			if t.Failed() {
				return
			}
			for _, r := range dev {
				if !strings.Contains(r.Message, "[") {
					t.Errorf("%s did not come to its end: %s", r.Test, r.Message)
				}
			}
		})
	}
}

// TestPrintRandomConcurrency prints one generated program, for inspection:
// KELP_FUZZ_PRINT=seed go test ./internal/emit -run TestPrintRandomConcurrency -v
func TestPrintRandomConcurrency(t *testing.T) {
	s := os.Getenv("KELP_FUZZ_PRINT")
	if s == "" {
		t.Skip("set KELP_FUZZ_PRINT to a seed")
	}
	seed, _ := strconv.ParseInt(s, 10, 64)
	t.Log("\n" + genConcurrency(seed, 20))
}
