package emit

// Derived instances (SPEC.md section 8). The checker gives the instance a
// dictionary for the type's view and the functions between the type and its
// view. The instance's own dictionary converts that one when a method is
// first called: a recursive type's view holds the dictionary being made, and
// a dictionary in a package-level variable is filled in init.

import (
	"strings"

	"kelp/internal/core"
	"kelp/internal/types"
)

// viaDict reports whether a method of an instance has no function of its own
// that is known here: one of a derived instance that internal/derive did not
// write out, or a derived one of another module.
func (e *emitter) viaDict(d *core.DictInst, method int) bool {
	if d.Derived == nil {
		return false
	}
	in := e.insts[d.ID]
	return in == nil || in.Method(method) == nil
}

// fillDerived returns the statements that fill the dictionary d of a derived
// instance, and the declaration of a variable they use, if any.
func (e *emitter) fillDerived(in *core.Instance, d string, env *tenv) (cell string, fill []string) {
	v := in.Derived
	class := e.classOf(in.Info.ID.Class)
	f := &tfn{e: e, env: env, eff: &effEnv{ctx: "nil"}, self: in, selfDict: d}
	for i, s := range in.Supers {
		fill = append(fill, d+".S"+itoa(i)+" = "+f.dict(s))
	}
	t := e.dictType(env, types.Constraint{Class: class.Name, Type: in.Info.Type})
	own, seen := e.gt(env, in.Info.Type), e.gt(env, v.View)
	// A class whose methods are all written out, or which has none, needs no
	// conversion, and Go refuses a variable that nothing reads.
	converts := false
	for i := range class.Methods {
		converts = converts || in.Method(i) == nil
	}
	var get string
	if converts {
		var c string
		c, get = e.temp(), e.temp()
		cell = "var " + c + " " + e.rt("Lazy") + "[" + t + "]"
		fill = append(fill, get+" := func() "+t+" {\nreturn "+c+".Get(func() "+t+" {\nreturn "+
			e.qual(class.Name.Module)+core.DictConvIdent(e.name(class.Name))+typeArgList([]string{seen, own})+
			"("+f.dict(v.Dict)+", "+e.viewFunc(in, v.From)+", "+e.viewFunc(in, v.To)+")\n})\n}")
	}
	outer := newEnv(nil)
	outer.vars[class.Param] = binding{goType: own}
	for i, mi := range class.Methods {
		if in.Method(i) != nil {
			fill = append(fill, d+".M"+itoa(i)+" = "+e.methodValue(in, class, mi, env))
			continue
		}
		menv := e.methodEnv(outer, mi)
		ps := e.methodParams(menv, mi, "p")
		names := make([]string, len(ps))
		for j, p := range ps {
			names[j] = p[:strings.IndexByte(p, ' ')]
		}
		fill = append(fill, d+".M"+itoa(i)+" = func("+strings.Join(ps, ", ")+") "+e.gt(menv, e.methodFunc(mi).Result)+
			" { return "+get+"().M"+itoa(i)+"("+strings.Join(names, ", ")+") }")
	}
	return cell, fill
}

// viewFunc returns the function between a type and its view, declared once
// for all classes derived for the type.
func (e *emitter) viewFunc(in *core.Instance, x *core.Lambda) string {
	env := newEnv(nil)
	tps := env.bind(in.Info.Vars, e.instErased[in.Info.ID])
	env.bindKeys(in.Info.Vars, nil, instKey(in.Info.ID))
	key := viewKey{x, strings.Join(tps, ",")}
	name := e.viewFuncs[key]
	if name == "" {
		name = e.temp()
		e.viewFuncs[key] = name
		f := &tfn{e: e, env: env, eff: &effEnv{ctx: "nil"}, self: in}
		code := f.lambda(x, e.norm(f.view(x)), nil, "")
		e.extra = append(e.extra, "func "+name+typeParamDecl(tps)+strings.TrimPrefix(code, "func"))
	}
	return name + typeArgList(tps)
}

// viewed gives a method that goes through the view a function that calls the
// dictionary, for the modules that use the instance.
func (e *emitter) viewed(fd *fundef, in *core.Instance, class *types.ClassInfo, mi *types.MethodInfo) {
	at := core.Info{Span: in.Span}
	typed := func(t types.Type) core.Info { return core.Info{Span: in.Span, Type: t} }
	fn := fd.sig.fn
	self := &core.DictInst{ID: in.Info.ID, Module: e.m.Name, Args: dictRefs(in.Context), TypeArgs: varTypes(in.Info.Vars), Derived: in.Info.Type}
	var f core.Expr = &core.Method{Info: typed(fn), Dict: self, Class: class.Name, Name: mi.Name, Index: mi.Index, TypeArgs: varTypes(mi.Scheme.Vars)}
	for i := len(in.Context); i < len(fd.sig.cons); i++ {
		fd.dicts = append(fd.dicts, &core.DictVar{Name: "dict", ID: i, Constraint: fd.sig.cons[i]})
	}
	if own := fd.dicts[len(in.Context):]; len(own) > 0 {
		f = &core.DictApp{Info: typed(fn), Fn: f, Dicts: dictRefs(own)}
	}
	call := &core.Call{Info: typed(fn.Result), Fn: f}
	for i, p := range fn.Params {
		v := &core.Var{Name: "p", ID: i, Type: p}
		fd.params = append(fd.params, v)
		e.used[v] = true
		call.Args = append(call.Args, &core.Local{Info: typed(p), Var: v})
	}
	fd.span, fd.body = at.Span, call
}

