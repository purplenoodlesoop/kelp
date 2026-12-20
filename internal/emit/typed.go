package emit

// The typed representation of a module (doc/typed-representation.md).

import (
	"fmt"
	"strings"

	"kelp/internal/core"
	"kelp/internal/types"
)

func newTEmitter(m *core.Module, opt Options) *temitter {
	e := &temitter{
		emitter: newEmitter(m, opt),
		data:    map[types.QName]*types.DataInfo{},
		effects: map[types.QName]*types.EffectInfo{},
		classes: map[types.QName]*types.ClassInfo{},
		layouts: map[types.QName]*layout{},
		defs:    map[types.QName]*core.Def{},
		convs:   map[types.QName]bool{},
	}
	for _, d := range m.Data {
		if !d.Builtin {
			e.data[d.Name] = d
		}
	}
	for _, d := range m.ForeignData {
		if !d.Builtin {
			e.data[d.Name] = d
		}
	}
	for _, x := range m.Effects {
		e.effects[x.Name] = x
	}
	for _, x := range m.ForeignEffects {
		e.effects[x.Name] = x
	}
	for _, c := range m.Classes {
		e.classes[c.Info.Name] = c.Info
	}
	for _, c := range m.ForeignClasses {
		e.classes[c.Name] = c
	}
	for _, d := range m.Defs {
		e.defs[d.Name] = d
	}
	return e
}

func (e *temitter) module() []byte {
	m := e.m
	e.countUses()
	e.checkPolymorphicRecursion()
	var body []string
	for _, d := range m.Data {
		if d.Builtin {
			continue
		}
		body = append(body, e.dataDecl(d)...)
	}
	for _, x := range m.Effects {
		if x.Name == types.GoEffect || rtEffects[x.Name] {
			continue
		}
		body = append(body, e.handlerDecl(x))
	}
	for _, c := range m.Classes {
		body = append(body, e.classDecl(c)...)
	}
	for _, in := range m.Instances {
		body = append(body, e.instanceDecl(in)...)
	}
	for _, d := range m.Defs {
		body = append(body, e.tdef(d, globalIdent(d.Name)))
	}
	if len(m.Tests) > 0 {
		body = append(body, e.ttests())
	}
	var code strings.Builder
	for _, d := range e.decls {
		code.WriteString(d + "\n\n")
	}
	for _, d := range body {
		if d != "" {
			code.WriteString(d + "\n\n")
		}
	}
	text, imports := e.resolveImports(code.String())
	var b strings.Builder
	b.WriteString(header)
	b.WriteString("package " + core.PackageName(m.Name) + "\n\n")
	if len(imports) > 0 {
		b.WriteString("import (\n" + strings.Join(imports, "\n") + "\n)\n\n")
	}
	b.WriteString(text)
	return []byte(b.String())
}

// ---------------------------------------------------------------------------
// Variant types

