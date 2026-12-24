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
// are resolved in source order and repeatedly, while resolving one or solving
// a row reveals the type another waits for; one whose type stays unknown is an
// error.

// deferral is a decision that waits for a type.
type deferral struct {
	t       types.Type
	unknown func() bool
	resolve func()
	// noType is set for one that waits for no type, only for the end of the
	// body. It is resolved before anything is defaulted.
	noType bool
}

// whenKnown runs f once t is not a bare unknown: at once, or at the end of
// the body.
func (b *body) whenKnown(t types.Type, f func()) {
	if !unknownYet(t) {
		f()
		return
	}
	b.deferred = append(b.deferred, &deferral{t: t, unknown: func() bool { return unknownYet(t) }, resolve: f})
}

// settleKnown resolves the deferred decisions of a body whose types are known
// and passes effects on, until neither reveals more.
func (c *checker) settleKnown(b *body) {
	for n := 0; c.again(b, n); n++ {
		binds, resolved := c.supply.Binds(), false
		for i := 0; i < len(b.deferred); i++ {
			if d := b.deferred[i]; d != nil && !d.noType && !d.unknown() {
				b.deferred[i], resolved = nil, true
				d.resolve()
			}
		}
		c.supply.Retry()
		c.retryRows(b)
		if !resolved && c.supply.Binds() == binds {
			return
		}
	}
}

// force resolves the first deferred decision that is left, of those that wait
// for no type or of the others, and reports whether there was one.
func (c *checker) force(b *body, noType bool) bool {
	for i, d := range b.deferred {
		if d == nil || d.noType != noType {
			continue
		}
		// A type known only as the type of literals takes their default, also
		// inside another: the pair that a generic Go function makes of ("k", 5).
		if !noType {
			for _, m := range types.FreeMetas(d.t) {
				if t := c.literalDefault(m); t != nil {
					m.Ref = t
				}
			}
		}
		b.deferred[i] = nil
		d.resolve()
		return true
	}
	return false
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
	return unknownYet(h)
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
	unknown := func() bool { return c.selectorUnknown(rt) }
	if d.isDot() {
		unknown = func() bool { return c.dotUnknown(rt, sel.Name) }
	}
	x.b.deferred = append(x.b.deferred, &deferral{t: rt, unknown: unknown, resolve: func() { c.resolveSelect(d) }})
	return d.place, d.result
}

// isDot reports whether the selection is a call x.f(y), and not (x.f)(y).
func (d *deferredSel) isDot() bool {
	if d.call == nil {
		return false
	}
	_, ok := d.call.Fn.(*syntax.Select)
	return ok
}

// resolveDot is resolveSelect for a call of what is no field; ok is false for
// one.
func (c *checker) resolveDot(d *deferredSel) (core.Expr, types.Type, bool) {
	if !d.isDot() {
		return nil, nil, false
	}
	if c.dotUnknown(d.rt, d.sel.Name) {
		if !types.ContainsError(d.rt) {
			c.unknownSubject(&d.x, d.sel)
			setErrors([]types.Type{d.rt}) // once for the value
		}
		return errExpr(d.call.Span()), types.ErrorType, true
	}
	args := make([]inferred, len(d.args))
	for i, a := range d.args {
		args[i] = inferred{a, d.argTypes[i]}
	}
	return c.dotCall(&d.x, d.call, d.sel, inferred{d.recv, d.rt}, args)
}

func (c *checker) resolveSelect(d *deferredSel) {
	x := &d.x
	out, t, ok := c.resolveDot(d)
	if ok {
		// It is an ordinary call.
	} else if gt, ok := c.goTypeOfValue(d.rt); ok {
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
	} else {
		setErrors([]types.Type{d.result}) // reported: nothing follows from it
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
	obj, d.recv = c.inPlace(obj, d.recv)
	c.checkReceiver(obj, d.recv, d.sel.Span())
	obj = c.instantiateGo(x, obj, d.sel.NameSpan, d.sel.Name)
	c.writtenTypeArgs(x, e, obj, d.sel.Name)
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
	return c.goCalled(x, e, obj, d.recv, d.args)
}

// applyTyped calls a selected function value with arguments that were
// already inferred.
func (c *checker) applyTyped(x *ctx, d *deferredSel, fnCore core.Expr, ft types.Type) (core.Expr, types.Type) {
	if conv, t, ok := c.fromGo(fnCore, ft); ok {
		fnCore, ft = conv, t
	}
	e := d.call
	c.noTypeArgs(e)
	f := c.expectFunc(e.Fn.Span(), ft, len(e.Args), d.sel.Name)
	if f == nil {
		return errExpr(e.Span()), types.ErrorType
	}
	if len(f.Params) != len(e.Args) {
		c.arityError(e, d.sel.Name, len(f.Params))
		return errExpr(e.Span()), f.Result
	}
	defer c.openPlaces(x.b, e.Span(), f.Params, f.Result, d.sel.Name)()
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
