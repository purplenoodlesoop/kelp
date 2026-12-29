package emit

// The Go file of one module: its types, effects, classes, instances,
// functions, constants and tests.

import (
	"fmt"
	"os"
	"runtime/debug"
	"strings"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/types"
)

// emitter compiles one module.
type emitter struct {
	m   *core.Module
	opt Options
	tmp int

	goNames map[string]string // Go import path -> import name (from m.GoImports)
	goExtra map[string]string // Go import path -> G_x<n> for packages not imported by the module

	data    map[types.QName]*types.DataInfo
	effects map[types.QName]*types.EffectInfo
	classes map[types.QName]*types.ClassInfo
	layouts map[types.QName]*layout

	funs       []*fundef
	byKey      map[string]*fundef
	insts      map[types.InstanceID]*core.Instance
	instErased map[types.InstanceID][]bool

	// dataKeyed and classLabelled belong to keys.go.
	dataKeyed     map[types.QName][]keyMark
	classLabelled map[types.QName]keyMark

	natives map[types.QName]bool // the natives this module declares

	confined map[*core.Var]bool // see confined.go

	crosses bool // the module passes Go a function that performs effects

	used   map[*core.Var]bool
	frames map[int]*frame // by Handle.ID
	// catches are the targets of the exits of core.Catch, by its ID.
	catches map[int]*catchTarget
	lifted  map[*core.Var]*lifted

	grown // see grow.go

	readsOnly bool      // copies of Go containers are allowed (conv.go)
	where     diag.Span // the source of the code being compiled

	hoisted   map[string]string // code -> the variable that holds its value
	viewFuncs map[viewKey]string
	extra     []string // declarations that the code of functions needs
	impls     int      // the implementations of Go interfaces among them
}

func newEmitter(m *core.Module, opt Options) *emitter {
	e := &emitter{
		m: m, opt: opt,
		goNames: map[string]string{}, goExtra: map[string]string{},
		data: map[types.QName]*types.DataInfo{}, effects: map[types.QName]*types.EffectInfo{},
		classes: map[types.QName]*types.ClassInfo{}, layouts: map[types.QName]*layout{},
		byKey: map[string]*fundef{}, insts: map[types.InstanceID]*core.Instance{}, instErased: map[types.InstanceID][]bool{},
		dataKeyed: map[types.QName][]keyMark{}, classLabelled: map[types.QName]keyMark{},
		natives: map[types.QName]bool{},
		used:    map[*core.Var]bool{}, frames: map[int]*frame{}, catches: map[int]*catchTarget{}, lifted: map[*core.Var]*lifted{}, grown: newGrown(), hoisted: map[string]string{}, viewFuncs: map[viewKey]string{},
		confined: map[*core.Var]bool{},
	}
	for _, d := range m.Defs {
		if d.Native {
			e.natives[d.Name] = true
		}
	}
	for _, g := range m.GoImports {
		if _, ok := e.goNames[g.Path]; !ok && g.Alias != "" {
			e.goNames[g.Path] = core.GoImportName(g.Alias)
		}
	}
	for _, ds := range [][]*types.DataInfo{m.Data, m.ForeignData} {
		for _, d := range ds {
			if !d.Builtin {
				e.data[d.Name] = d
			}
		}
	}
	for _, xs := range [][]*types.EffectInfo{m.Effects, m.ForeignEffects} {
		for _, x := range xs {
			e.effects[x.Name] = x
		}
	}
	for _, c := range m.Classes {
		e.classes[c.Info.Name] = c.Info
	}
	for _, c := range m.ForeignClasses {
		e.classes[c.Name] = c
	}
	return e
}

// failure is the panic value of emitter errors; Module turns it into an
// error.
type failure struct{ msg string }

func (e *emitter) fail(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if os.Getenv("KELP_EMIT_TRACE") != "" {
		msg += "\n" + string(debug.Stack())
	}
	panic(failure{msg})
}

func (e *emitter) temp() string {
	e.tmp++
	return "T_" + itoa(e.tmp)
}