func (e *temitter) dataDecl(d *types.DataInfo) []string {
	env := newEnv(nil)
	tps := env.bindParams(d.Params)
	l := e.layoutOf(d.Name)
	id := core.DataIdent(d.Name.Name)
	self := id + typeArgList(tps)
	var out []string
	doc := "// " + id + " is the variant type " + d.Name.Name + "."
	switch l.kind {
	case layoutEnum:
		out = append(out, doc+"\ntype "+id+typeParamDecl(tps)+" "+tagType(d))
	default:
		var fs []string
		if l.tagged {
			fs = append(fs, "Tag "+tagType(d))
		}
		for _, c := range d.Ctors {
			for i, ft := range c.Fields {
				fs = append(fs, ctorField(c.Name, i)+" "+e.gt(env, ft))
			}
		}
		out = append(out, doc+"\ntype "+id+typeParamDecl(tps)+" struct {\n"+strings.Join(fs, "\n")+"\n}")
	}
	// KelpVariant, for rt.Equal and rt.Show.
	var cases []string
	for _, c := range d.Ctors {
		var vals []string
		for i := range c.Fields {
			vals = append(vals, "v."+ctorField(c.Name, i))
		}
		ret := "return " + quote(c.Name) + ", "
		if len(vals) == 0 {
			ret += "nil"
		} else {
			ret += "[]any{" + strings.Join(vals, ", ") + "}"
		}
		cases = append(cases, "case "+itoa(c.Tag)+":\n"+ret)
	}
	var body string
	switch {
	case l.kind == layoutEnum:
		body = "switch v {\n" + strings.Join(cases, "\n") + "\n}\nreturn \"?\", nil"
	case !l.tagged && l.kind == layoutValue:
		body = strings.SplitN(cases[0], "\n", 2)[1]
	default:
		pre := ""
		if l.nilCtor >= 0 {
			pre = "if v == nil {\nreturn " + quote(d.Ctors[l.nilCtor].Name) + ", nil\n}\n"
		}
		if l.tagged {
			body = pre + "switch v.Tag {\n" + strings.Join(cases, "\n") + "\n}\nreturn \"?\", nil"
		} else {
			for _, c := range d.Ctors {
				if len(c.Fields) > 0 {
					body = pre + strings.SplitN(cases[c.Tag], "\n", 2)[1]
				}
			}
		}
	}
	recv := "v " + self
	if l.kind == layoutPtr {
		recv = "v *" + self
	}
	out = append(out, "func ("+recv+") KelpVariant() (string, []any) {\n"+body+"\n}")
	// Shared values for the variants without fields of a non-generic pointer
	// type.
	if l.kind == layoutPtr && !l.generic {
		for _, c := range d.Ctors {
			if len(c.Fields) == 0 && c.Tag != l.nilCtor {
				out = append(out, "var "+core.CtorIdent(c.Name)+" = &"+id+"{Tag: "+itoa(c.Tag)+"}")
			}
		}
	}
	if conv := e.boxConvDecl(d); conv != "" {
		out = append(out, conv)
	}
	return out
}

// ---------------------------------------------------------------------------
// Classes

func (e *temitter) classDecl(c *core.Class) []string {
	info := c.Info
	env := newEnv(nil)
	var tps []string
	if isStar(info.Param.Kind) {
		tps = env.bindParams([]*types.Var{info.Param})
	} else {
		env.hkt[info.Param] = true
	}
	var fields []string
	for i, s := range info.Supers {
		fields = append(fields, "S"+itoa(i)+" "+e.dictType(env, s))
	}
	for i, mi := range info.Methods {
		fields = append(fields, "M"+itoa(i)+" "+e.methodFieldType(env, mi))
	}
	id := core.DictTypeIdent(info.Name.Name)
	out := []string{"// " + id + " is a dictionary of class " + info.Name.Name + ".\ntype " + id + typeParamDecl(tps) +
		" struct {\n" + strings.Join(fields, "\n") + "\n}"}
	for _, d := range c.Defaults {
		out = append(out, e.tdef(d, globalIdent(d.Name)))
	}
	return out
}

// methodFieldType is the Go type of a dictionary field: a function value
// of the method's type whose own variables are boxed, taking the method's
// own dictionaries first.
func (e *temitter) methodFieldType(env *tenv, mi *types.MethodInfo) string {
	fenv := newEnv(env)
	for _, v := range mi.Scheme.Vars {
		switch {
		case isStar(v.Kind):
			fenv.vars[v] = "any"
		case isEffectRow(v.Kind), isFieldRow(v.Kind):
		default:
			fenv.hkt[v] = true
		}
	}
	ft, ok := mi.Scheme.Type.(*types.Func)
	if !ok {
		e.fail("method %s is not a function", mi.Name)
	}
	ps := []string{"*" + e.rt("Ctx")}
	for _, c := range mi.Scheme.Constraints {
		ps = append(ps, e.dictType(fenv, c))
	}
	for _, p := range ft.Params {
		ps = append(ps, e.gt(fenv, p))
	}
	return "func(" + strings.Join(ps, ", ") + ") " + e.gt(fenv, ft.Result)
}

