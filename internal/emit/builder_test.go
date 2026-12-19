package emit

// Builders for hand-written core modules. The checker is written
// concurrently, so the emitter is tested on core built directly.

import (
	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/types"
)

const P = "Std.Prelude"

func q(mod, name string) types.QName { return types.QName{Module: mod, Name: name} }

var (
	cEq      = q(P, "Eq")
	cOrd     = q(P, "Ord")
	cShow    = q(P, "Show")
	cNum     = q(P, "Num")
	cFunctor = q(P, "Functor")

	tOption   = q(P, "Option")
	tResult   = q(P, "Result")
	tOrdering = q(P, "Ordering")
	tInt      = types.Int.Name
	tArray    = types.Array.Name
	tString   = types.String.Name
)

// ids hands out variable IDs, unique per module.
type ids struct{ n int }

func (i *ids) v(name string) *core.Var { i.n++; return &core.Var{Name: name, ID: i.n} }
func (i *ids) d(name string, class types.QName) *core.DictVar {
	i.n++
	return &core.DictVar{Name: name, ID: i.n, Constraint: types.Constraint{Class: class}}
}
func (i *ids) vs(names ...string) []*core.Var {
	out := make([]*core.Var, len(names))
	for j, n := range names {
		out[j] = i.v(n)
	}
	return out
}

func sp(file string, line, col int) diag.Span {
	return diag.Span{File: file, Start: diag.Pos{Offset: line*10 + col, Line: line, Col: col},
		End: diag.Pos{Offset: line*10 + col + 5, Line: line, Col: col + 5}}
}

func iLit(n int64) *core.Lit    { return &core.Lit{Kind: core.LitInt, Int: n} }
func i64Lit(n int64) *core.Lit  { return &core.Lit{Kind: core.LitInt64, Int: n} }
func fLit(f float64) *core.Lit  { return &core.Lit{Kind: core.LitFloat, Float: f} }
func sLit(s string) *core.Lit   { return &core.Lit{Kind: core.LitString, Str: s} }
func bLit(b bool) *core.Lit     { return &core.Lit{Kind: core.LitBool, Bool: b} }
func unit() *core.Lit           { return &core.Lit{Kind: core.LitUnit} }
func loc(v *core.Var) core.Expr { return &core.Local{Var: v} }

func gl(mod, name string, arity int) *core.Global {
	return &core.Global{Name: q(mod, name), Arity: arity}
}
func glD(mod, name string, arity, dicts int) *core.Global {
	return &core.Global{Name: q(mod, name), Arity: arity, Dicts: dicts}
}
func call(fn core.Expr, args ...core.Expr) *core.Call { return &core.Call{Fn: fn, Args: args} }
func dapp(fn core.Expr, ds ...core.Dict) *core.DictApp {
	return &core.DictApp{Fn: fn, Dicts: ds}
}
func meth(d core.Dict, class types.QName, name string, index int) *core.Method {
	return &core.Method{Dict: d, Class: class, Name: name, Index: index}
}
func inst(class, head types.QName, module string, args ...core.Dict) *core.DictInst {
	return &core.DictInst{ID: types.InstanceID{Class: class, Head: head}, Module: module, Args: args}
}
func dref(v *core.DictVar) *core.DictRef { return &core.DictRef{Var: v} }
func lam(params []*core.Var, body core.Expr) *core.Lambda {
	if params == nil {
		params = []*core.Var{}
	}
	return &core.Lambda{Params: params, Body: body}
}
func blk(result core.Expr, stmts ...core.Stmt) *core.Block {
	return &core.Block{Stmts: stmts, Result: result}
}
func let(p core.Pattern, v core.Expr) *core.Let { return &core.Let{Pat: p, Value: v} }
func do(x core.Expr) *core.Do                   { return &core.Do{X: x} }
func iff(c, t, e core.Expr) *core.If            { return &core.If{Cond: c, Then: t, Else: e} }
func match(s core.Expr, arms ...*core.Arm) *core.Match {
	return &core.Match{Scrutinee: s, Arms: arms}
}
func arm(p core.Pattern, body core.Expr) *core.Arm { return &core.Arm{Pat: p, Body: body} }
func con(data types.QName, ctor string, tag int, args ...core.Expr) *core.Construct {
	return &core.Construct{Data: data, Ctor: ctor, Tag: tag, Args: args}
}
func pcon(data types.QName, ctor string, tag int, args ...core.Pattern) *core.PCtor {
	return &core.PCtor{Data: data, Ctor: ctor, Tag: tag, Args: args}
}
func pvar(v *core.Var) *core.PVar               { return &core.PVar{Var: v} }
func pwild() *core.PWild                        { return &core.PWild{} }
func plit(l *core.Lit) *core.PLit               { return &core.PLit{Lit: l} }
func ptup(ps ...core.Pattern) *core.PTuple      { return &core.PTuple{Elems: ps} }
func tup(es ...core.Expr) *core.Tuple           { return &core.Tuple{Elems: es} }
func arr(es ...core.Expr) *core.Array           { return &core.Array{Elems: es} }
func and(x, y core.Expr) *core.BoolOp           { return &core.BoolOp{Op: core.And, X: x, Y: y} }
func or(x, y core.Expr) *core.BoolOp            { return &core.BoolOp{Op: core.Or, X: x, Y: y} }
func not(x core.Expr) *core.BoolOp              { return &core.BoolOp{Op: core.Not, X: x} }
func abort(h int, v core.Expr) *core.Abort      { return &core.Abort{Handle: h, Value: v} }
func sel(r core.Expr, l string) *core.Select    { return &core.Select{Record: r, Label: l} }
func fld(l string, v core.Expr) core.Field      { return core.Field{Label: l, Value: v} }
func rec(fs ...core.Field) *core.Record         { return &core.Record{Fields: fs} }
func pfld(l string, p core.Pattern) core.PField { return core.PField{Label: l, Pat: p} }

