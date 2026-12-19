package emit

import (
	"kelp/internal/core"
	"kelp/internal/types"
)

const M = "Main"

// mainB builds a Main module out of scenarios. Every scenario adds
// definitions and a list of (function, expected output) checks: each
// function is a Main definition of arity 0 returning a String.
type mainB struct {
	id      *ids
	m       *core.Module
	handles int
	checks  []check
}

type check struct{ fn, want string }

func newMain() *mainB {
	return &mainB{id: &ids{}, m: &core.Module{Name: M, File: "Main.kelp", Imports: []string{P, types.GoModule}}}
}

func (b *mainB) def(d *core.Def) *core.Def {
	if d.Span.File == "" {
		d.Span = sp("Main.kelp", len(b.m.Defs)+1, 1)
	}
	b.m.Defs = append(b.m.Defs, d)
	return d
}

func (b *mainB) check(name string, body core.Expr, want string) {
	b.def(fnDef(M, name, nil, body))
	b.checks = append(b.checks, check{name, want})
}

func (b *mainB) handleID() int { b.handles++; return b.handles }

func mg(name string, arity int) *core.Global { return gl(M, name, arity) }

// typed sets the type of a local reference.
func locT(v *core.Var, t types.Type) core.Expr {
	return &core.Local{Info: core.Info{Type: t}, Var: v}
}

var (
	tList  = q(M, "List")
	eAsk   = q(M, "Ask")
	eExc   = q(M, "Exc")
	eOther = q(M, "Other")
)

func cons(x, xs core.Expr) core.Expr { return con(tList, "Cons", 0, x, xs) }
func nilL() core.Expr                { return con(tList, "Nil", 1) }
func list(xs ...int64) core.Expr {
	e := nilL()
	for i := len(xs) - 1; i >= 0; i-- {
		e = cons(iLit(xs[i]), e)
	}
	return e
}

func ask() core.Expr                { return perform(eAsk, "ask", 0) }
func raise(x core.Expr) core.Expr   { return perform(eExc, "raise", 0, x) }
func iadd(x, y core.Expr) core.Expr { return add(numInt(), x, y) }
func isub(x, y core.Expr) core.Expr { return sub(numInt(), x, y) }
func imul(x, y core.Expr) core.Expr { return mul(numInt(), x, y) }
func ieq(x, y core.Expr) core.Expr  { return eq(eqInt(), x, y) }

// scenarioNum: arithmetic through a Num dictionary, fromInt.
func (b *mainB) scenarioNum() {
	id := b.id
	dN := id.d("dNum", cNum)
	x, y := id.v("x"), id.v("y")
	b.def(fnDef(M, "sumSq", []*core.Var{x, y},
		add(dref(dN), mul(dref(dN), loc(x), loc(x)), mul(dref(dN), loc(y), loc(y))), dN))
	dN2 := id.d("dNum", cNum)
	z := id.v("z")
	b.def(fnDef(M, "twice", []*core.Var{z},
		mul(dref(dN2), loc(z), call(meth(dref(dN2), cNum, "fromInt", 6), i64Lit(2))), dN2))
	b.check("tNum", cat(
		intShow(call(dapp(glD(M, "sumSq", 2, 1), numInt()), iLit(3), iLit(4))), sLit(" "),
		intShow(call(dapp(glD(M, "twice", 1, 1), numInt()), iLit(21))), sLit(" "),
		intShow(call(meth(numInt(), cNum, "negate", 5), iLit(7))), sLit(" "),
		intShow(call(meth(numInt(), cNum, "mod", 4), iLit(-7), iLit(3)))),
		"25 42 -7 -1")
}