// ---------------------------------------------------------------------------
// Instances

// instanceScheme is the scheme of an instance's method function: the
// instance's variables then the method's own, the instance's context then
// the method's own constraints, the method's type at the instance type.
func (e *temitter) instanceScheme(in *types.InstanceInfo, ci *types.ClassInfo, mi *types.MethodInfo) *types.Scheme {
	sub := map[*types.Var]types.Type{ci.Param: in.Type}
	return &types.Scheme{
		Vars:        append(append([]*types.Var{}, in.Vars...), mi.Scheme.Vars...),
		Constraints: append(append([]types.Constraint{}, in.Context...), types.SubstConstraints(mi.Scheme.Constraints, sub)...),
		Type:        types.Subst(mi.Scheme.Type, sub),
	}
}

func (e *temitter) instanceDecl(in *core.Instance) []string {
	info := in.Info
	ci := e.classes[info.ID.Class]
	if ci == nil {
		e.fail("no descriptor for class %s", info.ID.Class)
	}
	var out []string
	impls := map[int]*core.MethodImpl{}
	for _, mi := range in.Methods {
		impls[mi.Index] = mi
	}
	for _, mi := range ci.Methods {
		impl := impls[mi.Index]
		if impl == nil {
			e.fail("instance %s lacks method %s", info.ID, mi.Name)
		}
		out = append(out, e.instanceMethod(in, ci, mi, impl))
	}
	out = append(out, e.instanceDict(in, ci)...)
	return out
}

// instanceMethod declares the Go function implementing one method.
func (e *temitter) instanceMethod(in *core.Instance, ci *types.ClassInfo, mi *types.MethodInfo, impl *core.MethodImpl) string {
	info := in.Info
	sc := e.instanceScheme(info, ci, mi)
	s := e.sigOf(sc)
	env := newEnv(nil)
	var dictNames []string
	for _, d := range in.Context {
		dictNames = append(dictNames, dictParam(d))
	}
	for _, d := range impl.Dicts {
		dictNames = append(dictNames, dictParam(d))
	}
	tps, hidden, eff := e.bindSig(env, s, dictNames)
	id := core.InstanceMethodIdent(info.ID, mi.Name)
	f := &tfn{e: e, env: env, eff: eff, span: impl.Span}
	var params []string
	var body string
	if impl.Default {
		var names []string
		for i, p := range s.fn.Params {
			n := "TA_" + itoa(i)
			params = append(params, n+" "+e.gt(env, p))
			names = append(names, n)
		}
		body = "return " + e.defaultCall(f, in, ci, mi, sc, s, hidden, dictNames, names)
	} else {
		if impl.Body == nil {
			e.fail("instance %s method %s has no body", info.ID, mi.Name)
		}
		for i, p := range impl.Params {
			var t types.Type = p.Type
			if i < len(s.fn.Params) {
				t = s.fn.Params[i]
			}
			params = append(params, e.local(p)+" "+e.gt(env, t))
		}
		body = f.bodyOf(impl.Body)
	}
	return e.topDirective(impl.Span) + "func " + id + typeParamDecl(tps) + "(" + joinArgs(hiddenDecls(hidden), params) + ") " +
		e.gt(env, s.fn.Result) + " {\n" + body + "\n}"
}

func hiddenDecls(h []string) []string { return h }

// paramNames returns the names of hidden parameter declarations.
func paramNames(decls []string) []string {
	out := make([]string, len(decls))
	for i, d := range decls {
		out[i] = strings.Fields(d)[0]
	}
	return out
}