func perform(eff types.QName, op string, idx int, args ...core.Expr) *core.Perform {
	return &core.Perform{Effect: eff, Op: op, Index: idx, Args: args}
}

func clause(op string, idx int, params []*core.Var, body core.Expr) *core.Clause {
	return &core.Clause{Op: op, Index: idx, Params: params, Body: body}
}

func handle(id int, body core.Expr, ret *core.ReturnClause, hs ...*core.Handler) *core.Handle {
	return &core.Handle{ID: id, Body: body, Effects: hs, Return: ret}
}

func handler(eff types.QName, cs ...*core.Clause) *core.Handler {
	return &core.Handler{Effect: eff, Clauses: cs}
}

// fnScheme is a scheme of a function of n parameters; the emitter only
// looks at the arity.
func fnScheme(n int) *types.Scheme {
	ps := make([]types.Type, n)
	for i := range ps {
		ps[i] = types.Int
	}
	return types.Mono(&types.Func{Params: ps, Result: types.Int, Effects: types.PureRow()})
}

func fnDef(mod, name string, params []*core.Var, body core.Expr, dicts ...*core.DictVar) *core.Def {
	if params == nil {
		params = []*core.Var{}
	}
	return &core.Def{Name: q(mod, name), Scheme: fnScheme(len(params)), Params: params, Body: body, Dicts: dicts}
}

func valDef(mod, name string, body core.Expr, dicts ...*core.DictVar) *core.Def {
	return &core.Def{Name: q(mod, name), Scheme: types.Mono(types.Int), Body: body, Dicts: dicts}
}

func nativeDef(mod, name string, arity int) *core.Def {
	return &core.Def{Name: q(mod, name), Scheme: fnScheme(arity), Native: true}
}

func classInfo(name types.QName, supers []types.QName, methods ...string) *types.ClassInfo {
	ci := &types.ClassInfo{Name: name, Param: &types.Var{Name: "a", Kind: types.KStar}}
	for _, s := range supers {
		ci.Supers = append(ci.Supers, types.Constraint{Class: s, Type: ci.Param})
	}
	for i, m := range methods {
		ci.Methods = append(ci.Methods, &types.MethodInfo{Name: m, Index: i, Scheme: fnScheme(2)})
	}
	return ci
}

func instInfo(class, head types.QName, module string) *types.InstanceInfo {
	return &types.InstanceInfo{ID: types.InstanceID{Class: class, Head: head}, Module: module, Type: &types.Con{Name: head, Kind: types.KStar}}
}