func (e *emitter) module() []byte {
	m := e.m
	e.countUses()
	e.computeDataKeys()
	e.collectFuns()
	e.findConfined()
	e.liftLocals()
	e.eraseFuncs()
	e.findGroups()
	e.growFolds()
	var body []string
	for _, d := range m.Data {
		if !d.Builtin {
			body = append(body, e.dataDecl(d)...)
		}
	}
	for _, x := range m.Effects {
		if effectHasHandler(x.Name) && !rtEffects[x.Name] {
			body = append(body, e.handlerDecl(x))
		}
	}
	for _, c := range m.Classes {
		body = append(body, e.classDecl(c.Info)...)
	}
	for _, in := range m.Instances {
		body = append(body, e.instanceDecl(in)...)
	}
	for _, fd := range e.funs {
		body = append(body, e.fun(fd)...)
	}
	for _, d := range m.Defs {
		switch {
		case d.Native && (m.Whole || d.Name.Module != m.Name):
			// Calls go to the runtime directly.
		case d.Native:
			body = append(body, e.native(d))
		case e.byKey[globalKey(d.Name)] == nil:
			body = append(body, e.constDecl(d)...)
		}
	}
	if len(m.Tests) > 0 {
		body = append(body, e.tests())
	}
	if e.crosses {
		body = append(body, "func init() { "+e.rt("Tasks")+" = true }")
	}
	if len(m.Benches) > 0 {
		body = append(body, e.benches())
	}
	body = append(body, e.extra...)
	var code strings.Builder
	for _, d := range body {
		if d != "" {
			code.WriteString(d + "\n\n")
		}
	}
	text, imports := e.resolveImports(code.String())
	if m.Name == "Std.Time" {
		// The zone database, for machines that have none (Std.Time.zone).
		imports = append(imports, `_ "time/tzdata"`)
	}
	var b strings.Builder
	b.WriteString(fileHeader)
	b.WriteString("package " + core.PackageName(m.Name) + "\n\n")
	if len(imports) > 0 {
		b.WriteString("import (\n" + strings.Join(imports, "\n") + "\n)\n\n")
	}
	b.WriteString(text)
	return []byte(b.String())
}

// ---------------------------------------------------------------------------
// Declared types

func (e *emitter) dataDecl(d *types.DataInfo) []string {
	l := e.layoutOf(d.Name)
	env := newEnv(nil)
	tps := env.bind(d.Params, l.erased)
	id := core.DataIdent(e.name(d.Name))
	decl := "// " + id + " is the type " + d.Name.Name + ".\ntype " + id + typeParamDecl(tps) + " "
	if l.kind == layoutEnum {
		decl += tagType(d)
	} else {
		var fs []string
		if l.tagged {
			fs = append(fs, "Tag "+tagType(d))
		}
		for _, c := range d.Ctors {
			for i, t := range c.Fields {
				fs = append(fs, ctorField(d, c.Tag, i)+" "+e.gt(env, t))
			}
		}
		decl += "struct {\n" + strings.Join(fs, "\n") + "\n}"
	}
	out := []string{decl, e.variantMethod(d, l, id+typeArgList(tps))}
	// Shared values for the variants without fields.
	if l.kind == layoutPtr && !l.generic {
		for _, c := range d.Ctors {
			if len(c.Fields) == 0 && c.Tag != l.nilCtor {
				out = append(out, "var "+core.CtorIdent(e.name(types.QName{Module: d.Name.Module, Name: c.Name}))+" = &"+id+"{Tag: "+itoa(c.Tag)+"}")
			}
		}
	}
	return append(out, e.boxConvDecl(d))
}

// variantMethod declares KelpVariant, through which rt.Equal and rt.Show see
// a value without knowing its layout.
func (e *emitter) variantMethod(d *types.DataInfo, l *layout, self string) string {
	ret := func(c *types.CtorInfo) string {
		if len(c.Fields) == 0 {
			return "return " + quote(c.Name) + ", nil, nil"
		}
		labels := "nil"
		if c.Named() {
			qs := make([]string, len(c.FieldNames))
			for i, n := range c.FieldNames {
				qs[i] = quote(n)
			}
			labels = "[]string{" + strings.Join(qs, ", ") + "}"
		}
		vals := make([]string, len(c.Fields))
		for i := range c.Fields {
			vals[i] = "v." + ctorField(d, c.Tag, i)
		}
		return "return " + quote(c.Name) + ", " + labels + ", []any{" + strings.Join(vals, ", ") + "}"
	}
	subject, recv, body := "v.Tag", "v "+self, ""
	switch l.kind {
	case layoutEnum:
		subject = "v"
	case layoutPtr:
		recv = "v *" + self
	}
	var cases []string
	for _, c := range d.Ctors {
		if c.Tag == l.nilCtor {
			body = "if v == nil {\n" + ret(c) + "\n}\n"
			continue
		}
		cases = append(cases, ret(c))
	}
	switch {
	case len(d.Ctors) == 0:
		body = "return \"\", nil, nil"
	case len(cases) == 1:
		body += cases[0]
	default:
		i := 0
		body += "switch " + subject + " {\n"
		for _, c := range d.Ctors {
			if c.Tag != l.nilCtor {
				body += "case " + itoa(c.Tag) + ":\n" + cases[i] + "\n"
				i++
			}
		}
		body += "}\nreturn \"?\", nil, nil"
	}
	return "func (" + recv + ") KelpVariant() (string, []string, []any) {\n" + body + "\n}"
}

