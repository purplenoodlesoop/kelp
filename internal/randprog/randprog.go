// Package randprog generates random well-typed Kelp programs for tests.
//
// Every generated
// expression comes with the value it must evaluate to, computed by the
// generator itself, so a program's tests assert those values: the check
// does not depend on another emitter. The programs mix arithmetic,
// records, tuples, variants in every layout, closures, arrays through the
// natives, classes (at known instances and through dictionaries, with
// higher-kinded parameters), user effects with handlers and aborts, several
// handlers of one effect in one match, State and Fail, local functions and
// tail calls among functions.
package randprog

import (
	"fmt"
	"math/rand"
	"strconv"
	"strings"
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
	gtSmall // Int32
	gtUser  // a declared product
	gtNest  // a type that holds itself at a larger type
	gtInt8
	gtByte
	gtUInt64
	gtChar
	numGt
)

type pairV struct {
	a int64
	b string
}
type optV struct {
	ok bool
	v  int64
}
type shapeV struct {
	tag  int
	x, y int64
}

type nestV struct {
	deep int
	xs   []int64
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
	ask    *int64 // value of ask() when inside an Ask handler
	exc    bool   // inside an Exc handler: raise may be performed
	budget int
	// layered, when set, has functions of other modules to call.
	layered *layered
}

func (g *gen) fresh(p string) string { g.n++; return p + strconv.Itoa(g.n) }

func lit(t gtype, v any) string {
	switch t {
	case gtInt:
		n := v.(int64)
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
		return strings.ReplaceAll(strconv.Quote(v.(string)), "${", "\\${")
	case gtPair:
		p := v.(pairV)
		return "(" + lit(gtInt, p.a) + ", " + lit(gtStr, p.b) + ")"
	case gtRec:
		p := v.(pairV)
		return "(a = " + lit(gtInt, p.a) + ", b = " + lit(gtStr, p.b) + ")"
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
			return "Rect(width = " + lit(gtInt, s.x) + ", height = " + lit(gtInt, s.y) + ")"
		}
		return "Dot"
	case gtList:
		xs := v.([]int64)
		out := "Nil"
		for i := len(xs) - 1; i >= 0; i-- {
			out = "Cons(head = " + lit(gtInt, xs[i]) + ", tail = " + out + ")"
		}
		return out
	case gtArr:
		xs := v.([]int64)
		parts := make([]string, len(xs))
		for i, x := range xs {
			parts[i] = lit(gtInt, x)
		}
		if len(xs) == 0 {
			return "noInts()"
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case gtSmall:
		return "toSmall(" + lit(gtInt, int64(v.(smallV))) + ")"
	case gtInt8:
		return "toInt8(" + lit(gtInt, int64(v.(int8))) + ")"
	case gtByte:
		return "toByte(" + strconv.Itoa(int(v.(uint8))) + ")"
	case gtUInt64:
		return "toUInt64(" + strconv.FormatUint(v.(uint64), 10) + ")"
	case gtChar:
		return charLits[v.(rune)]
	case gtUser:
		p := v.(pairV)
		return "User(name = " + lit(gtStr, p.b) + ", age = " + lit(gtInt, p.a) + ")"
	case gtNest:
		n := v.(nestV)
		var tree func(xs []int64) string
		tree = func(xs []int64) string {
			if len(xs) == 1 {
				return lit(gtInt, xs[0])
			}
			h := len(xs) / 2
			return "(" + tree(xs[:h]) + ", " + tree(xs[h:]) + ")"
		}
		return strings.Repeat("Deeper(", n.deep) + "Flat(" + tree(n.xs) + ")" + strings.Repeat(")", n.deep)
	}
	panic("bad type")
}

// charLits are the characters the programs use, as Kelp writes them.
var charLits = map[rune]string{'a': "'a'", 'z': "'z'", '(': "'('", '"': `'"'`, '\'': `'\''`, '\\': `'\\'`, '{': "'{'", 'é': "'é'", '\n': `'\n'`, '😀': "'😀'"}

