package emit

// A generator of random well-typed Kelp programs. Every generated
// expression comes with the value it must evaluate to, computed by the
// generator itself, so a program's tests assert those values: the check
// does not depend on another emitter. The programs mix arithmetic,
// records, tuples, variants in every layout, closures, arrays through the
// natives, classes, user effects with handlers and aborts, State and Fail.
//
// go test ./internal/emit -run TestRandomPrograms (KELP_FUZZ_PROGRAMS and
// KELP_FUZZ_SEED widen or move the search).

import (
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"testing"
)

type gtype int

const (
	gtInt gtype = iota
	gtBool
	gtStr
	gtPair
	gtRec
	gtOpt
	gtShape
	gtList
	gtArr
	numGt
)

type pairV struct {
	a int32
	b string
}
type optV struct {
	ok bool
	v  int32
}
type shapeV struct {
	tag  int
	x, y int32
}

type gvar struct {
	name string
	t    gtype
	v    any
}

type gen struct {
	r      *rand.Rand
	n      int
	vars   []gvar
	ask    *int32 // value of ask() when inside an Ask handler
	exc    bool   // inside an Exc handler: raise may be performed
	budget int
}

func (g *gen) fresh(p string) string { g.n++; return p + strconv.Itoa(g.n) }

func lit(t gtype, v any) string {
	switch t {
	case gtInt:
		n := v.(int32)
		if n < 0 {
			return "(" + strconv.Itoa(int(n)) + ")"
		}
		return strconv.Itoa(int(n))
	case gtBool:
		if v.(bool) {
			return "True"
		}
		return "False"
	case gtStr:
		return strconv.Quote(v.(string))
	case gtPair:
		p := v.(pairV)
		return "(" + lit(gtInt, p.a) + ", " + lit(gtStr, p.b) + ")"
	case gtRec:
		p := v.(pairV)
		return "{ a = " + lit(gtInt, p.a) + ", b = " + lit(gtStr, p.b) + " }"
	case gtOpt:
		o := v.(optV)
		if o.ok {
			return "Some(" + lit(gtInt, o.v) + ")"
		}
		return "noInt()"
	case gtShape:
		s := v.(shapeV)
		switch s.tag {
		case 0:
			return "Circle(" + lit(gtInt, s.x) + ")"
		case 1:
			return "Rect(" + lit(gtInt, s.x) + ", " + lit(gtInt, s.y) + ")"
		}
		return "Dot"
	case gtList:
		xs := v.([]int32)
		out := "Nil"
		for i := len(xs) - 1; i >= 0; i-- {
			out = "Cons(" + lit(gtInt, xs[i]) + ", " + out + ")"
		}
		return out
	case gtArr:
		xs := v.([]int32)
		parts := make([]string, len(xs))
		for i, x := range xs {
			parts[i] = lit(gtInt, x)
		}
		if len(xs) == 0 {
			return "noInts()"
		}
		return "[" + strings.Join(parts, ", ") + "]"
	}
	panic("bad type")
}

func (g *gen) small() int32 { return int32(g.r.Intn(41) - 20) }

func (g *gen) word() string {
	ws := []string{"", "a", "kelp", "x y", "é", "\"q\""}
	return ws[g.r.Intn(len(ws))]
}

func (g *gen) randValue(t gtype) any {
	switch t {
	case gtInt:
		return g.small()
	case gtBool:
		return g.r.Intn(2) == 0
	case gtStr:
		return g.word()
	case gtPair, gtRec:
		return pairV{g.small(), g.word()}
	case gtOpt:
		return optV{g.r.Intn(3) > 0, g.small()}
	case gtShape:
		return shapeV{g.r.Intn(3), g.small(), g.small()}
	case gtList, gtArr:
		xs := make([]int32, g.r.Intn(4))
		for i := range xs {
			xs[i] = g.small()
		}
		return xs
	}
	panic("bad type")
}

func (g *gen) varOf(t gtype) (gvar, bool) {
	var cands []gvar
	for _, v := range g.vars {
		if v.t == t {
			cands = append(cands, v)
		}
	}
	if len(cands) == 0 {
		return gvar{}, false
	}
	return cands[g.r.Intn(len(cands))], true
}