// ---------------------------------------------------------------------------
// Classes and instances

// classDecl declares a class's dictionary type: S<i> are the superclass
// dictionaries, M<i> the methods.
func (e *emitter) classDecl(info *types.ClassInfo) []string {
	env := newEnv(nil)
	tps := env.bind([]*types.Var{info.Param}, nil)
	var fields []string
	for i, s := range info.Supers {
		fields = append(fields, "S"+itoa(i)+" "+e.dictType(env, s))
	}
	for i, mi := range info.Methods {
		fields = append(fields, "M"+itoa(i)+" "+e.methodType(env, mi))
	}
	id := core.DictTypeIdent(e.name(info.Name))
	return []string{
		"// " + id + " is a dictionary of class " + info.Name.Name + ".\ntype " + id + typeParamDecl(tps) +
			" struct {\n" + strings.Join(fields, "\n") + "\n}",
		e.dictConvDecl(info),
	}
}

// methodEnv is the environment of a method's type in a dictionary field:
// Go function values cannot be generic, so the method's own variables are
// boxed, and their keys are parameters key_0, ...
func (e *emitter) methodEnv(outer *tenv, mi *types.MethodInfo) *tenv {
	env := newEnv(outer)
	keyed := e.methodKeys(mi)
	for i, v := range mi.Scheme.Vars {
		b := binding{goType: "any", boxed: true, key: quote("?" + core.LocalIdent(v.Name, v.ID))}
		if keyed[i] != keyNone {
			b.key, b.keyFields = "key_"+itoa(i), keyed[i] == keyFields
		}
		env.vars[v] = b
	}
	return env
}

func (e *emitter) methodFunc(mi *types.MethodInfo) *types.Func {
	fn, ok := mi.Scheme.Type.(*types.Func)
	if !ok {
		e.fail("method %s is not a function", mi.Name)
	}
	return fn
}

// methodParams renders the parameters of a method in a dictionary: a
// context when its row has handlers, its own dictionaries (dict_0, ...), the
// keys of its own variables, then its parameters (prefix0, ...).
func (e *emitter) methodParams(env *tenv, mi *types.MethodInfo, prefix string) []string {
	fn := e.methodFunc(mi)
	var ps []string
	if needsCtx(fn) {
		ps = append(ps, "ctx *"+e.rt("Ctx"))
	}
	for i, c := range mi.Scheme.Constraints {
		ps = append(ps, "dict_"+itoa(i)+" "+e.dictType(env, c))
	}
	for i, k := range e.methodKeys(mi) {
		if k != keyNone {
			ps = append(ps, "key_"+itoa(i)+" string")
		}
	}
	for i, p := range fn.Params {
		ps = append(ps, prefix+itoa(i)+" "+e.gt(env, p))
	}
	return ps
}

func (e *emitter) methodType(outer *tenv, mi *types.MethodInfo) string {
	env := e.methodEnv(outer, mi)
	ps := e.methodParams(env, mi, "p")
	for i, p := range ps {
		ps[i] = p[strings.IndexByte(p, ' ')+1:]
	}
	return "func(" + strings.Join(ps, ", ") + ") " + e.gt(env, e.methodFunc(mi).Result)
}