// selfDict is the expression of the instance's own dictionary inside its
// method functions.
func (e *temitter) selfDict(env *tenv, info *types.InstanceInfo, ctxDicts []string) string {
	var targs []string
	for _, v := range info.Vars {
		if isStar(v.Kind) {
			targs = append(targs, typeParam(v))
		}
	}
	id := core.InstanceIdent(info.ID)
	if len(targs) == 0 && len(info.Context) == 0 {
		return id
	}
	return id + typeArgList(targs) + "(" + strings.Join(ctxDicts, ", ") + ")"
}

// defaultCall calls the class's default method with the instance's own
// dictionary, converting between the instance's typed values and the
// default's (boxed for a higher-kinded class parameter).
func (e *temitter) defaultCall(f *tfn, in *core.Instance, ci *types.ClassInfo, mi *types.MethodInfo, sc *types.Scheme, s *tsig,
	hidden, dictNames, params []string) string {
	info := in.Info
	nctx := len(info.Context)
	self := e.selfDict(f.env, info, dictNames[:nctx])
	hs := paramNames(hidden)
	// hidden holds handlers, ctx, then all dictionaries; the default takes
	// handlers, ctx, its class dictionary, then the method's own ones.
	nh := len(s.labels)
	if s.tail != nil {
		nh++
	}
	args := append([]string{}, hs[:nh]...)
	args = append(args, self)
	args = append(args, dictNames[nctx:]...)
	ft := s.fn
	typed, boxed := newEnv(f.env), newEnv(f.env)
	hkt := !isStar(ci.Param.Kind)
	if hkt {
		typed.hinst[ci.Param] = info.Type
		boxed.hkt[ci.Param] = true
	}
	mft := mi.Scheme.Type.(*types.Func)
	for i, p := range params {
		if hkt {
			args = append(args, e.conv(p, mft.Params[i], typed, boxed, true))
		} else {
			args = append(args, p)
		}
	}
	call := e.qual(ci.Name.Module) + core.DefaultMethodIdent(ci.Name.Name, mi.Name) + "(" + strings.Join(args, ", ") + ")"
	if hkt {
		return e.conv(call, mft.Result, typed, boxed, false)
	}
	_ = ft
	return call
}

// instanceDict declares the instance's dictionary: a package variable
// filled in init, or a generic constructor function.
func (e *temitter) instanceDict(in *core.Instance, ci *types.ClassInfo) []string {
	info := in.Info
	env := newEnv(nil)
	tps := env.bindParams(info.Vars)
	id := core.InstanceIdent(info.ID)
	dt := e.dictType(env, types.Constraint{Class: ci.Name, Type: info.Type})
	var ctxParams, ctxNames []string
	for i, c := range info.Context {
		name := dictParam(in.Context[i])
		ctxNames = append(ctxNames, name)
		ctxParams = append(ctxParams, name+" "+e.dictType(env, c))
	}
	generic := len(tps) > 0 || len(info.Context) > 0
	self := id
	if generic {
		self = e.temp()
	}
	f := &tfn{e: e, env: env, eff: &effEnv{ctx: "nil"}, span: in.Span}
	var assigns []string
	for i, sd := range in.Supers {
		assigns = append(assigns, self+".S"+itoa(i)+" = "+f.dict(sd))
	}
	for _, mi := range ci.Methods {
		assigns = append(assigns, self+".M"+itoa(mi.Index)+" = "+e.methodAdapter(env, in, ci, mi, tps, ctxNames))
	}
	doc := "// " + id + " is the dictionary of " + info.ID.String() + "."
	if !generic {
		return []string{doc + "\nvar " + id + " = &" + dt[1:] + "{}", "func init() {\n" + strings.Join(assigns, "\n") + "\n}"}
	}
	body := append([]string{self + " := &" + dt[1:] + "{}"}, assigns...)
	body = append(body, "return "+self)
	return []string{e.topDirective(in.Span) + doc + "\nfunc " + id + typeParamDecl(tps) + "(" + strings.Join(ctxParams, ", ") + ") " + dt +
		" {\n" + strings.Join(body, "\n") + "\n}"}
}