// scenarioRec: recursion, self tail calls as loops, closures capturing
// loop parameters.
func (b *mainB) scenarioRec() {
	id := b.id
	n := id.v("n")
	b.def(fnDef(M, "fact", []*core.Var{n},
		iff(ieq(loc(n), iLit(0)), iLit(1), imul(loc(n), call(mg("fact", 1), isub(loc(n), iLit(1)))))))
	n2, acc := id.v("n"), id.v("acc")
	b.def(fnDef(M, "sumTo", []*core.Var{n2, acc},
		iff(ieq(loc(n2), iLit(0)), loc(acc), call(mg("sumTo", 2), isub(loc(n2), iLit(1)), iadd(loc(acc), loc(n2))))))
	n3, acc3 := id.v("n"), id.v("acc")
	b.def(fnDef(M, "collect", []*core.Var{n3, acc3},
		iff(ieq(loc(n3), iLit(0)), loc(acc3),
			call(mg("collect", 2), isub(loc(n3), iLit(1)), call(pre("arrayAppend", 2), loc(acc3), arr(lam(nil, loc(n3))))))))
	fs, s, f := id.v("fs"), id.v("s"), id.v("f")
	b.def(fnDef(M, "sumThunks", []*core.Var{fs},
		call(pre("arrayFold", 3), iLit(0), lam([]*core.Var{s, f}, iadd(loc(s), call(loc(f)))), loc(fs))))
	b.check("tRec", cat(
		intShow(call(mg("fact", 1), iLit(10))), sLit(" "),
		intShow(call(mg("sumTo", 2), iLit(100000), iLit(0))), sLit(" "),
		intShow(call(mg("sumThunks", 1), call(mg("collect", 2), iLit(4), arr())))),
		"3628800 705082704 10")
}

// scenarioData: data types, nested patterns tried in order, literal
// patterns, matches in value position.
func (b *mainB) scenarioData() {
	id := b.id
	b.m.Data = append(b.m.Data, &types.DataInfo{Name: tList, Ctors: []*types.CtorInfo{
		{Name: "Cons", Tag: 0, Fields: []types.Type{types.Int, &types.Con{Name: tList, Kind: types.KStar}}},
		{Name: "Nil", Tag: 1},
	}})
	xs, r := id.v("xs"), id.v("r")
	b.def(fnDef(M, "len", []*core.Var{xs}, match(loc(xs),
		arm(pcon(tList, "Nil", 1), iLit(0)),
		arm(pcon(tList, "Cons", 0, pwild(), pvar(r)), iadd(iLit(1), call(mg("len", 1), loc(r)))))))
	ys, y, x, rest, unused := id.v("xs"), id.v("y"), id.v("x"), id.v("rest"), id.v("unused")
	b.def(fnDef(M, "describe", []*core.Var{ys}, match(loc(ys),
		arm(pcon(tList, "Cons", 0, plit(iLit(1)), pcon(tList, "Cons", 0, pvar(y), pvar(unused))), cat(sLit("one then "), intShow(loc(y)))),
		arm(pcon(tList, "Cons", 0, pvar(x), pcon(tList, "Nil", 1)), cat(sLit("single "), intShow(loc(x)))),
		arm(pcon(tList, "Cons", 0, pwild(), pcon(tList, "Cons", 0, pwild(), pvar(rest))), cat(sLit("long, rest "), intShow(call(mg("len", 1), loc(rest))))),
		arm(pcon(tList, "Nil", 1), sLit("empty")))))
	o, v := id.v("o"), id.v("v")
	b.def(fnDef(M, "label", []*core.Var{o}, cat(sLit("<"), match(loc(o),
		arm(pcon(tOption, "Some", 0, pvar(v)), intShow(loc(v))),
		arm(pcon(tOption, "None", 1), sLit("-"))), sLit(">"))))
	s := id.v("s")
	b.def(fnDef(M, "classify", []*core.Var{s}, match(loc(s),
		arm(plit(sLit("a")), iLit(1)),
		arm(plit(sLit("b")), iLit(2)),
		arm(pwild(), iLit(0)))))
	bb := id.v("b")
	b.def(fnDef(M, "yesno", []*core.Var{bb}, match(loc(bb),
		arm(plit(bLit(true)), sLit("yes")),
		arm(plit(bLit(false)), sLit("no")))))
	p, pa, pb := id.v("p"), id.v("a"), id.v("b")
	b.def(fnDef(M, "swapSum", []*core.Var{p}, blk(iadd(loc(pa), loc(pb)),
		let(ptup(pvar(pa), pvar(pb)), loc(p)))))
	ls := id.v("l")
	b.check("tData", cat(
		call(mg("describe", 1), list(1, 2, 3)), sLit("|"),
		call(mg("describe", 1), list(5)), sLit("|"),
		call(mg("describe", 1), list(1)), sLit("|"),
		call(mg("describe", 1), list(4, 5, 6, 7)), sLit("|"),
		call(mg("describe", 1), list()), sLit("|"),
		call(mg("label", 1), some(iLit(3))), call(mg("label", 1), none()), sLit("|"),
		intShow(iadd(call(mg("classify", 1), sLit("b")), call(mg("classify", 1), sLit("zz")))), sLit("|"),
		call(mg("yesno", 1), ieq(iLit(1), iLit(1))), call(mg("yesno", 1), and(bLit(true), bLit(false))), sLit("|"),
		intShow(call(mg("swapSum", 1), tup(iLit(20), iLit(22)))), sLit("|"),
		blk(intShow(call(mg("len", 1), loc(ls))), let(pvar(ls), list(9, 9, 9)))),
		"one then 2|single 5|single 1|long, rest 2|empty|<3><->|2|yesno|42|3")
}

