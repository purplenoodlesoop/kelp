package check

import (
	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/goimport"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// goTypeOf maps a Kelp type to the Go type of its values, as the importer
// defines it.
func goTypeOf(t types.Type) (types.GoType, bool) { return goimport.GoTypeOf(types.Zonk(t)) }

// isGoOpaque reports whether t is an opaque Go type: a Go named type or
// one of Std.Go's types.
func isGoOpaque(t types.Type) bool {
	h, _ := types.Spine(types.Zonk(t))
	con, ok := h.(*types.Con)
	if !ok {
		return false
	}
	if _, ok := con.Name.GoPackage(); ok || types.IsChan(con.Name) {
		return true
	}
	return con.Name.Module == types.GoModule
}

func isChan(t types.Type) bool {
	h, _ := types.Spine(types.Zonk(t))
	con, ok := h.(*types.Con)
	return ok && types.IsChan(con.Name)
}

// goTypeOfValue reports whether a receiver of a selector has a Go type,
// and which.
func (c *checker) goTypeOfValue(t types.Type) (types.GoType, bool) {
	if !isGoOpaque(t) || len(types.FreeMetas(types.Zonk(t))) > 0 {
		return types.GoType{}, false
	}
	return goTypeOf(t)
}

func (c *checker) goEffect() types.Type { return &types.Con{Name: types.GoEffect, Kind: types.KEffect} }

func (c *checker) goRow(fn *types.GoFunc) *types.EffectRow {
	row := &types.EffectRow{Labels: []types.Type{c.goEffect()}}
	if fn != nil && fn.Error {
		if fail := c.effectByQ[types.FailEffect]; fail != nil {
			row.Labels = append(row.Labels, types.Apply(effectCon(fail), types.GoError))
		}
	}
	if fn != nil && fn.Context {
		row.Labels = append(row.Labels, &types.Con{Name: types.AsyncEffect, Kind: types.KEffect})
	}
	return row
}

// goMember resolves Name.Member of a Go import, reporting errors.
func (c *checker) goMember(g *goImportInfo, q *syntax.QualName) *types.GoObject {
	if !g.ok {
		return nil
	}
	obj, err := c.cfg.Go.Member(g.path, q.Name)
	if err != nil {
		c.add(c.goDiag(err, q.NameSpan).WithNote("%s is the Go package %q", q.Qualifier, g.path))
		return nil
	}
	if obj.Unsupported != "" {
		c.errorf(codeUnsupportedMember, q.Span(), "the Go member %s cannot be used: %s", q.String(), obj.Unsupported)
		return nil
	}
	return obj
}

func (c *checker) goDiag(err error, span diag.Span) diag.Diagnostic {
	n := len(c.diags)
	c.goError(err, span)
	d := c.diags[n]
	c.diags = c.diags[:n]
	return d
}

func (c *checker) goSelector(gt types.GoType, e *syntax.Select) *types.GoObject {
	obj, err := c.cfg.Go.Selector(gt, e.Name)
	if err != nil {
		c.add(c.goDiag(err, e.NameSpan))
		return nil
	}
	if obj.Unsupported != "" {
		c.errorf(codeUnsupportedMember, e.NameSpan, "the Go member %s cannot be used: %s", obj.String(), obj.Unsupported)
		return nil
	}
	return obj
}

// goMemberValue elaborates a Go package member that is not called.
func (c *checker) goMemberValue(x *ctx, g *goImportInfo, q *syntax.QualName, span diag.Span) (core.Expr, types.Type) {
	obj := c.goMember(g, q)
	if obj == nil {
		return errExpr(span), types.ErrorType
	}
	switch obj.Kind {
	case types.GoObjFunc:
		return c.goFuncValue(x, obj, nil, span, q.String())
	case types.GoObjVar, types.GoObjConst:
		if obj.Value == nil || obj.Value.Kelp == nil {
			return errExpr(span), types.ErrorType
		}
		if obj.Untyped {
			return c.goConst(x, obj, span)
		}
		if obj.Kind == types.GoObjVar {
			c.effects(x, span, c.goRow(nil))
		}
		t := obj.Value.Kelp
		return &core.GoRead{Info: core.Info{Span: span, Type: t}, Obj: obj}, t
	case types.GoObjType:
		c.errorf(codeNotAFunction, span, "%s is a Go type, not a value", q.String())
	}
	return errExpr(span), types.ErrorType
}

// goFuncValue eta-expands a Go function (or a method on a bound receiver)
// into a Kelp function value.
func (c *checker) goFuncValue(x *ctx, obj *types.GoObject, recv core.Expr, span diag.Span, name string) (core.Expr, types.Type) {
	fn := obj.Func
	if fn == nil {
		return errExpr(span), types.ErrorType
	}
	if fn.Variadic != nil {
		c.errorf(codeNotAFunction, span, "the variadic Go function %s must be called directly, not used as a value", name)
		return errExpr(span), types.ErrorType
	}
	ps := make([]types.Type, len(fn.Params))
	params := make([]*core.Var, len(fn.Params))
	args := make([]core.Expr, len(fn.Params))
	for i, p := range fn.Params {
		pt := p.Kelp
		if pt == nil {
			pt = c.meta()
		}
		ps[i] = pt
		params[i] = c.freshVar("a", pt)
		args[i] = &core.Local{Info: core.Info{Span: span, Type: pt}, Var: params[i]}
	}
	res := goResult(fn)
	row := c.goRow(fn)
	t := &types.Func{Params: ps, Result: res, Effects: row}
	call := &core.GoCall{Info: core.Info{Span: span, Type: res}, Obj: obj, Recv: recv, Args: args}
	return &core.Lambda{Info: core.Info{Span: span, Type: t}, Params: params, Body: call}, t
}

func goResult(fn *types.GoFunc) types.Type {
	if fn.Result != nil {
		return fn.Result
	}
	switch len(fn.Results) {
	case 0:
		return types.Unit
	case 1:
		return fn.Results[0].Kelp
	}
	es := make([]types.Type, len(fn.Results))
	for i, r := range fn.Results {
		es[i] = r.Kelp
	}
	return &types.Tuple{Elems: es}
}

// goCall checks a call of a Go function or method.
func (c *checker) goCall(x *ctx, e *syntax.Call, obj *types.GoObject, recv core.Expr, name string) (core.Expr, types.Type) {
	fn := obj.Func
	if fn == nil {
		c.inferArgs(x, e.Args)
		return errExpr(e.Span()), types.ErrorType
	}
	n := len(fn.Params)
	if len(e.Args) < n || (fn.Variadic == nil && len(e.Args) > n) {
		want := n
		if fn.Variadic != nil {
			c.errorf(CodeArityMismatch, e.Span(), "%s takes at least %d argument%s, but %d %s given", name, n, plural(n), len(e.Args), isAre(len(e.Args)))
		} else {
			c.arityError(e, name, want)
		}
		c.inferArgs(x, e.Args)
		return errExpr(e.Span()), goResult(fn)
	}
	args := make([]core.Expr, len(e.Args))
	for i, a := range e.Args {
		gv := fn.Variadic
		if i < n {
			gv = &fn.Params[i]
		}
		args[i] = c.goArg(x, a.Value, gv)
	}
	if obj.Kind != types.GoObjType { // a conversion does nothing
		c.effects(x, e.Span(), c.goRow(fn))
	}
	res := goResult(fn)
	return &core.GoCall{Info: core.Info{Span: e.Span(), Type: res}, Obj: obj, Recv: recv, Args: args}, res
}

// goArg checks one argument of a Go call against its parameter plan.
func (c *checker) goArg(x *ctx, a syntax.Expr, gv *types.GoValue) core.Expr {
	if want, ok := gv.Kelp.(*types.Func); ok && gv.Conv == types.ConvWrapKelpFunc {
		if lam, ok := stripParens(a).(*syntax.Lambda); ok && len(lam.Params) == len(want.Params) {
			// What the function performs is worked out from its body, so that
			// only one that requires Async opens a scope for each call.
			own := &types.Func{Params: want.Params, Result: want.Result, Effects: c.rowMeta()}
			origin := &ambOrigin{kind: originCallback, span: a.Span()}
			ce, _ := c.inferLambda(x, lam, own, origin)
			c.handedOver(x, a.Span(), gv, own.Effects, origin)
			return ce
		}
	} else if gv.Kelp != nil && !isGoOpaque(gv.Kelp) {
		return c.check(x, a, gv.Kelp)
	}
	ce, t := c.infer(x, a)
	return c.goArgTyped(x, a, ce, t, gv)
}

// goArgTyped checks an argument of a Go call whose type is already
// inferred.
func (c *checker) goArgTyped(x *ctx, a syntax.Expr, ce core.Expr, t types.Type, gv *types.GoValue) core.Expr {
	z := types.Zonk(t)
	if types.ContainsError(z) {
		return ce
	}
	switch {
	case gv.Kelp == nil:
		if isMetaType(z) {
			// Known only later, if at all: an argument of any type is fine
			// until something fixes it.
			x.b.late = append(x.b.late, func() {
				if !isMetaType(t) {
					c.goArgTyped(x, a, ce, t, gv)
				}
			})
			return ce
		}
		if _, ok := goTypeOf(z); !ok && !types.Equal(z, types.Unit) {
			what := "a value of type " + c.show(z)[0]
			if len(types.FreeMetas(z)) > 0 {
				switch z.(type) {
				case *types.Record:
					what = "a record"
				case *types.Tuple:
					what = "a tuple"
				case *types.Func:
					what = "a function"
				}
			}
			c.add(diag.Errorf(codeNotAssignable, a.Span(), "%s cannot be passed to a Go parameter of type any", what).
				WithNote("only primitive values and Go values can be passed as any; convert the value first"))
		}
		return ce
	case gv.Conv == types.ConvWrapKelpFunc:
		want, ok := gv.Kelp.(*types.Func)
		if !ok {
			break
		}
		f := c.expectFunc(a.Span(), t, len(want.Params), "")
		if f == nil {
			return ce
		}
		c.handedOver(x, a.Span(), gv, rowOf(f), nil)
		want = &types.Func{Params: want.Params, Result: want.Result, Effects: f.Effects}
		return c.fits(x, a, ce, want, f)
	case isChan(gv.Kelp) && isChan(z) && len(types.FreeMetas(z)) > 0:
		// "c = Chan.make(1)" whose elements only this call fixes: a channel
		// may be passed as either of its sides.
		_, want := types.Spine(types.Zonk(gv.Kelp))
		_, have := types.Spine(z)
		if err := c.supply.Unify(want[0], have[0]); err != nil {
			c.mismatch(a.Span(), gv.Kelp, t, err)
			return ce
		}
		return c.goArgTyped(x, a, ce, t, gv)
	case isGoOpaque(gv.Kelp) && isGoOpaque(z) && len(types.FreeMetas(z)) == 0:
		if gt, ok := goTypeOf(z); ok {
			if !types.Equal(z, gv.Kelp) && !c.cfg.Go.AssignableTo(gt, gv.Go) {
				c.add(diag.Errorf(codeNotAssignable, a.Span(), "a value of Go type %s cannot be used as %s", gt.String(), gv.Go.String()).
					WithNote("expected %s, found %s", c.show(gv.Kelp)[0], c.show(z)[0]))
			}
			return ce
		}
	}
	return c.fits(x, a, ce, gv.Kelp, t)
}

// handedOver records that a function whose requirements are row is passed to
// Go: Go calls it later, so what it requires beyond Go, Async and the failure
// it may return is required here (SPEC.md section 9, "Functions passed to
// Go"). lambda is the origin of the effects in its body, when it is written
// in place.
func (c *checker) handedOver(x *ctx, span diag.Span, gv *types.GoValue, row *types.EffectRow, lambda *ambOrigin) {
	at := *x
	at.origin = &ambOrigin{}
	if x.origin != nil {
		*at.origin = *x.origin
	}
	at.origin.callback = lambda
	at.amb = &types.EffectRow{Labels: append(c.goRow(gv.Func).Labels, &types.Con{Name: types.AsyncEffect, Kind: types.KEffect}), Tail: x.amb}
	c.effects(&at, span, row)
}

func (c *checker) goFieldRead(x *ctx, e *syntax.Select, obj *types.GoObject, recv core.Expr) (core.Expr, types.Type) {
	if obj.Value == nil || obj.Value.Kelp == nil {
		return errExpr(e.Span()), types.ErrorType
	}
	c.effects(x, e.Span(), c.goRow(nil))
	t := obj.Value.Kelp
	return &core.GoRead{Info: core.Info{Span: e.Span(), Type: t}, Obj: obj, Recv: recv}, t
}

// goMethodValue is a method selected but not called: the receiver is
// evaluated now and the method becomes a function value.
func (c *checker) goMethodValue(x *ctx, e *syntax.Select, obj *types.GoObject, recv core.Expr) (core.Expr, types.Type) {
	rv := c.freshVar("recv", core.TypeOf(recv))
	local := &core.Local{Info: core.Info{Span: e.X.Span(), Type: rv.Type}, Var: rv}
	fv, ft := c.goFuncValue(x, obj, local, e.Span(), obj.String())
	if types.IsError(ft) {
		return fv, ft
	}
	return &core.Block{Info: core.Info{Span: e.Span(), Type: ft},
		Stmts:  []core.Stmt{&core.Let{Span: e.X.Span(), Pat: &core.PVar{Info: core.Info{Span: e.X.Span(), Type: rv.Type}, Var: rv}, Value: recv}},
		Result: fv}, ft
}
