package syntax

import (
	"fmt"
	"math/rand"
	"regexp"
	"strings"
	"testing"
)

// generator writes random programs that follow the grammar of SPEC.md, with
// a random layout: names of all lengths, line breaks and comments wherever
// the newline rules allow them, and trailing commas.
type generator struct {
	r *rand.Rand
}

func (g *generator) one(n int) bool { return g.r.Intn(n) == 0 }

func (g *generator) pick(xs ...string) string { return xs[g.r.Intn(len(xs))] }

func (g *generator) lower() string {
	n := g.pick("a", "b", "x", "user", "_tmp", "go", "js", "value", "let", "data", "with")
	if g.one(6) {
		n += strings.Repeat("Long", g.r.Intn(12))
	}
	return n
}

func (g *generator) upper() string {
	n := g.pick("A", "Some", "None", "_Row", "User", "Go", "T")
	if g.one(6) {
		n += strings.Repeat("Long", g.r.Intn(12))
	}
	return n
}

func (g *generator) qual() string {
	if g.one(3) {
		return "M." + g.upper()
	}
	return g.upper()
}

// gap is white space where a line break is insignificant.
func (g *generator) gap() string {
	switch g.r.Intn(12) {
	case 0:
		return "\n"
	case 1:
		return "\n\n  "
	case 2:
		return " // note\n"
	case 3:
		return "\n// line\n"
	}
	return g.pick("", " ")
}

// list writes a bracketed list of n items.
func (g *generator) list(open, close string, n int, item func(i int) string) string {
	var b strings.Builder
	b.WriteString(open)
	for i := 0; i < n; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(g.gap())
		b.WriteString(item(i))
	}
	if n > 0 && g.one(5) {
		b.WriteString(",")
	}
	b.WriteString(g.gap())
	return b.String() + close
}

func (g *generator) typ(d int) string {
	if d <= 0 {
		return g.pick("Int", "a", "()", g.qual())
	}
	switch g.r.Intn(8) {
	case 0:
		return g.qual() + "<" + g.typ(d-1) + g.pick("", ", \"id\"", ", "+g.typ(d-1), ", []", ", "+g.list("[", "]", 1+g.r.Intn(3), func(int) string { return g.pick("Go", "r", "Fail<String>", g.qual()) })) + ">"
	case 1:
		return "f<" + g.typ(d-1) + ">"
	case 2:
		return g.list("(", ")", 2+g.r.Intn(2), func(int) string { return g.typ(d - 1) })
	case 3:
		return g.list("(", ")", 1+g.r.Intn(3), func(int) string { return g.typ(d-1) + " " + g.pick(g.lower(), "Addr") })
	case 4:
		return "(" + g.typ(d-1) + ")"
	case 5, 6:
		result := g.typ(d-1) + " "
		if result == "() " || g.one(3) {
			result = ""
		}
		return result + "fn" + g.reqs() + g.list("(", ")", g.r.Intn(3), func(int) string { return g.typ(d - 1) })
	}
	return g.typ(0)
}

func (g *generator) reqs() string {
	if g.one(2) {
		return ""
	}
	return g.list("[", "]", 1+g.r.Intn(3), func(int) string { return g.pick("Go", "r", "Fail<String>", g.qual()) })
}

func (g *generator) literal() string {
	return g.pick("0", "1", "0x0F", "1_000", "-5", "\"a\\n\\${\"", "'x'", "'\\''", "True", "()", "\"\"", "\"it's\"",
		"\"\"\"\n  a \\\"\"\"\n\n    b\n  \"\"\"")
}