// scenarioRecords: record literals, closed and row-polymorphic access,
// update, record patterns, evaluation order of fields.
func (b *mainB) scenarioRecords() {
	id := b.id
	person := &types.Record{Fields: []types.Field{{Label: "age", Type: types.Int}, {Label: "name", Type: types.String}}}
	open := &types.Record{Fields: []types.Field{{Label: "name", Type: types.String}}, Tail: &types.Var{Name: "r", Kind: types.KFieldRow}}
	name, age := id.v("name"), id.v("age")
	mk := fnDef(M, "mk", []*core.Var{name, age}, rec(fld("name", loc(name)), fld("age", loc(age))))
	b.def(mk)
	p := id.v("p")
	b.def(fnDef(M, "older", []*core.Var{p}, &core.Update{Record: locT(p, person),
		Fields: []core.Field{fld("age", iadd(sel(locT(p, person), "age"), iLit(1)))}}))
	r := id.v("r")
	b.def(fnDef(M, "getName", []*core.Var{r}, sel(locT(r, open), "name")))
	r2 := id.v("r")
	b.def(fnDef(M, "rename", []*core.Var{r2}, &core.Update{Record: locT(r2, open),
		Fields: []core.Field{fld("name", sLit("Bob"))}}))
	q1, a := id.v("q"), id.v("a")
	b.check("tRecords", blk(cat(
		call(mg("getName", 1), loc(q1)), sLit(" "),
		intShow(sel(locT(q1, person), "age")), sLit(" "),
		match(locT(q1, person), arm(&core.PRecord{Info: core.Info{Type: person}, Fields: []core.PField{pfld("age", pvar(a))}}, intShow(loc(a)))), sLit(" "),
		call(mg("getName", 1), call(mg("rename", 1), loc(q1)))),
		let(pvar(q1), call(mg("older", 1), call(mg("mk", 2), sLit("Ann"), iLit(41))))),
		"Ann 42 42 Bob")
}

// scenarioClosures: lambdas capturing locals and parameters.
func (b *mainB) scenarioClosures() {
	id := b.id
	n, x := id.v("n"), id.v("x")
	b.def(fnDef(M, "adder", []*core.Var{n}, lam([]*core.Var{x}, iadd(loc(x), loc(n)))))
	f, g, y := id.v("f"), id.v("g"), id.v("y")
	b.def(fnDef(M, "compose", []*core.Var{f, g}, lam([]*core.Var{y}, call(loc(f), call(loc(g), loc(y))))))
	k, h := id.v("k"), id.v("h")
	b.check("tClosures", blk(cat(
		intShow(call(call(mg("compose", 2), call(mg("adder", 1), iLit(1)), call(mg("adder", 1), iLit(10))), iLit(5))), sLit(" "),
		intShow(call(loc(h), iLit(2)))),
		let(pvar(k), iLit(100)),
		let(pvar(h), lam([]*core.Var{id.v("z")}, loc(k)))),
		"16 100")
}

