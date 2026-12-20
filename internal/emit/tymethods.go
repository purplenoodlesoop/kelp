package emit

// Class methods in the typed representation: a method of a statically
// known instance is a direct call of the instance's method function;
// otherwise it is a call of the dictionary's field, whose types box the
// method's own variables and higher-kinded class parameters.

import (
	"strings"

	"kelp/internal/core"
	"kelp/internal/types"
)

// callEnvs returns the environments in which a declaration's types render
// as the caller's typed values (typed) and as the callee's compiled
// signature (boxed): kind * variables are Go type arguments in both,
// higher-kinded ones are boxed by the callee.
func (f *tfn) callEnvs(vars []*types.Var, args []types.Type) (typed, boxed *tenv, hkt bool) {
	typed, boxed = newEnv(f.env), newEnv(f.env)
	for i, v := range vars {
		if i >= len(args) {
			break
		}
		switch {
		case isStar(v.Kind):
			g := f.e.gt(f.env, args[i])
			typed.vars[v], boxed.vars[v] = g, g
		case isEffectRow(v.Kind), isFieldRow(v.Kind):
		default:
			typed.hinst[v] = args[i]
			boxed.hkt[v] = true
			hkt = true
		}
	}
	return typed, boxed, hkt
}

// methodScheme returns the class method's scheme and the variables of its
// own, after the class parameter.
func (f *tfn) methodInfo(class types.QName, index int) (*types.ClassInfo, *types.MethodInfo) {
	info := f.e.classes[class]
	if info == nil || index >= len(info.Methods) {
		f.e.fail("unknown method %d of class %s", index, class)
	}
	return info, info.Methods[index]
}

func (f *tfn) methodCall(b *block, m *core.Method, mdicts []core.Dict, args []core.Expr) gexpr {
	info, mi := f.methodInfo(m.Class, m.Index)
	mf, ok := mi.Scheme.Type.(*types.Func)
	if !ok || len(mf.Params) != len(args) {
		f.e.fail("call of method %s with %d arguments", mi.Name, len(args))
	}
	vs := f.values(b, args)
	sub := map[*types.Var]types.Type{}
	for i, v := range mi.Scheme.Vars {
		if i < len(m.TypeArgs) {
			sub[v] = m.TypeArgs[i]
		}
	}
	labels, tail := rowSplit(mf.Effects)
	lsub := map[*types.Var]types.Type{}
	for k, v := range sub {
		lsub[k] = v
	}
	if _, ct := f.dictConstraint(m.Dict); ct != nil {
		lsub[info.Param] = ct
	}
	var hidden []string
	for _, l := range labels {
		hidden = append(hidden, f.handler(types.Subst(l, lsub)))
	}
	if di, ok := m.Dict.(*core.DictInst); ok {
		if tail != nil {
			hidden = append(hidden, f.ctxFor(types.Subst(tail, sub)))
		}
		for _, v := range mi.Scheme.Vars {
			if !isStar(v.Kind) && !isEffectRow(v.Kind) && !isFieldRow(v.Kind) {
				f.e.fail("method %s has a higher-kinded variable of its own; calling it at a known instance is not designed (open question)", mi.Name)
			}
		}
		module := di.Module
		if module == "" {
			module = di.ID.Class.Module
		}
		targs := f.kindStarArgs(di.TypeArgs)
		for i, v := range mi.Scheme.Vars {
			if isStar(v.Kind) && i < len(m.TypeArgs) {
				targs = append(targs, f.e.gt(f.env, m.TypeArgs[i]))
			}
		}
		id := f.e.qual(module) + core.InstanceMethodIdent(di.ID, mi.Name) + typeArgList(targs)
		return impure(id+"("+joinArgs(hidden, f.dictArgs(di.Args), f.dictArgs(mdicts), codes(vs))+")", "")
	}
	// A dictionary field: a function value taking the context.
	typed, boxed := f.methodEnvs(info, mi, m)
	ctx := "nil"
	if rowNeedsCtx(types.Subst(mf.Effects, sub).(*types.EffectRow)) {
		ctx = f.fullCtx()
	}
	for _, c := range mi.Scheme.Constraints {
		if isStar(types.KindOf(c.Type)) {
			f.e.fail("method %s has a class constraint on a variable of its own; passing it through a dictionary field is not designed (open question)", mi.Name)
		}
	}
	cs := make([]string, len(vs))
	for i, v := range vs {
		cs[i] = f.e.conv(v.code, mf.Params[i], typed, boxed, true)
	}
	call := f.dict(m.Dict) + ".M" + itoa(m.Index) + "(" + joinArgs([]string{ctx}, f.dictArgs(mdicts), cs) + ")"
	return impure(f.e.conv(call, mf.Result, typed, boxed, false), "")
}

// methodEnvs returns the environments rendering a method's declared types
// as the caller's typed values and as the dictionary field's types.
func (f *tfn) methodEnvs(info *types.ClassInfo, mi *types.MethodInfo, m *core.Method) (*tenv, *tenv) {
	typed, boxed := newEnv(f.env), newEnv(f.env)
	_, ct := f.dictConstraint(m.Dict)
	if ct == nil {
		f.e.fail("dictionary of %s without a known type", m.Class)
	}
	if isStar(info.Param.Kind) {
		g := f.e.gt(f.env, ct)
		typed.vars[info.Param], boxed.vars[info.Param] = g, g
	} else {
		typed.hinst[info.Param] = ct
		boxed.hkt[info.Param] = true
	}
	for i, v := range mi.Scheme.Vars {
		if !isStar(v.Kind) || i >= len(m.TypeArgs) {
			continue
		}
		typed.vars[v] = f.e.gt(f.env, m.TypeArgs[i])
		boxed.vars[v] = "any"
	}
	return typed, boxed
}

