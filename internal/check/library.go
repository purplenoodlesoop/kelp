package check

import (
	"go/token"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/goimport"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// A library that Go calls (SPEC.md section 9, "Kelp called from Go"). Its entry
// point is a function that handles an effect,
//
//	a library[Go, Async, r](a fn[Edge, Go, Async, r]() serve)
//
// and Go calls the operations of the effect. What the generated package needs
// of it is a function that runs library with a serve that hands each operation
// to the runtime and then waits for as long as the process lives. It is written
// here, in core, as a function that passes Kelp functions to Go: all that holds
// for such functions then holds for these, and neither the emitter nor the
// optimizer has to know about libraries.

// libraryEntry finds the effect that library handles, and what library is when
// its type variables are () and no effects. It reports what is wrong and
// returns nil.
func (c *checker) libraryEntry(td *topDef) (effect types.Type, fn *core.Global) {
	bad := func(why string) (types.Type, *core.Global) {
		c.add(diag.Errorf(CodeBadLibrary, td.nameSpan(), "library must be declared as `a library[Go, Async, r](a fn[E, Go, Async, r]() serve)`: %s", why).
			WithNote("E is an effect of the program, whose operations are what Go can call").
			WithNote("its type here is %s", c.printer().Scheme(td.scheme)))
		return nil, nil
	}
	if td.fn == nil {
		return bad("it is no function")
	}
	if len(td.scheme.Constraints) > 0 {
		return bad("nobody can give it the instances of a class")
	}
	sub := map[*types.Var]types.Type{}
	var targs []types.Type
	for _, v := range td.scheme.Vars {
		var t types.Type = types.Unit
		switch types.ResolveKind(v.Kind) {
		case types.Kind(types.KEffectRow):
			t = &types.EffectRow{}
		case types.Kind(types.KStar):
		default:
			return bad("the variable " + v.Name + " stands for something that takes arguments")
		}
		sub[v] = t
		targs = append(targs, t)
	}
	f := types.Zonk(types.Subst(td.scheme.Type, sub)).(*types.Func)
	for _, l := range f.Effects.Labels {
		if !runtimeEffect(l) {
			return bad("it can require only Go and Async, and not " + c.show(l)[0])
		}
	}
	if len(f.Params) != 1 {
		return bad("it takes one parameter, serve")
	}
	serve, ok := f.Params[0].(*types.Func)
	if !ok || len(serve.Params) > 0 || !types.Equal(serve.Result, types.Unit) || !types.Equal(f.Result, types.Unit) {
		return bad("serve is a function without parameters, and library returns what serve returns")
	}
	for _, l := range serve.Effects.Labels {
		switch {
		case runtimeEffect(l):
		case effect != nil:
			return bad("it handles one effect, and here are " + c.show(effect)[0] + " and " + c.show(l)[0])
		default:
			effect = l
		}
	}
	if effect == nil {
		return bad("serve performs no effect of the program")
	}
	return effect, &core.Global{Info: core.Info{Span: td.nameSpan(), Type: f}, Name: td.q, Arity: 1, TypeArgs: targs, Scheme: td.scheme}
}

// addLibrary adds the start function of a library to its entry module, and
// the list of what Go can call.
func (c *checker) addLibrary(mod *core.Module) {
	td := c.defByName["library"]
	if td == nil || td.scheme == nil || types.ContainsError(td.scheme.Type) {
		return // the driver reports that there is none
	}
	effect, library := c.libraryEntry(td)
	if effect == nil {
		return
	}
	head, eargs := types.Spine(effect)
	info := c.effectByQ[head.(*types.Con).Name]
	sub := map[*types.Var]types.Type{}
	for i, v := range info.Params {
		sub[v] = eargs[i]
	}
	span := td.nameSpan()
	unit := core.Info{Span: span, Type: types.Unit}
	runtime := func(at diag.Span, name string, async bool, params []types.GoValue, args ...core.Expr) core.Stmt {
		return &core.Do{X: &core.GoCall{Info: core.Info{Span: at, Type: types.Unit}, Args: args, Obj: &types.GoObject{
			Kind: types.GoObjFunc, Pkg: core.RuntimePackage, Name: name,
			Func: &types.GoFunc{Params: params, Results: []types.GoValue{}, Result: types.Unit, Context: async}}}}
	}
	body := &core.Block{Info: unit, Result: &core.Lit{Info: unit, Kind: core.LitUnit}}
	body.Stmts = append(body.Stmts, runtime(span, "Serving", false, []types.GoValue{}))
	names := map[string]string{}
	for i, op := range info.Ops {
		if types.ContainsError(op.Result) || slices.ContainsFunc(op.Params, types.ContainsError) {
			continue // reported where it is
		}
		lf := &core.LibraryFunc{Name: op.Name}
		at := span
		if d := c.effectDecl(info.Name); d != nil {
			at, lf.Doc = d.Ops[i].Name.Span(), d.Ops[i].Doc
			for _, p := range d.Ops[i].Params {
				if p.Name != nil {
					lf.Params = append(lf.Params, p.Name.Text)
				} else {
					lf.Params = append(lf.Params, "")
				}
			}
		}
		exported, why := exportedName(op.Name)
		if other := names[exported]; why == "" && other != "" {
			why = "its name in Go is " + exported + ", which is that of " + other
		}
		names[exported], lf.Exported = op.Name, exported
		if why == "" && len(op.Vars) > 0 {
			why = "it is generic"
		}
		var call *core.Lambda
		if why == "" {
			call = c.operationCall(info, op, effect, eargs, sub, at)
			lf.Plan, why = c.libraryPlan(call.Type.(*types.Func), effect)
		}
		if why != "" {
			d := diag.Errorf(CodeBadLibrary, at, "Go cannot call %s: %s", op.Name, why)
			if strings.HasSuffix(why, notInGo) {
				d = d.WithNote("what crosses is text, numbers, Bool, the types of Go packages, and Go.Slice, Go.Map and Go.Ptr of those")
			}
			c.add(d)
			continue
		}
		body.Stmts = append(body.Stmts, runtime(at, "Publish", false,
			[]types.GoValue{{Go: goimport.Basic("string"), Kelp: types.String, Conv: types.ConvAssert}, lf.Plan},
			&core.Lit{Info: core.Info{Span: at, Type: types.String}, Kind: core.LitString, Str: op.Name}, call))
		mod.Library = append(mod.Library, lf)
	}
	serve := library.Type.(*types.Func).Params[0].(*types.Func)
	async := slices.ContainsFunc(serve.Effects.Labels, func(l types.Type) bool { return isEffect(l, types.AsyncEffect) })
	wait := "Serve"
	if !async {
		wait = "ServeAlways"
	}
	body.Stmts = append(body.Stmts, runtime(span, wait, async, []types.GoValue{}))
	start := &core.Call{Info: unit, Fn: library, Args: []core.Expr{&core.Lambda{Info: core.Info{Span: span, Type: serve}, Body: body}}}
	mod.Defs = append(mod.Defs, &core.Def{Name: c.q(core.LibraryStart), Span: span, Exported: true, Body: start,
		Scheme: &types.Scheme{Type: &types.Func{Result: types.Unit, Effects: library.Type.(*types.Func).Effects}}})
}

func (c *checker) effectDecl(q types.QName) *syntax.EffectDecl {
	for _, le := range c.effDecls {
		if le.info.Name == q {
			return le.decl
		}
	}
	return nil
}

// operationCall is a function that performs an operation. The operation says
// that it failed with a Result<Go.Error, a>, which becomes the failure
// Fail<Go.Error>, and so the error that Go gets.
func (c *checker) operationCall(info *types.EffectInfo, op *types.OpInfo, effect types.Type, eargs []types.Type, sub map[*types.Var]types.Type, at diag.Span) *core.Lambda {
	of := func(t types.Type) core.Info { return core.Info{Span: at, Type: t} }
	result := types.Zonk(types.Subst(op.Result, sub))
	perform := &core.Perform{Info: of(result), Effect: info.Name, Op: op.Name, Index: op.Index, TypeArgs: eargs}
	call := &core.Lambda{Body: perform}
	ft := &types.Func{Result: result, Effects: &types.EffectRow{Labels: []types.Type{effect}}}
	for _, p := range op.Params {
		t := types.Zonk(types.Subst(p, sub))
		v := c.freshVar("p", t)
		ft.Params = append(ft.Params, t)
		call.Params = append(call.Params, v)
		perform.Args = append(perform.Args, &core.Local{Info: of(t), Var: v})
	}
	head, args := types.Spine(result)
	if con, ok := head.(*types.Con); ok && con.Name == types.ResultName && types.Equal(args[0], types.GoError) {
		fail := types.Apply(effectCon(c.effectByQ[types.FailEffect]), types.GoError)
		failed, value := c.freshVar("error", types.GoError), c.freshVar("value", args[1])
		arm := func(ctor string, v *core.Var, body core.Expr) *core.Arm {
			for _, ct := range c.dataByQ[types.ResultName].Ctors {
				if ct.Name == ctor {
					return &core.Arm{Span: at, Body: body, Pat: &core.PCtor{Info: of(result), Data: types.ResultName, Ctor: ctor, Tag: ct.Tag, TypeArgs: args,
						Args: []core.Pattern{&core.PVar{Info: of(v.Type), Var: v}}}}
				}
			}
			panic("Result has no " + ctor)
		}
		call.Body = &core.Match{Info: of(args[1]), Scrutinee: perform, Arms: []*core.Arm{
			arm("Err", failed, &core.Perform{Info: of(args[1]), Effect: types.FailEffect, Op: "raise", TypeArgs: []types.Type{types.GoError, args[1]},
				Args: []core.Expr{&core.Local{Info: of(types.GoError), Var: failed}}}),
			arm("Ok", value, &core.Local{Info: of(args[1]), Var: value}),
		}}
		ft.Result = args[1]
		ft.Effects = types.Zonk(&types.EffectRow{Labels: []types.Type{effect, fail}}).(*types.EffectRow)
	}
	call.Info = of(ft)
	return call
}

// exportedName is the name of a function in Go, or why it has none.
func exportedName(name string) (exported, why string) {
	if syntax.IsPrivateName(name) {
		return "", "a name with a leading _ is private"
	}
	r, n := utf8.DecodeRuneInString(name)
	if exported = string(unicode.ToUpper(r)) + name[n:]; !token.IsExported(exported) {
		return "", "the name of an exported Go function begins with an upper-case letter, and that of this one has none"
	}
	return exported, ""
}

// libraryPlan plans how Go calls a Kelp function that performs the effect
// handled, or says why it cannot.
func (c *checker) libraryPlan(f *types.Func, handled types.Type) (types.GoValue, string) {
	g, why := c.goSignature(f, handled)
	if why != "" {
		return types.GoValue{}, why
	}
	plan, err := (&goimport.Planner{}).Plan(g, false)
	if c.cfg.Go != nil {
		plan, err = c.cfg.Go.Plan(g, false)
	}
	if err != nil {
		return types.GoValue{}, err.Error()
	}
	for i, p := range f.Params {
		if given := plan.Func.Params[i].Kelp; !types.Equal(types.Zonk(given), types.Zonk(p)) {
			return types.GoValue{}, "its parameter " + strconv.Itoa(i+1) + " is " + c.show(p)[0] + ", and Go gives " + c.show(given)[0]
		}
	}
	return plan, ""
}

// goSignature is the Go function type of a Kelp function that Go calls, or
// why there is none. handled is an effect that is handled where the function is
// handed over.
func (c *checker) goSignature(f *types.Func, handled types.Type) (types.GoType, string) {
	var params, results []types.GoType
	for i, p := range f.Params {
		if h, args := types.Spine(types.Resolve(p)); len(args) == 1 && types.Equal(args[0], types.GoError) {
			if con, ok := h.(*types.Con); ok && con.Name == types.OptionName {
				params = append(params, goimport.ErrorType()) // nil is None
				continue
			}
		}
		g, why := c.goSide(p)
		if why != "" {
			return g, "its parameter " + strconv.Itoa(i+1) + " " + why
		}
		params = append(params, g)
	}
	parts := []types.Type{f.Result}
	if t, ok := types.Resolve(f.Result).(*types.Tuple); ok {
		parts = t.Elems
	} else if types.Equal(f.Result, types.Unit) {
		parts = nil
	}
	if n := len(parts); n > 0 && types.Equal(parts[n-1], types.GoError) {
		return types.GoType{}, "its result ends in a Go.Error, which in Go says that it failed: return a Result<Go.Error, a>"
	}
	for i, p := range parts {
		g, why := c.goSide(p)
		if why != "" {
			if len(parts) > 1 {
				return g, "part " + strconv.Itoa(i+1) + " of its result " + why
			}
			return g, "its result " + why
		}
		results = append(results, g)
	}
	if f.Effects != nil && f.Effects.Tail != nil {
		return types.GoType{}, "it requires whatever a row variable stands for"
	}
	if f.Effects != nil {
		for _, l := range f.Effects.Labels {
			if runtimeEffect(l) || handled != nil && types.Equal(l, handled) {
				continue
			}
			if app, ok := types.Resolve(l).(*types.App); !ok || !isEffect(l, types.FailEffect) || !types.Equal(app.Arg, types.GoError) {
				return types.GoType{}, "it requires " + c.show(l)[0] + ", and Go provides only Go, Async and Fail<Go.Error>"
			}
			results = append(results, goimport.ErrorType())
		}
	}
	return goimport.Func(params, slices.Clip(results), false), ""
}

const notInGo = ", which is not one of Go's"

// goSide is the Go type of a value that crosses, or why there is none.
func (c *checker) goSide(t types.Type) (types.GoType, string) {
	if f, ok := types.Resolve(t).(*types.Func); ok {
		g, why := c.goSignature(f, nil)
		if why != "" {
			why = "is a function that Go cannot have: " + why
		}
		return g, why
	}
	g, ok := goimport.GoTypeOf(t)
	switch {
	case !ok:
		return g, "has the type " + c.show(t)[0] + notInGo
	case types.HoldsHidden(t):
		return g, "has the type " + c.show(t)[0] + ", which its Go package keeps to itself"
	}
	return g, ""
}
