package emit

// A generator of random matches. Values of random types are matched against
// random arms: nested variants, tuples, records, arrays with and without a
// rest, literals of every type, alternatives, `as` and guards. An interpreter of patterns
// written here says which arm a value takes and what it binds, and the
// compiled programs must agree.
//
// Every program is compiled twice, with decision trees and arm by arm.
//
// The interpreter also checks the checker: an arm or alternative reported as
// unreachable must be taken by no value tried, a match accepted without
// `else` must take every value, and the case named as missing must be one no
// arm takes.
//
//	KELP_FUZZ_MATCHES=200 KELP_FUZZ_SEED=7 go test ./internal/emit -run TestRandomMatches

import (
	"fmt"
	"math/rand"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"kelp/internal/check"
	"kelp/internal/iface"
	"kelp/internal/syntax"
)

// mtype is a type of the generated matches.
type mtype struct {
	kind mkind
	lits *mlits // mLits
	args []*mtype
}

type mkind int

const (
	mInt mkind = iota
	mBool
	mStr
	mColor
	mLits
	mOption
	mTuple
	mRecord
	mShape
	mArray
)

// mlits is a type matched by literals of which a few values are tried: a
// number type, at its limits among others, or Char.
type mlits struct {
	name string
	vals []string
}

var litTypes = []*mlits{
	{"Int", []string{"-9223372036854775808", "-1", "0", "9223372036854775807"}},
	{"Int8", []string{"-128", "-1", "0", "127"}},
	{"Int16", []string{"-32768", "-1", "0", "32767"}},
	{"Int32", []string{"-2147483648", "-1", "0", "2147483647"}},
	{"UInt8", []string{"0", "1", "128", "255"}},
	{"UInt16", []string{"0", "1", "32768", "65535"}},
	{"UInt32", []string{"0", "1", "2147483648", "4294967295"}},
	{"UInt64", []string{"0", "1", "9223372036854775808", "18446744073709551615"}},
	{"Char", []string{"'a'", "'('", `'\''`, `'\n'`, "'é'", "'😀'"}},
}

// mval is a value: a number for mInt and mBool, an index for mLits, a tag
// for variants.
type mval struct {
	n    int64
	s    string
	args []mval
}

func (t *mtype) String() string {
	arg := func(i int) string { return t.args[i].String() }
	switch t.kind {
	case mInt:
		return "Int"
	case mBool:
		return "Bool"
	case mStr:
		return "String"
	case mColor:
		return "Color"
	case mLits:
		return t.lits.name
	case mOption:
		return "Option<" + arg(0) + ">"
	case mTuple:
		return "(" + arg(0) + ", " + arg(1) + ")"
	case mRecord:
		return "(" + arg(0) + " x, " + arg(1) + " y)"
	case mShape:
		return "Shape<" + arg(0) + ">"
	}
	return "Array<" + arg(0) + ">"
}

var matchPrelude = litCodes() + `type Color = Red | Green | Blue

type Shape<a> = Dot | Circle(a) | Rect(a width, Int height)

Int codeInt(Int n) {
  n + 1
}

Int codeBool(Bool b) {
  if b { 2 } else { 3 }
}

Int codeString(String s) {
  if s == "" { 4 } else if s == "a" { 5 } else { 6 }
}

Int codeColor(Color c) {
  match c {
    Red -> 7,
    Green -> 8,
    Blue -> 9
  }
}

Int codeOption(Option<a> o, Int fn(a) code) {
  match o {
    None -> 11,
    Some(x) -> 3 * code(x) + 1
  }
}

Int codeTuple((a, b) t, Int fn(a) one, Int fn(b) two) {
  (x, y) = t
  5 * one(x) + two(y)
}

Int codeRecord((a x, b y) r, Int fn(a) one, Int fn(b) two) {
  7 * one(r.x) + two(r.y)
}

Int codeShape(Shape<a> s, Int fn(a) code) {
  match s {
    Dot -> 13,
    Circle(x) -> 2 * code(x),
    Rect(width, height) -> 9 * code(width) + height
  }
}

Int codeArray(Array<a> xs, Int fn(a) code) {
  Foldable.fold(xs, 17, (acc, x) -> acc * 3 + code(x))
}

`

