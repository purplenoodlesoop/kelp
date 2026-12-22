package core

import (
	"bytes"
	"strings"
	"testing"

	"kelp/internal/types"
)

// Every Go identifier the emitter writes is built from Escape and Sep, so
// two different name tuples must never mangle to the same identifier.
func TestEscapeJoinIsInjective(t *testing.T) {
	alphabet := []string{"a", "Z", "0", "x", "d", "_", ".", "/"}
	var frags []string
	var gen func(prefix string, n int)
	gen = func(prefix string, n int) {
		frags = append(frags, prefix)
		if n == 0 {
			return
		}
		for _, c := range alphabet {
			gen(prefix+c, n-1)
		}
	}
	gen("", 3)
	seen := map[string][2]string{}
	for _, a := range frags {
		for _, b := range frags {
			k := Escape(a) + Sep + Escape(b)
			if prev, ok := seen[k]; ok {
				t.Fatalf("%q and %q both mangle to %q", prev, [2]string{a, b}, k)
			}
			seen[k] = [2]string{a, b}
		}
	}
	if got := PackageName("Std.Prelude"); got != "LStd_Prelude" {
		t.Errorf("PackageName = %s", got)
	}
}

func TestDumpIsDeterministic(t *testing.T) {
	fail := types.FailEffect
	x := &Var{Name: "x", ID: 1, Type: types.String}
	e := &Var{Name: "e", ID: 2, Type: types.String}
	body := &Handle{
		ID:   1,
		Body: &Perform{Effect: fail, Op: "raise", Args: []Expr{&Lit{Kind: LitString, Str: "boom"}}},
		Effects: []*Handler{{Effect: fail, Clauses: []*Clause{{
			Op: "raise", Params: []*Var{e},
			Body: &Abort{Handle: 1, Value: &Local{Var: e}},
		}}}},
		Return: &ReturnClause{Param: x, Body: &Local{Var: x}},
	}
	m := &Module{
		Name:    "Main",
		Imports: []string{"Std.Prelude"},
		Defs: []*Def{{
			Name:   types.QName{Module: "Main", Name: "run"},
			Scheme: types.Mono(&types.Func{Result: types.String, Effects: types.PureRow()}),
			Params: []*Var{},
			Body:   body,
		}},
		Tests: []*Test{{Name: "run", Def: types.QName{Module: "Main", Name: "run"}, Pure: true}},
	}
	var a, b bytes.Buffer
	if err := Dump(&a, m, DumpOptions{Width: 60}); err != nil {
		t.Fatal(err)
	}
	if err := Dump(&b, m, DumpOptions{Width: 60}); err != nil {
		t.Fatal(err)
	}
	want := `(module Main
  (import Std.Prelude)
  (def Main.run : String fn()
    ()
    (handle #1
      (perform Std.Prelude.Fail raise #0
        (lit String "boom"))
      (handler Std.Prelude.Fail
        (clause raise #0 (e#2) (abort #1 e#2)))
      (return x#1 x#1)))
  (test "run" pure Main.run))
`
	if a.String() != want || b.String() != want {
		t.Fatalf("got\n%s\nwant\n%s", a.String(), want)
	}
	if !strings.Contains(DumpExpr(body, DumpOptions{Types: true}), ": ") {
		t.Fatal("Types option ignored")
	}
}