var chars = []rune{'a', 'z', '(', '"', '\'', '\\', '{', 'é', '\n', '😀'}

// smallV is an Int32 value.
type smallV int32

func (g *gen) small() int64 { return int64(g.r.Intn(41) - 20) }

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
	case gtPair, gtRec, gtUser:
		return pairV{g.small(), g.word()}
	case gtSmall:
		return smallV(g.r.Int31() - 1<<30)
	case gtInt8:
		return int8(g.r.Intn(256) - 128)
	case gtByte:
		return uint8(g.r.Intn(256))
	case gtUInt64:
		return g.r.Uint64()
	case gtChar:
		return chars[g.r.Intn(len(chars))]
	case gtNest:
		n := nestV{deep: g.r.Intn(3)}
		for range 1 << n.deep {
			n.xs = append(n.xs, g.small())
		}
		return n
	case gtOpt:
		return optV{g.r.Intn(3) > 0, g.small()}
	case gtShape:
		return shapeV{g.r.Intn(3), g.small(), g.small()}
	case gtList, gtArr:
		xs := make([]int64, g.r.Intn(4))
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
			return "Ask.ask()", *g.ask
		}
		v := g.randValue(t)
		return lit(t, v), v
	}
	if g.layered != nil && g.r.Intn(3) == 0 {
		if x, v, ok := g.layered.call(g, t); ok {
			return x, v
		}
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
		switch g.r.Intn(4) {
		case 2:
			// A String goes in as it is, the rest through Show.
			a, av := g.expr(gtStr, d)
			b, bv := g.expr(gtInt, d)
			c, cv := g.expr(gtUInt64, d)
			e, ev := g.expr(gtInt8, d)
			return "\"<${" + a + "}, ${" + b + "} \\${ ${" + c + "}${" + e + "}>\"",
				fmt.Sprintf("<%s, %d ${ %d%d>", av, bv, cv, ev)
		case 0:
			a, av := g.expr(gtStr, d)
			b, bv := g.expr(gtStr, d)
			return "(" + a + " ++ " + b + ")", av.(string) + bv.(string)
		case 1:
			a, av := g.expr(gtInt, d)
			return "Show.show(" + a + ")", strconv.Itoa(int(av.(int64)))
		}
		p, pv := g.expr(gtRec, d)
		return "(" + p + ").b", pv.(pairV).b
	case gtPair:
		a, av := g.expr(gtInt, d)
		b, bv := g.expr(gtStr, d)
		return "(" + a + ", " + b + ")", pairV{av.(int64), bv.(string)}
	case gtRec:
		if g.r.Intn(2) == 0 {
			r, rv := g.expr(gtRec, d)
			a, av := g.expr(gtInt, d)
			return "(...(" + r + "), a = " + a + ")", pairV{av.(int64), rv.(pairV).b}
		}
		a, av := g.expr(gtInt, d)
		b, bv := g.expr(gtStr, d)
		return "(b = " + b + ", a = " + a + ")", pairV{av.(int64), bv.(string)}
	case gtOpt:
		if g.r.Intn(2) == 0 {
			a, av := g.expr(gtInt, d)
			return "Some(" + a + ")", optV{true, av.(int64)}
		}
		a, av := g.expr(gtOpt, d)
		k := g.small()
		o := av.(optV)
		res := optV{o.ok, o.v + k}
		// At the known instance, through a dictionary, or by a function that
		// boxes the elements.
		fn := []string{"Functor.map", "mapAny", "mapTwice"}[g.r.Intn(3)]
		if fn == "mapTwice" {
			res.v += k
		}
		v := g.fresh("v")
		return fn + "(" + a + ", (" + v + ") -> " + v + " + " + lit(gtInt, k) + ")", res
	case gtShape:
		switch g.r.Intn(3) {
		case 0:
			a, av := g.expr(gtInt, d)
			return "Circle(" + a + ")", shapeV{0, av.(int64), 0}
		case 1:
			a, av := g.expr(gtInt, d)
			b, bv := g.expr(gtInt, d)
			return "Rect(width = " + a + ", height = " + b + ")", shapeV{1, av.(int64), bv.(int64)}
		}
		return "Dot", shapeV{2, 0, 0}
	case gtList:
		a, av := g.expr(gtInt, d)
		l, lv := g.expr(gtList, d)
		return "Cons(head = " + a + ", tail = " + l + ")", append([]int64{av.(int64)}, lv.([]int64)...)
	case gtArr:
		switch g.r.Intn(3) {
		case 0:
			a, av := g.expr(gtArr, d)
			b, bv := g.expr(gtArr, d)
			return "(" + a + " ++ " + b + ")", append(append([]int64{}, av.([]int64)...), bv.([]int64)...)
		case 1:
			a, av := g.expr(gtArr, d)
			x := g.fresh("x")
			saved := g.vars
			g.vars = append(g.vars, gvar{x, gtInt, int64(0)})
			k, kv := g.expr(gtInt, 0)
			g.vars = saved
			if strings.Contains(k, x) {
				k, kv = lit(gtInt, int64(3)), int64(3)
			}
			out := make([]int64, len(av.([]int64)))
			for i, e := range av.([]int64) {
				out[i] = e + kv.(int64)
			}
			return "Functor.map(" + a + ", (" + x + ") -> " + x + " + " + k + ")", out
		}
		a, av := g.expr(gtInt, d)
		return "[" + a + ", " + a + "]", []int64{av.(int64), av.(int64)}
	}
	switch t {
	case gtSmall:
		a, av := g.expr(gtSmall, d)
		b, bv := g.expr(gtSmall, d)
		x, y := av.(smallV), bv.(smallV)
		switch g.r.Intn(3) {
		case 0:
			return "(" + a + " + " + b + ")", x + y
		case 1:
			return "(" + a + " * " + b + ")", x * y
		}
		return "dbl(" + a + ")", x * 2
	case gtInt8:
		a, av := g.expr(gtInt8, d)
		b, bv := g.expr(gtInt8, d)
		op, v := arith(g.r.Intn(5), av.(int8), bv.(int8))
		return op(a, b), v
	case gtByte:
		a, av := g.expr(gtByte, d)
		b, bv := g.expr(gtByte, d)
		op, v := arith(g.r.Intn(5), av.(uint8), bv.(uint8))
		return op(a, b), v
	case gtUInt64:
		a, av := g.expr(gtUInt64, d)
		b, bv := g.expr(gtUInt64, d)
		op, v := arith(g.r.Intn(5), av.(uint64), bv.(uint64))
		return op(a, b), v
	case gtChar:
		a, av := g.expr(gtChar, d)
		b, bv := g.expr(gtChar, d)
		if g.r.Intn(2) == 0 {
			return "later(" + a + ", " + b + ")", max(av.(rune), bv.(rune))
		}
		v := bv.(rune)
		if av.(rune) == '(' {
			v = 'a'
		}
		return "match " + a + " {\n  '(' -> 'a',\n  else -> " + b + "\n}", v
	case gtUser:
		if g.r.Intn(2) == 0 {
			u, uv := g.expr(gtUser, d)
			b, bv := g.expr(gtStr, d)
			return "User(...(" + u + "), name = " + b + ")", pairV{uv.(pairV).a, bv.(string)}
		}
		p, pv := g.expr(gtRec, d)
		return "fromPlain(" + p + ")", pv
	case gtNest:
		n, nv := g.expr(gtNest, d)
		k := g.small()
		x := nv.(nestV)
		out := nestV{deep: x.deep}
		for _, e := range x.xs {
			out.xs = append(out.xs, e*k)
		}
		v := g.fresh("v")
		return "mapNested(" + n + ", (" + v + ") -> " + v + " * " + lit(gtInt, k) + ")", out
	}
	v := g.randValue(t)
	return lit(t, v), v
}

