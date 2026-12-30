package check

import (
	"strings"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/goimport"
	"kelp/internal/syntax"
	"kelp/internal/types"
	"slices"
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
	return con.Name.Module == types.GoModule || con.Name.IsGoExact()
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
	g := goimport.ExactGoType(types.Zonk(t))
	return g, g.Kind != types.GoKelpType
}

func (c *checker) goEffect() types.Type { return &types.Con{Name: types.GoEffect, Kind: types.KEffect} }

func (c *checker) goRow(fn *types.GoFunc) *types.EffectRow {
	row := &types.EffectRow{}
	if fn == nil || !fn.Pure {
		row.Labels = append(row.Labels, c.goEffect())
	}
	if fn != nil && fn.Error {
		if fail := c.effectOf(types.FailEffect); fail != nil {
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
		d := c.goDiag(err, q.NameSpan).WithNote("%s is the Go package %q", q.Qualifier, g.path)
		if !q.IsUpper() {
			name := strings.ToUpper(q.Name[:1]) + q.Name[1:]
			if _, err := c.cfg.Go.Member(g.path, name); err == nil {
				d = d.WithNote("what a Go package shows to others begins with a capital").
					WithFix("write "+name, diag.TextEdit{Span: q.NameSpan, NewText: name})
			}
		}
		c.add(d)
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
		x.b.callsGo = x.b.callsGo || obj.Kind == types.GoObjVar
		if obj.Kind == types.GoObjVar && !obj.Constant {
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
	x.b.callsGo = true
	ref := goRef{obj: obj, recv: recv}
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
	lam := &core.Lambda{Info: core.Info{Span: span, Type: t}, Params: params, Body: call}
	if c.goRefs == nil {
		c.goRefs = map[*core.Lambda]goRef{}
	}
	c.goRefs[lam] = ref
	return lam, t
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
	obj, recv = c.inPlace(obj, recv)
	c.checkReceiver(obj, recv, e.Fn.Span())
	if obj.Func == nil {
		c.inferArgs(x, e.Args)
		return errExpr(e.Span()), types.ErrorType
	}
	obj = c.instantiateGo(x, obj, e.Fn.Span(), name)
	c.writtenTypeArgs(x, e, obj, name)
	fn := obj.Func
	if !c.goArity(e, fn, name) {
		c.inferArgs(x, e.Args)
		return errExpr(e.Span()), goResult(fn)
	}
	c.useHint(hint, goResult(fn))
	args := make([]core.Expr, len(e.Args))
	for i, a := range e.Args {
		if (fn.PureCopied || fn.PureFresh) && slices.Contains(fn.Slices, i) {
			c.offerSlice(argCall(e, i))
		}
		args[i] = c.goArg(x, a.Value, goParam(fn, i))
		c.coreTypes(obj)
	}
	return c.goCalled(x, e, obj, recv, args)
}

// goCalled finishes a call whose arguments are checked: its requirements
// and its result.
func (c *checker) goCalled(x *ctx, e *syntax.Call, obj *types.GoObject, recv core.Expr, args []core.Expr) (core.Expr, types.Type) {
	x.b.callsGo = true
	_, offered := c.slices.offered[e]
	fresh := obj.Func.PureFresh && (offered || c.slices.read == e)
	if fn := obj.Func; !fn.Pure && (fn.PureCopied || fresh) && c.givesCopies(obj, e, args) {
		o, f := *obj, *fn
		f.Pure = true
		o.Func = &f
		obj = &o
		if offered {
			c.slices.made[e] = &f
		} else if fresh {
			c.slices.pure = e
		}
	} else {
		c.goSlicesKept(x, e)
	}
	c.effects(x, e.Span(), c.goRow(obj.Func))
	res := goResult(obj.Func)
	return &core.GoCall{Info: core.Info{Span: e.Span(), Type: res}, Obj: obj, Recv: recv, Args: args}, res
}

// givesCopies reports whether a call gives a Kelp array, or a slice made for
// it (goSlices), to every slice parameter and has type arguments whose values
// never change, so that nothing the function sees can change
// (GoFunc.PureCopied).
func (c *checker) givesCopies(obj *types.GoObject, e *syntax.Call, args []core.Expr) bool {
	for _, i := range obj.Func.Slices {
		if _, made := c.slices.made[argCall(e, i)]; !made && !isArray(core.TypeOf(args[i])) {
			return false
		}
	}
	for _, t := range obj.TypeArgs {
		h, targs := types.Spine(types.Zonk(t))
		if con, ok := h.(*types.Con); ok && con.Name == types.GoSlice.Name && len(targs) == 1 {
			t = targs[0] // S ~[]E, given as an array
		}
		if !c.unchanging(t) {
			return false
		}
	}
	return true
}

func isArray(t types.Type) bool {
	h, _ := types.HeadName(types.Resolve(t))
	return h == types.Array.Name
}

// unchanging reports whether values of t hold nothing that Go code could
// change: no Go value but numbers, and no function.
func (c *checker) unchanging(t types.Type) bool {
	return c.changeable(t, func(t types.Type) bool {
		con, ok := t.(*types.Con)
		return ok && (con.Name == types.GoInt.Name || con.Name == types.GoUInt.Name || con.Name == types.GoComplex.Name)
	}) == nil
}

// changeable returns the first part of a value of type t, private fields
// included, that Go code might change: a Go value, a function, which can hold
// one, or a value of a type that is not known. It is nil when there is none.
// Parts that allowed accepts do not count.
func (c *checker) changeable(t types.Type, allowed func(types.Type) bool) types.Type {
	seen := map[types.QName]bool{}
	var part func(types.Type) types.Type
	first := func(ts []types.Type) types.Type {
		for _, t := range ts {
			if p := part(t); p != nil {
				return p
			}
		}
		return nil
	}
	part = func(t types.Type) types.Type {
		t = types.Zonk(t)
		if allowed(t) {
			return nil
		}
		switch t := t.(type) {
		case *types.Tuple:
			return first(t.Elems)
		case *types.Record:
			for _, f := range t.Fields {
				if p := part(f.Type); p != nil {
					return p
				}
			}
			return nil
		case *types.Con, *types.App:
			h, args := types.Spine(t)
			con, ok := h.(*types.Con)
			if !ok || isGoOpaque(con) {
				return t
			}
			if p := first(args); p != nil {
				return p
			}
			if seen[con.Name] {
				return nil
			}
			seen[con.Name] = true
			d := c.dataOf(con.Name)
			if d == nil {
				return t
			}
			for _, ct := range d.Ctors {
				for _, f := range ct.Fields {
					// The arguments were looked at above.
					if p := part(types.Subst(f, unitVars(f))); p != nil {
						return p
					}
				}
			}
			return nil
		}
		return t
	}
	return part(t)
}

// unitVars maps the variables of a type to ().
func unitVars(t types.Type) map[*types.Var]types.Type {
	out := map[*types.Var]types.Type{}
	for _, v := range types.FreeVars(t) {
		out[v] = types.Unit
	}
	return out
}

// checkReceiver refuses a method that may change the struct it is called on
// when that is held by value: it would change a copy that is thrown away.
func (c *checker) checkReceiver(obj *types.GoObject, recv core.Expr, span diag.Span) {
	if !obj.MayWrite || !obj.PtrRecv || recv == nil {
		return
	}
	name := "value"
	if l, ok := recv.(*core.Local); ok {
		name = l.Var.Name
	}
	c.add(diag.Errorf(codeWritesValue, span, "%s may change the struct it is called on, and this one is held by value: the change would be made to a copy and lost", obj.Name).
		WithNote("hold it by pointer: `pointer = Go.ptr(%s)`, then `pointer.%s(...)`, and `Go.deref(pointer)` to have it by value again", name, obj.Name).
		WithNote("if the method changes nothing, say so in kelp.facts with read-only"))
}

// inPlace makes pointer.Field.Method() call a method declared on the pointer
// on the field itself, as in Go, and not on a copy of it.
func (c *checker) inPlace(obj *types.GoObject, recv core.Expr) (*types.GoObject, core.Expr) {
	if !obj.PtrRecv {
		return obj, recv
	}
	r, ok := recv.(*core.GoRead)
	if !ok || r.Recv == nil || !r.Obj.ViaPtr || r.Obj.Addr {
		return obj, recv
	}
	read, field, method := *r, *r.Obj, *obj
	field.Addr, method.PtrRecv = true, false
	read.Obj = &field
	return &method, &read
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
	if ce, ok := c.goRecordInterface(x, a, gv.Kelp); ok {
		return ce
	}
	switch stripParens(a).(type) {
	case *syntax.If, *syntax.Match, *syntax.Block:
		if gv.Kelp != nil && gv.Func == nil && gv.Conv == types.ConvAssert && isGoOpaque(gv.Kelp) {
			// Each branch is an argument of its own, which may be Go.nil. An
			// array is not: the copy is made outside the branches.
			plan, inner := *gv, *x
			plan.Elem = nil
			inner.goPlan, inner.goResult = &plan, gv.Kelp
			return c.check(&inner, a, gv.Kelp)
		}
	}
	if want := callbackType(gv); want != nil {
		if lam, ok := stripParens(a).(*syntax.Lambda); ok && (len(lam.Params) == len(want.Params) || leavesContext(want, len(lam.Params))) {
			return c.goLambda(x, lam, want, gv)
		}
	} else if gv.Kelp != nil && !isGoOpaque(gv.Kelp) && gv.Elem == nil {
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
	if gv.Elem != nil && isArray(z) {
		return c.goArrayArg(x, a, ce, z, gv)
	}
	if isChan(gv.Kelp) && isChan(z) && len(types.FreeMetas(z)) > 0 {
		// "c = Chan.make(1)" whose elements only this call fixes: a channel
		// may be passed as either of its sides.
		_, want := types.Spine(types.Zonk(gv.Kelp))
		_, have := types.Spine(z)
		if err := c.supply.Unify(want[0], have[0]); err != nil {
			c.mismatch(a.Span(), gv.Kelp, t, err)
			return ce
		}
		return c.goArgTyped(x, a, ce, t, gv)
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
	if f, g := c.goFunction(ce); f != nil && c.cfg.Go.AssignableTo(g, goimport.Exact(gv.Go)) {
		return f
	}
	if conv, ct, ok := c.fromGo(ce, z); ok {
		ce, t = conv, ct
	}
	short := *want
	if f, ok := types.Resolve(t).(*types.Func); ok && leavesContext(want, len(f.Params)) {
		short.Params = want.Params[1:]
	}
	f := c.expectFunc(a.Span(), t, len(short.Params), "")
	if f == nil {
		return ce
	}
	c.handedOver(x, a.Span(), gv, rowOf(f), nil)
	short.Effects = f.Effects
	return c.withContext(c.fits(x, a, ce, &short, f), &short, want)
}

// goArrayArg checks a Kelp array given to a slice parameter: the call gets a
// copy, which is right only when the function does not write to it.
func (c *checker) goArrayArg(x *ctx, a syntax.Expr, ce core.Expr, t types.Type, gv *types.GoValue) core.Expr {
	if !gv.ReadOnly {
		c.add(diag.Errorf(codeWritesArray, a.Span(), "a Kelp array cannot be passed here: the Go function may write to the slice or keep it, and would have a copy that nobody else sees").
			WithNote("make the slice with Go.arrayToSlice, keep it, and read it back with Go.sliceToArray").
			WithNote("if the function does not write to it, say so in kelp.facts with read-only"))
		return ce
	}
	_, args := types.Spine(t)
	if isMetaType(gv.Kelp) {
		if g, err := goimport.ExactType(goimport.Slice(gv.Elem.Go)); err == nil {
			_ = c.supply.Unify(gv.Kelp, g)
		}
	}
	if gv.Elem.Kelp == nil {
		c.goAnyArg(x, a.Span(), args[0])
		return ce
	}
	return c.fits(x, a, ce, types.Apply(types.Array, gv.Elem.Kelp), t)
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

// goLambda checks a function written where Go takes one, as want. What it
// performs is worked out from its body, so that only one that requires Async
// opens a scope for each call.
func (c *checker) goLambda(x *ctx, lam *syntax.Lambda, want *types.Func, gv *types.GoValue) core.Expr {
	own := &types.Func{Params: want.Params[len(want.Params)-len(lam.Params):], Result: want.Result, Effects: c.rowMeta()}
	origin := &ambOrigin{kind: originCallback, span: lam.Span()}
	ce, _ := c.inferLambda(x, lam, own, origin)
	c.handedOver(x, lam.Span(), gv, own.Effects, origin)
	return c.withContext(ce, own, want)
}

// leavesContext reports whether a function of n parameters may stand where
// Go calls one as want, because it only leaves out a context that comes
// first. The scope of the call is tied to that context all the same, and a Go
// function that takes one first has it left out already.
func leavesContext(want *types.Func, n int) bool {
	if len(want.Params) != n+1 {
		return false
	}
	con, ok := types.Resolve(want.Params[0]).(*types.Con)
	return ok && con.Name == types.GoQName("context", "Context")
}

// withContext gives a function of type have the leading context parameter
// that want has, if it left it out.
func (c *checker) withContext(ce core.Expr, have, want *types.Func) core.Expr {
	if len(have.Params) == len(want.Params) {
		return ce
	}
	span := core.SpanOf(ce)
	var lets []core.Stmt
	call := &core.Call{Info: core.Info{Span: span, Type: have.Result}, Fn: c.letVar(&lets, "f", ce)}
	lam := &core.Lambda{Info: core.Info{Span: span, Type: &types.Func{Params: want.Params, Result: have.Result, Effects: have.Effects}}, Body: call}
	for i, t := range want.Params {
		v := c.freshVar("a", t)
		lam.Params = append(lam.Params, v)
		if i > 0 {
			call.Args = append(call.Args, &core.Local{Info: core.Info{Span: span, Type: t}, Var: v})
		}
	}
	return &core.Block{Info: lam.Info, Stmts: lets, Result: lam}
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
	if obj.ViaPtr {
		c.effects(x, e.Span(), c.goRow(nil))
	}
	t := obj.Value.Kelp
	return &core.GoRead{Info: core.Info{Span: e.Span(), Type: t}, Obj: obj, Recv: recv}, t
}

// goMethodValue is a method selected but not called: the receiver is
// evaluated now and the method becomes a function value.
func (c *checker) goMethodValue(x *ctx, e *syntax.Select, obj *types.GoObject, recv core.Expr) (core.Expr, types.Type) {
	obj, recv = c.inPlace(obj, recv)
	c.checkReceiver(obj, recv, e.Span())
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
