package emit

// Random folds and loops whose arrays grow (grow.go), each written twice: with
// `++`, and with a function that appends and that the compiler does not see
// through, so it copies. Both have to give the same.
//
// go test ./internal/emit -run TestRandomGrowth (KELP_FUZZ_PROGRAMS and
// KELP_FUZZ_SEED widen or move the search).

import (
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"testing"
)

const growPrelude = `import Std.Array

type Both(Array<Int> a, Array<Int> b, Array<Array<Int>> kept)

type Way = One(Array<Int> a) | Two(Array<Int> a, Array<Int> b)

Array<x> joined(Array<x> left, Array<x> right) { left ++ right }

Array<Int> upTo(Int n) { Array.range(0, n) }

Array<Array<Int>> bothParts(Way way) {
  match way {
    One(a) -> [a],
    Two(a, b) -> [a, b]
  }
}

`

type growGen struct{ r *rand.Rand }

// appended writes left ++ right, or the call that copies.
func appended(copies bool, left, right string) string {
	if copies {
		return "joined(" + left + ", " + right + ")"
	}
	return left + " ++ " + right
}

// item is the array that a round appends.
func (g *growGen) item(a, b string) string {
	return []string{
		"[x]", "[-x, x]", "[" + a + ".length()]", "[]", a + ".slice(0, 2)", b + ".slice(1, 4)", "[" + b + ".get(x).getOr(7)]",
		"(if x % 2 == 0 { [x] } else { [] })",
	}[g.r.Intn(8)]
}

// part is the next value of a, both ways: it is made of the arrays a and b.
func (g *growGen) part(a, b string, depth int) (grown, copied string) {
	two := func(left, right string) (string, string) {
		return "(" + appended(false, left, right) + ")", appended(true, left, right)
	}
	switch g.r.Intn(11) {
	case 0:
		return a, a
	case 1:
		return b, b
	case 2:
		return two(b, g.item(a, b))
	case 3:
		return "start", "start"
	case 4, 5:
		if depth > 0 {
			t1, t2 := g.part(a, b, depth-1)
			e1, e2 := g.part(a, b, depth-1)
			c := "if x % " + strconv.Itoa(2+g.r.Intn(4)) + " == 0 { "
			return c + t1 + " } else { " + e1 + " }", c + t2 + " } else { " + e2 + " }"
		}
	case 6:
		if depth > 0 {
			l1, l2 := two(a, g.item(a, b))
			r := g.item(a, b)
			return appended(false, l1, r), appended(true, l2, r)
		}
	case 7:
		if depth > 0 {
			n := strconv.Itoa(g.r.Intn(5))
			w1, w2 := two("w", "[y, x]")
			fold := func(w string) string { return "upTo(" + n + ").fold(" + a + ", (w, y) -> " + w + ")" }
			return fold(w1), fold(w2)
		}
	}
	return two(a, g.item(a, b))
}

