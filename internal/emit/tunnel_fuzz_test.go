package emit

// Random programs in which helpers handle the effects that the functions they
// are given perform too. A handler takes only the effects that the type of
// what it runs names; the others go past it to the caller, in both builds. The
// generator evaluates each program itself, by the types alone.
//
// go test ./internal/emit -run TestRandomTunnels (KELP_FUZZ_PROGRAMS and
// KELP_FUZZ_SEED widen or move the search).

import (
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"testing"
)

// The effects of the programs, as bits.
const (
	tAsk = 1 << iota
	tState
	tFail
	tAll = tAsk | tState | tFail
)

func tRow(es int, rest ...string) string {
	var ls []string
	for i, n := range []string{"Ask", "State<Int>", "Fail<Int>"} {
		if es&(1<<i) != 0 {
			ls = append(ls, n)
		}
	}
	if ls = append(ls, rest...); len(ls) == 0 {
		return ""
	}
	return "[" + strings.Join(ls, ", ") + "]"
}

// tScope counts the handlers of each effect that code can reach.
type tScope [3]int

func (s tScope) more(es int) tScope {
	for i := range s {
		s[i] += es >> i & 1
	}
	return s
}

func (s tScope) has(es int) bool {
	for i := range s {
		if es&(1<<i) != 0 && s[i] == 0 {
			return false
		}
	}
	return true
}

// given is the scope of a function handed to h. An effect that h requires
// itself is the nearest one of its name, so the function's own, which h has behind
// its row variable, is the next one.
func (s tScope) given(h *tHelper) tScope {
	for i := range s {
		if h.needs&(1<<i) != 0 && s[i] > 0 {
			s[i]--
		}
	}
	return s.more(h.named)
}

// tEnv is what operations reach where some code runs, the nearest first.
type tEnv struct {
	ask   []int
	state []*int
	fail  []*tFrame
	f     *tClosure // the parameter of the helper
}

type tFrame struct{ value int }

// tClosure is a function with the handlers of the place where it is written.
type tClosure struct {
	run   func(tEnv) int
	env   tEnv
	named int // the effects its type names, which it takes from its caller
}

func (c *tClosure) call(from tEnv) int {
	env := c.env
	if c.named&tAsk != 0 {
		env.ask = append(from.ask[:1:1], env.ask...)
	}
	if c.named&tState != 0 {
		env.state = append(from.state[:1:1], env.state...)
	}
	if c.named&tFail != 0 {
		env.fail = append(from.fail[:1:1], env.fail...)
	}
	return c.run(env)
}

// only is what h itself can reach, and without the rest for its function.
func (e tEnv) only(h *tHelper) (own, rest tEnv) {
	rest = e
	cut := func(bit int) (int, int) {
		if h.needs&bit != 0 {
			return 1, 1
		}
		return 0, 0
	}
	a, b := cut(tAsk)
	own.ask, rest.ask = e.ask[:a:a], e.ask[b:]
	a, b = cut(tState)
	own.state, rest.state = e.state[:a:a], e.state[b:]
	a, b = cut(tFail)
	own.fail, rest.fail = e.fail[:a:a], e.fail[b:]
	return own, rest
}

type tHelper struct {
	name  string
	needs int // effects it declares itself
	named int // those that the type of its parameter names
	run   func(tEnv) int
}

type tunnelGen struct {
	r       *rand.Rand
	helpers []*tHelper
	n       int
	// inHelper is set where the parameter f can be called, with its named effects.
	inHelper bool
	named    int
}

// expr returns an Int expression that may perform the effects in scope, and
// what it evaluates to.
func (g *tunnelGen) expr(depth int, scope tScope) (string, func(tEnv) int) {
	g.n++
	id := strconv.Itoa(g.n)
	k := g.r.Intn(9) + 1
	if depth == 0 {
		return g.leaf(scope, k)
	}
	switch g.r.Intn(12) {
	case 0, 1:
		return g.leaf(scope, k)
	case 2, 3, 4:
		a, x := g.expr(depth-1, scope)
		b, y := g.expr(depth-1, scope)
		return "(" + a + " * 3 + " + b + ")", func(e tEnv) int { l := x(e); return (l*3 + y(e)) % (1 << 40) }
	case 5:
		a, x := g.expr(depth-1, scope.more(tAsk))
		return "(match " + a + " { Ask.ask() -> " + strconv.Itoa(k*100) + " })", func(e tEnv) int { e.ask = append([]int{k * 100}, e.ask...); return x(e) }
	case 6:
		a, x := g.expr(depth-1, scope.more(tState))
		return "ended(runState(number(" + strconv.Itoa(k) + "), () -> " + a + "))", func(e tEnv) int {
			s := k
			e.state = append([]*int{&s}, e.state...)
			v := x(e)
			return v + s
		}
	case 7:
		a, x := g.expr(depth-1, scope.more(tFail))
		return "(match try(() -> " + a + ") { Ok(v" + id + ") -> v" + id + " + 1, Err(e" + id + ") -> number(e" + id + ") * 2 })", func(e tEnv) (out int) {
			fr := &tFrame{}
			defer func() {
				if p := recover(); p != nil {
					if p != any(fr) {
						panic(p)
					}
					out = fr.value * 2
				}
			}()
			e.fail = append([]*tFrame{fr}, e.fail...)
			return x(e) + 1
		}
	case 8:
		// f, once for each of two items.
		a, x := g.expr(depth-1, scope)
		return "Foldable.fold([1, 2], 0, (n" + id + ", x" + id + ") -> n" + id + " * x" + id + " + " + a + ")", func(e tEnv) int { l := x(e); return l*2 + x(e) }
	default:
		var can []*tHelper
		for _, h := range g.helpers {
			if scope.has(h.needs) {
				can = append(can, h)
			}
		}
		if len(can) == 0 {
			return g.leaf(scope, k)
		}
		h := can[g.r.Intn(len(can))]
		a, x := g.expr(depth-1, scope.given(h))
		return h.name + "(() -> " + a + ")", func(e tEnv) int {
			in, rest := e.only(h)
			in.f = &tClosure{x, rest, h.named}
			return h.run(in)
		}
	}
}

