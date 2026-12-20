package check

import (
	"math"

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
	sites    []effSite
	pending  []*pendingRow
	deferred []*deferredSel
}

// wanted is a class constraint to be solved; the dictionary goes to slot.
type wanted struct {
	c        types.Constraint
	slot     *core.Dict
	span     diag.Span
	optional bool
	literal  bool // the Num constraint of an integer literal
}

type effSite struct {
	span diag.Span
	row  *types.EffectRow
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
	// where abort is not allowed (SPEC.md section 6, "Further rules").
	lambdaInClause bool
}

type originKind uint8

const (
	originInferred originKind = iota
	originSig
	originValue
	originMethod
	originExpected
	originCallback
)

// ambOrigin says where an ambient row comes from, for diagnostics.
type ambOrigin struct {
	kind originKind
	name string
	span diag.Span
	fn   *syntax.FuncDecl // the declaration, for fixes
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
	case *syntax.Lambda:
		if f, ok := types.Resolve(want).(*types.Func); ok && len(f.Params) == len(e.Params) {
			origin := &ambOrigin{kind: originExpected, span: e.Span()}
			if x.origin != nil && x.origin.kind == originCallback {
				origin = x.origin
			}
			ce, _ := c.inferLambda(x, e, f, origin)
			return ce
		}
	}
	if isNumberLiteral(e) && !c.numericType(want) {
		c.add(diag.Errorf(CodeTypeMismatch, e.Span(), "type mismatch: expected %s, found an integer literal", c.show(want)[0]).
			WithNote("integer literals have a number type: Int, Int64, Float or another type with a Num instance"))
		ce, _ := c.infer(x, e)
		return ce
	}
	ce, got := c.infer(x, e)
	c.unify(e.Span(), want, got)
	return ce
}

// numericType reports whether t could be the type of an integer literal:
// anything but a known type constructor without a Num instance.
func (c *checker) numericType(t types.Type) bool {
	z := types.Zonk(t)
	if types.ContainsError(z) {
		return true
	}
	hq, ok := types.HeadName(z)
	if !ok {
		_, isRecord := z.(*types.Record)
		_, isFunc := z.(*types.Func)
		return !isRecord && !isFunc
	}
	return c.instances[types.InstanceID{Class: types.NumClass, Head: hq}] != nil
}