// scenarioFunctor: a higher-kinded Functor dictionary at two instances.
func (b *mainB) scenarioFunctor() {
	id := b.id
	dF := id.d("dFunctor", cFunctor)
	xs, x := id.v("xs"), id.v("x")
	b.def(fnDef(M, "incAll", []*core.Var{xs},
		call(meth(dref(dF), cFunctor, "map", 0), lam([]*core.Var{x}, iadd(loc(x), iLit(1))), loc(xs)), dF))
	ys, acc, e := id.v("ys"), id.v("acc"), id.v("e")
	b.def(fnDef(M, "showArr", []*core.Var{ys}, call(pre("arrayFold", 3), sLit(""),
		lam([]*core.Var{acc, e}, cat(loc(acc), intShow(loc(e)), sLit(";"))), loc(ys))))
	showOpt := inst(cShow, tOption, P, showInt())
	b.check("tFunctor", cat(
		call(meth(showOpt, cShow, "show", 0), call(dapp(glD(M, "incAll", 1, 1), inst(cFunctor, tOption, P)), some(iLit(41)))), sLit(" "),
		call(meth(showOpt, cShow, "show", 0), call(dapp(glD(M, "incAll", 1, 1), inst(cFunctor, tOption, P)), none())), sLit(" "),
		call(mg("showArr", 1), call(dapp(glD(M, "incAll", 1, 1), inst(cFunctor, tArray, P)), arr(iLit(1), iLit(2), iLit(3)))), sLit(" "),
		// default method through a dictionary built with context
		call(mg("yesno", 1), call(meth(inst(cEq, tOption, P, eqInt()), cEq, "neq", 1), some(iLit(1)), some(iLit(2)))),
		call(mg("yesno", 1), call(meth(inst(cOrd, tInt, P), cOrd, "lt", 1), iLit(1), iLit(2))),
		call(mg("yesno", 1), call(meth(inst(cEq, tOption, P, eqInt()), cEq, "eq", 0), none(), none()))),
		"Some(42) None 2;3;4; yesyesyes")
}

// scenarioEffects: a user effect with tail-resumptive handlers, return
// clauses, clauses performing the outer handler's effect.
func (b *mainB) scenarioEffects() {
	b.m.Effects = append(b.m.Effects,
		&types.EffectInfo{Name: eAsk, Ops: []*types.OpInfo{{Name: "ask", Index: 0}}},
		&types.EffectInfo{Name: eExc, Ops: []*types.OpInfo{{Name: "raise", Index: 0}}},
		&types.EffectInfo{Name: eOther, Ops: []*types.OpInfo{{Name: "other", Index: 0}}},
	)
	id := b.id
	b.def(fnDef(M, "prog", nil, iadd(ask(), imul(ask(), iLit(2)))))
	h1 := b.handleID()
	h2 := b.handleID()
	rx := id.v("x")
	h3, h4 := b.handleID(), b.handleID()
	b.check("tEffects", cat(
		intShow(handle(h1, call(mg("prog", 0)), nil, handler(eAsk, clause("ask", 0, nil, iLit(7))))), sLit(" "),
		intShow(handle(h2, call(mg("prog", 0)), &core.ReturnClause{Param: rx, Body: imul(loc(rx), iLit(10))},
			handler(eAsk, clause("ask", 0, nil, iLit(1))))), sLit(" "),
		intShow(handle(h3,
			handle(h4, call(mg("prog", 0)), nil, handler(eAsk, clause("ask", 0, nil, iadd(ask(), iLit(1))))),
			nil, handler(eAsk, clause("ask", 0, nil, iLit(10)))))),
		"21 30 33")
}

// scenarioAbort: abort crossing other handlers, nested handlers of the
// same effect, and recursive handlers told apart by frame identity.
func (b *mainB) scenarioAbort() {
	id := b.id
	e1 := id.v("e")
	ha, hb := b.handleID(), b.handleID()
	b.def(fnDef(M, "abortA", nil, handle(ha,
		iadd(handle(hb, iadd(raise(iLit(5)), iLit(1)), nil, handler(eAsk, clause("ask", 0, nil, iLit(0)))), iLit(100)),
		nil, handler(eExc, clause("raise", 0, []*core.Var{e1}, abort(ha, imul(loc(e1), iLit(2))))))))
	ei, eo := id.v("e"), id.v("e")
	hi, ho := b.handleID(), b.handleID()
	b.def(fnDef(M, "abortB", nil, handle(ho,
		handle(hi, raise(iLit(1)), nil, handler(eExc, clause("raise", 0, []*core.Var{ei}, raise(iadd(loc(ei), iLit(1)))))),
		nil, handler(eExc, clause("raise", 0, []*core.Var{eo}, abort(ho, loc(eo)))))))
	n, er := id.v("n"), id.v("e")
	hr := b.handleID()
	b.def(fnDef(M, "depth", []*core.Var{n}, handle(hr,
		iff(ieq(loc(n), iLit(0)), raise(iLit(0)), iadd(call(mg("depth", 1), isub(loc(n), iLit(1))), iLit(1))),
		nil, handler(eExc, clause("raise", 0, []*core.Var{er},
			iff(ieq(loc(n), iLit(2)), abort(hr, iadd(loc(er), iLit(100))), raise(iadd(loc(er), iLit(1)))))))))
	// several effects in one handle, abort from a lambda inside a clause
	hm := b.handleID()
	em := id.v("e")
	b.def(fnDef(M, "multi", nil, handle(hm, iadd(ask(), raise(iLit(3))), nil,
		handler(eAsk, clause("ask", 0, nil, iLit(1000))),
		handler(eExc, clause("raise", 0, []*core.Var{em}, call(lam(nil, abort(hm, imul(loc(em), iLit(3))))))))))
	b.check("tAbort", cat(
		intShow(call(mg("abortA", 0))), sLit(" "),
		intShow(call(mg("abortB", 0))), sLit(" "),
		intShow(call(mg("depth", 1), iLit(4))), sLit(" "),
		intShow(call(mg("multi", 0)))),
		"10 2 104 9")
}

