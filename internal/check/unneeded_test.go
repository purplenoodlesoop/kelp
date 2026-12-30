package check

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"

	"kelp/internal/diag"
	"kelp/internal/iface"
	"kelp/internal/syntax"
)

// Random modules whose functions list effects by chance, perform some of them, and call
// each other: straight, in a lambda, as a value and in rings. What is reported is compared with
// what the checker says of the same module without an effect.

var ringEffects = []string{"Log", "Ask", "State<Int>", "State<String>", "Fail<Int>", "Fail<String>", "Go", "r"}

const ringHead = `import Std.Array
import Std.Process

effect Log {
  log(String text)
}

effect Ask {
  Int ask()
}

type Wide = [Log, State<Int>, Go]

a quiet[r](a fn[Log, r]() action) {
  match action() {
    Log.log(_) -> ()
  }
}

given[r](fn[r](Bool, fn()) f, Bool flag) {
  f(flag, () -> ())
}

`

type ring struct {
	r    *rand.Rand
	rows [][]string
	n    int
}

func (g *ring) step(d int, in []string) string {
	has := func(e string) bool { return slices.Contains(in, e) }
	switch k := g.r.Intn(10); {
	case k < 3:
		return "()"
	case k < 5:
		switch e := ringEffects[g.r.Intn(len(ringEffects))]; {
		case !has(e):
			return "()"
		case e == "Log":
			return `Log.log("a")`
		case e == "Ask":
			return "_ = Ask.ask()"
		case e == "State<Int>":
			return "State.update((Int n) -> n)"
		case e == "State<String>":
			return "State.update((String n) -> n)"
		case e == "Fail<Int>":
			return "if flag { fail(1) }"
		case e == "Fail<String>":
			return `if flag { fail("a") }`
		case e == "Go":
			return "_ = Process.arguments()"
		}
		return "act()"
	case k < 8:
		j := g.r.Intn(len(g.rows))
		for _, e := range g.rows[j] {
			if !has(e) {
				return "()"
			}
		}
		plain := fmt.Sprintf("f%d(flag, () -> ())", j)
		if !slices.Contains(g.rows[j], "r") {
			return []string{plain, "[1].forEach((_) -> " + plain + ")", fmt.Sprintf("given(f%d, flag)", j)}[g.r.Intn(3)]
		}
		return []string{
			fmt.Sprintf("f%d(flag, act)", j),
			fmt.Sprintf("[1].forEach((_) -> f%d(flag, act))", j),
			fmt.Sprintf("[flag].forEach((one) -> f%d(one, () -> act()))", j),
			fmt.Sprintf("quiet(() -> f%d(flag, act))", j),
		}[g.r.Intn(4)]
	case d == 0:
		return "()"
	case k == 8:
		return "quiet(() -> {\n" + g.step(d-1, append([]string{"Log"}, in...)) + "\n()\n})"
	}
	g.n++
	return fmt.Sprintf("Result<Int, Int> tried%d = try(() -> {\nif flag { fail(1) }\n%s\n1\n})", g.n, g.step(d-1, append([]string{"Fail<Int>"}, in...)))
}

func (g *ring) program(n int) string {
	g.rows = nil
	for range n {
		var row []string
		for _, e := range ringEffects {
			if g.r.Intn(2) == 0 {
				row = append(row, e)
			}
		}
		g.rows = append(g.rows, row)
	}
	var b strings.Builder
	b.WriteString(ringHead)
	for i, row := range g.rows {
		reqs, act := "", "fn()"
		if len(row) > 0 {
			reqs = "[" + strings.Join(row, ", ") + "]"
			if g.r.Intn(2) == 0 {
				reqs = strings.Replace(strings.Replace(reqs, "State<Int>, ", "", 1), "Log, ", "Wide, ", 1)
				if slices.Contains(row, "Log") && slices.Contains(row, "State<Int>") && slices.Contains(row, "Go") {
					reqs = strings.NewReplacer(", Go", "", "Go, ", "").Replace(reqs)
				} else {
					reqs = "[" + strings.Join(row, ", ") + "]"
				}
			}
		}
		if slices.Contains(row, "r") {
			act = "fn[r]()"
		}
		fmt.Fprintf(&b, "f%d%s(Bool flag, %s act) {\n%s\n%s\n()\n}\n\n", i, reqs, act, g.step(2, row), g.step(2, row))
	}
	return b.String()
}