// arith picks an operation on a number type and computes it with Go's
// arithmetic of the same width. Division by zero gives the other operand.
func arith[T int8 | uint8 | uint64](n int, x, y T) (func(a, b string) string, T) {
	bin := func(op string) func(a, b string) string {
		return func(a, b string) string { return "(" + a + " " + op + " " + b + ")" }
	}
	switch n {
	case 0:
		return bin("+"), x + y
	case 1:
		return bin("-"), x - y
	case 2:
		return bin("*"), x * y
	case 3:
		v := x
		if y != 0 {
			v = x / y
		}
		return func(a, b string) string { return "divided(" + a + ", " + b + ")" }, v
	}
	v := x
	if y != 0 {
		v = x % y
	}
	return func(a, b string) string { return "left(" + a + ", " + b + ")" }, v
}

func (g *gen) intExpr(d int) (string, any) {
	switch g.r.Intn(18) {
	case 0, 1:
		a, av := g.expr(gtInt, d)
		b, bv := g.expr(gtInt, d)
		ops := []string{"+", "-", "*"}
		op := ops[g.r.Intn(3)]
		x, y := av.(int64), bv.(int64)
		var v int64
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
		v := map[int]int64{0: x.x * 3, 1: x.x * x.y, 2: 0}[x.tag]
		return "area(" + s + ")", v
	case 4:
		l, lv := g.expr(gtList, d)
		var s int64
		for _, e := range lv.([]int64) {
			s += e
		}
		return "sumList(" + l + ", 0)", s
	case 5:
		a, av := g.expr(gtArr, d)
		var s int64
		for _, e := range av.([]int64) {
			s += e
		}
		return "Foldable.fold(" + a + ", 0, (acc, e) -> acc + e)", s
	case 6:
		a, av := g.expr(gtInt, d)
		return "dbl(" + a + ")", av.(int64) * 2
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
		return "match " + a + " {\n  Ask.ask() -> " + lit(gtInt, k) + "\n}", av
	case 9:
		// State through runState.
		init, d1, m := g.small(), g.small(), int64(g.r.Intn(3)+1)
		r, s := g.fresh("r"), g.fresh("s")
		res := (init+d1)*m + (init + d1)
		return "{\n  (" + r + ", " + s + ") = runState(" + lit(gtInt, init) + ", () -> {\n    State.update((x) -> x + " + lit(gtInt, d1) +
			")\n    State.get() * " + lit(gtInt, m) + "\n  })\n  " + r + " + " + s + "\n}", res
	case 10:
		// Fail through try.
		c, cv := g.expr(gtBool, d)
		a, av := g.expr(gtInt, d)
		k, ok := g.small(), g.fresh("ok")
		v := av.(int64)
		if cv.(bool) {
			v = k
		}
		return "match try(() -> if " + c + " { fail(\"no\") } else { " + a + " }) {\n  Ok(" + ok + ") -> " + ok + ",\n  Err(_) -> " + lit(gtInt, k) + "\n}", v
	case 11:
		// Tail calls between functions, with a closure along.
		a, av := g.expr(gtInt, d)
		n := int64(g.r.Intn(6))
		return "even(" + a + ", " + lit(gtInt, n) + ", (x) -> x + 1)", av.(int64) + n
	case 12:
		// A local function that calls itself.
		a, av := g.expr(gtInt, d)
		n := int64(g.r.Intn(5))
		f, k, acc := g.fresh("f"), g.fresh("k"), g.fresh("acc")
		return "{\n  " + f + " = (" + k + ", " + acc + ") -> if " + k + " == 0 { " + acc + " } else { " + f + "(" + k + " - 1, " + acc +
				" * 2 + " + k + ") }\n  " + f + "(" + lit(gtInt, n) + ", " + a + ")\n}", func() int64 {
				x := av.(int64)
				for i := n; i > 0; i-- {
					x = x*2 + i
				}
				return x
			}()
	case 13:
		// Two failures of different types in one match.
		c, cv := g.expr(gtBool, d)
		e, ev := g.expr(gtBool, d)
		a, av := g.expr(gtInt, d)
		x, y := g.fresh("x"), g.fresh("y")
		v := av.(int64)
		switch {
		case cv.(bool):
			v = 7
		case ev.(bool):
			v = 2
		}
		return "match (if " + c + " { fail(7) } else if " + e + " { fail(\"no\") } else { " + a + " }) {\n  Fail.raise(" + x +
			") -> abort " + x + " + 0,\n  Fail.raise(" + y + ") -> abort sizeOf(" + y + " ++ \"\")\n}", v
	case 14:
		u, uv := g.expr(gtUser, d)
		return "(" + u + ").age", uv.(pairV).a
	case 15:
		n, nv := g.expr(gtNest, d)
		var s int64
		for _, e := range nv.(nestV).xs {
			s += e
		}
		return "Foldable.fold(flatten(" + n + "), 0, (p, q) -> p + q)", s
	case 16:
		// State.modify, whose result has a type of its own.
		a, av := g.expr(gtInt, d)
		b, bv := g.expr(gtStr, d)
		r, st, w := g.fresh("r"), g.fresh("st"), g.fresh("w")
		v := av.(int64) + 1
		if bv.(string) == "a" {
			v += 100
		}
		return "{\n  " + w + " = " + b + "\n  (" + r + ", " + st + ") = runState(" + a + ", () -> State.modify((x) -> (" + w + ", x + 1)))\n  if " +
			r + " == \"a\" { " + st + " + 100 } else { " + st + " }\n}", v
	default:
		// Abort to the handler entered here.
		c, cv := g.expr(gtBool, d)
		a, av := g.expr(gtInt, d)
		k := g.small()
		v := av.(int64)
		if cv.(bool) {
			v = k
		}
		return "match (if " + c + " { Exc.raise(1) } else { " + a + " }) {\n  Exc.raise(_) -> abort " + lit(gtInt, k) + "\n}", v
	}
}