// scenarioState: runState, and record fields evaluated in source order.
func (b *mainB) scenarioState() {
	id := b.id
	nv := id.v("n")
	get := perform(eState, "get", 0)
	put := func(x core.Expr) core.Expr { return perform(eState, "put", 1, x) }
	b.def(fnDef(M, "next", nil, blk(loc(nv), let(pvar(nv), get), do(put(iadd(loc(nv), iLit(1)))))))
	ab := &types.Record{Fields: []types.Field{{Label: "a", Type: types.Int}, {Label: "b", Type: types.Int}}}
	r, res, s, st := id.v("r"), id.v("res"), id.v("s"), id.v("st")
	body := blk(cat(intShow(sel(locT(r, ab), "a")), intShow(sel(locT(r, ab), "b"))),
		let(pvar(r), rec(fld("b", call(mg("next", 0))), fld("a", call(mg("next", 0))))),
		do(put(imul(get, iLit(2)))))
	b.check("tState", blk(match(loc(res), arm(ptup(pvar(s), pvar(st)), cat(loc(s), sLit(" "), intShow(loc(st))))),
		let(pvar(res), call(pre("runState", 2), iLit(10), lam(nil, body)))),
		"1110 24")
}

// scenarioTry: try over Fail.
func (b *mainB) scenarioTry() {
	id := b.id
	x, y := id.v("x"), id.v("y")
	b.def(fnDef(M, "safeDiv", []*core.Var{x, y},
		iff(ieq(loc(y), iLit(0)), fail(sLit("div by zero")), call(meth(numInt(), cNum, "div", 3), loc(x), loc(y)))))
	r, v, e := id.v("r"), id.v("v"), id.v("e")
	b.def(fnDef(M, "showRes", []*core.Var{r}, match(loc(r),
		arm(pcon(tResult, "Ok", 1, pvar(v)), cat(sLit("Ok "), intShow(loc(v)))),
		arm(pcon(tResult, "Err", 0, pvar(e)), cat(sLit("Err "), loc(e))))))
	b.check("tTry", cat(
		call(mg("showRes", 1), call(pre("try", 1), lam(nil, call(mg("safeDiv", 2), iLit(10), iLit(2))))), sLit("; "),
		call(mg("showRes", 1), call(pre("try", 1), lam(nil, call(mg("safeDiv", 2), iLit(1), iLit(0)))))),
		"Ok 5; Err div by zero")
}

