package emit

// Derived instances against the values they were made from: random types and
// values (match_fuzz_test.go), whose text, order and equality are computed
// here as well.
//
//	KELP_FUZZ_DERIVED=50 KELP_FUZZ_SEED=7 go test ./internal/emit -run TestRandomDerived

import (
	"cmp"
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"testing"

	"kelp/internal/core"
)

// compare orders two values as the derived Ord does: fields in order, an
// earlier variant first, and a shorter array before a longer one.
func (t *mtype) compare(a, b mval) int {
	args := func(ts []*mtype) int {
		for i, at := range ts {
			if c := at.compare(a.args[i], b.args[i]); c != 0 {
				return c
			}
		}
		return 0
	}
	switch t.kind {
	case mStr:
		return cmp.Compare(a.s, b.s)
	case mLits:
		// The numbers are listed in order, the characters are not.
		if t.lits.name == "Char" {
			char := func(v mval) string {
				s, err := strconv.Unquote(t.lits.vals[v.n])
				if err != nil {
					panic(err)
				}
				return s
			}
			return cmp.Compare(char(a), char(b))
		}
	case mTuple, mRecord:
		return args(t.args)
	case mOption:
		if c := cmp.Compare(a.n, b.n); c != 0 || a.n == 0 {
			return c
		}
		return args(t.args)
	case mShape:
		if c := cmp.Compare(a.n, b.n); c != 0 || a.n == 0 {
			return c
		}
		if a.n == 1 {
			return args(t.args)
		}
		return args([]*mtype{t.args[0], {kind: mInt}})
	case mArray:
		for i := range min(len(a.args), len(b.args)) {
			if c := t.args[0].compare(a.args[i], b.args[i]); c != 0 {
				return c
			}
		}
		return cmp.Compare(len(a.args), len(b.args))
	}
	return cmp.Compare(a.n, b.n)
}

func TestRandomDerived(t *testing.T) {
	goTool(t)
	loadStd()
	programs, seed := 2, int64(1)
	if s := os.Getenv("KELP_FUZZ_DERIVED"); s != "" {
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
			const tests = 25
			for n := range tests {
				// Declared types around the generated ones: with named fields, with
				// several variants, and with a parameter.
				x, y := g.typ(2), g.typ(1)
				fmt.Fprintf(&b, "type One%d(%s first, %s second)\n\n", n, x, y)
				fmt.Fprintf(&b, "type Many%d<a> = Zero%d | Two%d(a first, %s second) | Last%d(One%d)\n\n", n, n, n, y, n, n)
				wide := g.wide(&b, n, x, y)
				one := func(v, w mval) string {
					return fmt.Sprintf("One%d(first = %s, second = %s)", n, x.lit(v), y.lit(w))
				}
				fmt.Fprintf(&b, "t%d[Test]() {\n", n)
				for range 12 {
					v, w, v2, w2 := g.val(x), g.val(y), g.val(x), g.val(y)
					if g.r.Intn(2) == 0 {
						v2 = v
					}
					two := fmt.Sprintf("Two%d(first = %s, second = %s)", n, x.lit(v2), y.lit(w2))
					last := fmt.Sprintf("Last%d(%s)", n, one(v, w))
					order := cmp.Or(x.compare(v, v2), y.compare(w, w2))
					want := [3]string{"Less", "Equal", "Greater"}[order+1]
					fmt.Fprintf(&b, "  Test.assertEqual(%s, Show.show(%s))\n", strconv.Quote(one(v, w)), one(v, w))
					fmt.Fprintf(&b, "  Test.assertEqual(%s, Ord.compare(%s, %s))\n", want, one(v, w), one(v2, w2))
					fmt.Fprintf(&b, "  Test.assertEqual(%v, %s == %s)\n", map[bool]string{true: "True", false: "False"}[order == 0], one(v, w), one(v2, w2))
					if order == 0 {
						fmt.Fprintf(&b, "  Test.assertEqual(Hash.hash(%s, 5), Hash.hash(%s, 5))\n", one(v, w), one(v2, w2))
					}
					fmt.Fprintf(&b, "  Test.assertEqual(%s, both%d(%s, %s))\n", strconv.Quote("("+two+", "+last+", 1)True"), n, two, last)
				}
				wide()
				b.WriteString("}\n\n")
				fmt.Fprintf(&b, "Ordering order%d(Wide%d<%s> v, Wide%d<%s> w) {\n  Ord.compare(v, w)\n}\n\nBool same%d(Wide%d<%s> v, Wide%d<%s> w) {\n  v == w && !(v < w) && Hash.hash(v, 3) == Hash.hash(w, 3)\n}\n\n", n, n, x, n, x, n, n, x, n, x)
				fmt.Fprintf(&b, "String both%d(Many%d<%s> two, Many%d<%s> last) {\n  Show.show((two, last, 1)) ++ Show.show(two < last && two == two && Zero%d < two && last != two)\n}\n\n", n, n, x, n, x, n)
			}
			views, _ := compileViews(t, map[string]string{"Main": b.String()}, goImporter(t))
			lines := strings.Split(b.String(), "\n")
			// Written out, and through the views at run time, both as a release too.
			for i, mods := range [][]*core.Module{expand(views), views} {
				res, stderr := runKelpTestsBoth(t, mods)
				if len(res) != tests {
					t.Fatalf("got %d results\n%s", len(res), stderr)
				}
				for _, r := range res {
					if r.Status != "pass" {
						t.Errorf("%s, %s: %s\n%s", []string{"written out", "through views"}[i], r.Test, r.Message, lines[max(r.Span.Start.Line-1, 0)])
					}
				}
			}
		})
	}
}

