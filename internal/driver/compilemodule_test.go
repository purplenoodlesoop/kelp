package driver

import (
	"slices"
	"strings"
	"testing"

	"kelp/internal/syntax"
)

// The Nix library finds declarations by their layout, so what it hands over is
// a claim that compile-module must check.
func TestReducedSourceIsChecked(t *testing.T) {
	const full = `import Std.Array

/// Documented.
Int limit = 10

Int twice(Int n) {
  n * 2
}

a same(a value) {
  value
}
`
	parse := func(src string) *syntax.Module {
		m, ds := syntax.Parse("M.kelp", []byte(src))
		if len(ds) > 0 {
			t.Fatalf("%v in:\n%s", ds, src)
		}
		return m
	}
	const absent = `Prelude.unreachable("")`
	reduce := func(pairs ...string) string { return strings.NewReplacer(pairs...).Replace(full) }
	good := reduce("/// Documented.\n", "", "= 10", "= "+absent, "{\n  n * 2\n}", "{ "+absent+" }")
	if !reductionOf(parse(good), parse(full)) {
		t.Errorf("rejected:\n%s", good)
	}
	if got := reducedNames(parse(good)); !slices.Equal(got, []string{"V_limit", "V_twice"}) {
		t.Errorf("reduced names: %v", got)
	}
	for what, src := range map[string]string{
		"another body":               reduce("n * 2", "n * 3"),
		"another signature":          reduce("twice(Int n) {\n  n * 2", "twice(Int m) {\n  "+absent),
		"another import":             reduce("Std.Array", "Std.Int"),
		"a generic function's body":  reduce("{\n  value\n}", "{ "+absent+" }"),
		"a declaration missing":      reduce("/// Documented.\nInt limit = 10\n", ""),
		"a declaration of its own":   full + "\nInt other = 1\n",
		"a constant of another type": reduce("Int limit = 10", "String limit = "+absent),
	} {
		if reductionOf(parse(src), parse(full)) {
			t.Errorf("%s was accepted", what)
		}
	}
}