// simple writes an expression that may be an operand of any operator.
func (g *generator) simple(d int) string {
	if d <= 0 {
		return g.pick(g.lower(), g.qual(), g.literal(), "2.5e-3", "M.find")
	}
	switch g.r.Intn(13) {
	case 0, 1:
		return g.pick(g.lower(), "M.find", g.qual()) + g.list("(", ")", g.r.Intn(4), func(int) string { return g.expr(d - 1) })
	case 2:
		return g.qual() + g.list("(", ")", 1+g.r.Intn(3), func(i int) string {
			return g.pick(g.lower(), "Field") + " =" + g.gap() + " " + g.expr(d-1)
		})
	case 3:
		return g.pick("", g.qual()) + g.list("(", ")", 1+g.r.Intn(3), func(i int) string {
			if i == 0 {
				return "..." + g.expr(d-1)
			}
			return g.lower() + " = " + g.expr(d-1)
		})
	case 4:
		return g.list("(", ")", 2+g.r.Intn(2), func(int) string { return g.expr(d - 1) })
	case 5:
		return g.list("[", "]", g.r.Intn(4), func(int) string { return g.expr(d - 1) })
	case 6:
		return "(" + g.gap() + g.expr(d-1) + g.gap() + ")"
	case 7:
		return g.lower() + g.pick("", "\n") + "." + g.pick("name", "Path") + g.pick("", "()")
	case 8:
		return "\"a ${" + g.gap() + g.expr(d-1) + g.gap() + "} b" + g.pick("", "${"+g.expr(d-1)+"}") + "\""
	case 9:
		return "\"\"\"\n    a ${" + g.expr(d-1) + "}\n      b\n    \"\"\""
	case 10:
		switch g.r.Intn(3) {
		case 0:
			return g.list("[", "]", 1+g.r.Intn(40), func(int) string { return g.pick("1", "0xFF", "123456789", "'x'") })
		case 1:
			// A call whose last argument is a lambda, among other lambdas or not.
			return g.lower() + g.list("(", ")", 1+g.r.Intn(3), func(i int) string {
				if g.one(3) {
					return g.expr(d - 1)
				}
				return g.pick("(x)", "()", "(Int "+g.lower()+")", "(x) -> (y)") + " ->" + g.pick(" ", "\n", " // why\n") +
					g.pick(g.expr(d-1), "{ "+g.expr(d-1)+" }", "{\n// why\n"+g.expr(d-1)+" }", g.block(d-1))
			})
		}
		return g.block(d - 1)
	case 11:
		s := "if " + g.simple(0) + " " + g.block(d-1)
		if g.one(2) {
			s += " else if " + g.simple(0) + " " + g.block(d-1)
		}
		return s + " else " + g.block(d-1)
	}
	return g.match(d - 1)
}

func (g *generator) expr(d int) string {
	if d <= 0 {
		return g.simple(0)
	}
	switch g.r.Intn(10) {
	case 0, 1:
		op := g.pick("|>", "||", "&&", "==", "<", "++", "+", "-", "*", "/", "%")
		return g.simple(d-1) + " " + op + g.pick(" ", "\n", " // why\n") + g.simple(d-1)
	case 2:
		return g.simple(d-1) + " > " + g.simple(d-1)
	case 3:
		if g.one(2) {
			s := g.simple(0)
			if strings.HasPrefix(s, "-") {
				s = "x" // a number with a sign has parentheses before a dot
			}
			for n := 1 + g.r.Intn(4); n > 0; n-- {
				s += g.pick("", "\n", "\n  // why\n  ") + "." + g.lower()
				if !g.one(4) {
					s += g.list("(", ")", g.r.Intn(3), func(int) string { return g.expr(d - 1) })
				}
			}
			return s
		}
		return g.simple(0) + " |> " + g.simple(0) + "\n  |> " + g.simple(0)
	case 4:
		return g.pick("-", "!") + g.simple(d-1)
	case 5:
		return g.list("(", ")", g.r.Intn(3), func(int) string { return g.pattern(1, false) }) + " ->" + g.pick(" ", "\n") + g.expr(d-1)
	case 6:
		return g.list("(", ")", 1+g.r.Intn(2), func(int) string { return g.typ(1) + " " + g.pick(g.lower(), "_") }) + " -> " + g.expr(d-1)
	}
	return g.simple(d)
}

func (g *generator) block(d int) string {
	var b strings.Builder
	b.WriteString("{" + g.gap())
	for n := g.r.Intn(3); n > 0; n-- {
		switch g.r.Intn(6) {
		case 0:
			b.WriteString(g.typ(1) + " " + g.pick(g.lower(), "_") + " = ")
		case 1:
			b.WriteString(g.pick(g.lower(), "_") + " =" + g.pick(" ", "\n"))
		case 2:
			b.WriteString(g.pattern(1, false) + " = ")
		case 3:
			b.WriteString("with " + g.pick("", g.lower()+" = ", "_ = ", g.typ(1)+" "+g.lower()+" =\n", g.pattern(1, false)+" = ") +
				g.pick(g.lower()+"a", "M.find", "M.Users.find", "a.b") + g.list("(", ")", g.r.Intn(3), func(int) string { return g.expr(d - 1) }) +
				g.pick("\n", "\n\n", " // step\n", "\n// line\n"))
			continue
		}
		b.WriteString(g.expr(d) + g.pick("\n", "\n\n", " // step\n", "\n// line\n"))
	}
	switch g.r.Intn(5) {
	case 0: // gives nothing
		b.WriteString("_ = " + g.expr(d) + g.pick("", "", "\n()", "\n()", " // step\n()", "\n// line\n()", "\n() // step\n") + g.gap())
	default:
		b.WriteString(g.expr(d) + g.gap())
	}
	return b.String() + "}"
}