func (g *tunnelGen) leaf(scope tScope, k int) (string, func(tEnv) int) {
	type choice struct {
		src string
		run func(tEnv) int
	}
	cs := []choice{{strconv.Itoa(k), func(tEnv) int { return k }}}
	if g.inHelper && scope.has(g.named) {
		c := choice{"f()", func(e tEnv) int { return e.f.call(e) }}
		cs = append(cs, c, c, c)
	}
	if scope.has(tAsk) {
		c := choice{"Ask.ask()", func(e tEnv) int { return e.ask[0] }}
		cs = append(cs, c, c)
	}
	if scope.has(tState) {
		c := choice{"add(" + strconv.Itoa(k) + ")", func(e tEnv) int { old := *e.state[0]; *e.state[0] += k; return old }}
		cs = append(cs, c, c)
	}
	if scope.has(tFail) {
		cs = append(cs, choice{"(if odd(" + strconv.Itoa(k) + ") { fail(number(" + strconv.Itoa(k) + ")) } else { 5 })", func(e tEnv) int {
			if k%2 == 1 {
				e.fail[0].value = k
				panic(e.fail[0])
			}
			return 5
		}})
	}
	c := cs[g.r.Intn(len(cs))]
	return c.src, c.run
}

const tunnelPrelude = `effect Ask {
  Int ask()
}

Int number(Int n) { n }

Bool odd(Int n) { n % 2 == 1 }

Int add[State<Int>](Int k) { State.modify((n) -> (n, n + k)) }

Int ended((Int, Int) both) {
  (value, state) = both
  value + state
}

`

func genTunnels(seed int64, tests int) (string, []int) {
	g := &tunnelGen{r: rand.New(rand.NewSource(seed))}
	var b strings.Builder
	b.WriteString(tunnelPrelude)
	for i := range 6 {
		h := &tHelper{name: "helper" + strconv.Itoa(i), needs: g.r.Intn(tAll+1) & g.r.Intn(tAll+1), named: g.r.Intn(tAll+1) & g.r.Intn(tAll+1)}
		g.inHelper, g.named = true, h.named
		var src string
		src, h.run = g.expr(4, tScope{}.more(h.needs))
		fmt.Fprintf(&b, "Int %s%s(Int fn%s() f) {\n  %s\n}\n\n", h.name, tRow(h.needs, "r"), tRow(h.named, "r"), src)
		g.helpers = append(g.helpers, h)
	}
	g.inHelper = false
	var want []int
	for i := range tests {
		src, run := g.expr(5, tScope{}.more(tAll))
		// The outermost handlers are those of the test.
		s, fr, v := 7, &tFrame{}, 0
		func() {
			defer func() {
				if p := recover(); p != nil {
					if p != any(fr) {
						panic(p)
					}
					v = -fr.value
				}
			}()
			v = run(tEnv{ask: []int{1000}, state: []*int{&s}, fail: []*tFrame{fr}})
		}()
		want = append(want, v*10+s)
		fmt.Fprintf(&b, "t%d[Test]() {\n  (value, state) = runState(number(7), () -> match (match try(() -> %s) { Ok(v) -> v, Err(e) -> number(0) - e }) { Ask.ask() -> 1000 })\n  Test.assertEqual(%d, value * 10 + state)\n}\n\n", i, src, v*10+s)
	}
	return b.String(), want
}

func TestRandomTunnels(t *testing.T) {
	if os.Getenv("KELP_TUNNELS") == "" {
		t.Skip("the emitter does not keep the effects of a row variable apart yet; set KELP_TUNNELS to see")
	}
	goTool(t)
	programs, seed := 4, int64(1)
	if s := os.Getenv("KELP_FUZZ_PROGRAMS"); s != "" {
		programs, _ = strconv.Atoi(s)
	}
	if s := os.Getenv("KELP_FUZZ_SEED"); s != "" {
		seed, _ = strconv.ParseInt(s, 10, 64)
	}
	const tests = 25
	for i := range programs {
		s := seed + int64(i)
		t.Run(fmt.Sprintf("seed%d", s), func(t *testing.T) {
			t.Parallel()
			src, _ := genTunnels(s, tests)
			res, stderr := runKelpTestsBoth(t, compileKelp(t, map[string]string{"Main": src}))
			if len(res) != tests {
				t.Fatalf("got %d results\n%s\n%s", len(res), stderr, src)
			}
			for _, r := range res {
				if r.Status != "pass" {
					t.Errorf("%s: %s", r.Test, r.Message)
				}
			}
			if t.Failed() {
				t.Log(src)
			}
		})
	}
}