// litCodes are the functions that number the values of the literal types.
func litCodes() string {
	var b strings.Builder
	for _, l := range litTypes {
		body := "0"
		for i, v := range l.vals {
			body = fmt.Sprintf("if x == %s { %d } else { %s }", v, 21+i, body)
		}
		fmt.Fprintf(&b, "Int codeLit%s(%s x) {\n  %s\n}\n\n", l.name, l.name, body)
	}
	return b.String()
}

// code is the Kelp expression that turns x into a number, and num the
// number.
func (t *mtype) code(x string) string {
	// A name of its own at every depth: lambdas may not rebind.
	w := "w"
	for strings.HasPrefix(x, w) {
		w += "w"
	}
	inner := func(i int) string { return "(" + w + ") -> " + t.args[i].code(w) }
	switch t.kind {
	case mInt:
		return "codeInt(" + x + ")"
	case mBool:
		return "codeBool(" + x + ")"
	case mStr:
		return "codeString(" + x + ")"
	case mColor:
		return "codeColor(" + x + ")"
	case mLits:
		return "codeLit" + t.lits.name + "(" + x + ")"
	case mOption:
		return "codeOption(" + x + ", " + inner(0) + ")"
	case mTuple:
		return "codeTuple(" + x + ", " + inner(0) + ", " + inner(1) + ")"
	case mRecord:
		return "codeRecord(" + x + ", " + inner(0) + ", " + inner(1) + ")"
	case mShape:
		return "codeShape(" + x + ", " + inner(0) + ")"
	}
	return "codeArray(" + x + ", " + inner(0) + ")"
}

func (t *mtype) num(v mval) int64 {
	switch t.kind {
	case mInt:
		return v.n + 1
	case mBool:
		return 3 - v.n
	case mStr:
		return map[string]int64{"": 4, "a": 5}[v.s] + map[bool]int64{true: 6}[v.s != "" && v.s != "a"]
	case mColor:
		return 7 + v.n
	case mLits:
		return 21 + v.n
	case mOption:
		if v.n == 0 {
			return 11
		}
		return 3*t.args[0].num(v.args[0]) + 1
	case mTuple:
		return 5*t.args[0].num(v.args[0]) + t.args[1].num(v.args[1])
	case mRecord:
		return 7*t.args[0].num(v.args[0]) + t.args[1].num(v.args[1])
	case mShape:
		switch v.n {
		case 0:
			return 13
		case 1:
			return 2 * t.args[0].num(v.args[0])
		}
		return 9*t.args[0].num(v.args[0]) + v.args[1].n
	}
	acc := int64(17)
	for _, x := range v.args {
		acc = acc*3 + t.args[0].num(x)
	}
	return acc
}