func (g *generator) match(d int) string {
	n := 1 + g.r.Intn(3)
	last := g.one(2)
	return "match " + g.simple(d) + " " + g.list("{", "}", n, func(i int) string {
		body := " -> " + g.expr(d)
		switch {
		case last && i == n-1:
			return "else" + g.pick("", " "+g.lower()) + body
		case g.one(4):
			return g.pick("", "M.") + "Users.find" + g.list("(", ")", g.r.Intn(3), func(int) string { return g.pattern(1, false) }) + body
		case g.one(6):
			return g.pick("Go.Ptr<Os.File>", "Os.File", "fn(Int)", "(Int, a)") + " " + g.pick(g.lower(), "_") + body
		}
		p := g.pick("Some(x)", "None", "[]", "1") // never a bare name
		if g.one(2) {
			p = g.qual() + "(" + g.pattern(2, true) + ")"
		}
		if g.one(3) {
			p += g.pick(" | ", "\n| ", "\n  // or\n  | ") + g.pick("None", "2", g.qual()+"(...)")
		} else if g.one(4) {
			p += " as " + g.lower()
		}
		if g.one(4) {
			p += " if " + g.simple(1)
		}
		return p + body
	})
}

func (g *generator) pattern(d int, alternatives bool) string {
	if d <= 0 {
		return g.pick(g.lower(), "_", g.qual())
	}
	sub := func(int) string { return g.pattern(d-1, alternatives) }
	rest := g.pick("", "", ", ...")
	switch g.r.Intn(9) {
	case 0:
		return g.list(g.qual()+"(", ")", 1+g.r.Intn(3), sub)
	case 1:
		return g.pick("", g.qual()) + "(" + g.lower() + " = " + sub(0) + rest + ")"
	case 2:
		return "(" + sub(0) + ", " + sub(0) + rest + ")"
	case 3:
		return "[" + sub(0) + g.pick("", ", ...rest", ", ...") + "]"
	case 4:
		return "(" + sub(0) + ")"
	case 5:
		return "(" + sub(0) + " as " + g.lower() + ")"
	case 6:
		if alternatives {
			return "(" + sub(0) + " | " + sub(0) + ")"
		}
	case 7:
		return g.pick("1", "-1", "'c'", "\"s\"", "True", "()", "[]")
	}
	return g.pattern(0, alternatives)
}

func (g *generator) doc() string {
	return g.pick("", "", "", "/// Text.\n", "/// Text,\n/// more.\n", "// plain\n/// Text.\n", "\n// plain\n\n")
}

func (g *generator) params(named bool) string {
	return g.list("(", ")", g.r.Intn(4), func(int) string {
		s := g.pick("", "", "", "\n/// Doc.\n") + g.typ(2)
		if named || g.one(2) {
			s += " " + g.lower()
		}
		return s
	})
}

func (g *generator) header(name string, named bool) string {
	result := g.typ(2) + " "
	if result == "() " || g.one(3) {
		result = ""
	}
	return result + name + g.reqs() + g.params(named)
}

func (g *generator) fields() string {
	if g.one(3) {
		return "(" + g.typ(1) + ")"
	}
	return g.list("(", ")", 1+g.r.Intn(3), func(int) string {
		return g.pick("", "", "", "\n/// Doc.\n") + g.typ(1) + " " + g.pick(g.lower(), "Addr") + g.pick("", "", " as \"x\"")
	})
}