func impl(name string, idx int, params []*core.Var, body core.Expr) *core.MethodImpl {
	return &core.MethodImpl{Name: name, Index: idx, Params: params, Body: body}
}

func dflt(name string, idx int) *core.MethodImpl {
	return &core.MethodImpl{Name: name, Index: idx, Default: true}
}

// Prelude helpers used by scenario modules.

func pre(name string, arity int) *core.Global { return gl(P, name, arity) }
func cat(xs ...core.Expr) core.Expr {
	e := xs[0]
	for _, x := range xs[1:] {
		e = call(pre("stringAppend", 2), e, x)
	}
	return e
}
func numInt() *core.DictInst  { return inst(cNum, tInt, P) }
func showInt() *core.DictInst { return inst(cShow, tInt, P) }
func eqInt() *core.DictInst   { return inst(cEq, tInt, P) }
func intShow(x core.Expr) core.Expr {
	return call(meth(showInt(), cShow, "show", 0), x)
}
func add(d core.Dict, x, y core.Expr) core.Expr { return call(meth(d, cNum, "add", 0), x, y) }
func sub(d core.Dict, x, y core.Expr) core.Expr { return call(meth(d, cNum, "sub", 1), x, y) }
func mul(d core.Dict, x, y core.Expr) core.Expr { return call(meth(d, cNum, "mul", 2), x, y) }
func eq(d core.Dict, x, y core.Expr) core.Expr  { return call(meth(d, cEq, "eq", 0), x, y) }
func some(x core.Expr) core.Expr                { return con(tOption, "Some", 0, x) }
func none() core.Expr                           { return con(tOption, "None", 1) }

var (
	eFail  = types.FailEffect
	eState = types.StateEffect
)

func fail(x core.Expr) core.Expr { return perform(eFail, "fail", 0, x) }