// expr generates an expression of type t and its value.
func (g *gen) expr(t gtype, depth int) (string, any) {
	g.budget--
	if depth <= 0 || g.budget <= 0 || g.r.Intn(5) == 0 {
		if v, ok := g.varOf(t); ok && g.r.Intn(2) == 0 {
			return v.name, v.v
		}
		if t == gtInt && g.ask != nil && g.r.Intn(3) == 0 {
			return "ask()", *g.ask
		}
		v := g.randValue(t)
		return lit(t, v), v
	}
	d := depth - 1
	switch g.r.Intn(4) {
	case 0:
		return g.control(t, d)
	case 1:
		return g.binding(t, d)
	}
	switch t {
	case gtInt:
		return g.intExpr(d)
	case gtBool:
		return g.boolExpr(d)
	case gtStr:
		switch g.r.Intn(3) {
		case 0:
			a, av := g.expr(gtStr, d)
			b, bv := g.expr(gtStr, d)
			return "(" + a + " ++ " + b + ")", av.(string) + bv.(string)
		case 1:
			a, av := g.expr(gtInt, d)
			return "show(" + a + ")", strconv.Itoa(int(av.(int32)))
		}
		p, pv := g.expr(gtRec, d)
		return "(" + p + ").b", pv.(pairV).b
	case gtPair:
		a, av := g.expr(gtInt, d)
		b, bv := g.expr(gtStr, d)
		return "(" + a + ", " + b + ")", pairV{av.(int32), bv.(string)}
	case gtRec:
		if g.r.Intn(2) == 0 {
			r, rv := g.expr(gtRec, d)
			a, av := g.expr(gtInt, d)
			return "{ ...(" + r + "), a = " + a + " }", pairV{av.(int32), rv.(pairV).b}
		}
		a, av := g.expr(gtInt, d)
		b, bv := g.expr(gtStr, d)
		return "{ b = " + b + ", a = " + a + " }", pairV{av.(int32), bv.(string)}
	case gtOpt:
		if g.r.Intn(2) == 0 {
			a, av := g.expr(gtInt, d)
			return "Some(" + a + ")", optV{true, av.(int32)}
		}
		a, av := g.expr(gtOpt, d)
		k := g.small()
		o := av.(optV)
		res := optV{o.ok, o.v + k}
		return "map(" + a + ", (v) -> v + " + lit(gtInt, k) + ")", res
	case gtShape:
		switch g.r.Intn(3) {
		case 0:
			a, av := g.expr(gtInt, d)
			return "Circle(" + a + ")", shapeV{0, av.(int32), 0}
		case 1:
			a, av := g.expr(gtInt, d)
			b, bv := g.expr(gtInt, d)
			return "Rect(" + a + ", " + b + ")", shapeV{1, av.(int32), bv.(int32)}
		}
		return "Dot", shapeV{2, 0, 0}
	case gtList:
		a, av := g.expr(gtInt, d)
		l, lv := g.expr(gtList, d)
		return "Cons(" + a + ", " + l + ")", append([]int32{av.(int32)}, lv.([]int32)...)
	case gtArr:
		switch g.r.Intn(3) {
		case 0:
			a, av := g.expr(gtArr, d)
			b, bv := g.expr(gtArr, d)
			return "(" + a + " ++ " + b + ")", append(append([]int32{}, av.([]int32)...), bv.([]int32)...)
		case 1:
			a, av := g.expr(gtArr, d)
			x := g.fresh("x")
			saved := g.vars
			g.vars = append(g.vars, gvar{x, gtInt, int32(0)})
			k, kv := g.expr(gtInt, 0)
			g.vars = saved
			if strings.Contains(k, x) {
				k, kv = lit(gtInt, int32(3)), int32(3)
			}
			out := make([]int32, len(av.([]int32)))
			for i, e := range av.([]int32) {
				out[i] = e + kv.(int32)
			}
			return "arrayMap(" + a + ", (" + x + ") -> " + x + " + " + k + ")", out
		}
		a, av := g.expr(gtInt, d)
		return "[" + a + ", " + a + "]", []int32{av.(int32), av.(int32)}
	}
	v := g.randValue(t)
	return lit(t, v), v
}

