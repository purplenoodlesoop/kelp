package check

import (
	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// A function may be given where one with more requirements is expected,
// also inside the parameters and results of function types (SPEC.md
// section 5). Such a value is wrapped in a lambda of the expected type, so
// that in core a function's type always says how it is called.

// subtype makes a value of type got acceptable where want is expected:
// equal types, except that the requirements of functions may be fewer in
// got. A row that cannot be decided yet is decided at the end of the body;
// late then receives the error, if any.
func (c *checker) subtype(x *ctx, want, got types.Type, late func(error)) error {
	w, wok := types.Resolve(want).(*types.Func)
	g, gok := types.Resolve(got).(*types.Func)
	if !wok || !gok || len(w.Params) != len(g.Params) {
		return c.supply.Unify(want, got)
	}
	for i := range w.Params {
		if err := c.subtype(x, g.Params[i], w.Params[i], late); err != nil {
			return err
		}
	}
	if err := c.subtype(x, w.Result, g.Result, late); err != nil {
		return err
	}
	pending, err := c.supply.SubRowDeferred(rowOf(g), rowOf(w))
	if pending && err == nil {
		x.b.pending = append(x.b.pending, &pendingRow{row: rowOf(g), sup: rowOf(w), at: c.at, fail: late})
	}
	return err
}

func rowOf(f *types.Func) *types.EffectRow {
	if f.Effects == nil {
		return types.PureRow()
	}
	return f.Effects
}

// fits checks an elaborated expression of type got where want is
// expected and returns it, converted if need be. e is its source, for
// fixes; it may be nil.
func (c *checker) fits(x *ctx, e syntax.Expr, ce core.Expr, want, got types.Type) core.Expr {
	defer func(old syntax.Expr) { c.fitted = old }(c.fitted)
	c.fitted = e
	span := core.SpanOf(ce)
	if e != nil {
		span = e.Span()
	}
	c.at = span
	if conv, ok := c.convertGo(x, ce, want, got, func(ce core.Expr, got, want types.Type) core.Expr {
		return c.fits(x, e, ce, want, got)
	}); ok {
		return conv
	}
	if conv, ok := c.asInterface(ce, want, got); ok {
		return conv
	}
	report := func(err error) {
		if ue, ok := err.(*types.UnifyError); ok && ue.Kind == types.MissingEffect {
			if sup, ok := ue.Left.(*types.EffectRow); ok && c.secondIn(x, span, ce, ue.LabelType, sup) {
				return
			}
		}
		c.mismatchOf(e, span, want, got, err)
	}
	if err := c.subtype(x, want, got, report); err != nil {
		report(err)
		return ce
	}
	return c.coerced(ce, want, got)
}

// coerced records the conversion of a value from got to want; finishExpr
// drops it when the types turn out equal.
func (c *checker) coerced(ce core.Expr, want, got types.Type) core.Expr {
	_, wok := types.Resolve(want).(*types.Func)
	_, gok := types.Resolve(got).(*types.Func)
	if !wok || !gok || types.Equal(want, got) {
		return ce
	}
	return &coerceExpr{Lit: &core.Lit{Info: core.Info{Span: core.SpanOf(ce), Type: want}}, x: ce, from: got}
}

// coerceExpr is a function converted to a type with more requirements.
// The embedded Lit only carries its span and type.
type coerceExpr struct {
	*core.Lit
	x    core.Expr
	from types.Type
}

// convertFunc wraps finished core of type from as a value of type to. The
// two differ only in the requirements of function types.
func (c *checker) convertFunc(e core.Expr, from, to types.Type) core.Expr {
	f, fok := from.(*types.Func)
	t, tok := to.(*types.Func)
	if !fok || !tok || types.Equal(from, to) {
		return e
	}
	if types.Equal(&types.Func{Params: f.Params, Result: f.Result, Effects: t.Effects}, t) && c.retype(e, t) {
		return e
	}
	span := core.SpanOf(e)
	var lets []core.Stmt
	if !c.isAtomic(e) {
		if app, ok := e.(*core.DictApp); !ok || !c.isAtomic(app.Fn) {
			e = c.letVar(&lets, "f", e)
		}
	}
	lam := &core.Lambda{Info: core.Info{Span: span, Type: to}}
	call := &core.Call{Info: core.Info{Span: span, Type: f.Result}, Fn: e}
	for i := range t.Params {
		v := c.freshVar("a", t.Params[i])
		lam.Params = append(lam.Params, v)
		arg := &core.Local{Info: core.Info{Span: span, Type: v.Type}, Var: v}
		call.Args = append(call.Args, c.convertFunc(arg, t.Params[i], f.Params[i]))
	}
	lam.Body = c.convertFunc(call, f.Result, t.Result)
	if len(lets) == 0 {
		return lam
	}
	return &core.Block{Info: lam.Info, Stmts: lets, Result: lam}
}

// retype gives a function whose own requirements are the only difference
// the larger type directly where no wrapper is needed: a lambda, and a
// reference to a function or method declared without a row variable, whose
// row is open for this purpose.
func (c *checker) retype(e core.Expr, t *types.Func) bool {
	switch e := e.(type) {
	case *core.Lambda:
		e.Type = t
		return true
	case *core.DictApp:
		if c.retype(e.Fn, t) {
			e.Type = t
			return true
		}
	case *core.Global:
		if closedRow(e.Scheme) {
			e.Type = t
			return true
		}
	case *core.Method:
		if closedRow(c.schemeOf(e)) {
			e.Type = t
			return true
		}
	}
	return false
}

// mismatchOf is mismatch with the fix for a missing conversion between a
// declared type and an anonymous record, or between two declared types
// (SPEC.md section 4, "Products").
func (c *checker) mismatchOf(e syntax.Expr, span diag.Span, want, got types.Type, err error) {
	n := len(c.diags)
	c.mismatch(span, want, got, err)
	if e == nil || len(c.diags) == n {
		return
	}
	c.withValue(e, want)
	wf, wd, wok := c.namedFields(want)
	gf, gd, gok := c.namedFields(got)
	if !wok || !gok || (wd == nil && gd == nil) || !sameFields(wf, gf) ||
		(wd != nil && c.isOpaque(wd)) || (gd != nil && c.isOpaque(gd)) {
		return
	}
	d := c.diags[n]
	at := func(p diag.Pos) diag.Span { return diag.Span{File: span.File, Start: p, End: p} }
	name := ""
	if wd != nil {
		name = c.qualify(wd.Name)
	}
	if rec, ok := e.(*syntax.RecordLit); ok && rec.Spread == nil {
		c.diags[n] = d.WithNote("a product has the type it is written with; name the type to build a %s", name).
			WithFix("build a "+name, diag.TextEdit{Span: at(span.Start), NewText: name})
		return
	}
	c.diags[n] = d.WithNote("nothing converts on its own; `...` takes the fields of one type into another").
		WithFix("convert with "+name+"(...)", diag.TextEdit{Span: at(span.Start), NewText: name + "(..."},
			diag.TextEdit{Span: at(span.End), NewText: ")"})
}

// sameFields reports whether two lists have the same fields, in any order.
func sameFields(a, b []types.Field) bool {
	if len(a) != len(b) {
		return false
	}
	for _, f := range a {
		t, ok := recordField(&types.Record{Fields: b}, f.Label)
		if !ok || !types.Equal(f.Type, t) {
			return false
		}
	}
	return true
}
