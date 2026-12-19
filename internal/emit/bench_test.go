package emit

import (
	"flag"
	"os/exec"
	"strings"
	"testing"

	"kelp/internal/core"
	"kelp/internal/types"
)

var emitBench = flag.Bool("emitbench", false, "build the benchmark module and run its Go benchmarks (slow)")

const B = "Bench"

var (
	bList  = q(B, "List")
	eTick  = q(B, "Tick")
	eNoise = q(B, "Noise")
)

// benchModule is the Kelp program of the two micro-benchmarks, as the
// checker would elaborate it (operators at Int are methods of the Num Int
// dictionary):
//
//	type List { Cons(Int, List), Nil }
//	build(Int n, List acc) -> List { if n == 0 { acc } else { build(n - 1, Cons(n, acc)) } }
//	sum(List xs, Int acc) -> Int { match xs { Nil -> acc, Cons(x, rest) -> sum(rest, acc + x) } }
//	listBench(Int n) -> Int { sum(build(n, Nil), 0) }
//
//	effect Tick { tick() -> Int }
//	effect Noise { noise() -> Unit }
//	{ Tick } loop(Int n, Int acc) -> Int { if n == 0 { acc } else { loop(n - 1, acc + tick()) } }
//	{ Tick } nest(Int k, Int n) -> Int {
//	  if k == 0 { loop(n, 0) } else { match nest(k - 1, n) { noise() -> () } }
//	}
//	effectBench(Int depth, Int n) -> Int { match nest(depth - 1, n) { tick() -> 1 } }
//
// effectBench(d, n) performs tick n times through a handler d frames
// away (d - 1 Noise frames in between).
func benchModule() *core.Module {
	id := &ids{}
	m := &core.Module{Name: B, File: "Bench.kelp", Imports: []string{P}}
	m.Data = []*types.DataInfo{{Name: bList, Ctors: []*types.CtorInfo{
		{Name: "Cons", Tag: 0, Fields: []types.Type{types.Int, &types.Con{Name: bList, Kind: types.KStar}}},
		{Name: "Nil", Tag: 1},
	}}}
	m.Effects = []*types.EffectInfo{
		{Name: eTick, Ops: []*types.OpInfo{{Name: "tick", Index: 0}}},
		{Name: eNoise, Ops: []*types.OpInfo{{Name: "noise", Index: 0}}},
	}
	bg := func(name string, arity int) *core.Global { return gl(B, name, arity) }
	n, acc := id.v("n"), id.v("acc")
	build := fnDef(B, "build", []*core.Var{n, acc}, iff(ieq(loc(n), iLit(0)), loc(acc),
		call(bg("build", 2), isub(loc(n), iLit(1)), con(bList, "Cons", 0, loc(n), loc(acc)))))
	xs, sacc, x, rest := id.v("xs"), id.v("acc"), id.v("x"), id.v("rest")
	sum := fnDef(B, "sum", []*core.Var{xs, sacc}, match(loc(xs),
		arm(pcon(bList, "Nil", 1), loc(sacc)),
		arm(pcon(bList, "Cons", 0, pvar(x), pvar(rest)), call(bg("sum", 2), loc(rest), iadd(loc(sacc), loc(x))))))
	ln := id.v("n")
	listBench := fnDef(B, "listBench", []*core.Var{ln},
		call(bg("sum", 2), call(bg("build", 2), loc(ln), con(bList, "Nil", 1)), iLit(0)))

	tick := perform(eTick, "tick", 0)
	n2, acc2 := id.v("n"), id.v("acc")
	loop := fnDef(B, "loop", []*core.Var{n2, acc2}, iff(ieq(loc(n2), iLit(0)), loc(acc2),
		call(bg("loop", 2), isub(loc(n2), iLit(1)), iadd(loc(acc2), tick))))
	k, kn := id.v("k"), id.v("n")
	nest := fnDef(B, "nest", []*core.Var{k, kn}, iff(ieq(loc(k), iLit(0)),
		call(bg("loop", 2), loc(kn), iLit(0)),
		handle(1, call(bg("nest", 2), isub(loc(k), iLit(1)), loc(kn)), nil,
			handler(eNoise, clause("noise", 0, nil, unit())))))
	d, dn := id.v("depth"), id.v("n")
	effectBench := fnDef(B, "effectBench", []*core.Var{d, dn},
		handle(2, call(bg("nest", 2), isub(loc(d), iLit(1)), loc(dn)), nil,
			handler(eTick, clause("tick", 0, nil, iLit(1)))))
	m.Defs = []*core.Def{build, sum, listBench, loop, nest, effectBench}
	return m
}

