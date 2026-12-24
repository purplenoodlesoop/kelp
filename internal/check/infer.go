package check

import (
	"slices"
	"strings"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// level is the let-level of every meta created while checking a
// top-level item; generalization quantifies metas above level 0.
const level = 1

// body is the state shared by one top-level item being checked (a
// function, a constant, an instance method, a class default).
type body struct {
	owner    *topDef
	wanted   []*wanted
	pending  []*pendingRow
	deferred []*deferral
	handlers []*handledEffect
	dups     []*dupHandlers
	places   []*place
	eachUses []eachUse
	declared *types.EffectRow // the requirements of the definition
	last     []func()         // run when no type will be learned any more, before constraints are solved
	late     []func()         // run when every type of the body is known
	// unknownRows are the effects of functions whose type was not known where
	// they were called.
	unknownRows []types.Type
	// calls and lambdas are for messages about effects (second.go): what the
	// body performs and handles, and the values that have a name.
	calls  []*effectCall
	tuples []writtenTuple
	// gs are the constraints of the declaration, and given those with their
	// superclasses (givensIn).
	gs, given []given
	values    map[*core.Var]diag.Span
	seconds   []diag.Span // reported already
}

// writtenTuple is a tuple as the body writes it, for messages.
type writtenTuple struct {
	e *syntax.Tuple
	t *types.Tuple
}

// wanted is a class constraint to be solved; the dictionary goes to slot.
type wanted struct {
	c        types.Constraint
	slot     *core.Dict
	span     diag.Span
	optional bool
	literal  bool // the Num constraint of an integer literal
}

// dropWanted forgets the constraints whose dictionaries go into dicts.
func (b *body) dropWanted(dicts []core.Dict) {
	b.wanted = slices.DeleteFunc(b.wanted, func(w *wanted) bool {
		for i := range dicts {
			if w.slot == &dicts[i] {
				return true
			}
		}
		return false
	})
}

// env is the lexical scope of local variables.
type env struct {
	parent *env
	name   string
	v      *core.Var
	span   diag.Span
}

func (e *env) find(name string) *env {
	for ; e != nil; e = e.parent {
		if e.name == name {
			return e
		}
	}
	return nil
}

func (e *env) lookup(name string) *core.Var {
	if f := e.find(name); f != nil {
		return f.v
	}
	return nil
}

func (e *env) bind(name string, v *core.Var, span diag.Span) *env {
	return &env{parent: e, name: name, v: v, span: span}
}

// clauseCtx is the innermost handler clause, the target of abort.
type clauseCtx struct {
	id     int
	result types.Type
}

// ctx is the context of an expression: its body, local scope, ambient
// effect row (what the enclosing function may perform) and handler clause.
type ctx struct {
	b      *body
	tvs    *tvScope // type variables of the enclosing declaration
	env    *env
	amb    *types.EffectRow
	origin *ambOrigin
	clause *clauseCtx
	// lambdaInClause is set inside a lambda written in an operation arm,
	// where abort is not allowed (SPEC.md section 7).
	lambdaInClause bool
	// afterWith is set in the rest of a block after a step "with".
	afterWith bool
	// goResult is the result type of the function given to Go whose body
	// this is, where Go.nil may be returned.
	goResult types.Type
	// goPlan is set while the branches of an argument of a Go call are
	// checked: each is checked as the argument (goArg).
	goPlan *types.GoValue
}

type originKind uint8

const (
	originInferred originKind = iota
	originSig
	originValue
	originMethod
	originExpected
	originCallback
	originGuard
)

// ambOrigin says where an ambient row comes from, for diagnostics.
type ambOrigin struct {
	kind originKind
	name string
	span diag.Span
	fn   *syntax.FuncDecl // the declaration, for fixes
	with bool             // the rest of a block after "with"
	// performed collects the effects in the body of a lambda passed to Go,
	// and callback is that lambda where they become requirements of the
	// function that passes it.
	performed []performed
	callback  *ambOrigin
}

func (b *body) want(k types.Constraint, slot *core.Dict, span diag.Span) {
	b.wanted = append(b.wanted, &wanted{c: k, slot: slot, span: span})
}

func (c *checker) meta() *types.Meta { return c.supply.Meta(types.KStar, level) }

func (c *checker) rowMeta() *types.EffectRow {
	return &types.EffectRow{Tail: c.supply.Meta(types.KEffectRow, level)}
}

// unify reports a mismatch at span and returns false on failure.
func (c *checker) unify(span diag.Span, expected, found types.Type) bool {
	c.at = span
	if err := c.supply.Unify(expected, found); err != nil {
		c.mismatch(span, expected, found, err)
		return false
	}
	return true
}

func errExpr(span diag.Span) core.Expr {
	return &core.Lit{Info: core.Info{Span: span, Type: types.ErrorType}, Kind: core.LitUnit}
}

func unitLit(span diag.Span) *core.Lit {
	return &core.Lit{Info: core.Info{Span: span, Type: types.Unit}, Kind: core.LitUnit}
}

// openRow gives the closed effect row of an instantiated function type a
// fresh tail: a function that performs fewer effects can be used where
// more are allowed.
func (c *checker) openRow(t types.Type) types.Type {
	f, ok := types.Resolve(t).(*types.Func)
	if !ok || f.Effects == nil {
		return t
	}
	labels, tail := flatRow(f.Effects)
	if tail != nil {
		return t
	}
	return &types.Func{Params: f.Params, Result: f.Result,
		Effects: &types.EffectRow{Labels: labels, Tail: c.supply.Meta(types.KEffectRow, level)}}
}

func flatRow(r *types.EffectRow) ([]types.Type, types.Type) {
	z := types.ZonkRow(r)
	return z.Labels, z.Tail
}

func stripParens(e syntax.Expr) syntax.Expr {
	for {
		p, ok := e.(*syntax.Paren)
		if !ok {
			return e
		}
		e = p.Inner
	}
}

// check checks e against an expected type, pushing the expectation into
// branches so that errors land on the smallest expression.
func (c *checker) check(x *ctx, e syntax.Expr, want types.Type) core.Expr {
	if done, ok := c.ready[e]; ok {
		return c.fits(x, e, done.core, want, done.t)
	}
	switch e := e.(type) {
	case *syntax.Paren:
		return c.check(x, e.Inner, want)
	case *syntax.Block:
		return c.inferBlock(x, e, want)
	case *syntax.If:
		ce, _ := c.inferIf(x, e, want)
		return ce
	case *syntax.Match:
		ce, _ := c.inferMatch(x, e, want)
		return ce
	}
	if x.goPlan != nil && want == x.goResult {
		leaf := *x
		leaf.goPlan, leaf.goResult = nil, nil
		return c.goArg(&leaf, e, x.goPlan)
	}
	if ce, ok := c.goRecordInterface(x, e, want); ok {
		return ce
	}
	switch e := e.(type) {
	case *syntax.Ident:
		if nilled, ok := c.goNilResult(x, e, want); ok {
			return nilled
		}
	case *syntax.Call:
		if c.resultSwapped(e, want) {
			return errExpr(e.Span())
		}
	case *syntax.Tuple:
		if t, ok := types.Resolve(want).(*types.Tuple); ok && (want == x.goResult || c.convertsInside(want)) && len(t.Elems) == len(e.Elems) {
			elems := make([]core.Expr, len(e.Elems))
			for i, el := range e.Elems {
				elems[i] = c.check(x, el, t.Elems[i])
			}
			return &core.Tuple{Info: core.Info{Span: e.Span(), Type: t}, Elems: elems}
		}
	case *syntax.Array:
		if h, args := types.Spine(types.Resolve(want)); len(args) == 1 && c.convertsInside(args[0]) {
			if con, ok := h.(*types.Con); ok && con.Name == types.Array.Name {
				elems := make([]core.Expr, len(e.Elems))
				for i, el := range e.Elems {
					elems[i] = c.check(x, el, args[0])
				}
				return &core.Array{Info: core.Info{Span: e.Span(), Type: want}, Elems: elems}
			}
		}
	case *syntax.Lambda:
		if e.With {
			if f := c.withFits(e, want); f != nil {
				ce, _ := c.inferLambda(x, e, f, &ambOrigin{kind: originInferred})
				return ce
			}
		}
		if g, ok := c.goFormed(want); ok && g.Kind != types.GoArrayType {
			if t, p, ok := c.kelpForm(g, false); ok {
				if f, ok := t.(*types.Func); ok && (len(f.Params) == len(e.Params) || leavesContext(f, len(e.Params))) {
					ce := c.goLambda(x, e, f, &p)
					return &core.GoBuild{Info: core.Info{Span: e.Span(), Type: want}, Kind: core.GoConvert, Go: g, Base: ce, Plan: p, ToGo: true}
				}
			}
		}
		if f, ok := types.Resolve(want).(*types.Func); ok && len(f.Params) == len(e.Params) {
			origin := &ambOrigin{kind: originExpected, span: e.Span(), with: e.With}
			if x.origin != nil && x.origin.kind == originCallback {
				origin = x.origin
			}
			ce, _ := c.inferLambda(x, e, f, origin)
			return ce
		} else if ok && len(f.Params) == 1 && len(e.Params) > 1 {
			if t, ok := types.Resolve(f.Params[0]).(*types.Tuple); ok && len(t.Elems) == len(e.Params) {
				first, last := e.Params[0].Span(), e.Params[len(e.Params)-1].Span()
				d := diag.Errorf(CodeTypeMismatch, first.Join(last), "the function gets one tuple here, not %d arguments", len(e.Params)).
					WithNote("a tuple is taken apart by a pattern with parentheses of its own: `((a, b)) -> ...`")
				if e.Params[0].Type == nil {
					d = d.WithFix("take the tuple apart",
						diag.TextEdit{Span: diag.Span{File: first.File, Start: first.Start, End: first.Start}, NewText: "("},
						diag.TextEdit{Span: diag.Span{File: last.File, Start: last.End, End: last.End}, NewText: ")"})
				}
				c.add(d)
				ce, _ := c.inferLambda(x, e, &types.Func{Params: t.Elems, Effects: f.Effects, Result: f.Result}, &ambOrigin{kind: originExpected, span: e.Span()})
				return ce
			}
		}
	}
	if class, what, ok := literalClass(e); ok && c.classByName(class) != nil && !c.numericType(want, class) {
		d := diag.Errorf(CodeTypeMismatch, e.Span(), "type mismatch: expected %s, found %s", c.show(want)[0], what)
		if h, args := types.Spine(types.Zonk(want)); len(args) == 1 && c.numericType(args[0], class) {
			if con, ok := h.(*types.Con); ok && con.Name == types.Array.Name {
				d = d.WithNote("one element is an array, too: [x]").
					WithFix("write an array", c.insert(e.Span().Start, "["), c.insert(e.Span().End, "]"))
			} else if ok && con.Name.Module == types.PreludeModule && con.Name.Name == "Option" {
				d = d.WithNote("a value that is there is Some(value)").
					WithFix("write Some", c.insert(e.Span().Start, "Some("), c.insert(e.Span().End, ")"))
			}
		}
		if con, ok := types.Resolve(want).(*types.Con); ok && con.Name == types.String.Name {
			d = d.WithNote("a number is put into a text: \"n is ${n}\"").
				WithFix("write a string", c.insert(e.Span().Start, "\""), c.insert(e.Span().End, "\""))
		}
		if d.Fix == nil {
			d = d.WithNote("%s", literalNote(class))
		}
		if con, ok := types.Resolve(want).(*types.Con); ok && con.Name == types.Int.Name {
			d = d.WithNote("numbers never convert by themselves; with an Int n it is Float.fromInt(n) * 1.5%s", c.importNote("Float"))
		}
		c.add(d)
		ce, _ := c.infer(x, e)
		return ce
	}
	ce, got := c.hinted(x, e, want)
	return c.fits(x, e, ce, want, got)
}

func (c *checker) infer(x *ctx, e syntax.Expr) (core.Expr, types.Type) {
	if done, ok := c.ready[e]; ok {
		return done.core, done.t
	}
	switch e := e.(type) {
	case *syntax.IntLit:
		return c.intLit(x, e.Span(), e.Value, e.Neg)
	case *syntax.FloatLit:
		return c.floatLit(x, e.Span(), e.Text, e.Neg)
	case *syntax.StringLit:
		return &core.Lit{Info: core.Info{Span: e.Span(), Type: types.String}, Kind: core.LitString, Str: e.Value}, types.String
	case *syntax.CharLit:
		return charLit(e.Span(), e.Value), types.Char
	case *syntax.InterpString:
		return c.interpolate(x, e)
	case *syntax.BoolLit:
		return &core.Lit{Info: core.Info{Span: e.Span(), Type: types.Bool}, Kind: core.LitBool, Bool: e.Value}, types.Bool
	case *syntax.UnitLit:
		return unitLit(e.Span()), types.Unit
	case *syntax.Ident:
		return c.inferIdent(x, e)
	case *syntax.Call:
		return c.inferCall(x, e)
	case *syntax.Lambda:
		return c.inferLambda(x, e, nil, nil)
	case *syntax.Block:
		ce := c.inferBlock(x, e, nil)
		return ce, core.TypeOf(ce)
	case *syntax.If:
		return c.inferIf(x, e, nil)
	case *syntax.Match:
		return c.inferMatch(x, e, nil)
	case *syntax.RecordLit:
		return c.inferRecord(x, e)
	case *syntax.Select:
		return c.inferSelect(x, e)
	case *syntax.Tuple:
		elems := make([]core.Expr, len(e.Elems))
		ts := make([]types.Type, len(e.Elems))
		for i, el := range e.Elems {
			elems[i], ts[i] = c.infer(x, el)
		}
		t := &types.Tuple{Elems: ts}
		x.b.tuples = append(x.b.tuples, writtenTuple{e, t})
		return &core.Tuple{Info: core.Info{Span: e.Span(), Type: t}, Elems: elems}, t
	case *syntax.Array:
		elem := types.Type(c.meta())
		elems := make([]core.Expr, len(e.Elems))
		for i, el := range e.Elems {
			if i == 0 && len(e.Elems) > 1 {
				var first types.Type
				elems[i], first = c.infer(x, el)
				elems[i], first = c.widened(x, el, elems[i], first)
				c.unify(el.Span(), elem, first)
				continue
			}
			elems[i] = c.check(x, el, elem)
		}
		t := types.Apply(types.Array, elem)
		return &core.Array{Info: core.Info{Span: e.Span(), Type: t}, Elems: elems}, t
	case *syntax.Paren:
		return c.infer(x, e.Inner)
	case *syntax.Pipe:
		return c.inferPipe(x, e)
	case *syntax.Binary:
		return c.inferBinary(x, e)
	case *syntax.Unary:
		return c.inferUnary(x, e)
	case *syntax.Abort:
		return c.inferAbort(x, e)
	case *syntax.BadExpr:
		return errExpr(e.Span()), types.ErrorType
	}
	c.errorf(CodeTypeMismatch, e.Span(), "internal error: the checker does not know this kind of expression")
	return errExpr(e.Span()), types.ErrorType
}

// desugarPipe turns "x |> f(y)" into "f(x, y)" and "x |> f" into "f(x)",
// with the pipe's span.
func desugarPipe(p *syntax.Pipe) *syntax.Call {
	left := &syntax.Arg{Loc: syntax.Loc{Range: p.Left.Span()}, Value: p.Left}
	if call, ok := stripParens(p.Right).(*syntax.Call); ok && p.Right == syntax.Expr(call) {
		args := append([]*syntax.Arg{left}, call.Args...)
		return &syntax.Call{Loc: p.Loc, Fn: call.Fn, TypeArgs: call.TypeArgs, Spread: call.Spread, Args: args}
	}
	return &syntax.Call{Loc: p.Loc, Fn: p.Right, Args: []*syntax.Arg{left}}
}

// inferPipe checks a pipe as the call it stands for. The piped value has a
// position and no name, so it cannot be a named field.
func (c *checker) inferPipe(x *ctx, p *syntax.Pipe) (core.Expr, types.Type) {
	call := desugarPipe(p)
	if OnPipe != nil {
		OnPipe(c.name, p)
		if c.pipes == nil {
			c.pipes = map[*syntax.Call]*syntax.Pipe{}
		}
		c.pipes[call] = p
	}
	if id, ok := stripParens(call.Fn).(*syntax.Ident); ok && id.Name.IsUpper() && c.goQuals[id.Name.Qualifier] == nil {
		if ent, found := c.lookupValue(id.Name); !found {
			call.Spread = nil
			c.inferArgs(x, call.Args)
			return errExpr(p.Span()), types.ErrorType
		} else if ent.kind == valCtor && ent.ctor.Named() {
			c.positionalField(p.Left.Span(), ent.ctor, c.mod.Text(call.Fn.Span()), "building", []string{c.mod.Text(p.Left.Span())})
			c.inferArgs(x, call.Args)
			_, res, _ := c.instCtor(ent.data, ent.ctor)
			return errExpr(p.Span()), res
		}
	}
	return c.inferCall(x, call)
}

// ---------------------------------------------------------------------------
// Class methods

func findMethod(cl *types.ClassInfo, name string) *types.MethodInfo {
	for _, m := range cl.Methods {
		if m.Name == name {
			return m
		}
	}
	return &types.MethodInfo{Name: name, Index: -1, Scheme: types.Mono(types.ErrorType)}
}

// ---------------------------------------------------------------------------
// Names

func (c *checker) inferIdent(x *ctx, e *syntax.Ident) (core.Expr, types.Type) {
	q := e.Name
	span := e.Span()
	if q.Qualifier == "" {
		if v := x.env.lookup(q.Name); v != nil {
			if _, rec := c.recVars[v]; rec {
				c.recVars[v] = true
			}
			return &core.Local{Info: core.Info{Span: span, Type: v.Type}, Var: v}, v.Type
		}
	} else if g, ok := c.goQualifier(q); ok {
		return c.goMemberValue(x, g, q, span)
	}
	ent, ok := c.lookupValue(q)
	if !ok {
		return errExpr(span), types.ErrorType
	}
	return c.valueRef(x, ent, span)
}

// valueRef elaborates a reference to a top-level entity used as a value.
func (c *checker) valueRef(x *ctx, ent *valueEnt, span diag.Span) (core.Expr, types.Type) {
	switch ent.kind {
	case valGlobal:
		if types.GoSpecials[ent.q] && c.name != types.GoModule {
			d := diag.Errorf(codeBadNil, span, "Go.%s must be called, with its arguments", ent.q.Name).
				WithNote("where a function is wanted, write a lambda: `(value) -> Go.%s(value)`", ent.q.Name)
			if ent.q.Name == "nil" {
				d = diag.Errorf(codeBadNil, span, "Go.nil can only be passed to a Go parameter or field that accepts it").
					WithNote("Kelp has no nil: use an Option for a value that may be missing")
			}
			c.add(d)
			return errExpr(span), types.ErrorType
		}
		if ent.q == types.GoErasing {
			c.onlyInWrappers("Go.erasing", span)
		}
		if ent.q == types.GoPure {
			c.errorf(codeBadPure, span, "Go.pure must be called where it is written, with its reason")
			return errExpr(span), types.ErrorType
		}
		if td := ent.def; td != nil {
			return c.instantiateGlobal(x, span, td.q, td.scheme)
		}
		return c.instantiateGlobal(x, span, ent.q, ent.scheme)
	case valCtor:
		return c.ctorValue(x, ent.data, ent.ctor, span)
	case valOp:
		return c.opValue(x, ent.effect, ent.op, span)
	case valMethod:
		return c.methodValue(x, span, ent.class, ent.method)
	}
	return errExpr(span), types.ErrorType
}

func schemeArity(s *types.Scheme) int {
	if f, ok := s.Type.(*types.Func); ok {
		return len(f.Params)
	}
	return -1
}

func (c *checker) instantiateGlobal(x *ctx, span diag.Span, q types.QName, sc *types.Scheme) (core.Expr, types.Type) {
	t, cs, metas := types.Instantiate(&c.supply, sc, level)
	t = c.openRow(t)
	c.usesEach(x.b, span, q.Name, t)
	c.checkGoArgs(x, q, metaTypes(metas), span)
	c.checkCopies(x, q, sc, metaTypes(metas), span)
	g := &core.Global{Info: core.Info{Span: span, Type: t}, Name: q, Arity: schemeArity(sc), Dicts: len(cs), TypeArgs: metaTypes(metas), Scheme: sc}
	if len(cs) == 0 {
		return g, t
	}
	app := &core.DictApp{Info: core.Info{Span: span, Type: t}, Fn: g, Dicts: make([]core.Dict, len(cs))}
	for i, k := range cs {
		x.b.want(k, &app.Dicts[i], span)
	}
	return app, t
}

func (c *checker) methodValue(x *ctx, span diag.Span, cl *types.ClassInfo, m *types.MethodInfo) (core.Expr, types.Type) {
	p := c.supply.Meta(cl.Param.Kind, level)
	sub := map[*types.Var]types.Type{cl.Param: p}
	var targs []types.Type
	for _, v := range m.Scheme.Vars {
		mv := c.supply.Meta(v.Kind, level)
		sub[v] = mv
		targs = append(targs, mv)
	}
	t := c.openRow(types.Subst(m.Scheme.Type, sub))
	c.usesEach(x.b, span, m.Name, t)
	me := &core.Method{Info: core.Info{Span: span, Type: t}, Class: cl.Name, Name: m.Name, Index: m.Index, TypeArgs: targs}
	x.b.want(types.Constraint{Class: cl.Name, Type: p}, &me.Dict, span)
	if len(m.Scheme.Constraints) == 0 {
		return me, t
	}
	cs := types.SubstConstraints(m.Scheme.Constraints, sub)
	app := &core.DictApp{Info: core.Info{Span: span, Type: t}, Fn: me, Dicts: make([]core.Dict, len(cs))}
	for i, k := range cs {
		x.b.want(k, &app.Dicts[i], span)
	}
	return app, t
}

// methodByOp returns the method an operator resolves to.
func (c *checker) methodByOp(op string, span diag.Span) (*types.ClassInfo, *types.MethodInfo) {
	ref := types.Operators[op]
	cl := c.classByName(ref.Class)
	if cl == nil {
		c.errorf(CodeNoInstance, span, "the operator %s needs the class %s", op, ref.Class.Name)
		return nil, nil
	}
	m := findMethod(cl, ref.Method)
	if m.Index < 0 {
		c.errorf(CodeNoInstance, span, "the class %s has no method %s for the operator %s", ref.Class.Name, ref.Method, op)
		return nil, nil
	}
	return cl, m
}

// instCtor instantiates a constructor: its field types, its result type
// and the type arguments of its data type's parameters.
func (c *checker) instCtor(d *types.DataInfo, ct *types.CtorInfo) ([]types.Type, types.Type, []types.Type) {
	sub := map[*types.Var]types.Type{}
	targs := make([]types.Type, len(d.Params))
	for i, p := range d.Params {
		m := c.supply.Meta(p.Kind, level)
		sub[p] = m
		targs[i] = m
	}
	fields := make([]types.Type, len(ct.Fields))
	for i, f := range ct.Fields {
		fields[i] = types.Subst(f, sub)
	}
	return fields, types.Subst(d.Applied(), sub), targs
}

func metaTypes(ms []*types.Meta) []types.Type {
	if len(ms) == 0 {
		return nil
	}
	out := make([]types.Type, len(ms))
	for i, m := range ms {
		out[i] = m
	}
	return out
}

// ctorValue is a constructor used as a value: one without fields builds
// the value, one with an unnamed field is a function, eta-expanded into a
// pure lambda. A constructor with named fields is not a value.
func (c *checker) ctorValue(x *ctx, d *types.DataInfo, ct *types.CtorInfo, span diag.Span) (core.Expr, types.Type) {
	fields, res, targs := c.instCtor(d, ct)
	c.usesEach(x.b, span, ct.Name, fields...)
	if c.opaqueUse(d, span, "built") {
		return errExpr(span), types.ErrorType
	}
	if ct.Named() {
		params := strings.Join(ct.FieldNames, ", ")
		c.add(diag.Errorf(CodeFieldNaming, span, "%s is not a function: its fields are given by name", ct.Name).
			WithNote("write a lambda, `(%s) -> %s(%s)`", params, ct.Name, params))
		return errExpr(span), types.ErrorType
	}
	if len(fields) == 0 {
		return &core.Construct{Info: core.Info{Span: span, Type: res}, Data: d.Name, Ctor: ct.Name, Tag: ct.Tag, TypeArgs: targs}, res
	}
	params := make([]*core.Var, len(fields))
	args := make([]core.Expr, len(fields))
	for i, f := range fields {
		params[i] = c.freshVar("a", f)
		args[i] = &core.Local{Info: core.Info{Span: span, Type: f}, Var: params[i]}
	}
	t := &types.Func{Params: fields, Result: res, Effects: c.rowMeta()}
	body := &core.Construct{Info: core.Info{Span: span, Type: res}, Data: d.Name, Ctor: ct.Name, Tag: ct.Tag, Args: args, TypeArgs: targs}
	return &core.Lambda{Info: core.Info{Span: span, Type: t}, Params: params, Body: body}, t
}

// instOp instantiates an operation: its parameter and result types, its
// effect label, and the type arguments (the effect's parameters, then the
// operation's own variables).
func (c *checker) instOp(e *types.EffectInfo, op *types.OpInfo) ([]types.Type, types.Type, types.Type, []types.Type) {
	sub := map[*types.Var]types.Type{}
	args := make([]types.Type, len(e.Params))
	for i, p := range e.Params {
		m := c.supply.Meta(p.Kind, level)
		sub[p] = m
		args[i] = m
	}
	targs := append([]types.Type(nil), args...)
	for _, v := range op.Vars {
		m := c.supply.Meta(v.Kind, level)
		sub[v] = m
		targs = append(targs, m)
	}
	ps := make([]types.Type, len(op.Params))
	for i, p := range op.Params {
		ps[i] = types.Subst(p, sub)
	}
	return ps, types.Subst(op.Result, sub), types.Apply(effectCon(e), args...), targs
}

func (c *checker) opValue(x *ctx, e *types.EffectInfo, op *types.OpInfo, span diag.Span) (core.Expr, types.Type) {
	ps, res, label, targs := c.instOp(e, op)
	c.usesEach(x.b, span, op.Name, append(ps[:len(ps):len(ps)], res, label)...)
	params := make([]*core.Var, len(ps))
	args := make([]core.Expr, len(ps))
	for i, p := range ps {
		params[i] = c.freshVar("a", p)
		args[i] = &core.Local{Info: core.Info{Span: span, Type: p}, Var: params[i]}
	}
	row := &types.EffectRow{Labels: []types.Type{label}, Tail: c.supply.Meta(types.KEffectRow, level)}
	t := &types.Func{Params: ps, Result: res, Effects: row}
	body := &core.Perform{Info: core.Info{Span: span, Type: res}, Effect: e.Name, Op: op.Name, Index: op.Index, Args: args, TypeArgs: targs}
	return &core.Lambda{Info: core.Info{Span: span, Type: t}, Params: params, Body: body}, t
}

// ---------------------------------------------------------------------------
// Calls

func (c *checker) inferCall(x *ctx, e *syntax.Call) (core.Expr, types.Type) {
	if name := c.goSpecial(x, e.Fn); name != "" {
		return c.goSpecialCall(x, e, name)
	}
	if ent := c.stdGoValue(x, e.Fn); ent != nil && ent.q == types.GoPure {
		return c.goPure(x, e, ent)
	}
	hint := c.takeHint()
	switch fn := stripParens(e.Fn).(type) {
	case *syntax.Ident:
		q := fn.Name
		if q.Qualifier == "" && x.env.lookup(q.Name) != nil {
			break
		}
		if q.Qualifier != "" {
			if g, ok := c.goQualifier(q); ok {
				bad := func() (core.Expr, types.Type) {
					if e.Spread != nil {
						c.infer(x, e.Spread)
					}
					c.inferArgs(x, e.Args)
					return errExpr(e.Span()), types.ErrorType
				}
				obj := c.goMember(g, q)
				if obj == nil {
					return bad()
				}
				if obj.Kind == types.GoObjType {
					c.hint = hint
					return c.goMake(x, e, obj, q.String())
				}
				if c.namedArgs(e, "the Go function "+q.String()) {
					return bad()
				}
				if obj.Kind != types.GoObjFunc {
					break
				}
				c.hint = hint
				return c.goCall(x, e, obj, nil, q.String())
			}
		}
		ent, ok := c.lookupValue(q)
		if !ok {
			if e.Spread != nil {
				c.infer(x, e.Spread)
			}
			c.inferArgs(x, e.Args)
			return errExpr(e.Span()), types.ErrorType
		}
		switch ent.kind {
		case valCtor:
			c.hint = hint
			return c.construct(x, e, ent.data, ent.ctor)
		case valOp:
			return c.perform(x, e, ent.effect, ent.op)
		}
		if ent.q == (types.QName{Module: types.PreludeModule, Name: "mapError"}) && c.actionFirst(e) {
			c.inferArgs(x, e.Args)
			return errExpr(e.Span()), types.ErrorType
		}
		fnCore, ft := c.valueRef(x, ent, fn.Span())
		c.hint = hint
		ce, t := c.applyFn(x, e, fnCore, ft, q.String())
		c.observe(x, e, ent, ce)
		return ce, t
	case *syntax.Select:
		if ent, ok := c.lookupSelected(fn); !ok {
			c.inferArgs(x, e.Args)
			return errExpr(e.Span()), types.ErrorType
		} else if ent != nil {
			if ent.kind == valOp {
				return c.perform(x, e, ent.effect, ent.op)
			}
			fnCore, ft := c.valueRef(x, ent, fn.Span())
			c.hint = hint
			return c.applyFn(x, e, fnCore, ft, fn.Name)
		}
		_, isDot := e.Fn.(*syntax.Select) // (x.f)(y) calls a field
		recv, rt := c.inferSubject(x, fn)
		if isDot && c.dotUnknown(rt, fn.Name) || !isDot && c.selectorUnknown(rt) {
			return c.deferSelect(x, fn, e, recv, rt)
		}
		if isDot {
			c.hint = hint
			if ce, t, ok := c.dotCall(x, e, fn, inferred{recv, rt}, nil); ok {
				return ce, t
			}
			c.hint = nil
		}
		if gt, ok := c.goTypeOfValue(rt); ok {
			obj := c.goSelector(gt, fn)
			if obj == nil {
				c.inferArgs(x, e.Args)
				return errExpr(e.Span()), types.ErrorType
			}
			if obj.Kind == types.GoObjMethod {
				c.hint = hint
				return c.goCall(x, e, obj, recv, fn.Name)
			}
			fc, ft := c.goFieldRead(x, fn, obj, recv)
			c.hint = hint
			return c.applyFn(x, e, fc, ft, fn.Name)
		}
		fc, ft := c.fieldSelect(x, fn, recv, rt)
		c.hint = hint
		return c.applyFn(x, e, fc, ft, fn.Name)
	}
	fnCore, ft := c.infer(x, e.Fn)
	name := ""
	if id, ok := stripParens(e.Fn).(*syntax.Ident); ok {
		name = id.Name.String()
	}
	c.hint = hint
	return c.applyFn(x, e, fnCore, ft, name)
}

func (c *checker) inferArgs(x *ctx, args []*syntax.Arg) {
	for _, a := range args {
		c.infer(x, a.Value)
	}
}

// namedArgs reports named arguments or "..." where there are no fields.
func (c *checker) namedArgs(e *syntax.Call, what string) bool {
	if e.Spread != nil {
		c.errorf(CodeFieldNaming, e.Spread.Span(), "%s has parameters, not fields: `...` cannot be used here", what)
		return true
	}
	for _, a := range e.Args {
		if a.Name != nil {
			c.add(diag.Errorf(CodeFieldNaming, a.Name.Span(), "%s takes its arguments by position", what).
				WithNote("names are for the fields of a product only"))
			return true
		}
	}
	return false
}

// goQualifier returns the Go package a name is qualified by. An effect or
// class of the same name has the lower-case names, which Go never exports.
func (c *checker) goQualifier(q *syntax.QualName) (*goImportInfo, bool) {
	g, ok := c.goQuals[q.Qualifier]
	if !ok || q.Qualifier == "" {
		return nil, false
	}
	if !q.IsUpper() {
		if t := c.findType(q.Qualifier); t != nil && t.member(q.Name) != nil {
			return nil, false
		}
	}
	return g, true
}

// expectFunc views t as a function type of n parameters.
func (c *checker) expectFunc(span diag.Span, t types.Type, n int, what string) *types.Func {
	switch r := types.Resolve(t).(type) {
	case *types.Func:
		return r
	case *types.Meta:
		ps := make([]types.Type, n)
		for i := range ps {
			ps[i] = c.meta()
		}
		f := &types.Func{Params: ps, Result: c.meta(), Effects: c.rowMeta()}
		if !c.unify(span, f, t) {
			return nil
		}
		if c.body != nil {
			c.body.unknownRows = append(c.body.unknownRows, f.Effects.Tail)
		}
		return f
	}
	if types.IsError(t) {
		return nil
	}
	if what == "" {
		what = "this expression"
	}
	c.errorf(CodeTypeMismatch, span, "%s is not a function: it has type %s", what, c.show(t)[0])
	return nil
}

func (c *checker) applyFn(x *ctx, e *syntax.Call, fnCore core.Expr, ft types.Type, name string) (core.Expr, types.Type) {
	hint := c.takeHint()
	c.noTypeArgs(e)
	if conv, t, ok := c.fromGo(fnCore, ft); ok {
		fnCore, ft = conv, t
	}
	f := c.expectFunc(e.Fn.Span(), ft, len(e.Args), name)
	if f == nil {
		c.inferArgs(x, e.Args)
		return errExpr(e.Span()), types.ErrorType
	}
	if len(f.Params) != len(e.Args) {
		c.arityError(e, name, len(f.Params))
		if len(e.Args) < len(f.Params) {
			c.addNote("its type is %s", c.show(f)[0])
		}
		// The arguments would have decided its constraints.
		if app, ok := fnCore.(*core.DictApp); ok {
			x.b.dropWanted(app.Dicts)
		}
		if m, ok := bare(fnCore).(*core.Method); ok {
			x.b.wanted = slices.DeleteFunc(x.b.wanted, func(w *wanted) bool { return w.slot == &m.Dict })
		}
		c.inferArgs(x, e.Args)
		if w, _ := syntax.WithStep(e); w != nil || len(e.Args) < len(f.Params) {
			return errExpr(e.Span()), types.ErrorType // it may have been meant as a function
		}
		return errExpr(e.Span()), f.Result
	}
	c.useHint(hint, f.Result)
	args := make([]core.Expr, len(e.Args))
	reads := c.readsSlice(fnCore, e)
	// Which argument, if any, decides what the function given as another may do.
	decides := make([]int, len(e.Args))
	for i := range e.Args {
		decides[i] = -1
		if m := rowTail(f.Params[i]); m != nil {
			for j := range i {
				if holdsTail(f.Params[j], m) {
					decides[i] = j
				}
			}
		}
	}
	fit := c.openPlaces(x.b, e.Span(), f.Params, f.Result, name)
	for i, a := range e.Args {
		errors := len(c.diags)
		args[i] = c.check(x, a.Value, f.Params[i])
		if j := decides[i]; j >= 0 && len(c.diags) > errors {
			if code := c.diags[len(c.diags)-1].Code; code == CodeUnhandledEffect || code == CodeTypeMismatch {
				if note := c.heldRowNote(e.Args[j].Value, f.Params[j]); note != "" {
					c.addNote("%s", note)
				}
			}
		}
		if len(c.diags) > errors {
			c.wantedBeside(fnCore, i, args[i])
		}
	}
	if !reads() && !c.makesSlice(fnCore, e) {
		c.effectsOf(x, &effectCall{span: e.Span(), whole: syntax.Whole(e), fn: fnCore, args: args, given: e.Args, gives: f.Result}, f.Effects)
	}
	fit()
	return &core.Call{Info: core.Info{Span: e.Span(), Type: f.Result}, Fn: fnCore, Args: args}, f.Result
}

func (c *checker) arityError(e *syntax.Call, name string, want int) {
	if name == "" {
		name = "the function"
	}
	if w, _ := syntax.WithStep(e); w != nil {
		c.withArity(e, name, want)
		return
	}
	span := e.Span()
	given := len(e.Args)
	if e.Dot != nil {
		// What is in front of the dot is no argument to who wrote the call.
		given, want = given-1, want-1
		if len(e.Args) > want+1 {
			span = e.Args[want+1].Span().Join(e.Args[len(e.Args)-1].Span())
		}
		c.add(diag.Errorf(CodeArityMismatch, span, "after a dot, %s takes %d argument%s, but %d %s given", name, want, plural(want), given, isAre(given)).
			WithNote("the value before the dot is the first of all: %s", c.callText(name, e.Dot, e.Dot.Fn.(*syntax.Select), 0)))
		return
	}
	if len(e.Args) > want {
		span = e.Args[want].Span().Join(e.Args[len(e.Args)-1].Span())
	}
	d := diag.Errorf(CodeArityMismatch, span, "%s takes %d argument%s, but %d %s given", name, want, plural(want), len(e.Args), isAre(len(e.Args)))
	if n := len(e.Args); n > 0 && n < want {
		given := strings.Join(strings.Split("abcdef"[:min(n, 6)], ""), ", ")
		open := strings.Join(strings.Split("xyzuvw"[:min(want-n, 6)], ""), ", ")
		d = d.WithNote("a call gives all arguments at once; to leave some open, write a lambda: (%s) -> %s(%s, %s)", open, name, given, open)
	}
	c.add(d)
}

func isAre(n int) string {
	if n == 1 {
		return "is"
	}
	return "are"
}

func (c *checker) perform(x *ctx, e *syntax.Call, ef *types.EffectInfo, op *types.OpInfo) (core.Expr, types.Type) {
	ps, res, label, targs := c.instOp(ef, op)
	c.usesEach(x.b, e.Fn.Span(), op.Name, append(ps[:len(ps):len(ps)], res, label)...)
	if len(ps) != len(e.Args) {
		c.arityError(e, "the operation "+ef.Name.Name+"."+op.Name, len(ps))
		c.inferArgs(x, e.Args)
		return errExpr(e.Span()), res
	}
	args := make([]core.Expr, len(e.Args))
	for i, a := range e.Args {
		args[i] = c.check(x, a.Value, ps[i])
	}
	c.effectsOf(x, &effectCall{span: e.Span(), whole: e.Span(), gives: res}, &types.EffectRow{Labels: []types.Type{label}})
	return &core.Perform{Info: core.Info{Span: e.Span(), Type: res}, Effect: ef.Name, Op: op.Name, Index: op.Index, Args: args, TypeArgs: targs}, res
}

// ---------------------------------------------------------------------------
// Lambdas and blocks

// bindParams checks parameter patterns against types and returns the core
// parameters, the extended scope and the destructuring lets for patterns
// that are not plain variables.
func (c *checker) bindParams(x *ctx, pats []syntax.Pattern, ts []types.Type) ([]*core.Var, *env, []core.Stmt) {
	params := make([]*core.Var, len(pats))
	var lets []core.Stmt
	binds := map[string]*core.Var{}
	for i, p := range pats {
		inner := stripParenPat(p)
		if v, ok := inner.(*syntax.VarPat); ok {
			params[i] = c.freshVar(v.Name, ts[i])
			c.bindName(binds, v.Name, params[i], v.Span())
			continue
		}
		if _, ok := inner.(*syntax.WildcardPat); ok {
			params[i] = c.freshVar("_", ts[i])
			continue
		}
		params[i] = c.freshVar("p", ts[i])
		cp := c.pattern(x, p, ts[i], binds)
		c.irrefutable(x, cp, p.Span(), "parameter")
		lets = append(lets, &core.Let{Span: p.Span(), Pat: cp,
			Value: &core.Local{Info: core.Info{Span: p.Span(), Type: ts[i]}, Var: params[i]}})
	}
	return params, c.bindAll(x.env, binds, pats), lets
}

// bindNames binds plain parameter names (function and instance method
// parameters).
func (c *checker) bindNames(en *env, names []*syntax.Name, ts []types.Type) ([]*core.Var, *env) {
	params := make([]*core.Var, len(names))
	for i, n := range names {
		var t types.Type = types.ErrorType
		if i < len(ts) {
			t = ts[i]
		}
		if n == nil {
			params[i] = c.freshVar("_", t)
			continue
		}
		params[i] = c.freshVar(n.Text, t)
		if n.Text == "_" {
			continue
		}
		if prev := en.find(n.Text); prev != nil {
			c.add(diag.Errorf(CodeRebinding, n.Span(), "the name %s is already bound", n.Text).
				WithRelated(prev.span, "the earlier binding"))
			continue
		}
		en = en.bind(n.Text, params[i], n.Span())
	}
	return params, en
}

func stripParenPat(p syntax.Pattern) syntax.Pattern {
	for {
		pp, ok := p.(*syntax.ParenPat)
		if !ok {
			return p
		}
		p = pp.Inner
	}
}

// bindAll extends a scope with pattern bindings in source order, reporting
// names that are already bound locally (doc/architecture.md, "Steps and
// bindings").
func (c *checker) bindAll(en *env, binds map[string]*core.Var, pats []syntax.Pattern) *env {
	seen := map[string]bool{}
	for _, p := range pats {
		for _, b := range patternBinders(p) {
			if seen[b.name] {
				continue
			}
			seen[b.name] = true
			v, ok := binds[b.name]
			if !ok {
				continue
			}
			if prev := en.find(b.name); prev != nil {
				c.add(diag.Errorf(CodeRebinding, b.span, "the name %s is already bound", b.name).
					WithRelated(prev.span, "the earlier binding").
					WithNote("there is no mutation: choose a new name for the new value"))
			}
			en = en.bind(b.name, v, b.span)
		}
	}
	return en
}

// localTypes is the scope of the type variables an annotation may name.
func localTypes(x *ctx) *tvScope {
	if x.tvs == nil {
		return newTV(nil, false)
	}
	return x.tvs
}

func withLets(span diag.Span, t types.Type, lets []core.Stmt, body core.Expr) core.Expr {
	if len(lets) == 0 {
		return body
	}
	return &core.Block{Info: core.Info{Span: span, Type: t}, Stmts: lets, Result: body}
}

// inferLambda infers a lambda, or checks it against an expected function
// type (want) whose row becomes the ambient row of the body.
func (c *checker) inferLambda(x *ctx, e *syntax.Lambda, want *types.Func, origin *ambOrigin) (core.Expr, types.Type) {
	var ps []types.Type
	var row *types.EffectRow
	var res types.Type
	if want != nil {
		ps, row, res = want.Params, want.Effects, want.Result
		if row == nil {
			row = types.PureRow()
		}
	} else {
		ps = make([]types.Type, len(e.Params))
		for i := range ps {
			ps[i] = c.meta()
		}
		row = c.rowMeta()
		origin = &ambOrigin{kind: originInferred}
	}
	pats := make([]syntax.Pattern, len(e.Params))
	for i, p := range e.Params {
		pats[i] = p.Pattern
		if p.Type != nil {
			t := c.convType(p.Type, localTypes(x), types.KStar)
			c.unify(p.Type.Span(), ps[i], t)
		}
	}
	params, en, lets := c.bindParams(x, pats, ps)
	inner := &ctx{b: x.b, tvs: x.tvs, env: en, amb: row, origin: origin, lambdaInClause: x.clause != nil || x.lambdaInClause, afterWith: e.With}
	if origin != nil && origin.kind == originCallback {
		inner.goResult = res
	}
	var bodyCore core.Expr
	if res != nil {
		bodyCore = c.check(inner, e.Body, res)
	} else {
		var bt types.Type
		bodyCore, bt = c.infer(inner, e.Body)
		res = bt
	}
	t := &types.Func{Params: ps, Result: res, Effects: row}
	return &core.Lambda{Info: core.Info{Span: e.Span(), Type: t}, Params: params, Body: withLets(e.Body.Span(), res, lets, bodyCore)}, t
}

// widened gives the first of several values that must have one type, the elements
// of an array or the branches of an if or a match, a type that the others can
// add requirements to when it is a function: [quiet, () -> Log.log("a")].
func (c *checker) widened(x *ctx, e syntax.Expr, ce core.Expr, t types.Type) (core.Expr, types.Type) {
	f, ok := types.Resolve(t).(*types.Func)
	if !ok || f.Effects != nil && types.ZonkRow(f.Effects).Tail != nil && isMetaType(types.ZonkRow(f.Effects).Tail) {
		return ce, t
	}
	wide := *f
	wide.Effects = c.rowMeta()
	return c.fits(x, e, ce, &wide, t), &wide
}

func (c *checker) inferBlock(x *ctx, e *syntax.Block, want types.Type) core.Expr {
	inner := *x
	var stmts []core.Stmt
	for _, st := range e.Stmts {
		switch st := st.(type) {
		case *syntax.BindStmt:
			var val core.Expr
			var vt types.Type
			if st.Type != nil {
				vt = c.convType(st.Type, localTypes(x), types.KStar)
			}
			if name, ok := stripParenPat(st.Pattern).(*syntax.VarPat); ok {
				if _, isLambda := stripParens(st.Value).(*syntax.Lambda); isLambda && inner.env.find(name.Name) == nil {
					stmts = append(stmts, c.bindLambda(&inner, st, name, vt))
					continue
				}
			}
			if vt != nil {
				val = c.check(&inner, st.Value, vt)
			} else {
				val, vt = c.infer(&inner, st.Value)
			}
			binds := map[string]*core.Var{}
			pat := c.pattern(&inner, st.Pattern, vt, binds)
			c.irrefutable(&inner, pat, st.Pattern.Span(), "binding")
			inner.env = c.bindAll(inner.env, binds, []syntax.Pattern{st.Pattern})
			c.nameGoFunction(pat, val)
			if v, ok := pat.(*core.PVar); ok {
				x.b.valueOf(v.Var, st.Value.Span())
			}
			if syntax.Discards(st) {
				c.discarded(x.b, st, val, vt)
			}
			stmts = append(stmts, &core.Let{Span: st.Span(), Pat: pat, Value: val})
		case *syntax.ExprStmt:
			ce, t := c.infer(&inner, st.X)
			// A number of no particular type is an Int, not "()".
			if m, ok := types.Resolve(t).(*types.Meta); ok {
				if d := c.literalDefault(m); d != nil {
					m.Ref = d
				}
			}
			if err := c.supply.Unify(types.Unit, t); err != nil && !types.ContainsError(t) {
				c.dropped(x.b, st, ce, t)
			}
			stmts = append(stmts, &core.Do{X: ce})
		}
	}
	var res core.Expr
	switch {
	case e.Result == nil:
		res = unitLit(e.Span())
		if want != nil {
			c.blockGivesNothing(e, want, stmts)
		}
	case want != nil:
		res = c.check(&inner, e.Result, want)
	default:
		res, _ = c.infer(&inner, e.Result)
	}
	if len(stmts) == 0 {
		return res
	}
	t := want
	if t == nil {
		t = core.TypeOf(res)
	}
	return &core.Block{Info: core.Info{Span: e.Span(), Type: t}, Stmts: stmts, Result: res}
}

// blockGivesNothing checks a block that ends with "_ = e" where a value of type
// want is expected.
func (c *checker) blockGivesNothing(e *syntax.Block, want types.Type, stmts []core.Stmt) {
	if types.ContainsError(want) || c.supply.Unify(want, types.Unit) == nil {
		return
	}
	last := e.Stmts[len(e.Stmts)-1].(*syntax.BindStmt)
	c.gaveNothing[last] = true
	d := diag.Errorf(CodeTypeMismatch, last.Span(), "type mismatch: expected %s, found ()", c.show(want)[0]).
		WithNote("a block that ends with `_ = ...` gives nothing: the value is discarded")
	if let, ok := stmts[len(stmts)-1].(*core.Let); ok && types.Compatible(want, core.TypeOf(let.Value)) {
		d = d.WithFix("give the value", diag.TextEdit{Span: diag.Span{File: last.Span().File, Start: last.Span().Start, End: last.Value.Span().Start}})
	}
	c.add(d)
}

// bindLambda binds a lambda to a name, which its body may call.
func (c *checker) bindLambda(x *ctx, st *syntax.BindStmt, name *syntax.VarPat, t types.Type) core.Stmt {
	stated := t != nil
	if !stated {
		t = c.meta()
	}
	v := c.freshVar(name.Name, t)
	inner := *x
	inner.env = x.env.bind(name.Name, v, name.Span())
	c.recVars[v] = false
	x.b.valueOf(v, st.Value.Span())
	var val core.Expr
	if stated {
		val = c.check(&inner, st.Value, t)
	} else {
		var vt types.Type
		val, vt = c.infer(&inner, st.Value)
		c.unify(st.Value.Span(), t, vt)
	}
	rec := c.recVars[v]
	delete(c.recVars, v)
	x.env = inner.env
	return &core.Let{Span: st.Span(), Rec: rec, Value: val,
		Pat: &core.PVar{Info: core.Info{Span: name.Span(), Type: t}, Var: v}}
}

// ---------------------------------------------------------------------------
// Conditionals and matches

func (c *checker) inferIf(x *ctx, e *syntax.If, want types.Type) (core.Expr, types.Type) {
	cond := c.check(x, e.Cond, types.Bool)
	if e.Else == nil {
		then := c.inferBlock(x, e.Then, nil)
		tt := core.TypeOf(then)
		shown := ""
		if isNumberLiteral(e.Then.Result) {
			if m, isMeta := types.Resolve(tt).(*types.Meta); isMeta {
				shown = types.TypeString(c.literalDefault(m))
			}
		}
		if shown == "" {
			if err := c.supply.Unify(types.Unit, tt); err != nil && !types.ContainsError(tt) {
				shown = c.show(tt)[0]
			}
		}
		if shown != "" {
			c.add(diag.Errorf(CodeMissingElse, e.Then.Span(), "if without else must have type (), but this branch has type %s", shown).
				WithNote("add an `else { ... }` branch: every if that has a value has one, and there is no early return"))
			return errExpr(e.Span()), types.ErrorType
		}
		if want != nil {
			c.unify(e.Span(), want, types.Unit)
		}
		return &core.If{Info: core.Info{Span: e.Span(), Type: types.Unit}, Cond: cond, Then: then, Else: unitLit(e.Span())}, types.Unit
	}
	t := want
	var then core.Expr
	if t == nil {
		then = c.inferBlock(x, e.Then, nil)
		then, t = c.widened(x, nil, then, core.TypeOf(then))
	} else {
		then = c.inferBlock(x, e.Then, t)
	}
	els := c.check(x, e.Else, t)
	return &core.If{Info: core.Info{Span: e.Span(), Type: t}, Cond: cond, Then: then, Else: els}, t
}

func (c *checker) inferMatch(x *ctx, e *syntax.Match, want types.Type) (core.Expr, types.Type) {
	for _, a := range e.Arms {
		if _, ok := a.(*syntax.OpArm); ok {
			return c.inferHandlingMatch(x, e, want)
		}
	}
	scrut, st := c.infer(x, e.Scrutinee)
	t, arms := c.resultArms(x, e.Arms, st, want)
	m := &core.Match{Info: core.Info{Span: e.Span(), Type: t}, Scrutinee: scrut, Arms: arms}
	x.b.late = append(x.b.late, func() { c.exhaustive(e, m, st) })
	return m, t
}

// resultArms checks the pattern and else arms of a match against the type
// of the matched value; the else arm becomes a final variable or wildcard
// arm.
func (c *checker) resultArms(x *ctx, as []syntax.Arm, st types.Type, want types.Type) (types.Type, []*core.Arm) {
	t := want
	var arms []*core.Arm
	body := func(inner *ctx, b syntax.Expr) core.Expr {
		if t == nil {
			ce, bt := c.infer(inner, b)
			if len(as) > 1 {
				ce, bt = c.widened(inner, b, ce, bt)
			}
			t = bt
			return ce
		}
		return c.check(inner, b, t)
	}
	for _, a := range as {
		switch a := a.(type) {
		case *syntax.PatternArm:
			binds := map[string]*core.Var{}
			pat := c.pattern(x, a.Pattern, st, binds)
			inner := *x
			inner.env = c.bindAll(x.env, binds, []syntax.Pattern{a.Pattern})
			var guard core.Expr
			if a.Guard != nil {
				// Whether an arm is taken must not have effects.
				g := inner
				g.amb = types.PureRow()
				g.origin = &ambOrigin{kind: originGuard, span: a.Guard.Span()}
				g.clause, g.lambdaInClause = nil, false
				guard = c.check(&g, a.Guard, types.Bool)
			}
			arms = append(arms, &core.Arm{Span: a.Span(), Pat: pat, Guard: guard, Body: body(&inner, a.Body)})
		case *syntax.ElseArm:
			inner := *x
			var pat core.Pattern = &core.PWild{Info: core.Info{Span: a.Span(), Type: st}}
			if a.Name != nil && a.Name.Text != "_" {
				v := c.freshVar(a.Name.Text, st)
				pat = &core.PVar{Info: core.Info{Span: a.Name.Span(), Type: st}, Var: v}
				if prev := x.env.find(a.Name.Text); prev != nil {
					c.add(diag.Errorf(CodeRebinding, a.Name.Span(), "the name %s is already bound", a.Name.Text).
						WithRelated(prev.span, "the earlier binding"))
				}
				inner.env = x.env.bind(a.Name.Text, v, a.Name.Span())
			}
			arms = append(arms, &core.Arm{Span: a.Span(), Pat: pat, Body: body(&inner, a.Body)})
		}
	}
	if t == nil {
		t = c.meta()
	}
	return t, arms
}

// ---------------------------------------------------------------------------
// Selections

func (c *checker) inferSelect(x *ctx, e *syntax.Select) (core.Expr, types.Type) {
	if ent, ok := c.lookupSelected(e); !ok {
		return errExpr(e.Span()), types.ErrorType
	} else if ent != nil {
		return c.valueRef(x, ent, e.Span())
	}
	recv, rt := c.infer(x, e.X)
	if c.selectorUnknown(rt) {
		return c.deferSelect(x, e, nil, recv, rt)
	}
	if gt, ok := c.goTypeOfValue(rt); ok {
		obj := c.goSelector(gt, e)
		if obj == nil {
			return errExpr(e.Span()), types.ErrorType
		}
		if obj.Kind == types.GoObjMethod {
			return c.goMethodValue(x, e, obj, recv)
		}
		return c.goFieldRead(x, e, obj, recv)
	}
	return c.fieldSelect(x, e, recv, rt)
}

// fieldSelect reads a field of an anonymous record or of a type with one
// variant whose fields are named.
func (c *checker) fieldSelect(x *ctx, e *syntax.Select, recv core.Expr, rt types.Type) (core.Expr, types.Type) {
	bad := func() (core.Expr, types.Type) { return errExpr(e.Span()), types.ErrorType }
	if types.ContainsError(rt) {
		return bad()
	}
	if each, ok := types.Resolve(rt).(*types.Each); ok && each.Unsolved() {
		if c.wronglyTyped() {
			return bad()
		}
		defer setErrors([]types.Type{each.Of}) // once, not for the call that it is from too
	}
	if unknownYet(rt) {
		c.unknownType(e.X.Span(), "the type of this value is not known, so its field %s cannot be read", e.Name)
		setErrors([]types.Type{rt}) // once for the value, not for each field
		return bad()
	}
	fields, data, ok := c.namedFields(rt)
	if data != nil && c.opaqueUse(data, e.NameSpan, "taken apart") {
		return bad()
	}
	shown := "the type " + c.show(rt)[0]
	if !ok {
		d := diag.Errorf(CodeUnknownField, e.NameSpan, "%s has no field %s", shown, e.Name)
		if note := c.noFieldsNote(rt); note != "" {
			d.Message = strings.TrimPrefix(shown, "the type ") + " has no field that can be read here"
			c.add(d.WithNote("%s", note))
			return bad()
		}
		if h, ok := c.fieldInside(d, e, rt); ok && c.innerHas(rt, e.Name) {
			c.add(h)
			return bad()
		}
		if h, ok := c.notCalled(x, d, e, rt); ok {
			c.add(h)
			return bad()
		}
		if h, ok := c.fieldInside(d, e, rt); ok {
			c.add(h)
			return bad()
		}
		if _, isFunc := types.Resolve(rt).(*types.Func); isFunc {
			d = d.WithNote("a point reads a field; functions are put together by a lambda, (x) -> f(g(x)), or in the order they run, x |> g |> f")
		}
		if dt, _ := c.declaredType(rt); dt != nil && !c.isOpaque(dt) {
			if len(dt.Ctors) > 1 {
				d = d.WithNote("fields can be read only of a type with one variant, and this is one of %s: use a match", joinNames(ctorNames(dt)))
			} else if len(dt.Ctors[0].Fields) == 1 {
				d = d.WithNote("its field has no name; match it, as in %s(value) = ...", dt.Ctors[0].Name)
			}
		}
		c.add(d)
		return bad()
	}
	rec := &types.Record{Fields: fields}
	ft, ok := recordField(rec, e.Name)
	if !ok {
		labels := recordLabels(rec)
		if data != nil {
			labels = data.Single().FieldNames
		}
		d := c.unknownField(e.NameSpan, shown, e.Name, labels)
		if h, ok := c.notCalled(x, diag.Errorf(d.Code, d.Span, "%s", d.Message), e, rt); ok && d.Fix == nil {
			d = h
		}
		c.add(d)
		return bad()
	}
	sel := &core.Select{Info: core.Info{Span: e.Span(), Type: ft}, Record: recv, Label: e.Name}
	if data != nil {
		sel.Data = data.Name
	}
	return sel, ft
}

// ---------------------------------------------------------------------------
// Operators

func (c *checker) inferBinary(x *ctx, e *syntax.Binary) (core.Expr, types.Type) {
	switch e.Op {
	case syntax.OpAnd, syntax.OpOr:
		l := c.check(x, e.Left, types.Bool)
		r := c.check(x, e.Right, types.Bool)
		op := core.And
		if e.Op == syntax.OpOr {
			op = core.Or
		}
		return &core.BoolOp{Info: core.Info{Span: e.Span(), Type: types.Bool}, Op: op, X: l, Y: r}, types.Bool
	}
	cl, m := c.methodByOp(e.Op.String(), e.OpPos)
	if cl == nil {
		c.infer(x, e.Left)
		c.infer(x, e.Right)
		return errExpr(e.Span()), types.ErrorType
	}
	c.operators = append(c.operators, e)
	at := len(x.b.wanted)
	fn, ft := c.methodValue(x, e.OpPos, cl, m)
	f := types.Resolve(ft).(*types.Func)
	before := len(c.diags)
	l := c.check(x, e.Left, f.Params[0])
	middle := len(c.diags)
	r := c.check(x, e.Right, f.Params[1])
	if d, ok := c.joining(e, core.TypeOf(l), core.TypeOf(r)); ok {
		if len(c.diags) == middle+1 && c.diags[middle].Span == e.Right.Span() {
			c.diags = c.diags[:middle] // "+" is the mistake, not the operand
		}
		if len(c.diags) == before {
			c.add(d)
		}
	}
	if len(c.diags) == middle+1 && middle == before && c.diags[middle].Span == e.Right.Span() && c.notANumber(e.Op, core.TypeOf(l)) {
		c.diags = c.diags[:middle] // the missing instance of Num says more
		return errExpr(e.Span()), types.ErrorType
	}
	if len(c.diags) > before {
		// The operands do not fit the operator: nothing follows from its result.
		x.b.wanted = append(x.b.wanted[:at], x.b.wanted[at+1:]...)
		return errExpr(e.Span()), types.ErrorType
	}
	c.effectsOf(x, &effectCall{span: e.Span(), whole: e.Span(), fn: fn}, f.Effects)
	return &core.Call{Info: core.Info{Span: e.Span(), Type: f.Result}, Fn: fn, Args: []core.Expr{l, r}}, f.Result
}

func (c *checker) inferUnary(x *ctx, e *syntax.Unary) (core.Expr, types.Type) {
	if e.Op == syntax.OpNot {
		v := c.check(x, e.X, types.Bool)
		return &core.BoolOp{Info: core.Info{Span: e.Span(), Type: types.Bool}, Op: core.Not, X: v}, types.Bool
	}
	// "-5" is one literal (the parser makes it an IntLit); "-(5)" negates
	// the literal 5, whose own range is checked.
	cl, m := c.methodByOp("neg", e.Span())
	if cl == nil {
		c.infer(x, e.X)
		return errExpr(e.Span()), types.ErrorType
	}
	fn, ft := c.methodValue(x, e.Span(), cl, m)
	f := types.Resolve(ft).(*types.Func)
	v := c.check(x, e.X, f.Params[0])
	return &core.Call{Info: core.Info{Span: e.Span(), Type: f.Result}, Fn: fn, Args: []core.Expr{v}}, f.Result
}

// ---------------------------------------------------------------------------
// Abort

func (c *checker) inferAbort(x *ctx, e *syntax.Abort) (core.Expr, types.Type) {
	if x.clause == nil && x.lambdaInClause && x.afterWith {
		c.add(diag.Errorf(CodeAbortOutsideHandler, e.Span(), "abort may not follow a \"with\"").
			WithNote("the function that gets the rest of the block could run it after the match has finished, when there is nothing left to abort; bind what the arm needs from it, x = f((y) -> ...), and abort below"))
		c.infer(x, e.Value)
		return errExpr(e.Span()), types.ErrorType
	}
	if x.clause == nil && x.lambdaInClause {
		c.add(diag.Errorf(CodeAbortOutsideHandler, e.Span(), "abort may not appear inside a lambda").
			WithNote("the lambda could run after the match has finished, when there is nothing left to abort; abort in the operation arm itself"))
		c.infer(x, e.Value)
		return errExpr(e.Span()), types.ErrorType
	}
	if x.clause == nil {
		c.add(diag.Errorf(CodeAbortOutsideHandler, e.Span(), "abort is only allowed inside an operation arm of a match").
			WithNote("abort ends the computation that the enclosing handling match runs; write it in an arm such as `Fail.raise(e) -> abort Err(e)`"))
		c.infer(x, e.Value)
		return errExpr(e.Span()), types.ErrorType
	}
	v := c.check(x, e.Value, x.clause.result)
	t := c.meta()
	return &core.Abort{Info: core.Info{Span: e.Span(), Type: t}, Handle: x.clause.id, Value: v}, t
}