// instanceDecl declares an instance's dictionary: a variable filled in init
// (methods may refer back to it), or a function of its type arguments and
// context.
func (e *emitter) instanceDecl(in *core.Instance) []string {
	info := in.Info
	ident := core.InstanceIdent(info.ID)
	doc := "// " + ident + " is the dictionary of " + info.ID.String() + "."
	self := types.Constraint{Class: info.ID.Class, Type: info.Type}
	where := instKey(info.ID)
	mark := keyNone
	if len(info.Vars) > 0 {
		mark = e.instKeyed(e.classOf(info.ID.Class), info.Type, constraintClasses(info.Context))
	}
	keyed := allKeyed(len(info.Vars), mark)
	if !instTakesArgs(stars(info.Vars), len(info.Context), mark) {
		t := e.dictType(newEnv(nil), self)
		if in.Derived != nil {
			cell, fill := e.fillDerived(in, ident, newEnv(nil))
			out := []string{doc + "\nvar " + ident + " = &" + t[1:] + "{}"}
			if cell != "" {
				out = append(out, cell)
			}
			return append(out, "func init() {\n"+strings.Join(fill, "\n")+"\n}")
		}
		return []string{
			doc + "\nvar " + ident + " = &" + t[1:] + "{}",
			"func init() {\n" + strings.Join(e.fillDict(in, ident, newEnv(nil)), "\n") + "\n}",
		}
	}
	params := func(env *tenv) string {
		keys := env.bindKeys(info.Vars, keyed, where)
		ps := make([]param, len(info.Context))
		for i, c := range info.Context {
			ps[i] = param{core.LocalIdent(in.Context[i].Name, in.Context[i].ID), e.dictType(env, c)}
		}
		return paramList(append(ps, keys...))
	}
	var out []string
	erased := e.instErased[info.ID]
	name := ident
	if anyOf(erased) {
		name = core.ErasedIdent(ident)
		env := newEnv(nil)
		tps := env.bind(info.Vars, nil)
		f := &tfn{e: e, env: env, eff: &effEnv{ctx: "nil"}, span: in.Span, stmt: in.Span}
		d := &core.DictInst{ID: info.ID, Module: e.m.Name, Args: dictRefs(in.Context), TypeArgs: varTypes(info.Vars), Derived: info.Type}
		ps := params(env)
		out = append(out, doc+"\nfunc "+ident+typeParamDecl(tps)+"("+ps+") "+e.dictType(env, self)+" { return "+f.dict(d)+" }")
	}
	env := newEnv(nil)
	tps := env.bind(info.Vars, erased)
	t := e.dictType(env, self)
	d := e.temp()
	ps := params(env)
	if in.Derived != nil {
		cell, fill := e.fillDerived(in, d, env)
		return append(out, doc+"\nfunc "+name+typeParamDecl(tps)+"("+ps+") "+t+" {\n"+d+" := &"+t[1:]+"{}\n"+cell+"\n"+
			strings.Join(fill, "\n")+"\nreturn "+d+"\n}")
	}
	return append(out, doc+"\nfunc "+name+typeParamDecl(tps)+"("+ps+") "+t+" {\n"+d+" := &"+t[1:]+"{}\n"+
		strings.Join(e.fillDict(in, d, env), "\n")+"\nreturn "+d+"\n}")
}

// fillDict assigns the fields of the dictionary d of an instance.
func (e *emitter) fillDict(in *core.Instance, d string, env *tenv) []string {
	class := e.classOf(in.Info.ID.Class)
	f := &tfn{e: e, env: env, eff: &effEnv{ctx: "nil"}, span: in.Span, stmt: in.Span}
	var out []string
	for i, s := range in.Supers {
		if s == nil {
			e.fail("instance %s lacks a superclass dictionary", in.Info.ID)
		}
		out = append(out, d+".S"+itoa(i)+" = "+f.dict(s))
	}
	for i, mi := range class.Methods {
		out = append(out, d+".M"+itoa(i)+" = "+e.methodValue(in, class, mi, env))
	}
	return out
}

// methodValue is the function in a dictionary field: the instance's method
// function, in the form the field has.
func (e *emitter) methodValue(in *core.Instance, class *types.ClassInfo, mi *types.MethodInfo, env *tenv) string {
	info := in.Info
	fn := e.methodFunc(mi)
	// The field sees the class parameter as the instance's type, or boxed.
	outer := newEnv(nil)
	if isStar(class.Param.Kind) {
		outer.vars[class.Param] = binding{goType: e.gt(env, info.Type)}
	} else {
		outer.vars[class.Param] = binding{boxed: true}
	}
	field := e.methodEnv(outer, mi)
	b := &block{}
	f := &tfn{e: e, env: e.methodEnv(env, mi), span: in.Span, stmt: in.Span}
	c := &callee{fd: e.byKey[methodKey(info.ID, mi.Name)]}
	c.sig = c.fd.sig
	c.dicts = dictRefs(in.Context)
	for i, k := range mi.Scheme.Constraints {
		c.dicts = append(c.dicts, &core.DictRef{Var: &core.DictVar{Name: "dict", ID: i, Constraint: k}})
	}
	f.eff = f.valueScope(b, c.sig.fn)
	f.openScope(b)
	f.instantiate(c, append(varTypes(info.Vars), varTypes(mi.Scheme.Vars)...), "", c.fd.ident)
	hidden := f.hidden(c)
	same := len(hidden) == 0
	args := make([]string, len(fn.Params))
	for i, p := range fn.Params {
		from := view{p, field}
		same = same && e.gv(from) == e.gv(c.param(i))
		args[i] = e.conv("p"+itoa(i), from, c.param(i))
	}
	res := view{fn.Result, field}
	if same && e.gv(res) == e.gv(c.result()) {
		return c.name
	}
	b.add("return " + e.conv(c.name+"("+strings.Join(append(hidden, args...), ", ")+")", c.result(), res))
	return "func(" + strings.Join(e.methodParams(field, mi, "p"), ", ") + ") " + e.gv(res) + " {\n" + b.String() + "\n}"
}