// prelude builds a hand-written core module standing in for the real
// Std.Prelude: classes with superclasses and defaults, instances with and
// without context, natives, try (handle with abort and return), and
// literal patterns.
func prelude() *core.Module {
	id := &ids{}
	m := &core.Module{Name: P, File: "$std/Std/Prelude.kelp"}
	a := &types.Var{Name: "a", Kind: types.KStar}
	m.Data = []*types.DataInfo{
		{Name: tOption, Params: []*types.Var{a}, Ctors: []*types.CtorInfo{{Name: "Some", Tag: 0, Fields: []types.Type{a}}, {Name: "None", Tag: 1}}},
		{Name: tResult, Params: []*types.Var{a, a}, Ctors: []*types.CtorInfo{{Name: "Err", Tag: 0, Fields: []types.Type{a}}, {Name: "Ok", Tag: 1, Fields: []types.Type{a}}}},
		{Name: tOrdering, Ctors: []*types.CtorInfo{{Name: "Less", Tag: 0}, {Name: "Equal", Tag: 1}, {Name: "Greater", Tag: 2}}},
	}
	m.Effects = []*types.EffectInfo{
		{Name: eFail, Ops: []*types.OpInfo{{Name: "fail", Index: 0}}},
		{Name: eState, Ops: []*types.OpInfo{{Name: "get", Index: 0}, {Name: "put", Index: 1}}},
	}

	// class Eq<a> { eq, neq; neq(x, y) = !eq(x, y) }
	eqC := classInfo(cEq, nil, "eq", "neq")
	eqC.Methods[1].HasDefault = true
	dE := id.d("dEq", cEq)
	x, y := id.v("x"), id.v("y")
	neqDefault := fnDef(P, core.DefaultMethodName("Eq", "neq"), []*core.Var{x, y},
		not(call(meth(dref(dE), cEq, "eq", 0), loc(x), loc(y))), dE)
	// class Ord<a>: Eq<a> { compare, lt; lt(x, y) = match compare(x, y) { Less => True, _ => False } }
	ordC := classInfo(cOrd, []types.QName{cEq}, "compare", "lt")
	ordC.Methods[1].HasDefault = true
	dO := id.d("dOrd", cOrd)
	x2, y2 := id.v("x"), id.v("y")
	ltDefault := fnDef(P, core.DefaultMethodName("Ord", "lt"), []*core.Var{x2, y2},
		match(call(meth(dref(dO), cOrd, "compare", 0), loc(x2), loc(y2)),
			arm(pcon(tOrdering, "Less", 0), bLit(true)),
			arm(pwild(), bLit(false))), dO)
	m.Classes = []*core.Class{
		{Info: eqC, Defaults: []*core.Def{neqDefault}},
		{Info: ordC, Defaults: []*core.Def{ltDefault}},
		{Info: classInfo(cShow, nil, "show")},
		{Info: classInfo(cNum, nil, "add", "sub", "mul", "div", "mod", "negate", "fromInt")},
		{Info: classInfo(cFunctor, nil, "map")},
	}

	bin := func(native string) (*core.Var, *core.Var, core.Expr, []*core.Var) {
		x, y := id.v("x"), id.v("y")
		return x, y, call(pre(native, 2), loc(x), loc(y)), []*core.Var{x, y}
	}
	un := func(native string) ([]*core.Var, core.Expr) {
		x := id.v("x")
		return []*core.Var{x}, call(pre(native, 1), loc(x))
	}
	_, _, eqB, eqP := bin("intEq")
	_, _, cmpB, cmpP := bin("intCmp")
	showP, showB := un("intShow")
	numMethods := []*core.MethodImpl{}
	for i, n := range []string{"intAdd", "intSub", "intMul", "intDiv", "intMod"} {
		_, _, b, ps := bin(n)
		numMethods = append(numMethods, impl([]string{"add", "sub", "mul", "div", "mod"}[i], i, ps, b))
	}
	negP, negB := un("intNegate")
	fromP, fromB := un("intFromInt64")
	numMethods = append(numMethods, impl("negate", 5, negP, negB), impl("fromInt", 6, fromP, fromB))

	// instance Show<Option<a>> where Show<a>
	dSA := id.d("dShowA", cShow)
	o, sx := id.v("o"), id.v("x")
	showOpt := &core.Instance{
		Info:    instInfo(cShow, tOption, P),
		Context: []*core.DictVar{dSA},
		Methods: []*core.MethodImpl{impl("show", 0, []*core.Var{o}, match(loc(o),
			arm(pcon(tOption, "Some", 0, pvar(sx)), cat(sLit("Some("), call(meth(dref(dSA), cShow, "show", 0), loc(sx)), sLit(")"))),
			arm(pcon(tOption, "None", 1), sLit("None"))))},
	}
	// instance Eq<Option<a>> where Eq<a>: a match on a tuple literal.
	dEA := id.d("dEqA", cEq)
	ox, oy, ea, eb := id.v("x"), id.v("y"), id.v("a"), id.v("b")
	eqOpt := &core.Instance{
		Info:    instInfo(cEq, tOption, P),
		Context: []*core.DictVar{dEA},
		Methods: []*core.MethodImpl{
			impl("eq", 0, []*core.Var{ox, oy}, match(tup(loc(ox), loc(oy)),
				arm(ptup(pcon(tOption, "Some", 0, pvar(ea)), pcon(tOption, "Some", 0, pvar(eb))), eq(dref(dEA), loc(ea), loc(eb))),
				arm(ptup(pcon(tOption, "None", 1), pcon(tOption, "None", 1)), bLit(true)),
				arm(pwild(), bLit(false)))),
			dflt("neq", 1),
		},
	}
	// instance Functor<Option>
	mf, mo, mx := id.v("f"), id.v("o"), id.v("x")
	fOpt := &core.Instance{
		Info: instInfo(cFunctor, tOption, P),
		Methods: []*core.MethodImpl{impl("map", 0, []*core.Var{mf, mo}, match(loc(mo),
			arm(pcon(tOption, "Some", 0, pvar(mx)), some(call(loc(mf), loc(mx)))),
			arm(pcon(tOption, "None", 1), none())))},
	}
	af, axs := id.v("f"), id.v("xs")
	fArr := &core.Instance{
		Info:    instInfo(cFunctor, tArray, P),
		Methods: []*core.MethodImpl{impl("map", 0, []*core.Var{af, axs}, call(pre("arrayMap", 2), loc(af), loc(axs)))},
	}
	m.Instances = []*core.Instance{
		{Info: instInfo(cEq, tInt, P), Methods: []*core.MethodImpl{impl("eq", 0, eqP, eqB), dflt("neq", 1)}},
		{Info: instInfo(cOrd, tInt, P), Supers: []core.Dict{eqInt()},
			Methods: []*core.MethodImpl{impl("compare", 0, cmpP, call(pre("ordering", 1), cmpB)), dflt("lt", 1)}},
		{Info: instInfo(cShow, tInt, P), Methods: []*core.MethodImpl{impl("show", 0, showP, showB)}},
		{Info: instInfo(cNum, tInt, P), Methods: numMethods},
		showOpt, eqOpt, fOpt, fArr,
	}

	// ordering(c) = match c { -1 => Less, 0 => Equal, _ => Greater }
	c := id.v("c")
	ordering := fnDef(P, "ordering", []*core.Var{c}, match(loc(c),
		arm(plit(iLit(-1)), con(tOrdering, "Less", 0)),
		arm(plit(iLit(0)), con(tOrdering, "Equal", 1)),
		arm(pwild(), con(tOrdering, "Greater", 2))))
	// try(action) = handle action() { fail(e) => abort Err(e), return(x) => Ok(x) }
	act, fe, rx := id.v("action"), id.v("e"), id.v("x")
	try := fnDef(P, "try", []*core.Var{act}, handle(1, call(loc(act)),
		&core.ReturnClause{Param: rx, Body: con(tResult, "Ok", 1, loc(rx))},
		handler(eFail, clause("fail", 0, []*core.Var{fe}, abort(1, con(tResult, "Err", 0, loc(fe)))))))
	try.Exported = true

	m.Defs = []*core.Def{ordering, try}
	for _, n := range []struct {
		name  string
		arity int
	}{
		{"intEq", 2}, {"intCmp", 2}, {"intShow", 1}, {"intAdd", 2}, {"intSub", 2}, {"intMul", 2},
		{"intDiv", 2}, {"intMod", 2}, {"intNegate", 1}, {"intFromInt64", 1}, {"stringAppend", 2},
		{"stringEq", 2}, {"stringQuote", 1}, {"arrayMap", 2}, {"arrayFold", 3}, {"arrayLength", 1},
		{"arrayGet", 2}, {"arrayAppend", 2}, {"runState", 2}, {"floatShow", 1}, {"int64Show", 1},
	} {
		m.Defs = append(m.Defs, nativeDef(P, n.name, n.arity))
	}
	return m
}

