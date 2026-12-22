package opt

// The passes are tested on whole programs in internal/emit (release_test.go),
// where Verify runs after each and the results are compared with development
// builds. These tests are about Verify and tidy themselves.

import (
	"strings"
	"testing"

	"kelp/internal/core"
	"kelp/internal/types"
)

func intLit(n int64) core.Expr {
	return &core.Lit{Info: core.Info{Type: types.Int}, Kind: core.LitInt, Int: n}
}

func local(v *core.Var) core.Expr { return &core.Local{Info: core.Info{Type: v.Type}, Var: v} }

func program(params []*core.Var, body core.Expr) *core.Module {
	ft := &types.Func{Result: types.Int, Effects: types.PureRow()}
	for _, p := range params {
		ft.Params = append(ft.Params, p.Type)
	}
	return &core.Module{Name: ProgramModule, Whole: true, Defs: []*core.Def{{
		Name: types.QName{Module: "Main", Name: "f"}, Scheme: types.Mono(ft), Params: params, Body: body,
	}}}
}

func bind(v *core.Var, x core.Expr) core.Stmt {
	return &core.Let{Pat: &core.PVar{Info: core.Info{Type: v.Type}, Var: v}, Value: x}
}

func TestVerifyFindsBrokenPrograms(t *testing.T) {
	x, y := &core.Var{Name: "x", ID: 1, Type: types.Int}, &core.Var{Name: "y", ID: 2, Type: types.Bool}
	i := core.Info{Type: types.Int}
	for _, c := range []struct {
		name, want string
		m          *core.Module
	}{
		{"fine", "", program([]*core.Var{x}, local(x))},
		{"another type", "has type Bool, not Int", program([]*core.Var{y}, local(y))},
		{"no binding", "not in scope", program(nil, local(x))},
		{"two bindings", "bound twice", program([]*core.Var{x}, &core.Block{Info: i, Stmts: []core.Stmt{bind(x, intLit(1))}, Result: local(x)})},
		{"an exit without its catch", "outside of it", program(nil, &core.Exit{Info: i, ID: 3, Value: intLit(1)})},
		{"an exit out of a function", "outside of it", program(nil, &core.Catch{Info: i, ID: 3, Body: &core.Call{Info: i, Fn: &core.Lambda{
			Info: core.Info{Type: &types.Func{Result: types.Int, Effects: types.PureRow()}}, Body: &core.Exit{Info: i, ID: 3, Value: intLit(1)},
		}}})},
	} {
		err := Verify(c.m)
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
}

func TestTidyKeepsWhatRuns(t *testing.T) {
	x, a, b := &core.Var{Name: "x", ID: 1, Type: types.Int}, &core.Var{Name: "a", ID: 2, Type: types.Int}, &core.Var{Name: "b", ID: 3, Type: types.Int}
	i := core.Info{Type: types.Int}
	crash := &core.Call{Info: i, Args: []core.Expr{intLit(1), local(x)}, Fn: &core.Global{
		Info: core.Info{Type: &types.Func{Params: []types.Type{types.Int, types.Int}, Result: types.Int, Effects: types.PureRow()}},
		Name: types.QName{Module: types.PreludeModule, Name: "_intDiv"}, Arity: 2,
	}}
	m := program([]*core.Var{x}, &core.Block{Info: i, Stmts: []core.Stmt{
		bind(a, &core.Prim{Info: i, Op: "+", X: local(x), Y: intLit(1)}),
		bind(b, crash),
	}, Result: intLit(7)})
	tidy(m)
	body, ok := m.Defs[0].Body.(*core.Block)
	if !ok || len(body.Stmts) != 1 || body.Stmts[0].(*core.Let).Value != core.Expr(crash) {
		t.Errorf("the division that may crash should be all that is left, got %#v", m.Defs[0].Body)
	}
}