// Go members used by the tests.
var (
	goAtoi = goFunc("strconv", "Atoi", &types.GoFunc{
		Params:  []types.GoValue{param(gString, types.ConvAssert)},
		Results: []types.GoValue{param(gInt, types.ConvIntFromGo)},
		Error:   true,
	})
	goMap = goFunc("strings", "Map", &types.GoFunc{
		Params: []types.GoValue{
			{Go: gFunc([]types.GoType{gRune}, []types.GoType{gRune}), Conv: types.ConvWrapKelpFunc, Func: &types.GoFunc{
				Params:  []types.GoValue{param(gRune, types.ConvNone)},
				Results: []types.GoValue{param(gRune, types.ConvAssert)},
			}},
			param(gString, types.ConvAssert),
		},
		Results: []types.GoValue{param(gString, types.ConvNone)},
	})
	goFieldsFunc = goFunc("strings", "FieldsFunc", &types.GoFunc{
		Params: []types.GoValue{
			param(gString, types.ConvAssert),
			{Go: gFunc([]types.GoType{gRune}, []types.GoType{gBool}), Conv: types.ConvWrapKelpFunc, Func: &types.GoFunc{
				Params:  []types.GoValue{param(gRune, types.ConvNone)},
				Results: []types.GoValue{param(gBool, types.ConvAssert)},
			}},
		},
		Results: []types.GoValue{{Go: gSlice(gString), Conv: types.ConvNone, NilCheck: true}},
	})
	goNewReplacer = goFunc("strings", "NewReplacer", &types.GoFunc{
		Variadic: &types.GoValue{Go: gString, Conv: types.ConvAssert},
		Results:  []types.GoValue{{Go: gPtr(gNamed("strings", "Replacer")), Conv: types.ConvNone, NilCheck: true}},
	})
	goReplace = func() *types.GoObject {
		recv := gPtr(gNamed("strings", "Replacer"))
		return &types.GoObject{Kind: types.GoObjMethod, Pkg: "strings", Name: "Replace", Recv: &recv, Func: &types.GoFunc{
			Params:  []types.GoValue{param(gString, types.ConvAssert)},
			Results: []types.GoValue{param(gString, types.ConvNone)},
		}}
	}()
	goURLParse = goFunc("net/url", "Parse", &types.GoFunc{
		Params:  []types.GoValue{param(gString, types.ConvAssert)},
		Results: []types.GoValue{{Go: gPtr(gNamed("net/url", "URL")), Conv: types.ConvNone, NilCheck: true}},
		Error:   true,
	})
	goURLHost = func() *types.GoObject {
		recv := gPtr(gNamed("net/url", "URL"))
		v := param(gString, types.ConvNone)
		return &types.GoObject{Kind: types.GoObjField, Pkg: "net/url", Name: "Host", Recv: &recv, Value: &v}
	}()
	goSwapper = goFunc("reflect", "Swapper", &types.GoFunc{
		Params: []types.GoValue{param(gAny, types.ConvNone)},
		Results: []types.GoValue{{Go: gFunc([]types.GoType{gInt, gInt}, nil), Conv: types.ConvWrapGoFunc, NilCheck: true,
			Func: &types.GoFunc{Params: []types.GoValue{param(gInt, types.ConvIntToGo), param(gInt, types.ConvIntToGo)}}}},
	})
	goPi = func() *types.GoObject {
		v := param(gBasic("float64"), types.ConvNone)
		return &types.GoObject{Kind: types.GoObjConst, Pkg: "math", Name: "Pi", Value: &v}
	}()
	goIntSize = func() *types.GoObject {
		v := param(gInt, types.ConvIntFromGo)
		return &types.GoObject{Kind: types.GoObjConst, Pkg: "strconv", Name: "IntSize", Value: &v}
	}()
	goErrorsNew = goFunc("errors", "New", &types.GoFunc{
		Params:  []types.GoValue{param(gString, types.ConvAssert)},
		Results: []types.GoValue{{Go: gError, Conv: types.ConvNone, NilCheck: true}},
	})
	goUnwrap = goFunc("errors", "Unwrap", &types.GoFunc{
		Params:  []types.GoValue{param(gError, types.ConvAssert)},
		Results: []types.GoValue{{Go: gError, Conv: types.ConvNone, NilCheck: true}},
	})
	goRepeat = goFunc("strings", "Repeat", &types.GoFunc{
		Params:  []types.GoValue{param(gString, types.ConvAssert), param(gInt, types.ConvIntToGo)},
		Results: []types.GoValue{param(gString, types.ConvNone)},
	})
	goPrintln = goFunc("fmt", "Println", &types.GoFunc{
		Variadic: &types.GoValue{Go: gAny, Conv: types.ConvNone},
		Results:  []types.GoValue{param(gInt, types.ConvIntFromGo)},
		Error:    true,
	})
)

func goRead(o *types.GoObject, recv core.Expr) *core.GoRead { return &core.GoRead{Obj: o, Recv: recv} }

func stdGoG(name string) *core.Global { return gl(types.GoModule, name, 1) }

