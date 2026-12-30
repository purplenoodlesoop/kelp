package check

import (
	"fmt"
	"math/rand"
	"regexp"
	"slices"
	"strings"
	"testing"

	"kelp/internal/diag"
	"kelp/internal/iface"
	"kelp/internal/syntax"
)

// Random functions with several effects of one name, whose states and failures
// are literals or stated: what decides which effect an operation reaches is
// spread over literals, types that are stated or expected and the context. The
// generator writes a type wherever more than one effect fits, so every program
// is right and must be accepted.

type effectGen struct {
	r *rand.Rand
	n int
}

var effectTypes = []string{"Int", "Float", "String", "Bool"}

var effectLiterals = map[string][]string{"Int": {"0", "7", "-3"}, "Float": {"1.5", "-0.5"}, "String": {`"s"`, `""`}, "Bool": {"True"}}

// reach is what an expression can reach and what it performs.
type reach struct{ states, fails []string }

func (r reach) with(state, fail string) reach {
	if state != "" {
		r.states = append(slices.Clone(r.states), state)
	}
	if fail != "" {
		r.fails = append(slices.Clone(r.fails), fail)
	}
	return r
}

func only(ts []string, t string) bool {
	return !slices.ContainsFunc(ts, func(u string) bool { return u != t })
}

func (g *effectGen) typ() string { return effectTypes[g.r.Intn(len(effectTypes))] }

func (g *effectGen) lit(t string) string { return effectLiterals[t][g.r.Intn(len(effectLiterals[t]))] }

func (g *effectGen) name() string {
	g.n++
	return fmt.Sprintf("v%d", g.n)
}

// block returns the steps of a block that gives an Int, and the failures that
// it performs and does not handle.
func (g *effectGen) block(d int, in reach) (string, []string) {
	var b strings.Builder
	var fails []string
	last := "1"
	for range 1 + g.r.Intn(3) {
		s, v, fs := g.step(d, in)
		b.WriteString(s + "\n")
		fails = append(fails, fs...)
		last = v
	}
	return b.String() + last, fails
}

// step returns a step, an Int that uses it, and the failures.
func (g *effectGen) step(d int, in reach) (step, value string, fails []string) {
	v := g.name()
	stated := func(t string, all []string) string {
		if only(all, t) && g.r.Intn(2) == 0 {
			return ""
		}
		return t + " "
	}
	switch k := g.r.Intn(8); {
	case k == 0 && len(in.states) > 0:
		t := in.states[g.r.Intn(len(in.states))]
		return stated(t, in.states) + v + " = State.get()", "is" + t + "(" + v + ")", nil
	case k == 1 && len(in.states) > 0:
		t := in.states[g.r.Intn(len(in.states))]
		return fmt.Sprintf("State.update((%s%s) -> same%s(%s))", stated(t, in.states), v, t, v), "1", nil
	case k <= 3 && len(in.fails) > 0:
		t := in.fails[g.r.Intn(len(in.fails))]
		return "if flag { fail(same" + t + "(" + g.lit(t) + ")) }", "1", []string{t}
	case d == 0:
		return v + " = 1", v, nil
	case k <= 5:
		t := g.typ()
		body, fs := g.block(d-1, in.with(t, ""))
		return fmt.Sprintf("(%s, _) = runState(%s, () -> {\n%s\n})", v, g.lit(t), body), v, fs
	default:
		t := g.typ()
		body, fs := g.block(d-1, in.with("", t))
		if len(fs) > 0 {
			t = fs[g.r.Intn(len(fs))]
		}
		rest := slices.DeleteFunc(slices.Clone(fs), func(u string) bool { return u == t })
		for _, u := range rest {
			if !slices.Contains(in.fails, u) {
				return v + " = 1", v, nil // nothing around takes the others
			}
		}
		if len(fs) == 0 && g.r.Intn(2) == 0 {
			// Nothing can fail, and classes are asked for all the same.
			ask := []string{"isString(\"${%s}\")", "ofBool(%s == Ok(1))", "ofBool(Ok(1) <= %s)", "Hash.hash(%s, 1)", "isString(Show.show((%s, [1.5])))"}[g.r.Intn(5)]
			return fmt.Sprintf("%s = try(() -> {\n%s\n})", v, body), fmt.Sprintf(ask, v), nil
		}
		how := g.r.Intn(4)
		if !only(fs, t) || len(fs) == 0 {
			how %= 3
		}
		switch how {
		case 0:
			return fmt.Sprintf("Result<%s, Int> %s = try(() -> {\n%s\n})", t, v, body), "ofResult(" + v + ")", rest
		case 1:
			return fmt.Sprintf("%s = match try(() -> {\n%s\n}) {\nOk(n) -> n,\nErr(e) -> is%s(e)\n}", v, body, t), v, rest
		case 2:
			return fmt.Sprintf("%s = match block(() -> {\n%s\n}) {\nFail.raise(e) -> abort is%s(e)\n}", v, body, t), v, rest
		}
		return fmt.Sprintf("%s = try(() -> {\n%s\n})", v, body), "ofResult(" + v + ")", rest
	}
}