const benchSource = `package bench

import (
	"testing"

	LBench "` + genPath + `/Bench"
)

const listN = 1000000

// Benchmark 1: build and fold a 1,000,000-element immutable list of boxed
// Int, in emitted code and in hand-written Go.

func BenchmarkListKelp(b *testing.B) {
	for i := 0; i < b.N; i++ {
		if r := LBench.V_listBench(nil, int32(listN)); r != listSum {
			b.Fatalf("got %v", r)
		}
	}
}

// listSum is the int32 (wrapping) sum of 1..listN.
var listSum any = func() int32 {
	var s int32
	for i := int32(1); i <= listN; i++ {
		s += i
	}
	return s
}()

// Idiomatic Go: a slice.
func BenchmarkListGoSlice(b *testing.B) {
	for i := 0; i < b.N; i++ {
		xs := make([]int32, 0, listN)
		for n := int32(listN); n > 0; n-- {
			xs = append(xs, n)
		}
		var s int32
		for _, x := range xs {
			s += x
		}
		if any(s) != listSum {
			b.Fatal(s)
		}
	}
}

// The same algorithm with a typed immutable linked list in Go.
type cell struct {
	head int32
	tail *cell
}

func BenchmarkListGoLinked(b *testing.B) {
	for i := 0; i < b.N; i++ {
		var l *cell
		for n := int32(listN); n > 0; n-- {
			l = &cell{n, l}
		}
		var s int32
		for c := l; c != nil; c = c.tail {
			s += c.head
		}
		if any(s) != listSum {
			b.Fatal(s)
		}
	}
}

// Benchmark 2: 10,000,000 effect operations through a handler 1, 5 and
// 20 frames deep. One op is the whole loop.

const effectN = 10000000

func benchEffect(b *testing.B, depth int32) {
	for i := 0; i < b.N; i++ {
		if r := LBench.V_effectBench(nil, depth, int32(effectN)); r != any(int32(effectN)) {
			b.Fatalf("got %v", r)
		}
	}
}

func BenchmarkEffectDepth1(b *testing.B)  { benchEffect(b, 1) }
func BenchmarkEffectDepth5(b *testing.B)  { benchEffect(b, 5) }
func BenchmarkEffectDepth20(b *testing.B) { benchEffect(b, 20) }
`

// TestEmittedBenchmarks emits the benchmark module and runs its Go
// benchmarks. Run with:
//
//	go test ./internal/emit -run TestEmittedBenchmarks -emitbench -v
func TestEmittedBenchmarks(t *testing.T) {
	if !*emitBench {
		t.Skip("pass -emitbench to run the emitted-code benchmarks")
	}
	goTool(t)
	dir := project(t, []*core.Module{prelude(), benchModule()}, map[string]string{"bench/bench_test.go": benchSource})
	cmd := exec.Command(goTool(t), "test", "-run", "^$", "-bench", ".", "-benchmem", "-benchtime", "3x", "-count", "3", "./bench")
	cmd.Dir = dir
	cmd.Env = goEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go test -bench: %v\n%s\n%s", err, out, dump(dir))
	}
	for _, l := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(l, "Benchmark") || strings.HasPrefix(l, "cpu:") || strings.HasPrefix(l, "goos") {
			t.Log(l)
		}
	}
}

// TestBenchModuleRuns checks the benchmark module on small inputs, so it
// stays correct without -emitbench.
func TestBenchModuleRuns(t *testing.T) {
	goTool(t)
	t.Parallel()
	r := runMain(t, []*core.Module{prelude(), benchModule()}, `package main

import (
	"fmt"

	LBench "`+genPath+`/Bench"
)

func main() {
	fmt.Println(LBench.V_listBench(nil, int32(100)), LBench.V_effectBench(nil, int32(1), int32(1000)), LBench.V_effectBench(nil, int32(20), int32(1000)))
}
`)
	if r.code != 0 || r.stdout != "5050 1000 1000\n" {
		t.Fatalf("exit %d stdout %q stderr %s", r.code, r.stdout, r.stderr)
	}
}