// scenarioGo: Go calls with error results, callbacks, a Go func result,
// a variadic function, a method, a field, constants.
func (b *mainB) scenarioGo() {
	b.m.GoImports = append(b.m.GoImports,
		core.GoImport{Path: "strconv", Alias: "Strconv"},
		core.GoImport{Path: "strings", Alias: "Strings"},
		core.GoImport{Path: "net/url", Alias: "Url"},
		core.GoImport{Path: "reflect", Alias: "Reflect"},
		core.GoImport{Path: "math", Alias: "Math"},
	)
	id := b.id
	s := id.v("s")
	b.def(fnDef(M, "atoi", []*core.Var{s}, goCall(goAtoi, nil, loc(s))))
	r, v, e := id.v("r"), id.v("v"), id.v("e")
	b.def(fnDef(M, "showRes64", []*core.Var{r}, match(loc(r),
		arm(pcon(tResult, "Ok", 1, pvar(v)), cat(sLit("Ok "), call(pre("int64Show", 1), loc(v)))),
		arm(pcon(tResult, "Err", 0, pvar(e)), cat(sLit("Err "), call(stdGoG("errorMessage"), loc(e)))))))
	rr := id.v("r")
	c := id.v("c")
	acc, w := id.v("acc"), id.v("w")
	sl, swap, u, uv, ue := id.v("sl"), id.v("swap"), id.v("u"), id.v("uv"), id.v("ue")
	join := func(x core.Expr) core.Expr {
		return call(pre("arrayFold", 3), sLit(""), lam([]*core.Var{acc, w}, cat(loc(acc), loc(w), sLit("/"))), x)
	}
	b.check("tGo", blk(cat(
		call(mg("showRes64", 1), call(pre("try", 1), lam(nil, call(mg("atoi", 1), sLit("42"))))), sLit("; "),
		call(mg("showRes64", 1), call(pre("try", 1), lam(nil, call(mg("atoi", 1), sLit("x"))))), sLit("; "),
		goCall(goMap, nil, lam([]*core.Var{rr}, iadd(loc(rr), iLit(1))), sLit("HAL")), sLit("; "),
		join(call(stdGoG("sliceToArray"), goCall(goFieldsFunc, nil, sLit("a,b,,c"), lam([]*core.Var{c}, ieq(loc(c), iLit(',')))))), sLit("; "),
		goCall(goReplace, goCall(goNewReplacer, nil, sLit("a"), sLit("o"), sLit("n"), sLit("m")), sLit("banana")), sLit("; "),
		join(call(stdGoG("sliceToArray"), loc(sl))), sLit("; "),
		match(loc(u),
			arm(pcon(tResult, "Ok", 1, pvar(uv)), goRead(goURLHost, loc(uv))),
			arm(pcon(tResult, "Err", 0, pvar(ue)), call(stdGoG("errorMessage"), loc(ue)))), sLit("; "),
		call(pre("floatShow", 1), goRead(goPi, nil)), sLit(" "),
		call(pre("int64Show", 1), goRead(goIntSize, nil))),
		let(pvar(sl), call(stdGoG("stringsToSlice"), arr(sLit("x"), sLit("y"), sLit("z")))),
		let(pvar(swap), goCall(goSwapper, nil, loc(sl))),
		do(call(loc(swap), i64Lit(0), i64Lit(2))),
		let(pvar(u), call(pre("try", 1), lam(nil, goCall(goURLParse, nil, sLit("http://example.com/x")))))),
		`Ok 42; Err strconv.Atoi: parsing "x": invalid syntax; IBM; a/b/c/; bomomo; z/y/x/; example.com; 3.141592653589793 64`)
}

// scenarioValues: lazily initialised top-level values, values with
// dictionaries, evaluation order with spilled arguments.
func (b *mainB) scenarioValues() {
	b.def(valDef(M, "answer", call(mg("sumTo", 2), iLit(6), iLit(36))))
	dN := b.id.d("dNum", cNum)
	b.def(valDef(M, "zero", call(meth(dref(dN), cNum, "fromInt", 6), i64Lit(0)), dN))
	b.check("tValues", cat(intShow(gl(M, "answer", -1)), sLit(" "), intShow(dapp(glD(M, "zero", -1, 1), numInt()))), "57 0")
}

// buildMain assembles all scenarios.
func buildMain() *mainB {
	b := newMain()
	b.scenarioNum()
	b.scenarioRec()
	b.scenarioData()
	b.scenarioRecords()
	b.scenarioClosures()
	b.scenarioFunctor()
	b.scenarioEffects()
	b.scenarioAbort()
	b.scenarioState()
	b.scenarioTry()
	b.scenarioGo()
	b.scenarioValues()
	return b
}
