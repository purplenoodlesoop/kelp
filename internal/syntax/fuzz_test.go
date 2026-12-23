package syntax

import (
	"bytes"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

// seedInputs returns every .kelp source the tests know about.
func seedInputs(tb testing.TB) [][]byte {
	var seeds [][]byte
	files, _ := filepath.Glob(filepath.Join("testdata", "parse", "*.kelp"))
	std, _ := filepath.Glob(filepath.Join("..", "..", "std", "Std", "*.kelp"))
	for _, f := range append(files, std...) {
		b, err := os.ReadFile(f)
		if err != nil {
			tb.Fatal(err)
		}
		seeds = append(seeds, b)
	}
	for seed := int64(0); seed < 100; seed++ {
		g := &generator{rand.New(rand.NewSource(seed))}
		seeds = append(seeds, []byte(g.module()))
	}
	for _, c := range errCases {
		seeds = append(seeds, []byte(c.src))
	}
	return seeds
}

// checkInput asserts the parser's invariants on arbitrary input: no
// panic, every span within the file, ParseImports agreeing with Parse,
// Format never failing, and diagnostic-free input surviving a format
// round trip.
func checkInput(t *testing.T, src []byte) {
	t.Helper()
	m, ds := Parse("f.kelp", src)
	if m == nil {
		t.Fatal("nil module")
	}
	checkSpans(t, "f.kelp", src, m, ds)
	ims, _ := ParseImports("f.kelp", src)
	if !sameImports(ims, m.Imports) {
		t.Errorf("ParseImports disagrees with Parse")
	}
	toks, lds := Lex("f.kelp", src)
	pc := newPosChecker("f.kelp", src)
	for _, tk := range toks {
		if !pc.span(tk.Span) {
			t.Errorf("token %s has bad span %+v", tk.Kind, tk.Span)
			break
		}
	}
	for _, d := range lds {
		if !pc.span(d.Span) {
			t.Errorf("lexer diagnostic has bad span %+v", d.Span)
		}
	}
	if err := Format(io.Discard, m); err != nil {
		t.Error(err)
	}
	if err := Dump(io.Discard, m); err != nil {
		t.Error(err)
	}
	if len(ds) == 0 {
		checkFormat(t, "f.kelp", m)
	}
	if t.Failed() {
		t.Logf("input: %q", src)
	}
}

func FuzzParse(f *testing.F) {
	for _, s := range seedInputs(f) {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, src []byte) { checkInput(t, src) })
}

// fragments are spliced into inputs by the deterministic fuzz run.
var fragments = []string{
	"(", ")", "[", "]", "{", "}", ",", ":", ".", "...", "=", "=>", "->", "!",
	"|", "|>", "<", ">", ">=", "-", ";", "\n", "\n\n", " ", "\"", "\\", "//",
	"// c\n", "x", "Foo", "_", "1", "1.5", "let ", "if ", "else ", "match ",
	"handle ", "abort ", "return", "import ", "export ", "data ", "type ",
	"effect ", "class ", "instance ", "test ", "where ", "assert ", "deriving",
	"True", "go ", "js ", "{ Go } ", "Int x", "é", "\xff",
	"'", "'a'", "\"\"\"", "\"\"\"\n", "${", "$", "fn", "fn(", "opaque ", "as ", " if ",
	"///", "\n/// d\n", "[Go]", "()", "...x", "x = ", "1e9", "0x", "_x", "E.op(", "T fn(a) ",
	"export import A (b)\n", "with ", "with x = f(y)\n", "with f(x)\n", "with f(x) as y:\n", "Unit", "Go.Ptr<X> p",
}

// TestFuzzDeterministic runs a short, reproducible mutation fuzz over the
// seed inputs as part of the normal test run.
func TestFuzzDeterministic(t *testing.T) {
	seeds := seedInputs(t)
	r := rand.New(rand.NewSource(1))
	iters := 3000
	if testing.Short() {
		iters = 300
	}
	for i := 0; i < iters; i++ {
		src := bytes.Clone(seeds[r.Intn(len(seeds))])
		for n := 1 + r.Intn(4); n > 0; n-- {
			src = mutate(r, src)
		}
		checkInput(t, src)
		if t.Failed() {
			return
		}
	}
}

func mutate(r *rand.Rand, src []byte) []byte {
	pos := 0
	if len(src) > 0 {
		pos = r.Intn(len(src) + 1)
	}
	switch r.Intn(4) {
	case 0: // insert a fragment
		frag := fragments[r.Intn(len(fragments))]
		return append(src[:pos:pos], append([]byte(frag), src[pos:]...)...)
	case 1: // delete a range
		end := min(len(src), pos+r.Intn(8))
		return append(src[:pos:pos], src[end:]...)
	case 2: // truncate
		return src[:pos]
	default: // overwrite one byte
		if pos < len(src) {
			src[pos] = byte(r.Intn(128))
		}
		return src
	}
}
