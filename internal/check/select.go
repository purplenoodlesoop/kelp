package check

import (
	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// A selection x.f means a record field or a Go field or method, depending
// on the type of x. When that type is not known yet where the selection is
// written (a lambda parameter typed by a later use, a binding typed by a
// later call), the choice is deferred: the selection gets a fresh result
// type and is resolved once the body is checked, in source order and
// repeatedly while resolving one selection reveals the receiver of another
// (SPEC.md section 12, "Checker changes"). A receiver that stays unknown is
// a record, the only reading that needs nothing more.

// deferredSel is a selection, possibly called, whose receiver type was not
// known when it was checked.
type deferredSel struct {
	x        ctx
	sel      *syntax.Select
	call     *syntax.Call // nil for a selection that is not called
	recv     core.Expr
	rt       types.Type
	args     []core.Expr
	argTypes []types.Type
	result   types.Type
	place    core.Expr // the placeholder in the elaborated tree
}

// selectorUnknown reports whether the type of a selection's receiver is
// still too unknown to choose between a record field and a Go selector.
func (c *checker) selectorUnknown(rt types.Type) bool {
	z := types.Zonk(rt)
	if isGoOpaque(z) {
		return len(types.FreeMetas(z)) > 0
	}
	h, _ := types.Spine(z)
	_, isMeta := h.(*types.Meta)
	return isMeta
}

func (c *checker) deferSelect(x *ctx, sel *syntax.Select, call *syntax.Call, recv core.Expr, rt types.Type) (core.Expr, types.Type) {
	d := &deferredSel{x: *x, sel: sel, call: call, recv: recv, rt: rt, result: c.meta()}
	span := sel.Span()
	if call != nil {
		span = call.Span()
		for _, a := range call.Args {
			ce, t := c.infer(x, a)
			d.args = append(d.args, ce)
			d.argTypes = append(d.argTypes, t)
		}
	}
	// The placeholder keeps the receiver and arguments in the tree; the
	// resolution replaces it (finishExpr follows c.replaced).
	d.place = &core.Select{Info: core.Info{Span: span, Type: d.result}, Record: recv, Label: sel.Name}
	x.b.deferred = append(x.b.deferred, d)
	return d.place, d.result
}

// settleSelects resolves the deferred selections of a body.
func (c *checker) settleSelects(b *body) {
	for progress := true; progress; {
		progress = false
		for i := 0; i < len(b.deferred); i++ {
			d := b.deferred[i]
			if d == nil || c.selectorUnknown(d.rt) {
				continue
			}
			c.resolveSelect(d)
			b.deferred[i] = nil
			progress = true
		}
	}
	for i, d := range b.deferred {
		if d == nil {
			continue
		}
		// A receiver known only as the type of integer literals takes the
		// literals' default, so the diagnostic names Int rather than a
		// missing Num instance for a record.
		if m, ok := types.Resolve(d.rt).(*types.Meta); ok && c.isLiteralType(m) {
			m.Ref = types.Int
		}
		c.resolveSelect(d)
		b.deferred[i] = nil
	}
	b.deferred = nil
}

func (c *checker) resolveSelect(d *deferredSel) {
	x := &d.x
	var out core.Expr
	var t types.Type
	if gt, ok := c.goTypeOfValue(d.rt); ok {
		out, t = c.resolveGo(x, d, gt)
	} else {
		fc, ft := c.recordSelect(x, d.sel, d.recv, d.rt)
		out, t = fc, ft
		if d.call != nil {
			out, t = c.applyTyped(x, d, fc, ft)
		}
	}
	if t != nil && !types.IsError(t) {
		c.unify(d.place.(*core.Select).Span, d.result, t)
	}
	c.replaced[d.place] = out
}

func (c *checker) resolveGo(x *ctx, d *deferredSel, gt types.GoType) (core.Expr, types.Type) {
	obj := c.goSelector(gt, d.sel)
	if obj == nil {
		return errExpr(d.place.(*core.Select).Span), types.ErrorType
	}
	if d.call == nil {
		if obj.Kind == types.GoObjMethod {
			return c.goMethodValue(x, d.sel, obj, d.recv)
		}
		return c.goFieldRead(x, d.sel, obj, d.recv)
	}
	if obj.Kind != types.GoObjMethod {
		fc, ft := c.goFieldRead(x, d.sel, obj, d.recv)
		return c.applyTyped(x, d, fc, ft)
	}
	fn := obj.Func
	e := d.call
	if fn == nil {
		return errExpr(e.Span()), types.ErrorType
	}
	n := len(fn.Params)
	if len(e.Args) < n || (fn.Variadic == nil && len(e.Args) > n) {
		if fn.Variadic != nil {
			c.errorf(CodeArityMismatch, e.Span(), "%s takes at least %d argument%s, but %d %s given", d.sel.Name, n, plural(n), len(e.Args), isAre(len(e.Args)))
		} else {
			c.arityError(e, d.sel.Name, n)
		}
		return errExpr(e.Span()), goResult(fn)
	}
	for i := range e.Args {
		gv := fn.Variadic
		if i < n {
			gv = &fn.Params[i]
		}
		c.goArgTyped(x, e.Args[i].Span(), d.argTypes[i], gv)
	}
	c.effects(x, e.Span(), c.goRow(fn))
	res := goResult(fn)
	return &core.GoCall{Info: core.Info{Span: e.Span(), Type: res}, Obj: obj, Recv: d.recv, Args: d.args}, res
}

// applyTyped calls a selected function value with arguments that were
// already inferred.
func (c *checker) applyTyped(x *ctx, d *deferredSel, fnCore core.Expr, ft types.Type) (core.Expr, types.Type) {
	e := d.call
	f := c.expectFunc(e.Fn.Span(), ft, len(e.Args), d.sel.Name)
	if f == nil {
		return errExpr(e.Span()), types.ErrorType
	}
	if len(f.Params) != len(e.Args) {
		c.arityError(e, d.sel.Name, len(f.Params))
		return errExpr(e.Span()), f.Result
	}
	for i, a := range e.Args {
		c.unify(a.Span(), f.Params[i], d.argTypes[i])
	}
	c.effects(x, e.Span(), f.Effects)
	return &core.Call{Info: core.Info{Span: e.Span(), Type: f.Result}, Fn: fnCore, Args: d.args}, f.Result
}

// goArgTyped checks an already inferred argument of a Go call against its
// parameter plan (the counterpart of goArg for deferred calls).
func (c *checker) goArgTyped(x *ctx, span diag.Span, t types.Type, gv *types.GoValue) {
	z := types.Zonk(t)
	if types.ContainsError(z) {
		return
	}
	switch {
	case gv.Kelp == nil:
		if _, isMeta := z.(*types.Meta); isMeta {
			return
		}
		if _, ok := goTypeOf(z); !ok && !types.Equal(z, types.Unit) {
			c.add(diag.Errorf(codeNotAssignable, span, "a value of type %s cannot be passed to a Go parameter of type any", c.show(z)[0]).
				WithNote("only primitive values and Go values can be passed as any; convert the value first"))
		}
	case gv.Conv == types.ConvWrapKelpFunc:
		want, ok := gv.Kelp.(*types.Func)
		if !ok {
			c.unify(span, gv.Kelp, t)
			return
		}
		f := c.expectFunc(span, t, len(want.Params), "")
		if f == nil {
			return
		}
		if !c.unify(span, &types.Func{Params: want.Params, Result: want.Result, Effects: f.Effects}, f) {
			return
		}
		if err := c.supply.SubRow(f.Effects, want.Effects); err != nil {
			if ue, ok := err.(*types.UnifyError); ok && ue.LabelType != nil {
				c.add(diag.Errorf(CodeUnhandledEffect, span, "a function passed to Go may perform only Go, but this one performs %s",
					c.show(ue.LabelType)[0]))
			}
		}
	case isGoOpaque(gv.Kelp) && len(types.FreeMetas(z)) == 0 && isGoOpaque(z):
		if gt, ok := goTypeOf(z); ok && !types.Equal(z, gv.Kelp) && !c.cfg.Go.AssignableTo(gt, gv.Go) {
			c.add(diag.Errorf(codeNotAssignable, span, "a value of Go type %s cannot be used as %s", gt.String(), gv.Go.String()).
				WithNote("expected %s, found %s", c.show(gv.Kelp)[0], c.show(z)[0]))
		}
	default:
		c.unify(span, gv.Kelp, t)
	}
}

// isLiteralType reports whether m is the type of an integer literal.
func (c *checker) isLiteralType(m *types.Meta) bool {
	for call := range c.litCalls {
		if types.Resolve(call.Type) == types.Type(m) {
			return true
		}
	}
	return false
}