func (g *gen) intExpr(d int) (string, any) {
	switch g.r.Intn(12) {
	case 0, 1:
		a, av := g.expr(gtInt, d)
		b, bv := g.expr(gtInt, d)
		ops := []string{"+", "-", "*"}
		op := ops[g.r.Intn(3)]
		x, y := av.(int32), bv.(int32)
		var v int32
		switch op {
		case "+":
			v = x + y
		case "-":
			v = x - y
		default:
			v = x * y
		}
		return "(" + a + " " + op + " " + b + ")", v
	case 2:
		a, av := g.expr(gtOpt, d)
		k := g.small()
		o := av.(optV)
		if o.ok {
			return "getOr(" + a + ", " + lit(gtInt, k) + ")", o.v
		}
		return "getOr(" + a + ", " + lit(gtInt, k) + ")", k
	case 3:
		s, sv := g.expr(gtShape, d)
		x := sv.(shapeV)
		v := map[int]int32{0: x.x * 3, 1: x.x * x.y, 2: 0}[x.tag]
		return "area(" + s + ")", v
	case 4:
		l, lv := g.expr(gtList, d)
		var s int32
		for _, e := range lv.([]int32) {
			s += e
		}
		return "sumList(" + l + ", 0)", s
	case 5:
		a, av := g.expr(gtArr, d)
		var s int32
		for _, e := range av.([]int32) {
			s += e
		}
		return "arrayFold(" + a + ", 0, (acc, e) -> acc + e)", s
	case 6:
		a, av := g.expr(gtInt, d)
		return "dbl(" + a + ")", av.(int32) * 2
	case 7:
		p, pv := g.expr(gtPair, d)
		n := g.fresh("n")
		s := g.fresh("s")
		return "{\n  (" + n + ", " + s + ") = " + p + "\n  " + n + "\n}", pv.(pairV).a
	case 8:
		// A user effect handled here; ask() inside sees k.
		k := g.small()
		saved := g.ask
		g.ask = &k
		a, av := g.expr(gtInt, d)
		g.ask = saved
		return "match " + a + " {\n  ask() -> " + lit(gtInt, k) + "\n}", av
	case 9:
		// State through runState.
		init, d1, m := g.small(), g.small(), int32(g.r.Intn(3)+1)
		r, s := g.fresh("r"), g.fresh("s")
		res := (init+d1)*m + (init + d1)
		return "{\n  (" + r + ", " + s + ") = runState(" + lit(gtInt, init) + ", () -> {\n    put(get() + " + lit(gtInt, d1) +
			")\n    get() * " + lit(gtInt, m) + "\n  })\n  " + r + " + " + s + "\n}", res
	case 10:
		// Fail through try.
		c, cv := g.expr(gtBool, d)
		a, av := g.expr(gtInt, d)
		k := g.small()
		v := av.(int32)
		if cv.(bool) {
			v = k
		}
		return "match try(() -> if " + c + " { fail(\"no\") } else { " + a + " }) {\n  Ok(v) -> v,\n  Err(_) -> " + lit(gtInt, k) + "\n}", v
	default:
		// Abort to the handler entered here.
		c, cv := g.expr(gtBool, d)
		a, av := g.expr(gtInt, d)
		k := g.small()
		v := av.(int32)
		if cv.(bool) {
			v = k
		}
		return "match (if " + c + " { raise(1) } else { " + a + " }) {\n  raise(e) -> abort " + lit(gtInt, k) + "\n}", v
	}
}

func (g *gen) boolExpr(d int) (string, any) {
	switch g.r.Intn(5) {
	case 0:
		a, av := g.expr(gtInt, d)
		b, bv := g.expr(gtInt, d)
		return "(" + a + " < " + b + ")", av.(int32) < bv.(int32)
	case 1:
		a, av := g.expr(gtStr, d)
		b, bv := g.expr(gtStr, d)
		return "(" + a + " == " + b + ")", av.(string) == bv.(string)
	case 2:
		a, av := g.expr(gtBool, d)
		b, bv := g.expr(gtBool, d)
		return "(" + a + " && " + b + ")", av.(bool) && bv.(bool)
	case 3:
		a, av := g.expr(gtBool, d)
		b, bv := g.expr(gtBool, d)
		return "(" + a + " || " + b + ")", av.(bool) || bv.(bool)
	}
	a, av := g.expr(gtBool, d)
	return "!" + a, !av.(bool)
}