// methodAdapter is the function value stored in a dictionary field: it
// calls the instance's method function at the method's own variables
// boxed, looking the method's handlers up in its context.
func (e *temitter) methodAdapter(env *tenv, in *core.Instance, ci *types.ClassInfo, mi *types.MethodInfo, instTPs, ctxNames []string) string {
	info := in.Info
	sc := e.instanceScheme(info, ci, mi)
	s := e.sigOf(sc)
	// The method's own variables are boxed in the field.
	aenv := newEnv(env)
	ownArgs := []string{}
	for _, v := range mi.Scheme.Vars {
		switch {
		case isStar(v.Kind):
			aenv.vars[v] = "any"
			ownArgs = append(ownArgs, "any")
		case isEffectRow(v.Kind), isFieldRow(v.Kind):
		default:
			aenv.hkt[v] = true
		}
	}
	fenv := newEnv(env)
	if !isStar(ci.Param.Kind) {
		fenv.hkt[ci.Param] = true
	}
	ft := s.fn
	mft := mi.Scheme.Type.(*types.Func)
	ps := []string{"ctx *" + e.rt("Ctx")}
	var ownDicts []string
	for i, c := range mi.Scheme.Constraints {
		n := "TD_" + itoa(i)
		ownDicts = append(ownDicts, n)
		ps = append(ps, n+" "+e.dictType(aenv, c))
	}
	// typed: the instance function's view (class parameter := instance
	// type); field: the dictionary's view (higher-kinded parameter boxed).
	typed, field := newEnv(aenv), newEnv(aenv)
	if !isStar(ci.Param.Kind) {
		typed.hinst[ci.Param] = info.Type
		field.hkt[ci.Param] = true
	} else {
		g := e.gt(env, info.Type)
		typed.vars[ci.Param], field.vars[ci.Param] = g, g
	}
	var args []string
	for i, p := range mft.Params {
		n := "TA_" + itoa(i)
		ps = append(ps, n+" "+e.gt(field, p))
		args = append(args, e.conv(n, p, typed, field, false))
	}
	var hs []string
	for _, l := range s.labels {
		q, _, _ := effectLabel(l)
		hs = append(hs, e.rt("Get")+"["+e.handlerType(aenv, l)+"](ctx, "+quote(core.EffectKey(q))+")")
	}
	if s.tail != nil {
		hs = append(hs, "ctx")
	}
	targs := append(append([]string{}, instTPs...), ownArgs...)
	call := core.InstanceMethodIdent(info.ID, mi.Name) + typeArgList(targs) + "(" + joinArgs(hs, ctxNames, ownDicts, args) + ")"
	_ = ft
	return "func(" + strings.Join(ps, ", ") + ") " + e.gt(field, mft.Result) + " {\nreturn " + e.conv(call, mft.Result, typed, field, true) + "\n}"
}

// ---------------------------------------------------------------------------
// Definitions

