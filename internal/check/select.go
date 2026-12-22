package check

import (
	"kelp/internal/core"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// A selection x.f means a field of a product or a Go field or method,
// depending on the type of x. When that type is not known yet where the
// selection is written (a lambda parameter typed by a later use, a binding
// typed by a later call), the choice is deferred: the selection gets a fresh
// result type and is resolved once the body is checked. "...value" in a
// product and "..." in a pattern wait for a type in the same way. Deferrals
// are resolved in source order and repeatedly, while resolving one reveals
// the type another waits for; one whose type stays unknown is an error.

// deferral is a decision that waits for a type.
type deferral struct {
	t       types.Type
	unknown func() bool
	resolve func()
}

// whenKnown runs f once t is not a bare unknown: at once, or at the end of
// the body.
func (b *body) whenKnown(t types.Type, f func()) {
	if !isMetaType(t) {
		f()
		return
	}
	b.deferred = append(b.deferred, &deferral{t: t, unknown: func() bool { return isMetaType(t) }, resolve: f})
}

// settleDeferred resolves the deferred decisions of a body.
func (c *checker) settleDeferred(b *body) {
	next := func(force bool) bool {
		for i, d := range b.deferred {
			if d == nil {
				continue
			}
			if d.unknown() {
				if !force {
					continue
				}
				// A type known only as the type of integer literals takes the
				// literals' default, so the message can name it.
				if m, ok := types.Resolve(d.t).(*types.Meta); ok && c.isLiteralType(m) {
					m.Ref = types.Int
				}
			}
			b.deferred[i] = nil
			d.resolve()
			return true
		}
		return false
	}
	for next(false) || next(true) {
	}
	b.deferred = nil
}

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
// still too unknown to choose between a field and a Go selector.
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
			if c.isGoNil(x, a.Value) {
				// Its type is that of the parameter.
				d.args, d.argTypes = append(d.args, errExpr(a.Span())), append(d.argTypes, nil)
				continue
			}
			ce, t := c.infer(x, a.Value)
			d.args = append(d.args, ce)
			d.argTypes = append(d.argTypes, t)
		}
	}
	// The placeholder keeps the receiver and arguments in the tree; the
	// resolution replaces it (finishExpr follows c.replaced).
	d.place = &core.Select{Info: core.Info{Span: span, Type: d.result}, Record: recv, Label: sel.Name}
	x.b.deferred = append(x.b.deferred, &deferral{t: rt, unknown: func() bool { return c.selectorUnknown(rt) }, resolve: func() { c.resolveSelect(d) }})
	return d.place, d.result
}

func (c *checker) resolveSelect(d *deferredSel) {
	x := &d.x
	var out core.Expr
	var t types.Type
	if gt, ok := c.goTypeOfValue(d.rt); ok {
		out, t = c.resolveGo(x, d, gt)
	} else {
		fc, ft := c.fieldSelect(x, d.sel, d.recv, d.rt)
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
	e := d.call
	if obj.Func == nil {
		return errExpr(e.Span()), types.ErrorType
	}
	obj = c.instantiateGo(x, obj, d.sel.NameSpan, d.sel.Name)
	fn := obj.Func
	if !c.goArity(e, fn, d.sel.Name) {
		return errExpr(e.Span()), goResult(fn)
	}
	for i := range e.Args {
		if d.argTypes[i] == nil {
			d.args[i] = c.goNil(e.Args[i].Span(), goParam(fn, i).Go)
			continue
		}
		d.args[i] = c.goArgTyped(x, e.Args[i].Value, d.args[i], d.argTypes[i], goParam(fn, i))
		c.coreTypes(obj)
	}
	c.effects(x, e.Span(), c.goRow(fn))
	res := goResult(fn)
	return &core.GoCall{Info: core.Info{Span: e.Span(), Type: res}, Obj: obj, Recv: d.recv, Args: d.args}, res
}

// applyTyped calls a selected function value with arguments that were
// already inferred.
func (c *checker) applyTyped(x *ctx, d *deferredSel, fnCore core.Expr, ft types.Type) (core.Expr, types.Type) {
	if conv, t, ok := c.fromGo(fnCore, ft); ok {
		fnCore, ft = conv, t
	}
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
		if d.argTypes[i] == nil {
			c.infer(x, a.Value)
			continue
		}
		d.args[i] = c.fits(x, a.Value, d.args[i], f.Params[i], d.argTypes[i])
	}
	c.effects(x, e.Span(), f.Effects)
	return &core.Call{Info: core.Info{Span: e.Span(), Type: f.Result}, Fn: fnCore, Args: d.args}, f.Result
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