func TestUnneededEffects(t *testing.T) {
	loadStd()
	check := func(src string, loose bool) []diag.Diagnostic {
		m, ds := syntax.Parse("Main.kelp", []byte(src))
		if len(ds) > 0 {
			t.Fatalf("%v\n%s", ds[0], src)
		}
		_, ds = Check(&Config{Module: "Main", Deps: iface.Of(copyDeps(stdIface)), loose: loose}, m)
		return slices.DeleteFunc(ds, func(d diag.Diagnostic) bool { return d.Code == CodeUnusedImport })
	}
	reported, kept := 0, 0
	for seed := range int64(150) {
		g := &ring{r: rand.New(rand.NewSource(seed))}
		src := g.program(7)
		if ds := check(src, true); len(ds) > 0 {
			t.Fatalf("seed %d: the program is wrong: %v\n%s", seed, ds[0], src)
		}
		text := src
		for round := 0; ; round++ {
			// A second round is there for what one function handles in one lambda and
			// hands on in another, which hides that another one no longer needs it.
			ds := slices.DeleteFunc(check(text, false), func(d diag.Diagnostic) bool { return d.Fix == nil && strings.Contains(d.Message, "gets Go from Wide") })
			if len(ds) == 0 {
				break
			}
			p := &patch{old: []byte(text), text: text}
			var edits []diag.TextEdit
			for _, d := range ds {
				if d.Code != CodeUnneededEffect || d.Fix == nil || round > 3 {
					t.Fatalf("seed %d, round %d: %v\n%s\n%s", seed, round, d, src, text)
				}
				edits = append(edits, d.Fix.Edits...)
			}
			reported += len(edits)
			slices.SortFunc(edits, func(a, b diag.TextEdit) int { return b.Span.Start.Offset - a.Span.Start.Offset })
			for _, e := range edits {
				if !p.apply(e.Span.Start.Offset, e.Span.End.Offset, e.NewText) {
					t.Fatalf("seed %d: the fixes overlap", seed)
				}
			}
			text = p.text
		}
		// None of the others can go, too.
		m, _ := syntax.Parse("Main.kelp", []byte(text))
		for _, decl := range m.Decls {
			f, ok := decl.(*syntax.FuncDecl)
			if !ok || f.Reqs == nil || !strings.HasPrefix(f.Name.Text, "f") {
				continue
			}
			for _, it := range f.Reqs.Items {
				if what := m.Text(it.Span()); what == "Wide" || what == "Log" || what == "Fail<Int>" || what == "r" && strings.Contains(text, "() -> act()") {
					// What a function performs in a lambda may be missed when it handles it itself, or
					// gives the lambda to nobody but itself.
					continue
				}
				kept++
				without := text[:f.Reqs.Span().Start.Offset] + text[f.Reqs.Span().End.Offset:]
				if len(f.Reqs.Items) > 1 {
					e := dropItems(f.Reqs.Items, []syntax.Type{it})[0]
					without = text[:e.Span.Start.Offset] + text[e.Span.End.Offset:]
				}
				if len(check(without, true)) == 0 {
					t.Fatalf("seed %d: %s does not need %s, which is not reported\n%s", seed, f.Name.Text, m.Text(it.Span()), text)
				}
			}
		}
	}
	if reported < 100 || kept < 100 {
		t.Errorf("%d reported and %d needed: the programs say little", reported, kept)
	}
	t.Logf("%d reported, %d needed", reported, kept)
}
