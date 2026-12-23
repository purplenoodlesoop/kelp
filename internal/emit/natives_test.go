package emit

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"

	"kelp/internal/types"
)

// TestEveryNativeIsImplemented: each native of the standard library exists
// in rt with the typed calling convention its scheme gives: the handlers
// of its effects, a *Ctx when the declaration has an effect row variable, then
// one parameter per Kelp parameter, and one result; as many type parameters
// as the scheme has variables of kind *.
func TestEveryNativeIsImplemented(t *testing.T) {
	loadStd()
	if stdErr != "" {
		t.Fatal(stdErr)
	}
	funcs := map[string]*ast.FuncDecl{}
	fset := token.NewFileSet()
	for _, f := range Runtime() {
		file, err := parser.ParseFile(fset, f.Path, f.Content, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range file.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok && fd.Recv == nil {
				funcs[fd.Name.Name] = fd
			}
		}
	}
	n := 0
	for _, mod := range stdAll {
		for _, d := range stdCore[mod.Name].Defs {
			if !d.Native {
				continue
			}
			n++
			name := types.NativeName(d.Name)
			fd := funcs[name]
			if fd == nil {
				t.Errorf("native %s is declared in std but not implemented in rt as %s", d.Name, name)
				continue
			}
			fn, ok := d.Scheme.Type.(*types.Func)
			if !ok {
				t.Errorf("%s: constant natives are not expected", d.Name)
				continue
			}
			want := len(fn.Params)
			if d.Name == unreachableName {
				want++ // the location of the call
			}
			labels, tail := rowSplit(fn.Effects)
			want += len(labels)
			if tail != nil {
				want++
			}
			// The identities of type variables that occur in effect labels.
			e := newEmitter(stdCore[mod.Name], opts())
			e.computeDataKeys()
			for _, keyed := range e.sigOf(d.Scheme).keyed {
				if keyed != keyNone {
					want++
				}
			}
			got := 0
			for _, p := range fd.Type.Params.List {
				if len(p.Names) == 0 {
					got++
				} else {
					got += len(p.Names)
				}
			}
			if got != want {
				t.Errorf("%s: %d parameters, want %d", name, got, want)
			}
			if tail != nil {
				if star, ok := fd.Type.Params.List[len(labels)].Type.(*ast.StarExpr); !ok || star.X.(*ast.Ident).Name != "Ctx" {
					t.Errorf("%s: the first parameter after the handlers must be the *Ctx of the row tail", name)
				}
			}
			stars := 0
			for _, v := range d.Scheme.Vars {
				if isStar(v.Kind) {
					stars++
				}
			}
			tps := 0
			if fd.Type.TypeParams != nil {
				for _, p := range fd.Type.TypeParams.List {
					tps += len(p.Names)
				}
			}
			if tps != stars {
				t.Errorf("%s: %d type parameters, want %d", name, tps, stars)
			}
			if r := fd.Type.Results; r == nil || len(r.List) != 1 {
				t.Errorf("%s: want exactly one result", name)
			}
		}
	}
	if n < 40 {
		t.Fatalf("found only %d natives in std", n)
	}
}