func (t *mtype) lit(v mval) string {
	arg := func(i int) string { return t.args[i].lit(v.args[i]) }
	switch t.kind {
	case mInt:
		return strconv.FormatInt(v.n, 10)
	case mBool:
		return [2]string{"False", "True"}[v.n]
	case mStr:
		return strconv.Quote(v.s)
	case mColor:
		return [3]string{"Red", "Green", "Blue"}[v.n]
	case mLits:
		return t.lits.vals[v.n]
	case mOption:
		if v.n == 0 {
			return "None"
		}
		return "Some(" + arg(0) + ")"
	case mTuple:
		return "(" + arg(0) + ", " + arg(1) + ")"
	case mRecord:
		return "(x = " + arg(0) + ", y = " + arg(1) + ")"
	case mShape:
		switch v.n {
		case 0:
			return "Dot"
		case 1:
			return "Circle(" + arg(0) + ")"
		}
		return "Rect(width = " + arg(0) + ", height = " + strconv.FormatInt(v.args[1].n, 10) + ")"
	}
	parts := make([]string, len(v.args))
	for i, x := range v.args {
		parts[i] = t.args[0].lit(x)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

type matchGen struct {
	r *rand.Rand
	n int
	// closed: only the names asked for may be bound.
	closed bool
}

func (g *matchGen) typ(depth int) *mtype {
	k := mkind(g.r.Intn(10))
	if depth == 0 {
		k = mkind(g.r.Intn(5))
	}
	t := &mtype{kind: k}
	if k == mLits {
		t.lits = litTypes[g.r.Intn(len(litTypes))]
	}
	n := map[mkind]int{mOption: 1, mShape: 1, mArray: 1, mTuple: 2, mRecord: 2}[k]
	for range n {
		t.args = append(t.args, g.typ(depth-1))
	}
	return t
}

func (g *matchGen) val(t *mtype) mval {
	switch t.kind {
	case mInt:
		return mval{n: int64(g.r.Intn(4))}
	case mBool:
		return mval{n: int64(g.r.Intn(2))}
	case mStr:
		return mval{s: []string{"", "a", "b"}[g.r.Intn(3)]}
	case mColor:
		return mval{n: int64(g.r.Intn(3))}
	case mLits:
		return mval{n: int64(g.r.Intn(len(t.lits.vals)))}
	case mOption:
		if g.r.Intn(3) == 0 {
			return mval{}
		}
		return mval{n: 1, args: []mval{g.val(t.args[0])}}
	case mTuple, mRecord:
		return mval{args: []mval{g.val(t.args[0]), g.val(t.args[1])}}
	case mShape:
		switch n := g.r.Intn(3); n {
		case 1:
			return mval{n: 1, args: []mval{g.val(t.args[0])}}
		case 2:
			return mval{n: 2, args: []mval{g.val(t.args[0]), {n: int64(g.r.Intn(3))}}}
		}
		return mval{}
	}
	v := mval{}
	for range g.r.Intn(4) {
		v.args = append(v.args, g.val(t.args[0]))
	}
	return v
}

// mpat is a pattern.
type mpat struct {
	src   string
	match func(v mval, env map[string]mval) bool
	binds map[string]*mtype
}

// pat generates a pattern of type t. alts is set where alternatives may
// stand; names are the variables the pattern has to bind, with their types.
func (g *matchGen) pat(t *mtype, depth int, need map[string]*mtype) mpat {
	// A variable that has to be bound is bound here when its type fits.
	for name, nt := range need {
		if nt.String() != t.String() {
			continue
		}
		rest := map[string]*mtype{}
		for n, x := range need {
			if n != name {
				rest[n] = x
			}
		}
		if len(rest) > 0 {
			// Only `as` binds more than one name here.
			p := g.pat(t, depth, rest)
			if p.match == nil {
				return p
			}
			return mpat{src: "(" + p.src + ") as " + name, binds: need, match: func(v mval, env map[string]mval) bool {
				env[name] = v
				return p.match(v, env)
			}}
		}
		return mpat{src: name, binds: need, match: func(v mval, env map[string]mval) bool { env[name] = v; return true }}
	}
	if len(need) > 0 && depth == 0 {
		return mpat{} // does not fit
	}
	if len(need) == 0 {
		k := g.r.Intn(8)
		if g.closed && (k == 2 || k == 3) {
			k = 0
		}
		switch k {
		case 0, 1:
			return mpat{src: "_", match: func(mval, map[string]mval) bool { return true }}
		case 2:
			g.n++
			name := "v" + strconv.Itoa(g.n)
			return mpat{src: name, binds: map[string]*mtype{name: t}, match: func(v mval, env map[string]mval) bool { env[name] = v; return true }}
		case 3:
			if depth > 0 {
				g.n++
				name := "v" + strconv.Itoa(g.n)
				p := g.pat(t, depth-1, nil)
				if p.src == "_" {
					return p
				}
				return mpat{src: "(" + p.src + ") as " + name, binds: join(p.binds, map[string]*mtype{name: t}),
					match: func(v mval, env map[string]mval) bool { env[name] = v; return p.match(v, env) }}
			}
		case 4:
			if depth > 0 {
				return g.alternatives(t, depth-1)
			}
		}
	}
	split := func(i int) map[string]*mtype { // the names part i binds
		out := map[string]*mtype{}
		for n, x := range need {
			if i == 0 && holds(t.args[0], x) || i == 1 && !holds(t.args[0], x) {
				out[n] = x
			}
		}
		return out
	}
	tag := func(name string, n int64, sub mpat) mpat {
		if sub.match == nil {
			return sub
		}
		return mpat{src: name + "(" + sub.src + ")", binds: sub.binds, match: func(v mval, env map[string]mval) bool {
			return v.n == n && sub.match(v.args[0], env)
		}}
	}
	constant := func(src string, ok func(mval) bool) mpat {
		if len(need) > 0 {
			return mpat{}
		}
		return mpat{src: src, match: func(v mval, _ map[string]mval) bool { return ok(v) }}
	}
	switch t.kind {
	case mInt, mBool, mStr, mColor, mLits:
		w := g.val(t)
		return constant(t.lit(w), func(v mval) bool { return v.n == w.n && v.s == w.s })
	case mOption:
		if len(need) == 0 && g.r.Intn(3) == 0 {
			return constant("None", func(v mval) bool { return v.n == 0 })
		}
		return tag("Some", 1, g.pat(t.args[0], max(depth-1, 0), need))
	case mTuple, mRecord:
		a, b := g.pat(t.args[0], max(depth-1, 0), split(0)), g.pat(t.args[1], max(depth-1, 0), split(1))
		if a.match == nil || b.match == nil {
			return mpat{}
		}
		src := "(" + a.src + ", " + b.src + ")"
		if t.kind == mRecord {
			src = "(y = " + b.src + ", x = " + a.src + ")"
			if b.src == "_" {
				src = "(x = " + a.src + ", ...)"
			}
		} else if b.src == "_" {
			src = "(" + a.src + ", ...)"
		}
		return mpat{src: src, binds: join(a.binds, b.binds), match: func(v mval, env map[string]mval) bool {
			return a.match(v.args[0], env) && b.match(v.args[1], env)
		}}
	case mShape:
		switch n := g.r.Intn(3); {
		case n == 0 && len(need) == 0:
			return constant("Dot", func(v mval) bool { return v.n == 0 })
		case n == 1:
			return tag("Circle", 1, g.pat(t.args[0], max(depth-1, 0), need))
		}
		a := g.pat(t.args[0], max(depth-1, 0), need)
		if a.match == nil {
			return a
		}
		h := int64(g.r.Intn(4)) - 1
		src := "Rect(width = " + a.src + ", ...)"
		if h >= 0 {
			src = "Rect(height = " + strconv.FormatInt(h, 10) + ", width = " + a.src + ")"
		}
		return mpat{src: src, binds: a.binds, match: func(v mval, env map[string]mval) bool {
			return v.n == 2 && (h < 0 || v.args[1].n == h) && a.match(v.args[0], env)
		}}
	}
	// An array: names go to the first element, or to a rest, which stands anywhere.
	n := g.r.Intn(4)
	if len(need) > 0 {
		n = 1 + g.r.Intn(2)
	}
	ps := make([]mpat, n)
	srcs := make([]string, n)
	binds := map[string]*mtype{}
	for i := range ps {
		var sub map[string]*mtype
		if i == 0 {
			sub = need
		}
		ps[i] = g.pat(t.args[0], max(depth-1, 0), sub)
		if ps[i].match == nil {
			return mpat{}
		}
		srcs[i] = ps[i].src
		binds = join(binds, ps[i].binds)
	}
	more, rest, after := n > 0 && g.r.Intn(2) == 0, "", 0
	if more {
		if g.r.Intn(2) == 0 {
			after = g.r.Intn(n + 1)
		}
		if len(need) == 0 && !g.closed && g.r.Intn(2) == 0 {
			g.n++
			rest = "v" + strconv.Itoa(g.n)
			binds = join(binds, map[string]*mtype{rest: t})
		}
		srcs = slices.Insert(srcs, n-after, "..."+rest)
	}
	return mpat{src: "[" + strings.Join(srcs, ", ") + "]", binds: binds, match: func(v mval, env map[string]mval) bool {
		if len(v.args) < n || len(v.args) > n && !more {
			return false
		}
		first, last := n-after, len(v.args)-after
		for i, p := range ps {
			if i >= first {
				i += last - first
			}
			if !p.match(v.args[i], env) {
				return false
			}
		}
		if rest != "" {
			env[rest] = mval{args: v.args[first:last]}
		}
		return true
	}}
}

// holds reports whether a pattern of type t has a place for a variable of
// type x that pat finds.
func holds(t, x *mtype) bool {
	if t.String() == x.String() {
		return true
	}
	for _, a := range t.args {
		if holds(a, x) {
			return true
		}
	}
	return false
}

func join(a, b map[string]*mtype) map[string]*mtype {
	out := map[string]*mtype{}
	for n, t := range a {
		out[n] = t
	}
	for n, t := range b {
		out[n] = t
	}
	return out
}

func (g *matchGen) alternatives(t *mtype, depth int) mpat {
	first := g.pat(t, depth, nil)
	alts := []mpat{first}
	defer func(old bool) { g.closed = old }(g.closed)
	g.closed = true
	for range 1 + g.r.Intn(2) {
		if p := g.pat(t, depth, first.binds); p.match != nil && len(p.binds) == len(first.binds) {
			alts = append(alts, p)
		}
	}
	if len(alts) == 1 {
		return first
	}
	srcs := make([]string, len(alts))
	for i, a := range alts {
		srcs[i] = a.src
		if strings.Contains(a.src, " as ") {
			srcs[i] = "(" + a.src + ")"
		}
	}
	return mpat{src: "(" + strings.Join(srcs, " | ") + ")", binds: first.binds, match: func(v mval, env map[string]mval) bool {
		for _, a := range alts {
			own := map[string]mval{}
			if a.match(v, own) {
				for n, x := range own {
					env[n] = x
				}
				return true
			}
		}
		return false
	}}
}

// marm is an arm: its value is a number made of its index and what it binds.
type marm struct {
	pat   mpat
	id    int64
	guard bool // the variables' codes add up to an even number
	order []string
}

func (a *marm) total(env map[string]mval) int64 {
	n := int64(0)
	for _, x := range a.order {
		n = n*2 + a.pat.binds[x].num(env[x])
	}
	return n
}

func (a *marm) source() string {
	sum := "0"
	for _, x := range a.order {
		sum = "(" + sum + " * 2 + " + a.pat.binds[x].code(x) + ")"
	}
	guard := ""
	if a.guard {
		guard = " if " + sum + " % 2 == 0"
	}
	return fmt.Sprintf("%s%s -> %d + %s", a.pat.src, guard, a.id*1000000, sum)
}

type rmatch struct {
	name string
	t    *mtype
	arms []*marm
	els  bool
}

func (m *rmatch) source() string {
	arms := make([]string, len(m.arms))
	for i, a := range m.arms {
		arms[i] = "    " + a.source()
	}
	if m.els {
		arms = append(arms, "    else -> -1")
	}
	body := "match value {\n" + strings.Join(arms, ",\n") + "\n  }"
	// In return position, bound to a name, and among other operands.
	return fmt.Sprintf("Int %s(%s value) {\n  %s\n}\n\nInt %sBound(%s value) {\n  held = value\n  r = %s\n  r + 1\n}\n\n", m.name, m.t, body, m.name, m.t, strings.Replace(body, "match value", "match held", 1))
}

// eval returns the index of the arm v takes, -1 for none, and the result.
func (m *rmatch) eval(v mval) (int, int64) {
	for i, a := range m.arms {
		env := map[string]mval{}
		if a.pat.match(v, env) {
			if n := a.total(env); !a.guard || n%2 == 0 {
				return i, a.id*1000000 + n
			}
		}
	}
	return -1, -1
}

func (g *matchGen) match(name string) *rmatch {
	m := &rmatch{name: name, t: g.typ(3)}
	for i := range 2 + g.r.Intn(6) {
		p := g.pat(m.t, 3, nil)
		if p.src == "_" || p.src == "" || len(p.binds) == 1 && p.binds[p.src] != nil {
			continue // written with else
		}
		a := &marm{pat: p, id: int64(i + 1), guard: len(p.binds) > 0 && g.r.Intn(3) == 0}
		for n := range p.binds {
			a.order = append(a.order, n)
		}
		sortStrings(a.order)
		m.arms = append(m.arms, a)
	}
	return m
}

func sortStrings(xs []string) {
	for i := range xs {
		for j := i; j > 0 && xs[j] < xs[j-1]; j-- {
			xs[j], xs[j-1] = xs[j-1], xs[j]
		}
	}
}

var missingCase = regexp.MustCompile("does not cover every (case|value)")

// settle removes the arms the checker calls unreachable and adds an else
// where it finds a case missing, checking both answers with values.
func (m *rmatch) settle(t *testing.T, values []mval) bool {
	for range 20 {
		if len(m.arms) == 0 {
			return false
		}
		src := matchPrelude + m.source()
		mod, ds := syntax.Parse("Main.kelp", []byte(src))
		first := strings.Count(matchPrelude, "\n") + 3
		if len(ds) > 0 {
			line := ds[0].Span.Start.Line - first
			if ds[0].Code != syntax.CodeBareArm || line < 0 || line >= len(m.arms) {
				t.Fatalf("%s\n%s", render(ds), src)
			}
			// A pattern that is only names, "(a) as b".
			m.arms = append(m.arms[:line:line], m.arms[line+1:]...)
			continue
		}
		_, ds = check.Check(&check.Config{Module: "Main", Deps: iface.Of(stdIface)}, mod)
		if len(ds) == 0 {
			for _, v := range values {
				if i, _ := m.eval(v); i < 0 && !m.els {
					t.Fatalf("accepted without a case for %s:\n%s", m.t.lit(v), m.source())
				}
			}
			return true
		}
		line := ds[0].Span.Start.Line - first
		switch {
		case ds[0].Code == check.CodeUnreachableArm && strings.HasPrefix(ds[0].Message, "this arm") && line == len(m.arms):
			m.els = false
		case ds[0].Code == check.CodeUnreachableArm:
			if line < 0 || line >= len(m.arms) {
				t.Fatalf("%s\n%s", render(ds), src)
			}
			if strings.HasPrefix(ds[0].Message, "this arm") {
				for _, v := range values {
					if i, _ := m.eval(v); i == line {
						t.Fatalf("arm %d is called unreachable, but %s takes it:\n%s", line+1, m.t.lit(v), m.source())
					}
				}
			}
			m.arms = append(m.arms[:line:line], m.arms[line+1:]...)
		case ds[0].Code == check.CodeNonExhaustive && missingCase.MatchString(ds[0].Message):
			m.els = true
		default:
			t.Fatalf("%s\n%s", render(ds), src)
		}
	}
	return false
}

func TestRandomMatches(t *testing.T) {
	goTool(t)
	loadStd()
	programs, seed := 4, int64(1)
	if s := os.Getenv("KELP_FUZZ_MATCHES"); s != "" {
		programs, _ = strconv.Atoi(s)
	}
	if s := os.Getenv("KELP_FUZZ_SEED"); s != "" {
		seed, _ = strconv.ParseInt(s, 10, 64)
	}
	for i := range programs {
		s := seed + int64(i)
		t.Run(fmt.Sprintf("seed%d", s), func(t *testing.T) {
			t.Parallel()
			g := &matchGen{r: rand.New(rand.NewSource(s))}
			var b strings.Builder
			b.WriteString(matchPrelude)
			sources := map[string]string{}
			for n := 0; len(sources) < 30; n++ {
				m := g.match("m" + strconv.Itoa(n))
				var values []mval
				for range 200 {
					values = append(values, g.val(m.t))
				}
				if !m.settle(t, values) {
					continue
				}
				sources["t"+strconv.Itoa(n)] = m.source()
				b.WriteString(m.source())
				fmt.Fprintf(&b, "t%d[Test]() {\n", n)
				seen := map[string]bool{}
				for _, v := range values {
					if l := m.t.lit(v); !seen[l] && len(seen) < 40 {
						seen[l] = true
						_, want := m.eval(v)
						fmt.Fprintf(&b, "  Test.assertEqual(%d, %s(%s))\n  Test.assertEqual(%d, %sBound(%s))\n", want, m.name, l, want+1, m.name, l)
					}
				}
				b.WriteString("}\n\n")
			}
			mods := compileKelp(t, map[string]string{"Main": b.String()})
			lines := strings.Split(b.String(), "\n")
			for i, armByArm := range []bool{false, true, false} {
				o := opts()
				o.armByArm = armByArm
				if i == 2 {
					mods = optimize(t, mods, "")
				}
				res, stderr := runKelpTestsWith(t, mods, o)
				if len(res) != len(sources) {
					t.Fatalf("got %d results\n%s", len(res), stderr)
				}
				for _, r := range res {
					if r.Status != "pass" {
						t.Errorf("arm by arm %v: %s: %s\n%s\n%s", armByArm, r.Test, r.Message, lines[max(r.Span.Start.Line-1, 0)], sources[r.Test])
						return
					}
				}
			}
		})
	}
}
