package driver

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"kelp/internal/emit"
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

// The runtime has files that exclude each other by build constraints; all of
// them together do not compile.
func TestSelectedRuntimeFilesDeclareNamesOnce(t *testing.T) {
	dir := t.TempDir()
	declared := map[string]string{}
	for _, f := range emit.Runtime() {
		name := filepath.Join(dir, filepath.Base(f.Path))
		if err := os.WriteFile(name, f.Content, 0o644); err != nil {
			t.Fatal(err)
		}
		ok, err := goBuildSelects(name)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, f.Content, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range file.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name != "init" {
				if other := declared[fn.Name.Name]; other != "" {
					t.Errorf("%s is declared in %s and %s", fn.Name.Name, other, f.Path)
				}
				declared[fn.Name.Name] = f.Path
			}
		}
	}
	if len(declared) == 0 {
		t.Error("no file was selected")
	}
}