// methodValue compiles a method that is not called: a function value.
func (f *tfn) methodValue(b *block, m *core.Method, mdicts []core.Dict, t types.Type) gexpr {
	ft, ok := types.Resolve(t).(*types.Func)
	if !ok {
		f.e.fail("method %s used as a non-function value", m.Name)
	}
	// Build the value as a lambda calling the method, so that both the
	// direct and the dictionary path are reused.
	var params []*core.Var
	var args []core.Expr
	for i, p := range ft.Params {
		v := &core.Var{Name: "p", ID: -1 - i, Type: p}
		params = append(params, v)
		args = append(args, &core.Local{Info: core.Info{Type: p}, Var: v})
		f.e.used[v] = true
	}
	var fn core.Expr = m
	if len(mdicts) > 0 {
		fn = &core.DictApp{Info: core.Info{Type: t}, Fn: m, Dicts: mdicts}
	}
	call := &core.Call{Info: core.Info{Span: f.span, Type: ft.Result}, Fn: fn, Args: args}
	return pure(f.lambda(params, ft, call), "")
}

// needsCtx reports whether evaluating x (outside nested function values,
// clauses and handled bodies) passes the full context to a callee.
func (e *temitter) needsCtx(x core.Expr) bool {
	found := false
	var walk func(x core.Expr)
	walk = func(x core.Expr) {
		if found || x == nil {
			return
		}
		switch x := x.(type) {
		case *core.Lambda:
			return
		case *core.Handle:
			// Its body is a scope of its own and its clauses are separate Go
			// functions; only the return clause runs in this scope.
			if x.Return != nil {
				walk(x.Return.Body)
			}
			return
		case *core.Call:
			if needsCtxCall(x) {
				found = true
				return
			}
		}
		forChildren(x, walk)
	}
	walk(x)
	return found
}

func needsCtxCall(c *core.Call) bool {
	switch fn := c.Fn.(type) {
	case *core.Global:
		return globalTailNeedsCtx(fn)
	case *core.DictApp:
		if g, ok := fn.Fn.(*core.Global); ok {
			return globalTailNeedsCtx(g)
		}
		return true
	case *core.Method:
		return true
	}
	if ft, ok := types.Resolve(core.TypeOf(c.Fn)).(*types.Func); ok {
		return rowNeedsCtx(ft.Effects)
	}
	return true
}

func globalTailNeedsCtx(g *core.Global) bool {
	if g.Scheme == nil {
		return true
	}
	f, ok := g.Scheme.Type.(*types.Func)
	if !ok {
		return false
	}
	_, tail := rowSplit(f.Effects)
	if tail == nil {
		return false
	}
	sub := map[*types.Var]types.Type{}
	for i, v := range g.Scheme.Vars {
		if i < len(g.TypeArgs) {
			sub[v] = g.TypeArgs[i]
		}
	}
	if r, ok := types.Resolve(types.Subst(tail, sub)).(*types.EffectRow); ok {
		return rowNeedsCtx(r)
	}
	return true
}

// walkExpr calls fn on x and every expression nested in it, including
// function bodies and clauses.
func walkExpr(x core.Expr, fn func(core.Expr)) {
	if x == nil {
		return
	}
	fn(x)
	forChildren(x, func(c core.Expr) { walkExpr(c, fn) })
}

// forChildren calls fn on the direct subexpressions of x.
func forChildren(x core.Expr, fn func(core.Expr)) {
	switch x := x.(type) {
	case *core.DictApp:
		fn(x.Fn)
	case *core.Call:
		fn(x.Fn)
		for _, a := range x.Args {
			fn(a)
		}
	case *core.Perform:
		for _, a := range x.Args {
			fn(a)
		}
	case *core.GoCall:
		if x.Recv != nil {
			fn(x.Recv)
		}
		for _, a := range x.Args {
			fn(a)
		}
	case *core.GoRead:
		if x.Recv != nil {
			fn(x.Recv)
		}
	case *core.Construct:
		for _, a := range x.Args {
			fn(a)
		}
	case *core.Lambda:
		fn(x.Body)
	case *core.Block:
		for _, s := range x.Stmts {
			switch s := s.(type) {
			case *core.Let:
				fn(s.Value)
			case *core.Do:
				fn(s.X)
			}
		}
		fn(x.Result)
	case *core.If:
		fn(x.Cond)
		fn(x.Then)
		fn(x.Else)
	case *core.Match:
		fn(x.Scrutinee)
		for _, a := range x.Arms {
			fn(a.Body)
		}
	case *core.BoolOp:
		fn(x.X)
		if x.Y != nil {
			fn(x.Y)
		}
	case *core.Tuple:
		for _, a := range x.Elems {
			fn(a)
		}
	case *core.Array:
		for _, a := range x.Elems {
			fn(a)
		}
	case *core.Record:
		for _, fl := range x.Fields {
			fn(fl.Value)
		}
	case *core.Select:
		fn(x.Record)
	case *core.Update:
		fn(x.Record)
		for _, fl := range x.Fields {
			fn(fl.Value)
		}
	case *core.Handle:
		fn(x.Body)
		for _, h := range x.Effects {
			for _, c := range h.Clauses {
				fn(c.Body)
			}
		}
		if x.Return != nil {
			fn(x.Return.Body)
		}
	case *core.Abort:
		fn(x.Value)
	}
}

func dictTypeName(class types.QName) string { return core.DictTypeIdent(class.Name) }

func core_escape(s string) string { return core.Escape(s) }

var _ = strings.Join