func (g *generator) decl(i int) string {
	name := fmt.Sprintf("%s%d", g.lower(), i)
	upper := fmt.Sprintf("%s%d", g.upper(), i)
	params := g.pick("", "<a>", "<a, b>")
	members := func(n int, item func(int) string) string {
		return " " + g.list("{", "}", n, func(i int) string { return g.pick("", "", "\n/// Doc.\n", "\n\n") + item(i) })
	}
	switch g.r.Intn(11) {
	case 0:
		return g.pick("", "opaque ") + "type " + upper + params + g.pick("", g.fields())
	case 1:
		s := g.pick("", "opaque ") + "type " + upper + params + " ="
		if g.one(2) {
			s += "\n  " + g.pick("", "/// Doc.\n  ") + "|"
		}
		for n := 2 + g.r.Intn(3); n > 0; n-- {
			s += " " + g.upper() + g.pick("", g.fields()) + g.pick("", "", " as \"x\"")
			if n > 1 {
				s += g.pick(" |", "\n|", "\n  // other\n |", " // same line\n |", "\n  /// Doc.\n  |")
			}
		}
		return s
	case 2:
		alias := g.typ(2)
		return "type " + upper + params + " = " + alias
	case 3:
		return "type " + upper + params + " = " + g.list("[", "]", 1+g.r.Intn(4), func(int) string { return g.qual() })
	case 4:
		return "effect " + upper + params + members(g.r.Intn(4), func(int) string {
			result := g.pick("", "Int ", "a ")
			return result + g.lower() + g.params(false)
		})
	case 5:
		return "class " + upper + "<f>" + g.reqs() + members(g.r.Intn(3), func(int) string {
			if g.one(3) {
				return g.header(g.lower(), true) + " " + g.block(1)
			}
			return g.header(g.lower(), false)
		})
	case 6:
		head := "instance " + g.qual() + "<" + g.typ(1) + ">" + g.reqs()
		if g.one(4) {
			return head
		}
		return head + members(g.r.Intn(3), func(int) string {
			return g.lower() + g.pick("()", "(a)", "(a, b)") + " " + g.block(2)
		})
	case 7:
		return g.typ(2) + " " + name + g.pick("", " = "+g.expr(3), " =\n"+g.expr(3))
	}
	return g.header(name, true) + " " + g.block(3)
}

func (g *generator) module() string {
	var b strings.Builder
	b.WriteString(g.pick("", "", "/// The module.\n\n", "// plain\n", "\n"))
	b.WriteString(g.pick("", "import Std.Map as M (Map,)\n// c\nimport go \"fmt\" as Fmt // d\n\n", "export import A.B (x, Y)\n\n"))
	for i, n := 0, 1+g.r.Intn(4); i < n; i++ {
		b.WriteString(g.doc() + g.decl(i) + g.pick("\n", "\n\n", " // end\n", "\n\n\n\n"))
	}
	b.WriteString(g.pick("", "", "// last\n"))
	return b.String()
}

// numbered gives each comment that the generator writes a text of its own, so that
// one that changes its place shows.
func numbered(src string) string {
	n := 0
	return generatedComment.ReplaceAllStringFunc(src, func(c string) string {
		n++
		return fmt.Sprintf("%s %d", c, n)
	})
}

var generatedComment = regexp.MustCompile(`(?m)(^|[^/])// [a-z]+`)

// checkGenerated: a generated program has no diagnostics, and formatting it
// keeps its tree and comments and is idempotent.
func checkGenerated(t *testing.T, seed int64) {
	t.Helper()
	src := numbered((&generator{rand.New(rand.NewSource(seed))}).module())
	m, ds := Parse("g.kelp", []byte(src))
	if len(ds) > 0 {
		t.Fatalf("seed %d: a valid program has diagnostics:\n%s\n%s", seed, formatDiags(ds), src)
	}
	checkSpans(t, "g.kelp", []byte(src), m, ds)
	checkFormat(t, "g.kelp", m)
	if t.Failed() {
		t.Fatalf("seed %d:\n%s", seed, src)
	}
}

func TestGenerated(t *testing.T) {
	n := int64(5000)
	if testing.Short() {
		n = 500
	}
	for seed := int64(0); seed < n; seed++ {
		checkGenerated(t, seed)
	}
}

// FuzzGenerated explores more seeds than TestGenerated.
func FuzzGenerated(f *testing.F) {
	f.Add(int64(1))
	f.Fuzz(func(t *testing.T, seed int64) { checkGenerated(t, seed) })
}