type viewKey struct {
	fn *core.Lambda
	// params are the type parameters: an erased variable has none.
	params string
}

// isSelf reports whether d is the dictionary that f is filling: the
// instance at its own variables and context.
func (f *tfn) isSelf(d *core.DictInst) bool {
	in := f.self
	if in == nil || d.ID != in.Info.ID || len(d.Args) != len(in.Context) {
		return false
	}
	for i, v := range in.Info.Vars {
		if types.Resolve(d.TypeArgs[i]) != types.Type(v) {
			return false
		}
	}
	for i, a := range d.Args {
		if r, ok := a.(*core.DictRef); !ok || r.Var != in.Context[i] {
			return false
		}
	}
	return true
}

// closedDict reports whether a dictionary depends on nothing in scope.
func closedDict(d core.Dict) bool {
	switch d := d.(type) {
	case *core.DictInst:
		for _, t := range d.TypeArgs {
			if len(types.FreeVars(t)) > 0 {
				return false
			}
		}
		for _, a := range d.Args {
			if !closedDict(a) {
				return false
			}
		}
		return true
	case *core.DictSuper:
		return closedDict(d.Of)
	case *core.DictKnown:
		return true
	}
	return false
}

// hoist declares a package-level variable for what code computes, once per
// code, and returns its name.
func (e *emitter) hoist(code string, decl func(name string) string) string {
	name := e.hoisted[code]
	if name == "" {
		name = e.temp()
		e.hoisted[code] = name
		e.extra = append(e.extra, decl(name))
	}
	return name
}

// known is the dictionary of Known for a label.
func (e *emitter) known(d *core.DictKnown) string {
	f := &tfn{e: e, env: newEnv(nil), eff: &effEnv{ctx: "nil"}}
	b := &block{}
	f.tail(b, d.Label, cont{kind: kRet})
	t := e.dictType(f.env, types.Constraint{Class: types.KnownClass, Type: d.Type})
	code := "&" + t[1:] + "{M0: func() " + e.gt(f.env, core.TypeOf(d.Label)) + " {\n" + b.String() + "\n}}"
	return e.hoist(code, func(name string) string { return "var " + name + " = " + code })
}

// caseView compiles the view of one variant. The Go type of a Case says
// nothing of its parts (viewParts), so the ones around it are made in a loop.
func (f *tfn) caseView(b *block, x *core.CaseView) gexpr {
	e := f.e
	vt := e.gv(f.view(x))
	ct := e.qual(types.PreludeModule) + core.DataIdent(e.name(types.ViewCase)) + "[struct{}]"
	other := e.hoist("other "+ct, func(name string) string {
		return "// " + name + " puts n variants before a case.\nfunc " + name + "(c " + ct + ", n int) " + ct +
			" {\nfor range n {\nc = " + ct + "{Tag: 1, OtherCase_0: c}\n}\nreturn c\n}"
	})
	fields := f.expr(b, x.Fields)
	code := vt + "{F_cases: " + other + "(" + ct + "{IsCase_0: " + fields.code + "}, " + itoa(x.Index) + ")}"
	if c, ok := x.Fields.(*core.Construct); ok && len(c.Args) == 0 {
		// A variant without fields has one view.
		return pure(e.hoist(code, func(name string) string { return "var " + name + " = " + code }))
	}
	return impure(code)
}

// caseSwitch compiles the way back.
func (f *tfn) caseSwitch(b *block, x *core.CaseSwitch, k cont) {
	e := f.e
	view := f.expr(b, x.View)
	if len(x.Arms) == 0 {
		b.add("_ = "+view.code, "panic(\"unreachable\")")
		return
	}
	ct := e.qual(types.PreludeModule) + core.DataIdent(e.name(types.ViewCase)) + "[struct{}]"
	c, n := e.temp(), e.temp()
	unbox := func(t, code string) string { return e.rt("Unbox") + "[" + t + "](" + code + ")" }
	b.add(c+", "+n+" := "+unbox(ct, view.code+".F_cases")+", 0",
		"for "+c+".Tag == 1 {\n"+c+" = "+unbox(ct, c+".OtherCase_0")+"\n"+n+"++\n}")
	code := "switch " + n + " {\n"
	for i, a := range x.Arms {
		ab := &block{}
		if e.used[a.Var] {
			ab.add(e.local(a.Var) + " := " + unbox(e.gt(f.env, a.Var.Type), c+".IsCase_0"))
		}
		f.tail(ab, a.Body, k)
		if i == len(x.Arms)-1 {
			code += "default:\n" + ab.String() + "\n"
		} else {
			code += "case " + itoa(i) + ":\n" + ab.String() + "\n"
		}
	}
	b.add(code + "}")
	if k.kind == kRet {
		b.add("panic(\"unreachable\")")
	}
}
