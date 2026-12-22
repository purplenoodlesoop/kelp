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
	if _, ok := con.Name.GoPackage(); ok {
		return true
	}
	return con.Name.Module == types.GoModule || con.Name.IsGoExact()
}

// goTypeOfValue reports whether a receiver of a selector has a Go type,
// and which.
func (c *checker) goTypeOfValue(t types.Type) (types.GoType, bool) {
	if !isGoOpaque(t) || len(types.FreeMetas(types.Zonk(t))) > 0 {
		return types.GoType{}, false
	}
	g := goimport.ExactGoType(types.Zonk(t))
	return g, g.Kind != types.GoKelpType
}

func (c *checker) goEffect() types.Type { return &types.Con{Name: types.GoEffect, Kind: types.KEffect} }

func (c *checker) goRow(fn *types.GoFunc) *types.EffectRow {
	row := &types.EffectRow{Labels: []types.Type{c.goEffect()}}
	if fn != nil && fn.Error {
		if fail := c.effectByQ[types.FailEffect]; fail != nil {
			row.Labels = append(row.Labels, types.Apply(effectCon(fail), types.GoError))
		}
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
// into a Kelp function value. A variadic function takes a Go.Slice for its
// extra arguments.
func (c *checker) goFuncValue(x *ctx, obj *types.GoObject, recv core.Expr, span diag.Span, name string) (core.Expr, types.Type) {
	if obj.Func == nil {
		return errExpr(span), types.ErrorType
	}
	obj = c.instantiateGo(x, obj, span, name)
	fn := *obj.Func
	if fn.Rest != nil {
		fn.Params = append(append([]types.GoValue(nil), fn.Params...), *fn.Rest)
		fn.Variadic, fn.Rest = nil, nil
		o := *obj
		o.Func, o.Spread = &fn, true
		obj = &o
	}
	ps := make([]types.Type, len(fn.Params))
	params := make([]*core.Var, len(fn.Params))
	args := make([]core.Expr, len(fn.Params))
	for i, p := range fn.Params {
		pt := p.Kelp
		if pt == nil {
			pt = c.meta()
			c.goAnyArg(x, span, pt)
		}
		ps[i] = pt
		params[i] = c.freshVar("a", pt)
		args[i] = &core.Local{Info: core.Info{Span: span, Type: pt}, Var: params[i]}
	}
	res := goResult(&fn)
	row := c.goRow(&fn)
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
	hint := c.takeHint()
	if obj.Func == nil {
		c.inferArgs(x, e.Args)
		return errExpr(e.Span()), types.ErrorType
	}
	obj = c.instantiateGo(x, obj, e.Fn.Span(), name)
	fn := obj.Func
	if !c.goArity(e, fn, name) {
		c.inferArgs(x, e.Args)
		return errExpr(e.Span()), goResult(fn)
	}
	c.useHint(hint, goResult(fn))
	args := make([]core.Expr, len(e.Args))
	for i, a := range e.Args {
		args[i] = c.goArg(x, a.Value, goParam(fn, i))
		c.coreTypes(obj)
	}
	c.effects(x, e.Span(), c.goRow(fn))
	res := goResult(fn)
	return &core.GoCall{Info: core.Info{Span: e.Span(), Type: res}, Obj: obj, Recv: recv, Args: args}, res
}

// goParam is the plan of argument i of a call.
func goParam(fn *types.GoFunc, i int) *types.GoValue {
	if i < len(fn.Params) {
		return &fn.Params[i]
	}
	return fn.Variadic
}

// goArity reports a call with too few or too many arguments.
func (c *checker) goArity(e *syntax.Call, fn *types.GoFunc, name string) bool {
	n := len(fn.Params)
	if len(e.Args) >= n && (fn.Variadic != nil || len(e.Args) == n) {
		return true
	}
	if fn.Variadic != nil {
		c.errorf(CodeArityMismatch, e.Span(), "%s takes at least %d argument%s, but %d %s given", name, n, plural(n), len(e.Args), isAre(len(e.Args)))
	} else {
		c.arityError(e, name, n)
	}
	return false
}

// goArg checks one argument of a Go call against its parameter plan.
func (c *checker) goArg(x *ctx, a syntax.Expr, gv *types.GoValue) core.Expr {
	if c.isGoNil(x, a) {
		return c.goNil(a.Span(), gv.Go)
	}
	if want := callbackType(gv); want != nil {
		if lam, ok := stripParens(a).(*syntax.Lambda); ok && len(lam.Params) == len(want.Params) {
			ce, _ := c.inferLambda(x, lam, want, &ambOrigin{kind: originCallback, span: a.Span()})
			return ce
		}
	} else if gv.Kelp != nil && !isGoOpaque(gv.Kelp) {
		return c.check(x, a, gv.Kelp)
	}
	ce, t := c.hinted(x, a, gv.Kelp)
	return c.goArgTyped(x, a, ce, t, gv)
}

// callbackType is the type of the Kelp function that a parameter takes, or
// nil when it takes none.
func callbackType(gv *types.GoValue) *types.Func {
	if gv.Func == nil {
		return nil
	}
	if f, ok := gv.Kelp.(*types.Func); ok {
		return f
	}
	return gv.Func.KelpType()
}

// goArgTyped checks an argument of a Go call whose type is already
// inferred.
func (c *checker) goArgTyped(x *ctx, a syntax.Expr, ce core.Expr, t types.Type, gv *types.GoValue) core.Expr {
	z := types.Zonk(t)
	if types.ContainsError(z) {
		return ce
	}
	if gv.Kelp == nil {
		c.goAnyArg(x, a.Span(), t)
		return ce
	}
	// A Go value is passed as it is where Go could assign it.
	if isGoOpaque(z) && len(types.FreeMetas(z)) == 0 {
		gt, target := goimport.ExactGoType(z), goimport.Exact(gv.Go)
		if gt.Kind != types.GoKelpType && len(types.FreeMetas(types.Zonk(gv.Kelp))) == 0 {
			if types.Equal(z, gv.Kelp) || c.cfg.Go.AssignableTo(gt, target) {
				return ce
			}
			if _, formed := c.goFormed(z); !formed && isGoOpaque(gv.Kelp) {
				c.add(diag.Errorf(codeNotAssignable, a.Span(), "a value of Go type %s cannot be used as %s", gt.String(), target.String()).
					WithNote("expected %s, found %s", c.show(gv.Kelp)[0], c.show(z)[0]))
				return ce
			}
		}
	}
	want := callbackType(gv)
	if want == nil {
		return c.fits(x, a, ce, gv.Kelp, t)
	}
	if conv, ct, ok := c.fromGo(ce, z); ok {
		ce, t = conv, ct
	}
	f := c.expectFunc(a.Span(), t, len(want.Params), "")
	if f == nil {
		return ce
	}
	report := func(err error) {
		if ue, ok := err.(*types.UnifyError); ok && ue.Kind == types.MissingEffect && ue.LabelType != nil {
			d := diag.Errorf(CodeUnhandledEffect, a.Span(), "a function passed to Go may perform only Go, but this one performs %s",
				c.show(ue.LabelType)[0])
			if gv.Func.Error {
				d = diag.Errorf(CodeUnhandledEffect, a.Span(), "a function passed here may perform only Go and Fail<Go.Error>, but this one performs %s",
					c.show(ue.LabelType)[0])
			}
			c.add(d)
			return
		}
		c.mismatch(a.Span(), want, f, err)
	}
	if err := c.subtype(x, want, f, report); err != nil {
		report(err)
		return ce
	}
	return c.coerced(ce, want, f)
}

// goAnyArg checks that values of type t may be passed where Go takes any. A
// type known only later is checked then.
func (c *checker) goAnyArg(x *ctx, span diag.Span, t types.Type) {
	z := types.Zonk(t)
	if isMetaType(z) {
		// An argument of any type is fine until something fixes it.
		x.b.late = append(x.b.late, func() {
			if !isMetaType(t) {
				c.goAnyArg(x, span, t)
			}
		})
		return
	}
	if types.ContainsError(z) {
		return
	}
	if _, ok := goTypeOf(z); ok {
		return
	}
	if h, _ := types.HeadName(z); h == types.GoArray.Name {
		return
	}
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
	c.add(diag.Errorf(codeNotAssignable, span, "%s cannot be passed to a Go parameter of type any", what).
		WithNote("only primitive values and Go values can be passed as any; convert the value first"))
}

func (c *checker) goFieldRead(x *ctx, e *syntax.Select, obj *types.GoObject, recv core.Expr) (core.Expr, types.Type) {
	if obj.Value == nil || obj.Value.Kelp == nil {
		return errExpr(e.Span()), types.ErrorType
	}
	if obj.ViaPtr {
		c.effects(x, e.Span(), c.goRow(nil))
	}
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