func (g *gen) boolExpr(d int) (string, any) {
	switch g.r.Intn(5) {
	case 0:
		a, av := g.expr(gtInt, d)
		b, bv := g.expr(gtInt, d)
		return "(" + a + " < " + b + ")", av.(int64) < bv.(int64)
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
	arms := "match " + s + " {\n  Rect(width = " + x + ", height = " + y + ") -> " + a + ",\n  Circle(" + x + ") -> " + b + ",\n  Dot -> " + c + "\n}"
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

const fuzzPrelude = `type Shape = Circle(Int) | Rect(Int width, Int height) | Dot

type IntList = Cons(Int head, IntList tail) | Nil

type User(String name, Int age)

type Nested<a> = Flat(a) | Deeper(Nested<(a, a)>)

effect Ask {
  Int ask()
}

effect Exc {
  a raise(Int code)
}

Int area(Shape s) {
  match s {
    Circle(r) -> r * 3,
    Rect(width, height) -> width * height,
    Dot -> 0
  }
}

Int sumList(IntList xs, Int acc) {
  match xs {
    Nil -> acc,
    Cons(head, tail) -> sumList(tail, acc + head)
  }
}

a dbl[Num<a>](a x) {
  x + x
}

Option<Int> noInt() {
  None
}

Array<Int> noInts() {
  Monad.flatMap([0], (x) -> if x > 0 { [x] } else { [] })
}

// The value of a literal that fits, through Int.
Int32 toSmall(Int n) {
  Num.fromInt(n)
}

Int8 toInt8(Int n) {
  Num.fromInt(n)
}

Byte toByte(Byte n) {
  n
}

UInt64 toUInt64(UInt64 n) {
  n
}

a divided[Integral<a>, Eq<a>](a x, a y) {
  if y == 0 { x } else { x / y }
}

a left[Integral<a>, Eq<a>](a x, a y) {
  if y == 0 { x } else { x % y }
}

Char later(Char a, Char b) {
  if a < b { b } else { a }
}

User fromPlain((Int a, String b) p) {
  User(name = p.b, age = p.a)
}

f<b> mapAny[Functor<f>, r](f<a> value, b fn[r](a) change) {
  Functor.map(value, change)
}

f<a> mapTwice[Functor<f>](f<a> value, a fn(a) change) {
  mapAny(mapAny(value, (x) -> (change(x), 1)), (p) -> {
    (x, _) = p
    change(x)
  })
}

Nested<b> mapNested(Nested<a> n, b fn(a) change) {
  match n {
    Flat(x) -> Flat(change(x)),
    Deeper(m) -> Deeper(mapNested(m, (both) -> {
      (x, y) = both
      (change(x), change(y))
    }))
  }
}

Array<a> flatten(Nested<a> n) {
  match n {
    Flat(x) -> [x],
    Deeper(m) -> Monad.flatMap(flatten(m), (both) -> {
      (x, y) = both
      [x, y]
    })
  }
}

Int even(Int x, Int n, Int fn(Int) f) {
  if n == 0 { x } else { odd(n - 1, f, f(x)) }
}

Int odd(Int n, Int fn(Int) f, Int x) {
  if n == 0 { x } else { even(f(x), n - 1, (y) -> f(y)) }
}

Int sizeOf(String s) {
  if s == "no" { 2 } else { 0 }
}

`

// Tests generates a module with n tests, t0 and so on.
func Tests(seed int64, n int) string {
	g := &gen{r: rand.New(rand.NewSource(seed))}
	var b strings.Builder
	b.WriteString(fuzzPrelude)
	for i := 0; i < n; i++ {
		g.vars = nil
		g.budget = 40
		t := gtype(g.r.Intn(int(numGt)))
		src, v := g.expr(t, 4)
		fmt.Fprintf(&b, "t%d[Test]() {\n  Test.assertEqual(%s, %s)\n}\n\n", i, lit(t, v), src)
	}
	return b.String()
}

var typeNames = [numGt]string{
	gtInt: "Int", gtBool: "Bool", gtStr: "String", gtPair: "(Int, String)", gtRec: "(Int a, String b)",
	gtOpt: "Option<Int>", gtShape: "Shape", gtList: "IntList", gtArr: "Array<Int>", gtSmall: "Int32",
	gtUser: "User", gtNest: "Nested<Int>", gtInt8: "Int8", gtByte: "Byte", gtUInt64: "UInt64", gtChar: "Char",
}

// Values generates a module with n constants and functions without parameters,
// v0 and so on, whose names and types do not depend on the seed and whose
// values do. Its function wrong lists those that are not what they must be.
func Values(seed int64, n int) string {
	g := &gen{r: rand.New(rand.NewSource(seed))}
	var b, wrong strings.Builder
	b.WriteString(fuzzPrelude)
	for i := 0; i < n; i++ {
		g.vars = nil
		g.budget = 40
		t := gtype(i % int(numGt))
		src, v := g.expr(t, 4)
		use := fmt.Sprintf("v%d", i)
		if i/int(numGt)%2 == 0 {
			fmt.Fprintf(&b, "%s %s = %s\n\n", typeNames[t], use, src)
		} else {
			fmt.Fprintf(&b, "%s %s() {\n  %s\n}\n\n", typeNames[t], use, src)
			use += "()"
		}
		// A body that mentions only this one, for Go to inline it into.
		fmt.Fprintf(&b, "%s again%d() {\n  %s\n}\n\n", typeNames[t], i, use)
		fmt.Fprintf(&wrong, " ++ (if again%d() == %s { noInts() } else { [%d] })", i, lit(t, v), i)
	}
	fmt.Fprintf(&b, "Array<Int> wrong() {\n  noInts()%s\n}\n", wrong.String())
	return b.String()
}