// ---------------------------------------------------------------------------
// Natives, constants, tests

// native declares the Go function of a native, which the runtime
// implements.
func (e *emitter) native(d *core.Def) string {
	if d.Name == unreachableName {
		// Calls go to the runtime directly (callee.go).
		return ""
	}
	s := e.sigOf(d.Scheme)
	if s.fn == nil {
		e.fail("the native %s is not a function", d.Name)
	}
	if len(s.cons) > 0 {
		e.fail("the native %s takes dictionaries", d.Name)
	}
	h := e.headerOf(s, nil, nil, globalKey(d.Name))
	ps := append([]param(nil), h.hidden...)
	for i, p := range s.fn.Params {
		ps = append(ps, param{"p" + itoa(i), e.gt(h.env, p)})
	}
	return e.topDirective(d.Span) + "func " + e.globalIdent(d.Name) + typeParamDecl(h.tps) + "(" + paramList(ps) + ") " + e.gt(h.env, s.fn.Result) +
		" {\nreturn " + e.rt(types.NativeName(d.Name)) + typeArgList(h.tps) + strings.TrimSuffix(e.directive(d.Span), " ") + "(" + strings.Join(paramNames(ps), ", ") + ")\n}"
}

// constDecl declares a constant: computed on first use, or on every use when
// it is generic, since Go has no generic variables.
func (e *emitter) constDecl(d *core.Def) []string {
	s := e.sigOf(d.Scheme)
	if d.Body == nil || s.fn != nil {
		e.fail("definition %s is malformed", d.Name)
	}
	h := e.headerOf(s, d.Dicts, nil, globalKey(d.Name))
	f := &tfn{e: e, env: h.env, eff: h.eff, span: d.Span, stmt: d.Span}
	b := &block{}
	f.tail(b, d.Body, cont{kind: kRet})
	t := e.gt(h.env, s.typ)
	head := e.topDirective(d.Span) + "func " + e.globalIdent(d.Name) + typeParamDecl(h.tps) + "(" + paramList(h.hidden) + ") " + t + " {\n"
	if len(h.tps)+len(h.hidden) > 0 {
		return []string{head + b.String() + "\n}"}
	}
	cell := e.temp()
	return []string{"var " + cell + " " + e.rt("Lazy") + "[" + t + "]",
		head + "return " + cell + ".Get(func() " + t + " {\n" + b.String() + "\n})\n}"}
}

func (e *emitter) tests() string {
	var items []string
	for _, t := range e.m.Tests {
		fd := e.byKey[globalKey(t.Def)]
		if fd == nil {
			e.fail("test %s: no definition %s in the module", t.Name, t.Def)
		}
		module := e.m.Name
		if t.Module != "" {
			module = t.Module
		}
		run := e.runBy("H_Test", fd)
		items = append(items, "{Module: "+quote(module)+", Name: "+quote(t.Name)+", Pure: "+fmt.Sprint(t.Pure)+
			", Span: "+e.spanCode(t.Span)+", "+run+"}")
	}
	return "var " + testsIdent + " = []" + e.rt("Test") + "{\n" + strings.Join(items, ",\n") + ",\n}"
}

// runBy is the field of a test or a benchmark that holds its function: Async
// when it requires Async, and Fn otherwise. handler is the type of the runner's
// handler.
func (e *emitter) runBy(handler string, fd *fundef) string {
	if !requiresAsync(fd.sig.labels) {
		return "Fn: " + fd.ident
	}
	var as []string
	for _, l := range fd.sig.labels {
		as = append(as, map[bool]string{true: "a", false: "h"}[headOf(l) == types.AsyncEffect])
	}
	return "Async: func(h *" + e.rt(handler) + ", a *" + e.rt("H_Async") + ") struct{} { return " + fd.ident + "(" + strings.Join(as, ", ") + ") }"
}