func (c *checker) infer(x *ctx, e syntax.Expr) (core.Expr, types.Type) {
	switch e := e.(type) {
	case *syntax.IntLit:
		return c.intLit(x, e.Span(), e.Value, e.Neg)
	case *syntax.FloatLit:
		v := e.Value
		if e.Neg {
			v = -v
		}
		return &core.Lit{Info: core.Info{Span: e.Span(), Type: types.Float}, Kind: core.LitFloat, Float: v}, types.Float
	case *syntax.StringLit:
		return &core.Lit{Info: core.Info{Span: e.Span(), Type: types.String}, Kind: core.LitString, Str: e.Value}, types.String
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
	case *syntax.RecordUpdate:
		return c.inferUpdate(x, e)
	case *syntax.Select:
		return c.inferSelect(x, e)
	case *syntax.Tuple:
		elems := make([]core.Expr, len(e.Elems))
		ts := make([]types.Type, len(e.Elems))
		for i, el := range e.Elems {
			elems[i], ts[i] = c.infer(x, el)
		}
		t := &types.Tuple{Elems: ts}
		return &core.Tuple{Info: core.Info{Span: e.Span(), Type: t}, Elems: elems}, t
	case *syntax.Array:
		elem := types.Type(c.meta())
		elems := make([]core.Expr, len(e.Elems))
		for i, el := range e.Elems {
			elems[i] = c.check(x, el, elem)
		}
		t := types.Apply(types.Array, elem)
		return &core.Array{Info: core.Info{Span: e.Span(), Type: t}, Elems: elems}, t
	case *syntax.Paren:
		return c.infer(x, e.Inner)
	case *syntax.Pipe:
		return c.inferCall(x, desugarPipe(e))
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
	if call, ok := stripParens(p.Right).(*syntax.Call); ok && p.Right == syntax.Expr(call) {
		args := append([]syntax.Expr{p.Left}, call.Args...)
		return &syntax.Call{Loc: p.Loc, Fn: call.Fn, Args: args}
	}
	return &syntax.Call{Loc: p.Loc, Fn: p.Right, Args: []syntax.Expr{p.Left}}
}

// ---------------------------------------------------------------------------
// Literals

func (c *checker) intLit(x *ctx, span diag.Span, v uint64, neg bool) (core.Expr, types.Type) {
	t := c.meta()
	num := c.classByQ[types.NumClass]
	if num == nil {
		c.errorf(CodeNoInstance, span, "integer literals need the class Num")
		return errExpr(span), types.ErrorType
	}
	fi := findMethod(num, types.FromInt.Method)
	val := int64(v)
	if neg {
		val = -val
	}
	lit := &core.Lit{Info: core.Info{Span: span, Type: types.Int64}, Kind: core.LitInt64, Int: val}
	m := &core.Method{Info: core.Info{Span: span, Type: &types.Func{Params: []types.Type{types.Int64}, Result: t, Effects: types.PureRow()}},
		Class: num.Name, Name: types.FromInt.Method, Index: fi.Index}
	x.b.wanted = append(x.b.wanted, &wanted{c: types.Constraint{Class: num.Name, Type: t}, slot: &m.Dict, span: span, literal: true})
	call := &core.Call{Info: core.Info{Span: span, Type: t}, Fn: m, Args: []core.Expr{lit}}
	c.litCalls[call] = litInfo{value: v, neg: neg}
	return call, t
}

type litInfo struct {
	value uint64
	neg   bool
}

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
			return &core.Local{Info: core.Info{Span: span, Type: v.Type}, Var: v}, v.Type
		}
	} else if g, ok := c.goQuals[q.Qualifier]; ok {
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
	cl := c.classByQ[ref.Class]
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

// ctorValue is a constructor used as a value: a nullary constructor
// builds the value, others are eta-expanded into a pure lambda.
func (c *checker) ctorValue(x *ctx, d *types.DataInfo, ct *types.CtorInfo, span diag.Span) (core.Expr, types.Type) {
	fields, res, targs := c.instCtor(d, ct)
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
	switch fn := stripParens(e.Fn).(type) {
	case *syntax.Ident:
		q := fn.Name
		if q.Qualifier == "" && x.env.lookup(q.Name) != nil {
			break
		}
		if q.Qualifier != "" {
			if g, ok := c.goQuals[q.Qualifier]; ok {
				obj := c.goMember(g, q)
				if obj == nil {
					c.inferArgs(x, e.Args)
					return errExpr(e.Span()), types.ErrorType
				}
				if obj.Kind != types.GoObjFunc {
					if obj.Kind == types.GoObjType {
						c.errorf(codeNotAFunction, fn.Span(), "%s is a Go type, not a function", q.String())
						c.inferArgs(x, e.Args)
						return errExpr(e.Span()), types.ErrorType
					}
					break
				}
				return c.goCall(x, e, obj, nil, q.String())
			}
		}
		ent, ok := c.lookupValue(q)
		if !ok {
			c.inferArgs(x, e.Args)
			return errExpr(e.Span()), types.ErrorType
		}
		switch ent.kind {
		case valCtor:
			return c.construct(x, e, ent.data, ent.ctor)
		case valOp:
			return c.perform(x, e, ent.effect, ent.op)
		}
		fnCore, ft := c.valueRef(x, ent, fn.Span())
		return c.applyFn(x, e, fnCore, ft, q.String())
	case *syntax.Select:
		recv, rt := c.infer(x, fn.X)
		if c.selectorUnknown(rt) {
			return c.deferSelect(x, fn, e, recv, rt)
		}
		if gt, ok := c.goTypeOfValue(rt); ok {
			obj := c.goSelector(gt, fn)
			if obj == nil {
				c.inferArgs(x, e.Args)
				return errExpr(e.Span()), types.ErrorType
			}
			if obj.Kind == types.GoObjMethod {
				return c.goCall(x, e, obj, recv, fn.Name)
			}
			fc, ft := c.goFieldRead(x, fn, obj, recv)
			return c.applyFn(x, e, fc, ft, fn.Name)
		}
		fc, ft := c.recordSelect(x, fn, recv, rt)
		return c.applyFn(x, e, fc, ft, fn.Name)
	}
	fnCore, ft := c.infer(x, e.Fn)
	name := ""
	if id, ok := stripParens(e.Fn).(*syntax.Ident); ok {
		name = id.Name.String()
	}
	return c.applyFn(x, e, fnCore, ft, name)
}

func isNumberLiteral(e syntax.Expr) bool {
	_, ok := stripParens(e).(*syntax.IntLit)
	return ok
}

func (c *checker) inferArgs(x *ctx, args []syntax.Expr) {
	for _, a := range args {
		c.infer(x, a)
	}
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
	f := c.expectFunc(e.Fn.Span(), ft, len(e.Args), name)
	if f == nil {
		c.inferArgs(x, e.Args)
		return errExpr(e.Span()), types.ErrorType
	}
	if len(f.Params) != len(e.Args) {
		c.arityError(e, name, len(f.Params))
		c.inferArgs(x, e.Args)
		return errExpr(e.Span()), f.Result
	}
	args := make([]core.Expr, len(e.Args))
	for i, a := range e.Args {
		args[i] = c.check(x, a, f.Params[i])
	}
	c.effects(x, e.Span(), f.Effects)
	return &core.Call{Info: core.Info{Span: e.Span(), Type: f.Result}, Fn: fnCore, Args: args}, f.Result
}

func (c *checker) arityError(e *syntax.Call, name string, want int) {
	if name == "" {
		name = "the function"
	}
	span := e.Span()
	if len(e.Args) > want {
		span = e.Args[want].Span().Join(e.Args[len(e.Args)-1].Span())
	}
	c.errorf(CodeArityMismatch, span, "%s takes %d argument%s, but %d %s given", name, want, plural(want), len(e.Args), isAre(len(e.Args)))
}

func isAre(n int) string {
	if n == 1 {
		return "is"
	}
	return "are"
}

func (c *checker) construct(x *ctx, e *syntax.Call, d *types.DataInfo, ct *types.CtorInfo) (core.Expr, types.Type) {
	fields, res, targs := c.instCtor(d, ct)
	if len(fields) != len(e.Args) {
		c.arityError(e, "the constructor "+ct.Name, len(fields))
		c.inferArgs(x, e.Args)
		return errExpr(e.Span()), res
	}
	args := make([]core.Expr, len(e.Args))
	for i, a := range e.Args {
		args[i] = c.check(x, a, fields[i])
	}
	return &core.Construct{Info: core.Info{Span: e.Span(), Type: res}, Data: d.Name, Ctor: ct.Name, Tag: ct.Tag, Args: args, TypeArgs: targs}, res
}

func (c *checker) perform(x *ctx, e *syntax.Call, ef *types.EffectInfo, op *types.OpInfo) (core.Expr, types.Type) {
	ps, res, label, targs := c.instOp(ef, op)
	if len(ps) != len(e.Args) {
		c.arityError(e, "the operation "+op.Name, len(ps))
		c.inferArgs(x, e.Args)
		return errExpr(e.Span()), res
	}
	args := make([]core.Expr, len(e.Args))
	for i, a := range e.Args {
		args[i] = c.check(x, a, ps[i])
	}
	c.effects(x, e.Span(), &types.EffectRow{Labels: []types.Type{label}})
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
		c.irrefutable(cp, p.Span(), "parameter")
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

func withLets(span diag.Span, lets []core.Stmt, body core.Expr) core.Expr {
	if len(lets) == 0 {
		return body
	}
	return &core.Block{Info: core.Info{Span: span, Type: core.TypeOf(body)}, Stmts: lets, Result: body}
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
	params, en, lets := c.bindParams(x, e.Params, ps)
	inner := &ctx{b: x.b, tvs: x.tvs, env: en, amb: row, origin: origin, lambdaInClause: x.clause != nil || x.lambdaInClause}
	var bodyCore core.Expr
	if res != nil {
		bodyCore = c.check(inner, e.Body, res)
	} else {
		var bt types.Type
		bodyCore, bt = c.infer(inner, e.Body)
		res = bt
	}
	t := &types.Func{Params: ps, Result: res, Effects: row}
	return &core.Lambda{Info: core.Info{Span: e.Span(), Type: t}, Params: params, Body: withLets(e.Body.Span(), lets, bodyCore)}, t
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
				sc := x.tvs
				if sc == nil {
					sc = newTV(nil, false)
				}
				vt = c.convType(st.Type, sc, types.KStar)
				val = c.check(&inner, st.Value, vt)
			} else {
				val, vt = c.infer(&inner, st.Value)
			}
			binds := map[string]*core.Var{}
			pat := c.pattern(&inner, st.Pattern, vt, binds)
			c.irrefutable(pat, st.Pattern.Span(), "binding")
			inner.env = c.bindAll(inner.env, binds, []syntax.Pattern{st.Pattern})
			stmts = append(stmts, &core.Let{Span: st.Span(), Pat: pat, Value: val})
		case *syntax.ExprStmt:
			ce, t := c.infer(&inner, st.X)
			if err := c.supply.Unify(types.Unit, t); err != nil && !types.ContainsError(t) {
				s := c.show(t)[0]
				start := st.X.Span()
				c.add(diag.Errorf(CodeResultDiscarded, st.X.Span(), "result discarded: this step has type %s, not Unit", s).
					WithNote("only the last expression of a block is its value; bind it to _ to discard a value on purpose").
					WithFix("discard the value explicitly", diag.TextEdit{Span: diag.Span{File: start.File, Start: start.Start, End: start.Start}, NewText: "_ = "}))
			}
			stmts = append(stmts, &core.Do{X: ce})
		}
	}
	var res core.Expr
	switch {
	case e.Result == nil:
		res = unitLit(e.Span())
		if want != nil {
			c.unify(e.Span(), want, types.Unit)
		}
	case want != nil:
		res = c.check(&inner, e.Result, want)
	default:
		res, _ = c.infer(&inner, e.Result)
	}
	if len(stmts) == 0 {
		return res
	}
	return &core.Block{Info: core.Info{Span: e.Span(), Type: core.TypeOf(res)}, Stmts: stmts, Result: res}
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
			if _, isMeta := types.Resolve(tt).(*types.Meta); isMeta {
				shown = "Int"
			}
		}
		if shown == "" {
			if err := c.supply.Unify(types.Unit, tt); err != nil && !types.ContainsError(tt) {
				shown = c.show(tt)[0]
			}
		}
		if shown != "" {
			c.add(diag.Errorf(CodeMissingElse, e.Then.Span(), "if without else must have type Unit, but this branch has type %s", shown).
				WithNote("add an `else { ... }` branch"))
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
		t = core.TypeOf(then)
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
	c.exhaustive(e, m, st)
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
			arms = append(arms, &core.Arm{Span: a.Span(), Pat: pat, Body: body(&inner, a.Body)})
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
// Records

func (c *checker) inferRecord(x *ctx, e *syntax.RecordLit) (core.Expr, types.Type) {
	var fields []core.Field
	var tfs []types.Field
	seen := map[string]diag.Span{}
	for _, f := range e.Fields {
		val, vt := c.infer(x, f.Value)
		if prev, dup := seen[f.Name.Text]; dup {
			c.add(diag.Errorf(CodeDuplicateField, f.Name.Span(), "the field %s appears twice in a record", f.Name.Text).
				WithRelated(prev, "first occurrence"))
			continue
		}
		seen[f.Name.Text] = f.Name.Span()
		fields = append(fields, core.Field{Label: f.Name.Text, Value: val})
		tfs = append(tfs, types.Field{Label: f.Name.Text, Type: vt})
	}
	t := types.Zonk(&types.Record{Fields: tfs})
	return &core.Record{Info: core.Info{Span: e.Span(), Type: t}, Fields: fields}, t
}

func (c *checker) inferUpdate(x *ctx, e *syntax.RecordUpdate) (core.Expr, types.Type) {
	base, bt := c.infer(x, e.Base)
	var tfs []types.Field
	metas := map[string]types.Type{}
	seen := map[string]diag.Span{}
	for _, f := range e.Fields {
		if prev, dup := seen[f.Name.Text]; dup {
			c.add(diag.Errorf(CodeDuplicateField, f.Name.Span(), "the field %s appears twice in a record update", f.Name.Text).
				WithRelated(prev, "first occurrence"))
			continue
		}
		seen[f.Name.Text] = f.Name.Span()
		m := c.meta()
		metas[f.Name.Text] = m
		tfs = append(tfs, types.Field{Label: f.Name.Text, Type: m})
	}
	shape := &types.Record{Fields: tfs, Tail: c.supply.Meta(types.KFieldRow, level)}
	if err := c.supply.Unify(shape, bt); err != nil {
		ue, _ := err.(*types.UnifyError)
		if ue != nil && ue.Kind == types.MissingField && !types.ContainsError(bt) {
			span := e.Span()
			for _, f := range e.Fields {
				if f.Name.Text == ue.Label {
					span = f.Name.Span()
				}
			}
			c.add(diag.Errorf(CodeUnknownField, span, "the record type %s has no field %s", c.show(bt)[0], ue.Label).
				WithNote("a record update can only replace existing fields"))
		} else {
			c.mismatch(e.Base.Span(), shape, bt, err)
		}
	}
	var fields []core.Field
	for _, f := range e.Fields {
		m, ok := metas[f.Name.Text]
		if !ok {
			continue
		}
		fields = append(fields, core.Field{Label: f.Name.Text, Value: c.check(x, f.Value, m)})
		delete(metas, f.Name.Text)
	}
	return &core.Update{Info: core.Info{Span: e.Span(), Type: bt}, Record: base, Fields: fields}, bt
}

func (c *checker) inferSelect(x *ctx, e *syntax.Select) (core.Expr, types.Type) {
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
	return c.recordSelect(x, e, recv, rt)
}

func (c *checker) recordSelect(x *ctx, e *syntax.Select, recv core.Expr, rt types.Type) (core.Expr, types.Type) {
	ft := c.meta()
	shape := &types.Record{Fields: []types.Field{{Label: e.Name, Type: ft}}, Tail: c.supply.Meta(types.KFieldRow, level)}
	if err := c.supply.Unify(shape, rt); err != nil {
		if !types.ContainsError(rt) {
			d := diag.Errorf(CodeUnknownField, e.NameSpan, "the type %s has no field %s", c.show(rt)[0], e.Name)
			if r, ok := types.Zonk(rt).(*types.Record); ok {
				var labels []string
				for _, f := range r.Fields {
					labels = append(labels, f.Label)
				}
				d = c.suggest(d, e.NameSpan, e.Name, labels)
			}
			c.add(d)
		}
		return errExpr(e.Span()), types.ErrorType
	}
	return &core.Select{Info: core.Info{Span: e.Span(), Type: ft}, Record: recv, Label: e.Name}, ft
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
	fn, ft := c.methodValue(x, e.OpPos, cl, m)
	f := types.Resolve(ft).(*types.Func)
	l := c.check(x, e.Left, f.Params[0])
	r := c.check(x, e.Right, f.Params[1])
	c.effects(x, e.Span(), f.Effects)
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
	if x.clause == nil && x.lambdaInClause {
		c.add(diag.Errorf(CodeAbortOutsideHandler, e.Span(), "abort may not appear inside a lambda").
			WithNote("the lambda could run after the match has finished, when there is nothing left to abort; abort in the operation arm itself"))
		c.infer(x, e.Value)
		return errExpr(e.Span()), types.ErrorType
	}
	if x.clause == nil {
		c.add(diag.Errorf(CodeAbortOutsideHandler, e.Span(), "abort is only allowed inside an operation arm of a match").
			WithNote("abort ends the computation that the enclosing handling match runs; write it in an arm such as `fail(e) -> abort Err(e)`"))
		c.infer(x, e.Value)
		return errExpr(e.Span()), types.ErrorType
	}
	v := c.check(x, e.Value, x.clause.result)
	t := c.meta()
	return &core.Abort{Info: core.Info{Span: e.Span(), Type: t}, Handle: x.clause.id, Value: v}, t
}

// litFits reports whether an integer literal fits the given kind.
func litFits(v uint64, neg bool, k core.LitKind) bool {
	switch k {
	case core.LitInt:
		if neg {
			return v <= 1<<31
		}
		return v <= math.MaxInt32
	default:
		if neg {
			return v <= 1<<63
		}
		return v <= math.MaxInt64
	}
}