func (e *temitter) tdef(d *core.Def, ident string) string {
	dir := e.topDirective(d.Span)
	s := e.sigOf(d.Scheme)
	env := newEnv(nil)
	var dictNames []string
	for _, dv := range d.Dicts {
		dictNames = append(dictNames, dictParam(dv))
	}
	tps, hidden, eff := e.bindSig(env, s, dictNames)
	if d.Native {
		if len(d.Dicts) > 0 {
			e.fail("native %s takes dictionaries", d.Name)
		}
		native := e.rt(types.NativeName(d.Name))
		if s.fn == nil {
			return dir + "func " + ident + typeParamDecl(tps) + "() " + e.gt(env, d.Scheme.Type) + " { return " + native + " }"
		}
		var ps, as []string
		for i, p := range s.fn.Params {
			n := "TA_" + itoa(i)
			ps = append(ps, n+" "+e.gt(env, p))
			as = append(as, n)
		}
		return dir + "func " + ident + typeParamDecl(tps) + "(" + joinArgs(hidden, ps) + ") " + e.gt(env, s.fn.Result) +
			" {\nreturn " + native + "(" + joinArgs(paramNames(hidden), as) + ")\n}"
	}
	if d.Body == nil {
		e.fail("definition %s has no body", d.Name)
	}
	if s.fn == nil {
		if d.Params != nil {
			e.fail("definition %s is a value but has parameters", d.Name)
		}
		f := &tfn{e: e, env: env, eff: eff, span: d.Span}
		rt := e.gt(env, d.Scheme.Type)
		inner := "func() " + rt + " {\n" + f.bodyOf(d.Body) + "\n}"
		if len(tps) > 0 || len(hidden) > 0 {
			return dir + "func " + ident + typeParamDecl(tps) + "(" + strings.Join(hidden, ", ") + ") " + rt + " {\nreturn " + inner + "()\n}"
		}
		cell := e.temp()
		return "var " + cell + " " + e.rt("Lazy") + "[" + rt + "]\n\n" + dir + "func " + ident + "() " + rt + " {\nreturn " + cell + ".Get(" + inner + ")\n}"
	}
	if len(d.Params) != len(s.fn.Params) {
		e.fail("definition %s: %d parameters for a function type of arity %d", d.Name, len(d.Params), len(s.fn.Params))
	}
	f := &tfn{e: e, env: env, eff: eff, span: d.Span}
	params := append([]string{}, hidden...)
	b := &block{}
	if e.hasSelfTailTyped(d) {
		f.self = d
		var rebindL, rebindR []string
		for i, p := range d.Params {
			t := e.temp()
			f.loopVars = append(f.loopVars, t)
			params = append(params, t+" "+e.gt(env, s.fn.Params[i]))
			if e.used[p] {
				rebindL = append(rebindL, e.local(p))
				rebindR = append(rebindR, t)
			}
		}
		inner := &block{}
		done := f.scopeCtx(b, d.Body)
		if len(rebindL) > 0 {
			inner.add(strings.Join(rebindL, ", ") + " := " + strings.Join(rebindR, ", "))
		}
		f.tail(inner, d.Body, cont{kind: kRet})
		b.add("for {\n" + inner.String() + "\n}")
		done()
	} else {
		for i, p := range d.Params {
			params = append(params, e.local(p)+" "+e.gt(env, s.fn.Params[i]))
		}
		done := f.scopeCtx(b, d.Body)
		f.tail(b, d.Body, cont{kind: kRet})
		done()
	}
	return dir + "func " + ident + typeParamDecl(tps) + "(" + strings.Join(params, ", ") + ") " + e.gt(env, s.fn.Result) +
		" {\n" + b.String() + "\n}"
}

// hasSelfTailTyped reports whether d's body has a self tail call with d's
// own type arguments (polymorphic recursion cannot become a loop).
func (e *temitter) hasSelfTailTyped(d *core.Def) bool {
	return e.selfTail(d, d.Body)
}

func (e *temitter) selfTail(d *core.Def, x core.Expr) bool {
	switch x := x.(type) {
	case *core.Block:
		return e.selfTail(d, x.Result)
	case *core.If:
		return e.selfTail(d, x.Then) || e.selfTail(d, x.Else)
	case *core.Match:
		for _, a := range x.Arms {
			if e.selfTail(d, a.Body) {
				return true
			}
		}
	case *core.Call:
		return len(x.Args) == len(d.Params) && isSelfCallOf(d, x) && sameTypeArgs(d, x)
	}
	return false
}