func (g *growGen) test(i int) string {
	n := strconv.Itoa(10 + g.r.Intn(60))
	a1, a2 := g.part("a", "b", 2)
	b1, b2 := g.part("b", "a", 2)
	keep := []string{"a", "b", "[a ++ [-1], b].get(x % 2).getOr([])", "a.slice(0, x)"}[g.r.Intn(4)]
	start := []string{"[]", "upTo(3)", "start"}[g.r.Intn(3)]
	k1, k2 := appended(false, "kept", "["+keep+"]"), appended(true, "kept", "["+keep+"]")
	var one, two string
	switch g.r.Intn(4) {
	case 0: // a tuple
		f := func(a, b, k string) string {
			return "upTo(" + n + ").fold((" + start + ", start, []), ((a, b, kept), x) -> (" + a + ", " + b + ", " + k + "))"
		}
		one, two = f(a1, b1, k1), f(a2, b2, k2)
	case 1: // a record, updated
		f := func(a, b, k string) string {
			body := "Both(...s, a = " + a + ", kept = " + k + ")"
			if g := i % 2; g == 0 {
				body = "Both(a = " + a + ", b = " + b + ", kept = " + k + ")"
			}
			for _, name := range []string{"a", "b", "kept"} {
				body = replaceName(body, name, "s."+name)
			}
			return "upTo(" + n + ").fold(Both(a = " + start + ", b = start, kept = []), (s, x) -> " + body + ")"
		}
		one, two = f(a1, b1, k1), f(a2, b2, k2)
	case 2: // variants
		f := func(a, b string) string {
			return "bothParts(upTo(" + n + ").fold(One(a = " + start + "), (way, x) -> match way {\n" +
				"    One(a) -> if x < 5 { One(a = " + replaceName(a, "b", "start") + ") } else { Two(a, b = a) },\n" +
				"    Two(a, b) -> if x % 7 == 0 { Two(a = b, b = a) } else { Two(a = " + a + ", b = " + b + ") }\n  }))"
		}
		one, two = f(a1, b1), f(a2, b2)
	default: // a function that goes round
		name := func(which string) string { return "round" + strconv.Itoa(i) + which }
		def := func(which, a, b, k string) string {
			end := "  if x > " + n + " { (a, b, kept) } else {"
			body := "    " + name(which) + "(x + 1, start, " + a + ", " + b + ", " + k + ")\n  }\n"
			if i%2 == 0 {
				end, body = "  with require(x <= "+n+", () -> (a, b, kept))", "  "+name(which)+"(x + 1, start, "+a+", "+b+", "+k+")\n"
			}
			return "(Array<Int>, Array<Int>, Array<Array<Int>>) " + name(which) +
				"(Int x, Array<Int> start, Array<Int> a, Array<Int> b, Array<Array<Int>> kept) {\n" + end + "\n" + body + "}\n\n"
		}
		call := func(which string) string { return name(which) + "(0, start, " + start + ", start, [])" }
		return def("", a1, b1, k1) + def("Copied", a2, b2, k2) + g.check(i, call(""), call("Copied"))
	}
	return g.check(i, one, two)
}

func (g *growGen) check(i int, one, two string) string {
	return fmt.Sprintf(`grown%d[Test]() {
  start = upTo(4).fold([9], (all, y) -> all ++ [y])
  one = %s
  two = %s
  Test.assertEqual(two, one)
  Test.assertEqual([9, 0, 1, 2, 3], start)
}

`, i, one, two)
}

// replaceName replaces a name that stands alone and is no field's label.
func replaceName(s, name, by string) string {
	var b strings.Builder
	letter := func(c byte) bool {
		return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '.' || c >= '0' && c <= '9'
	}
	for i := 0; i < len(s); {
		if strings.HasPrefix(s[i:], name) && (i == 0 || !letter(s[i-1])) &&
			(i+len(name) == len(s) || !letter(s[i+len(name)]) || s[i+len(name)] == '.') && !strings.HasPrefix(s[i+len(name):], " = ") {
			b.WriteString(by)
			i += len(name)
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func genGrowth(seed int64, n int) string {
	g := &growGen{r: rand.New(rand.NewSource(seed))}
	var b strings.Builder
	b.WriteString(growPrelude)
	for i := range n {
		b.WriteString(g.test(i))
	}
	b.WriteString("main() { () }\n")
	return b.String()
}

func TestRandomGrowth(t *testing.T) {
	goTool(t)
	programs, seed := 4, int64(1)
	if s := os.Getenv("KELP_FUZZ_PROGRAMS"); s != "" {
		programs, _ = strconv.Atoi(s)
	}
	if s := os.Getenv("KELP_FUZZ_SEED"); s != "" {
		seed, _ = strconv.ParseInt(s, 10, 64)
	}
	const tests = 60
	for i := range programs {
		s := seed + int64(i)
		t.Run(fmt.Sprintf("seed%d", s), func(t *testing.T) {
			t.Parallel()
			src := genGrowth(s, tests)
			res, stderr := runKelpTestsBoth(t, compileKelp(t, map[string]string{"Main": src}))
			failed := 0
			for _, r := range res {
				if r.Status != "pass" {
					failed++
					t.Errorf("%s: %s", r.Test, r.Message)
				}
			}
			if len(res) != tests || failed > 0 || t.Failed() {
				t.Fatalf("got %d results\n%s\n%s", len(res), stderr, src)
			}
		})
	}
}
