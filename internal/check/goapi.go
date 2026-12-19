package check

import (
	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// goTypeOf maps a Kelp type to the Go type of its values (SPEC.md section
// 9, read backwards). It mirrors goimport.GoTypeOf for the types the
// checker needs: receivers of selectors and arguments whose assignability
// is asked.
func goTypeOf(t types.Type) (types.GoType, bool) {
	t = types.Zonk(t)
	h, args := types.Spine(t)
	con, ok := h.(*types.Con)
	if !ok {
		return types.GoType{}, false
	}
	basic := func(name string) (types.GoType, bool) {
		return types.GoType{Kind: types.GoBasicType, Basic: name}, true
	}
	if pkg, ok := con.Name.GoPackage(); ok && len(args) == 0 {
		return types.GoType{Kind: types.GoNamedType, Pkg: pkg, Name: con.Name.Name}, true
	}
	switch con.Name {
	case types.Int.Name:
		return basic("int32")
	case types.Int64.Name:
		return basic("int64")
	case types.Float.Name:
		return basic("float64")
	case types.String.Name:
		return basic("string")
	case types.Bool.Name:
		return basic("bool")
	case types.GoError.Name:
		return types.GoType{Kind: types.GoNamedType, Name: "error"}, true
	case types.GoBytes.Name:
		return types.GoType{Kind: types.GoSliceType, Elem: &types.GoType{Kind: types.GoBasicType, Basic: "uint8"}}, true
	case types.GoAny.Name:
		return types.GoType{Kind: types.GoAnyType}, true
	case types.GoPtr.Name, types.GoSlice.Name:
		if len(args) != 1 {
			return types.GoType{}, false
		}
		e, ok := goTypeOf(args[0])
		if !ok {
			return types.GoType{}, false
		}
		k := types.GoPointerType
		if con.Name == types.GoSlice.Name {
			k = types.GoSliceType
		}
		return types.GoType{Kind: k, Elem: &e}, true
	case types.GoMap.Name:
		if len(args) != 2 {
			return types.GoType{}, false
		}
		k, ok1 := goTypeOf(args[0])
		v, ok2 := goTypeOf(args[1])
		if !ok1 || !ok2 {
			return types.GoType{}, false
		}
		return types.GoType{Kind: types.GoMapType, Key: &k, Elem: &v}, true
	}
	return types.GoType{}, false
}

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
	return con.Name.Module == types.GoModule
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
		args[i] = c.goArg(x, a, gv)
	}
	c.effects(x, e.Span(), c.goRow(fn))
	res := goResult(fn)
	return &core.GoCall{Info: core.Info{Span: e.Span(), Type: res}, Obj: obj, Recv: recv, Args: args}, res
}

// goArg checks one argument of a Go call against its parameter plan.
func (c *checker) goArg(x *ctx, a syntax.Expr, gv *types.GoValue) core.Expr {
	switch {
	case gv.Kelp == nil:
		ce, t := c.infer(x, a)
		z := types.Zonk(t)
		if types.ContainsError(z) {
			return ce
		}
		if _, isMeta := z.(*types.Meta); isMeta {
			return ce
		}
		if _, ok := goTypeOf(z); !ok && !types.Equal(z, types.Unit) {
			c.add(diag.Errorf(codeNotAssignable, a.Span(), "a value of type %s cannot be passed to a Go parameter of type any", c.show(z)[0]).
				WithNote("only primitive values and Go values can be passed as any; convert the value first"))
		}
		return ce
	case gv.Conv == types.ConvWrapKelpFunc:
		want, ok := gv.Kelp.(*types.Func)
		if !ok {
			return c.check(x, a, gv.Kelp)
		}
		if lam, ok := stripParens(a).(*syntax.Lambda); ok && len(lam.Params) == len(want.Params) {
			ce, _ := c.inferLambda(x, lam, want, &ambOrigin{kind: originCallback, span: a.Span()})
			return ce
		}
		ce, t := c.infer(x, a)
		f := c.expectFunc(a.Span(), t, len(want.Params), "")
		if f == nil {
			return ce
		}
		shape := &types.Func{Params: want.Params, Result: want.Result, Effects: f.Effects}
		if !c.unify(a.Span(), shape, f) {
			return ce
		}
		if err := c.supply.SubRow(f.Effects, want.Effects); err != nil {
			if ue, ok := err.(*types.UnifyError); ok && ue.LabelType != nil {
				c.add(diag.Errorf(CodeUnhandledEffect, a.Span(), "a function passed to Go may perform only Go, but this one performs %s",
					c.show(ue.LabelType)[0]))
			}
		}
		return ce
	case isGoOpaque(gv.Kelp):
		ce, t := c.infer(x, a)
		z := types.Zonk(t)
		if types.ContainsError(z) {
			return ce
		}
		if len(types.FreeMetas(z)) == 0 {
			if gt, ok := goTypeOf(z); ok && isGoOpaque(z) {
				if types.Equal(z, gv.Kelp) || c.cfg.Go.AssignableTo(gt, gv.Go) {
					return ce
				}
				c.add(diag.Errorf(codeNotAssignable, a.Span(), "a value of Go type %s cannot be used as %s",
					gt.String(), gv.Go.String()).
					WithNote("expected %s, found %s", c.show(gv.Kelp)[0], c.show(z)[0]))
				return ce
			}
		}
		c.unify(a.Span(), gv.Kelp, t)
		return ce
	}
	return c.check(x, a, gv.Kelp)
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