// wide declares a type of up to 14 variants, for which the variants are compared
// before the fields (internal/derive/pairs.go), and returns what writes the
// assertions about pairs of its values.
func (g *matchGen) wide(b *strings.Builder, n int, x, y *mtype) func() {
	fields := make([][]*mtype, 3+g.r.Intn(12))
	plain := g.r.Intn(4) == 0
	fmt.Fprintf(b, "type Wide%d<a> =", n)
	for i := range fields {
		fmt.Fprintf(b, "\n  | W%dn%d", n, i)
		if plain {
			continue
		}
		switch g.r.Intn(3) {
		case 0:
			fields[i] = []*mtype{x}
			fmt.Fprintf(b, "(a only)")
		case 1:
			fields[i] = []*mtype{y, x}
			fmt.Fprintf(b, "(%s left, a right)", y)
		}
	}
	b.WriteString("\n\n")
	names := map[int][]string{1: {"only"}, 2: {"left", "right"}}
	return func() {
		value := func(i int, vs []mval) string {
			out := fmt.Sprintf("W%dn%d", n, i)
			for j, v := range vs {
				out += []string{"(", ", "}[min(j, 1)] + names[len(vs)][j] + " = " + fields[i][j].lit(v)
			}
			if len(vs) > 0 {
				out += ")"
			}
			return out
		}
		for range 10 {
			i, j := g.r.Intn(len(fields)), g.r.Intn(len(fields))
			if g.r.Intn(2) == 0 {
				j = i
			}
			var vs, ws []mval
			for _, t := range fields[i] {
				vs = append(vs, g.val(t))
			}
			for k, t := range fields[j] {
				w := g.val(t)
				if i == j && g.r.Intn(2) == 0 {
					w = vs[k]
				}
				ws = append(ws, w)
			}
			order := cmp.Compare(i, j)
			for k := 0; i == j && order == 0 && k < len(vs); k++ {
				order = fields[i][k].compare(vs[k], ws[k])
			}
			want := [3]string{"Less", "Equal", "Greater"}[order+1]
			fmt.Fprintf(b, "  Test.assertEqual((%s, %v), (order%d(%s, %s), same%d(%s, %s)))\n", want,
				map[bool]string{true: "True", false: "False"}[order == 0], n, value(i, vs), value(j, ws), n, value(i, vs), value(j, ws))
		}
	}
}