// stdGo builds Std.Go with a few of its natives.
func stdGo() *core.Module {
	m := &core.Module{Name: types.GoModule, File: "$std/Std/Go.kelp", Imports: []string{P}}
	for _, n := range []string{"errorMessage", "sliceToArray", "stringsToSlice", "bytesToString", "stringToBytes"} {
		d := nativeDef(types.GoModule, n, 1)
		d.Exported = true
		m.Defs = append(m.Defs, d)
	}
	return m
}

// Go types and plans for the standard library members the tests call.

func gBasic(n string) types.GoType { return types.GoType{Kind: types.GoBasicType, Basic: n} }
func gNamed(pkg, n string) types.GoType {
	return types.GoType{Kind: types.GoNamedType, Pkg: pkg, Name: n}
}
func gPtr(t types.GoType) types.GoType { return types.GoType{Kind: types.GoPointerType, Elem: &t} }
func gSlice(t types.GoType) types.GoType {
	return types.GoType{Kind: types.GoSliceType, Elem: &t}
}

var (
	gString = gBasic("string")
	gInt    = gBasic("int")
	gRune   = gBasic("int32")
	gBool   = gBasic("bool")
	gError  = gNamed("", "error")
	gAny    = types.GoType{Kind: types.GoAnyType}
)

func gFunc(params, results []types.GoType) types.GoType {
	return types.GoType{Kind: types.GoFuncType, Sig: &types.GoSignature{Params: params, Results: results}}
}

func param(t types.GoType, c types.GoConv) types.GoValue { return types.GoValue{Go: t, Conv: c} }

func goFunc(pkg, name string, fn *types.GoFunc) *types.GoObject {
	return &types.GoObject{Kind: types.GoObjFunc, Pkg: pkg, Name: name, Func: fn}
}

func goCall(o *types.GoObject, recv core.Expr, args ...core.Expr) *core.GoCall {
	return &core.GoCall{Obj: o, Recv: recv, Args: args}
}