func (g *effectGen) program() string {
	var b strings.Builder
	for _, t := range effectTypes {
		fmt.Fprintf(&b, "Int is%s(%s _) {\n  1\n}\n\n%s same%s(%s value) {\n  value\n}\n\n", t, t, t, t, t)
	}
	b.WriteString("Int ofResult(Result<e, Int> _) {\n  1\n}\n\nInt ofBool(Bool _) {\n  1\n}\n\na block[r](a fn[r]() action) {\n  action()\n}\n\n")
	for i := range 20 {
		in := reach{}
		var row []string
		for _, t := range effectTypes {
			if g.r.Intn(3) == 0 {
				in, row = in.with(t, ""), append(row, "State<"+t+">")
			}
			if g.r.Intn(3) == 0 {
				in, row = in.with("", t), append(row, "Fail<"+t+">")
			}
		}
		slices.Sort(in.states)
		slices.Sort(in.fails)
		slices.Sort(row)
		reqs := ""
		if len(row) > 0 {
			reqs = "[" + strings.Join(row, ", ") + "]"
		}
		body, _ := g.block(4, in)
		fmt.Fprintf(&b, "Int f%d%s(Bool flag) {\n%s\n}\n\n", i, reqs, body)
	}
	return b.String()
}

// checkLoose checks a program whose functions may list more than they need.
func checkLoose(src string) []diag.Diagnostic {
	m, ds := syntax.Parse("Main.kelp", []byte(src))
	if len(ds) > 0 {
		return ds
	}
	return checkWay(src, func(r *iface.Reader) *Config { return &Config{Module: "Main", Deps: r, Go: fakeGo(), loose: true} }, stdIface, m)
}

func TestRandomEffectsOfOneName(t *testing.T) {
	loadStd()
	for seed := range int64(60) {
		g := &effectGen{r: rand.New(rand.NewSource(seed))}
		src := g.program()
		if ds := checkLoose(src); len(ds) > 0 {
			at := ds[0].Span.Start.Offset
			from, to := strings.LastIndex(src[:at], "\n\n"), strings.Index(src[at:], "\n\n")
			t.Fatalf("seed %d: %v\n%s", seed, ds[0], src[from+2:at+to])
		}
	}
}

// inOption puts every state and failure of a program into an Option and takes
// back what the program says about their types, so that much is ambiguous.
var inOption = []struct {
	of *regexp.Regexp
	is string
}{
	{regexp.MustCompile(`(State|Fail)<(\w+)>`), "$1<Option<$2>>"},
	{regexp.MustCompile(`runState\([^,]+,`), "runState(None,"},
	{regexp.MustCompile(`\w+ (v\d+) = State\.get`), "$1 = State.get"},
	{regexp.MustCompile(`State\.update\(\((?:\w+ )?(v\d+)\) -> (same\w+)\(v\d+\)`), "State.update(($1) -> Functor.map($1, $2)"},
	{regexp.MustCompile(`fail\((same\w+\([^()]*\))\)`), "fail(Some($1))"},
	{regexp.MustCompile(`\b(is(?:Int|Float|String|Bool))\((v\d+|e)\)`), "getOr(Functor.map($2, $1), 1)"},
}

// TestRandomEffectsEnd: a program that does not say which effect it means is
// checked to its end too, whatever is reported about it.
func TestRandomEffectsEnd(t *testing.T) {
	loadStd()
	right, ambiguous := 0, 0
	for seed := range int64(60) {
		g := &effectGen{r: rand.New(rand.NewSource(seed))}
		src := g.program()
		for _, r := range inOption {
			src = r.of.ReplaceAllString(src, r.is)
		}
		ds := checkLoose(src)
		if len(ds) == 0 {
			right++
		}
		for _, d := range ds {
			switch d.Code {
			case codeBug:
				t.Fatalf("seed %d: %v\n%s", seed, d, src)
			case CodeAmbiguousEffect:
				ambiguous++
			}
		}
	}
	if ambiguous == 0 {
		t.Error("nothing was ambiguous")
	}
	t.Logf("%d programs right, %d effects ambiguous", right, ambiguous)
}