// sameTypeArgs reports whether a self call passes the Def's own type
// variables unchanged.
func sameTypeArgs(d *core.Def, c *core.Call) bool {
	var g *core.Global
	switch fn := c.Fn.(type) {
	case *core.Global:
		g = fn
	case *core.DictApp:
		g, _ = fn.Fn.(*core.Global)
	}
	if g == nil || len(g.TypeArgs) != len(d.Scheme.Vars) {
		return g != nil && len(d.Scheme.Vars) == 0
	}
	for i, v := range d.Scheme.Vars {
		switch a := types.Resolve(g.TypeArgs[i]).(type) {
		case *types.Var:
			if a != v {
				return false
			}
		case *types.EffectRow:
			if len(a.Labels) != 0 || a.Tail == nil || types.Resolve(a.Tail) != types.Type(v) {
				return false
			}
		case *types.Record:
			if len(a.Fields) != 0 || a.Tail == nil || types.Resolve(a.Tail) != types.Type(v) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// ---------------------------------------------------------------------------
// Tests

func (e *temitter) ttests() string {
	var items []string
	for _, t := range e.m.Tests {
		d := e.defs[t.Def]
		if d == nil || d.Native {
			e.fail("test %s: no definition %s in the module", t.Name, t.Def)
		}
		items = append(items, "{Module: "+quote(e.m.Name)+", Name: "+quote(t.Name)+", Pure: "+fmt.Sprint(t.Pure)+
			", Span: "+e.spanCode(t.Span)+", Fn: "+globalIdent(d.Name)+"}")
	}
	return "var " + testsIdent + " = []" + e.rt("Test") + "{\n" + strings.Join(items, ",\n") + ",\n}"
}

// checkPolymorphicRecursion rejects a recursive group of definitions in
// which a call instantiates a type variable with a type that contains a
// type variable of the caller: Go rejects the resulting instantiation
// cycle, and the design compiles kind * variables to Go type parameters.
func (e *temitter) checkPolymorphicRecursion() {
	var names []types.QName
	calls := map[types.QName][]*core.Global{}
	edges := map[types.QName][]types.QName{}
	for _, d := range e.m.Defs {
		if d.Body == nil {
			continue
		}
		names = append(names, d.Name)
		walkExpr(d.Body, func(x core.Expr) {
			if g, ok := x.(*core.Global); ok && g.Name.Module == e.m.Name {
				calls[d.Name] = append(calls[d.Name], g)
				edges[d.Name] = append(edges[d.Name], g.Name)
			}
		})
	}
	rec := sccMembers(names, edges)
	comp := map[types.QName]int{}
	for i, n := range names {
		comp[n] = i
	}
	for _, d := range e.m.Defs {
		if !rec[d.Name] {
			continue
		}
		own := map[*types.Var]bool{}
		for _, v := range d.Scheme.Vars {
			if isStar(v.Kind) {
				own[v] = true
			}
		}
		for _, g := range calls[d.Name] {
			if !rec[g.Name] || g.Scheme == nil || !sameSCC(edges, d.Name, g.Name) {
				continue
			}
			for i, v := range g.Scheme.Vars {
				if !isStar(v.Kind) || i >= len(g.TypeArgs) {
					continue
				}
				arg := types.Resolve(g.TypeArgs[i])
				if _, plain := arg.(*types.Var); plain {
					continue
				}
				for _, fv := range types.FreeVars(arg) {
					if own[fv] {
						e.fail("%s calls %s at the type %s, which grows on every recursive call (polymorphic recursion): "+
							"Go generics reject the instantiation cycle and the typed representation has no boxed form for it (open question)",
							d.Name.Name, g.Name.Name, types.TypeString(arg))
					}
				}
			}
		}
	}
	_ = comp
}

// sameSCC reports whether b reaches a and a reaches b.
func sameSCC(edges map[types.QName][]types.QName, a, b types.QName) bool {
	return reaches(edges, a, b) && reaches(edges, b, a)
}

func reaches(edges map[types.QName][]types.QName, from, to types.QName) bool {
	seen := map[types.QName]bool{}
	stack := []types.QName{from}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if n == to && len(seen) > 0 {
			return true
		}
		if seen[n] {
			continue
		}
		seen[n] = true
		stack = append(stack, edges[n]...)
	}
	return from == to && len(edges[from]) > 0 && contains2(edges[from], to)
}

func contains2(xs []types.QName, x types.QName) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}