// control generates an if or a match producing type t.
func (g *gen) control(t gtype, d int) (string, any) {
	switch g.r.Intn(3) {
	case 0:
		c, cv := g.expr(gtBool, d)
		a, av := g.expr(t, d)
		b, bv := g.expr(t, d)
		if cv.(bool) {
			return "(if " + c + " { " + a + " } else { " + b + " })", av
		}
		return "(if " + c + " { " + a + " } else { " + b + " })", bv
	case 1:
		o, ov := g.expr(gtOpt, d)
		x := g.fresh("y")
		saved := g.vars
		opt := ov.(optV)
		g.vars = append(g.vars, gvar{x, gtInt, opt.v})
		a, av := g.expr(t, d)
		g.vars = saved
		b, bv := g.expr(t, d)
		if opt.ok {
			return "match " + o + " {\n  Some(" + x + ") -> " + a + ",\n  None -> " + b + "\n}", av
		}
		return "match " + o + " {\n  Some(" + x + ") -> " + a + ",\n  None -> " + b + "\n}", bv
	}
	s, sv := g.expr(gtShape, d)
	sh := sv.(shapeV)
	x, y := g.fresh("p"), g.fresh("q")
	saved := g.vars
	g.vars = append(g.vars, gvar{x, gtInt, sh.x}, gvar{y, gtInt, sh.y})
	a, av := g.expr(t, d)
	g.vars = saved[:len(saved):len(saved)]
	g.vars = append(g.vars, gvar{x, gtInt, sh.x})
	b, bv := g.expr(t, d)
	g.vars = saved
	c, cv := g.expr(t, d)
	arms := "match " + s + " {\n  Rect(" + x + ", " + y + ") -> " + a + ",\n  Circle(" + x + ") -> " + b + ",\n  Dot -> " + c + "\n}"
	switch sh.tag {
	case 1:
		return arms, av
	case 0:
		return arms, bv
	}
	return arms, cv
}

// binding generates a block binding a variable, or a lambda applied.
func (g *gen) binding(t gtype, d int) (string, any) {
	bt := gtype(g.r.Intn(int(numGt)))
	v, vv := g.expr(bt, d)
	x := g.fresh("v")
	saved := g.vars
	g.vars = append(g.vars, gvar{x, bt, vv})
	body, bodyV := g.expr(t, d)
	g.vars = saved
	if g.r.Intn(2) == 0 {
		return "{\n  " + x + " = " + v + "\n  " + body + "\n}", bodyV
	}
	return "((" + x + ") -> " + body + ")(" + v + ")", bodyV
}

const fuzzPrelude = `type Shape {
  Circle(Int),
  Rect(Int, Int),
  Dot
}

type IntList {
  Cons(Int, IntList),
  Nil
}

effect Ask {
  ask() -> Int
}

effect Exc {
  raise(Int code) -> a
}

area(Shape s) -> Int {
  match s {
    Circle(r) -> r * 3,
    Rect(w, h) -> w * h,
    Dot -> 0
  }
}

sumList(IntList xs, Int acc) -> Int {
  match xs {
    Nil -> acc,
    Cons(x, rest) -> sumList(rest, acc + x)
  }
}

{ Num<a> } dbl(a x) -> a {
  x + x
}

noInt() -> Option<Int> {
  None
}

noInts() -> Array<Int> {
  arrayFilter([0], (x) -> x > 0)
}

`

// genProgram generates a program with n tests.
func genProgram(seed int64, n int) string {
	g := &gen{r: rand.New(rand.NewSource(seed))}
	var b strings.Builder
	b.WriteString(fuzzPrelude)
	for i := 0; i < n; i++ {
		g.vars = nil
		g.budget = 40
		t := gtype(g.r.Intn(int(numGt)))
		src, v := g.expr(t, 4)
		fmt.Fprintf(&b, "{ Test } t%d() -> Unit {\n  assertEqual(%s, %s)\n}\n\n", i, lit(t, v), src)
	}
	return b.String()
}

func TestRandomPrograms(t *testing.T) {
	goTool(t)
	programs, seed := 6, int64(1)
	if s := os.Getenv("KELP_FUZZ_PROGRAMS"); s != "" {
		programs, _ = strconv.Atoi(s)
	}
	if s := os.Getenv("KELP_FUZZ_SEED"); s != "" {
		seed, _ = strconv.ParseInt(s, 10, 64)
	}
	for i := 0; i < programs; i++ {
		s := seed + int64(i)
		t.Run(fmt.Sprintf("seed%d", s), func(t *testing.T) {
			t.Parallel()
			src := genProgram(s, 25)
			mods := compileKelp(t, map[string]string{"Main": src})
			res, stderr := runKelpTests(t, mods)
			if len(res) != 25 {
				t.Fatalf("got %d results\n%s\n%s", len(res), stderr, src)
			}
			for _, r := range res {
				if r.Status != "pass" {
					t.Errorf("%s: %s\nprogram:\n%s", r.Test, r.Message, src)
					return
				}
			}
		})
	}
}

// TestPrintRandomProgram prints one generated program, for inspection:
// KELP_FUZZ_PRINT=seed go test ./internal/emit -run TestPrintRandomProgram -v
func TestPrintRandomProgram(t *testing.T) {
	s := os.Getenv("KELP_FUZZ_PRINT")
	if s == "" {
		t.Skip("set KELP_FUZZ_PRINT to a seed")
	}
	seed, _ := strconv.ParseInt(s, 10, 64)
	t.Log("\n" + genProgram(seed, 6))
}
