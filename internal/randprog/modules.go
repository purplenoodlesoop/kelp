package randprog

import (
	"fmt"
	"maps"
	"math/rand"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// fun is a generated function of a module, called with the same arguments
// everywhere, so that its value is known.
type fun struct {
	module, name string
	params       []gvar
	t            gtype
	v            any
	// ask is what Ask.ask() has to give in it, nil when it does not ask.
	ask *int64
	// raises: it requires Exc, and raises when aborts is set.
	raises, aborts bool
	// from and to are its State before and after, when it has one.
	from, to *int64
}

// layered makes the parts of a program that call functions of others.
type layered struct {
	funs   []*fun
	module string // the one being written
}

// call writes a call of a function that gives a value of type t, with what it
// requires handled there, or nothing when there is none.
func (l *layered) call(g *gen, t gtype) (string, any, bool) {
	var cands []*fun
	for _, f := range l.funs {
		if f.t == t && (f.name[0] != '_' || f.module == l.module) {
			cands = append(cands, f)
		}
	}
	if len(cands) == 0 {
		return "", nil, false
	}
	f := cands[g.r.Intn(len(cands))]
	args := make([]string, len(f.params))
	for i, p := range f.params {
		if args[i] = lit(p.t, p.v); g.r.Intn(3) == 0 {
			args[i] = "Worlds.same(" + args[i] + ")"
		} else if l.module != "Main" && g.r.Intn(4) == 0 {
			args[i] = "Depths.grown(" + args[i] + ", " + l.depth(g) + ")"
		}
	}
	name := f.name
	if f.module != l.module {
		name = f.module + "." + name
	}
	x, v := name+"("+strings.Join(args, ", ")+")", f.v
	if f.from != nil {
		r, s := g.fresh("r"), g.fresh("s")
		x = "{\n  (" + r + ", " + s + ") = " + []string{"runState", "Worlds.keeping"}[g.r.Intn(2)] + "(" + lit(gtInt, *f.from) + ", () -> " + x + ")\n  if " +
			s + " == " + lit(gtInt, *f.to) + " { " + r + " } else { " + lit(t, g.randValue(t)) + " }\n}"
	}
	if f.raises {
		other := g.randValue(t)
		if f.aborts {
			v = other
		}
		if g.r.Intn(2) == 0 {
			x = "Worlds.orElse(" + lit(t, other) + ", () -> " + x + ")"
		} else {
			x = "match " + x + " {\n  Exc.raise(_) -> abort " + lit(t, other) + "\n}"
		}
	}
	if f.ask != nil {
		k := lit(gtInt, *f.ask)
		ways := 4
		if l.module != "Main" {
			ways++
		}
		switch g.r.Intn(ways) {
		case 0:
			x = "match " + x + " {\n  Ask.ask() -> " + k + "\n}"
		case 1:
			x = "Worlds.asked(" + k + ", () -> " + x + ")"
		case 4:
			x = "Depths.deeply(True, " + l.depth(g) + ", " + k + ", () -> " + x + ")"
		default:
			x = "Worlds.asking(" + k + ", () -> " + x + ")"
		}
	}
	return x, v, true
}

// depth is a number of calls that a compiler may know, or not.
func (l *layered) depth(g *gen) string {
	if n := strconv.Itoa(1 + g.r.Intn(4)); g.r.Intn(2) == 0 {
		return n
	} else {
		return "Worlds.same(" + n + ")"
	}
}

// function writes a function of the current module, and adds it to those that can
// be called.
func (l *layered) function(g *gen, name string) string {
	f := &fun{module: l.module, name: name, t: gtype(g.r.Intn(int(numGt)))}
	for range g.r.Intn(3) {
		t := gtype(g.r.Intn(int(numGt)))
		f.params = append(f.params, gvar{g.fresh("a"), t, g.randValue(t)})
	}
	g.vars, g.budget = slices.Clone(f.params), 30
	var needs []string
	if g.r.Intn(2) == 0 {
		k := g.small()
		f.ask, needs = &k, append(needs, "Ask")
	}
	g.ask = f.ask
	body, v := g.expr(f.t, 3)
	f.v = v
	if g.r.Intn(3) == 0 {
		r := g.fresh("r")
		body = "{\n  " + r + " = " + body + "\n  Depths.grown(" + r + ", " + l.depth(g) + ")\n}"
	}
	other := func() string { return lit(f.t, g.randValue(f.t)) }
	if f.ask != nil {
		body = "if Ask.ask() == " + lit(gtInt, *f.ask) + " { " + body + " } else { " + other() + " }"
	}
	if g.r.Intn(3) == 0 {
		c, cv := g.expr(gtBool, 2)
		f.raises, f.aborts, needs = true, cv.(bool), append(needs, "Exc")
		body = "if " + c + " { Exc.raise(1) } else { " + body + " }"
	}
	if g.r.Intn(3) == 0 {
		from, by := g.small(), g.small()
		to := (from+by)*2 + from + by
		f.from, f.to, needs = &from, &to, append(needs, "State<Int>")
		r, s := g.fresh("r"), g.fresh("s")
		body = r + " = " + body + "\n  State.update((x) -> x + " + lit(gtInt, by) + ")\n  " + s + " = State.modify((Int x) -> (x, x * 2))\n  State.update((x) -> x + " + s + ")\n  " + r
	}
	g.ask, g.vars = nil, nil
	ps := make([]string, len(f.params))
	for i, p := range f.params {
		ps[i] = typeNames[p.t] + " " + p.name
	}
	requires := ""
	if len(needs) > 0 {
		requires = "[" + strings.Join(needs, ", ") + "]"
	}
	l.funs = append(l.funs, f)
	return typeNames[f.t] + " " + name + requires + "(" + strings.Join(ps, ", ") + ") {\n  " + body + "\n}\n\n"
}

// worlds are handlers that take what they handle for, as a module of its own.
const worlds = `// The value as it is, which no compiler knows by looking at the call.
a same(a x) {
  match [x] {
    [y] -> y,
    else -> x
  }
}

a asking[r](Int number, a fn[Ask, r]() action) {
  match action() {
    Ask.ask() -> number
  }
}

// The same through a State, and a function that loops.
a asked[r](Int number, a fn[Ask, r]() action) {
  (result, _) = keeping(number, () -> match action() {
    Ask.ask() -> _counted(State.get(), 3)
  })
  result
}

Int _counted(Int number, Int rounds) {
  if rounds == 0 { number } else { _counted(number, rounds - 1) }
}

(a, s) keeping[r](s start, a fn[State<s>, r]() action) {
  runState(start, action)
}

a orElse[r](a other, a fn[Exc, r]() action) {
  match action() {
    Exc.raise(_) -> abort other
  }
}

`

// depths are functions that call themselves at larger types, of which the optimizer makes no copies.
// Main mentions none of them: it comes to call them with the code that it takes of others.
const depths = `a grown(a x, Int depth) {
  if depth == 0 {
    x
  } else {
    (same, _) = grown((x, depth), depth - 1)
    same
  }
}

a deeply[r](b around, Int depth, Int number, a fn[Ask, r]() action) {
  if depth == 0 {
    match action() {
      Ask.ask() -> number
    }
  } else {
    deeply((around, depth), depth - 1, number, action)
  }
}

`

var (
	toolCall = regexp.MustCompile(`\b(area|sumList|dbl|noInt|noInts|toSmall|toInt8|toByte|toUInt64|divided|left|later|fromPlain|mapAny|mapTwice|mapNested|flatten|even|sizeOf)\(`)
	kindsOf  = map[string]*regexp.Regexp{
		"Shape": regexp.MustCompile(`\b(Shape|Circle|Rect|Dot)\b`), "IntList": regexp.MustCompile(`\b(IntList|Cons|Nil)\b`),
		"User": regexp.MustCompile(`\bUser\b`), "Nested": regexp.MustCompile(`\b(Nested|Flat|Deeper)\b`),
		"Ask": regexp.MustCompile(`\bAsk\b`), "Exc": regexp.MustCompile(`\bExc\b`),
	}
)

// Modules generates a program of several modules whose Main has n tests: the types
// and effects, the functions that Tests has too, handlers, functions that stay
// generic, and three modules of random functions, one above the other. What a
// function requires is handled in another module, there or in the handlers.
func Modules(seed int64, n int) map[string]string {
	g := &gen{r: rand.New(rand.NewSource(seed))}
	at := strings.Index(fuzzPrelude, "Int area(")
	out := map[string]string{"Kinds": fuzzPrelude[:at]}
	// use finishes a module: calls of the shared functions name their module, and
	// what it mentions is imported.
	use := func(name, src string, others ...string) {
		if name != "Tools" {
			src = toolCall.ReplaceAllString(src, "Tools.$1(")
		}
		var ims, kinds []string
		for _, k := range slices.Sorted(maps.Keys(kindsOf)) {
			if kindsOf[k].MatchString(src) {
				kinds = append(kinds, k)
			}
		}
		if len(kinds) > 0 {
			ims = append(ims, "import Kinds ("+strings.Join(kinds, ", ")+")\n")
		}
		for _, o := range others {
			if strings.Contains(src, o+".") {
				ims = append(ims, "import "+o+"\n")
			}
		}
		out[name] = strings.Join(ims, "") + "\n" + src
	}
	use("Tools", fuzzPrelude[at:])
	use("Worlds", worlds)
	use("Depths", depths)
	l := &layered{}
	g.layered = l
	below := []string{"Tools", "Worlds", "Depths"}
	for i := range 3 {
		l.module = fmt.Sprintf("Layer%d", i)
		var b strings.Builder
		for j := range 8 {
			name := fmt.Sprintf("f%d", j)
			if j%4 == 1 {
				name = "_" + name
			}
			b.WriteString(l.function(g, name))
		}
		use(l.module, b.String(), below...)
		below = append(below, l.module)
	}
	l.module = "Main"
	var b strings.Builder
	for i := range n {
		g.vars, g.budget = nil, 30
		t := gtype(g.r.Intn(int(numGt)))
		src, v := g.expr(t, 3)
		fmt.Fprintf(&b, "t%d[Test]() {\n  Test.assertEqual(%s, %s)\n}\n\n", i, lit(t, v), src)
	}
	// Every function is called once in any case.
	for i, f := range l.funs {
		if f.name[0] != '_' {
			only := &layered{funs: []*fun{f}, module: "Main"}
			src, v, _ := only.call(g, f.t)
			fmt.Fprintf(&b, "each%d[Test]() {\n  Test.assertEqual(%s, %s)\n}\n\n", i, lit(f.t, v), src)
		}
	}
	use("Main", b.String(), below...)
	return out
}
