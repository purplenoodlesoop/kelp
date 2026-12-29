package emit

// Function declarations: top-level functions, class defaults and the
// methods of instances.

import (
	"strings"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/types"
)

// fundef is a function of the module with a body to compile.
type fundef struct {
	key    string
	index  int
	ident  string // its public Go name
	span   diag.Span
	sig    *sig
	dicts  []*core.DictVar
	params []*core.Var
	body   core.Expr
	// dflt is set instead of a body for an instance method that the instance
	// leaves to the class's default.
	dflt *defaulted
	// erased marks the variables of sig that have no Go type parameter. When
	// there are any, the public function is a wrapper around the one with
	// core.ErasedIdent.
	erased []bool
	// grp is the set of functions this one exchanges tail calls with; slot
	// is its place there and vars are the variables its parameters are
	// assigned through: the hidden ones first in a modeSwitch group.
	grp  *group
	slot int
	vars []string
	// where names the declaration in the keys of type variables that are its
	// own business.
	where string
}

type defaulted struct {
	in     *core.Instance
	class  *types.ClassInfo
	method *types.MethodInfo
	// targs instantiate the default's variables: the class parameter, then
	// the method's own.
	targs []types.Type
}

// collectFuns lists the functions of the module, in output order.
func (e *emitter) collectFuns() {
	add := func(fd *fundef) {
		fd.index = len(e.funs)
		fd.where = fd.key
		e.funs = append(e.funs, fd)
		e.byKey[fd.key] = fd
	}
	def := func(d *core.Def) {
		s := e.sigOf(d.Scheme)
		if d.Native || s.fn == nil {
			return
		}
		if d.Body == nil {
			e.fail("definition %s has no body", d.Name)
		}
		if len(d.Params) != len(s.fn.Params) {
			e.fail("definition %s: %d parameters for a function type of arity %d", d.Name, len(d.Params), len(s.fn.Params))
		}
		add(&fundef{key: globalKey(d.Name), ident: e.globalIdent(d.Name), span: d.Span, sig: s, dicts: d.Dicts, params: d.Params, body: d.Body})
	}
	for _, c := range e.m.Classes {
		for _, d := range c.Defaults {
			def(d)
		}
	}
	for _, in := range e.m.Instances {
		e.insts[in.Info.ID] = in
		class := e.classOf(in.Info.ID.Class)
		impls := map[int]*core.MethodImpl{}
		for _, m := range in.Methods {
			impls[m.Index] = m
		}
		for _, mi := range class.Methods {
			m := impls[mi.Index]
			if m == nil && in.Derived != nil {
				continue
			}
			if m == nil || !m.Default && !m.Viewed && m.Body == nil {
				e.fail("instance %s lacks method %s", in.Info.ID, mi.Name)
			}
			fd := &fundef{
				key: methodKey(in.Info.ID, mi.Name), ident: core.InstanceMethodIdent(in.Info.ID, mi.Name), span: m.Span,
				sig:   e.methodSig(class, mi, in.Info.Vars, in.Info.Context, constraintClasses(in.Info.Context), in.Info.Type),
				dicts: append(append([]*core.DictVar(nil), in.Context...), m.Dicts...), params: m.Params, body: m.Body,
			}
			if m.Default {
				fd.dflt = &defaulted{in: in, class: class, method: mi, targs: append([]types.Type{in.Info.Type}, varTypes(mi.Scheme.Vars)...)}
				for i := len(in.Context); i < len(fd.sig.cons); i++ {
					fd.dicts = append(fd.dicts, &core.DictVar{Name: "dict", ID: i, Constraint: fd.sig.cons[i]})
				}
			}
			if m.Viewed {
				e.viewed(fd, in, class, mi)
			}
			add(fd)
		}
	}
	for _, d := range e.m.Defs {
		def(d)
	}
}

// param is a Go parameter.
type param struct{ name, typ string }

func paramList(ps []param) string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.name + " " + p.typ
	}
	return strings.Join(out, ", ")
}

// header is the Go signature of a function: what comes before its Kelp
// parameters, and the scopes those open.
type header struct {
	env    *tenv
	tps    []string
	hidden []param
	eff    *effEnv
}

func (e *emitter) headerOf(s *sig, dicts []*core.DictVar, erased []bool, where string) *header {
	h := &header{env: newEnv(nil), eff: &effEnv{ctx: "nil"}}
	h.tps = h.env.bind(s.vars, erased)
	keys := h.env.bindKeys(s.vars, s.keyed, where)
	for i, l := range s.labels {
		name := "TH_" + itoa(i)
		h.hidden = append(h.hidden, param{name, e.handlerType(h.env, l)})
		h.eff.entries = append(h.eff.entries, &effEntry{label: l, key: e.labelKey(h.env, l), expr: name})
	}
	if s.tail != nil {
		h.hidden = append(h.hidden, param{"ctx", "*" + e.rt("Ctx")})
		h.eff.ctx = "ctx"
	}
	for i, c := range s.cons {
		if i >= len(dicts) {
			e.fail("missing dictionary parameter for %s", c.Class)
		}
		h.hidden = append(h.hidden, param{core.LocalIdent(dicts[i].Name, dicts[i].ID), e.dictType(h.env, c)})
	}
	h.hidden = append(h.hidden, keys...)
	return h
}

func dictRefs(vs []*core.DictVar) []core.Dict {
	out := make([]core.Dict, len(vs))
	for i, v := range vs {
		out[i] = &core.DictRef{Var: v}
	}
	return out
}

func paramNames(ps []param) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.name
	}
	return out
}

// fun declares a function.
func (e *emitter) fun(fd *fundef) []string {
	dir := e.topDirective(fd.span)
	h := e.headerOf(fd.sig, fd.dicts, fd.erased, fd.where)
	res := e.gt(h.env, fd.sig.fn.Result)
	ident := fd.ident
	var out []string
	if anyOf(fd.erased) {
		out = append(out, e.forward(fd))
		ident = core.ErasedIdent(ident)
	}
	f := &tfn{e: e, env: h.env, eff: h.eff, span: fd.span, stmt: fd.span, fd: fd}
	declare := func(name string, ps []param, results, body string) {
		out = append(out, dir+"func "+name+typeParamDecl(h.tps)+"("+paramList(append(append([]param(nil), h.hidden...), ps...))+") "+results+" {\n"+body+"\n}")
	}
	if fd.dflt != nil {
		var ps []param
		var names []string
		for i, t := range fd.sig.fn.Params {
			ps = append(ps, param{"p" + itoa(i), e.gt(h.env, t)})
			names = append(names, "p"+itoa(i))
		}
		b := &block{}
		f.openScope(b)
		c := f.defaultCallee(fd)
		b.add("return " + f.through(c, names, fd.sig.fn))
		declare(ident, ps, res, b.String())
		return out
	}
	direct := func() []param {
		var ps []param
		for i, p := range fd.params {
			ps = append(ps, param{e.local(p), e.gt(h.env, fd.sig.fn.Params[i])})
		}
		return ps
	}
	if fd.grp == nil {
		b := &block{}
		f.openScope(b)
		f.checkpoint(b)
		f.tail(b, fd.body, cont{kind: kRet})
		declare(ident, direct(), res, b.String())
		return out
	}
	if fd.grp.mode != modeSwitch {
		// A loop over the function's own parameters, declared under new names
		// and bound in each round, so that a closure keeps the values of the
		// round it was made in.
		b, round := &block{}, &block{}
		f.openScope(b)
		ps := f.rebind(round, fd)
		if fd.grp.mode == modeLoop {
			e.growLoop(fd.params, fd.body, func(c *core.Call) bool {
				t := f.tailTarget(c)
				return t != nil && t.fd == fd
			})
			e.clipParams(b, fd.params, fd.vars)
		}
		f.checkpoint(round)
		if fd.grp.mode == modeBounce {
			f.ret = func(code string) string { return "return " + code + ", nil" }
		}
		f.tail(round, fd.body, cont{kind: kRet})
		b.add("for {\n" + round.String() + "\n}")
		if fd.grp.mode == modeLoop {
			declare(ident, ps, res, b.String())
			return out
		}
		declare(jumpIdent(ident), ps, "("+res+", "+e.rt("Next")+"["+res+"])", b.String())
		args := append(paramNames(h.hidden), paramNames(ps)...)
		r, n := e.temp(), e.temp()
		declare(ident, ps, res, r+", "+n+" := "+jumpIdent(ident)+typeArgList(h.tps)+"("+strings.Join(args, ", ")+")\nfor "+
			n+" != nil {\n"+r+", "+n+" = "+n+"()\n}\nreturn "+r)
		return out
	}
	if fd == fd.grp.members[0] {
		out = append(out, e.groupFun(fd.grp, dir))
	}
	// Enter the group's function at this member, with zero values for the
	// parameters of the others.
	ps := direct()
	var args []string
	if len(fd.grp.members) > 1 {
		args = append(args, itoa(fd.slot))
	}
	for _, m := range fd.grp.members {
		if m == fd {
			args = append(append(args, paramNames(h.hidden)...), paramNames(ps)...)
			continue
		}
		mh := e.headerOf(m.sig, m.dicts, m.erased, m.where)
		for _, p := range mh.hidden {
			args = append(args, "*new("+p.typ+")")
		}
		for _, t := range m.sig.fn.Params {
			args = append(args, "*new("+e.gt(mh.env, t)+")")
		}
	}
	declare(ident, ps, res, "return "+fd.grp.name+"("+strings.Join(args, ", ")+")")
	return out
}

// rebind returns parameters for fd under new names, recorded in fd.vars, and
// binds the Kelp names in b.
func (f *tfn) rebind(b *block, fd *fundef) []param {
	var ps []param
	var l, r []string
	for i, p := range fd.params {
		t := f.e.temp()
		ps = append(ps, param{t, f.e.gt(f.env, fd.sig.fn.Params[i])})
		fd.vars = append(fd.vars, t)
		if f.e.used[p] {
			l, r = append(l, f.e.local(p)), append(r, t)
		}
	}
	if len(l) > 0 {
		b.add(strings.Join(l, ", ") + " := " + strings.Join(r, ", "))
	}
	return ps
}

// groupFun declares the function that holds the bodies of a modeSwitch
// group.
func (e *emitter) groupFun(g *group, dir string) string {
	g.name = e.temp()
	var ps []param
	if len(g.members) > 1 {
		g.state = e.temp()
		ps = append(ps, param{g.state, "int"})
	}
	type opened struct {
		f *tfn
		b *block
	}
	var bodies []opened
	res := ""
	// The variables of every member first: any body may jump to any other.
	for i, m := range g.members {
		m.slot = i
		h := e.headerOf(m.sig, m.dicts, m.erased, m.where)
		res = e.gt(h.env, m.sig.fn.Result)
		f := &tfn{e: e, env: h.env, eff: h.eff, span: m.span, stmt: m.span, fd: m}
		b := &block{}
		for _, p := range h.hidden {
			t := e.temp()
			ps = append(ps, param{t, p.typ})
			m.vars = append(m.vars, t)
			b.add(p.name+" := "+t, "_ = "+p.name)
		}
		ps = append(ps, f.rebind(b, m)...)
		bodies = append(bodies, opened{f, b})
	}
	var out string
	for i, m := range g.members {
		f, b := bodies[i].f, bodies[i].b
		f.openScope(b)
		f.checkpoint(b)
		f.tail(b, m.body, cont{kind: kRet})
		if len(g.members) == 1 {
			out = b.String()
		} else {
			out += "case " + itoa(i) + ":\n" + b.String() + "\n"
		}
	}
	if len(g.members) > 1 {
		out = "switch " + g.state + " {\n" + out + "}"
	}
	names := make([]string, len(g.members))
	for i, m := range g.members {
		names[i] = m.ident
	}
	doc := "// " + g.name + " runs " + strings.Join(names, ", ") + ", which call each other in tail position.\n"
	if len(names) == 1 {
		doc = "// " + g.name + " runs " + names[0] + ", which calls itself in tail position.\n"
	}
	return doc + dir +
		"func " + g.name + "(" + paramList(ps) + ") " + res + " {\nfor {\n" + out + "\n}\n}"
}

// forward declares the public function of one with erased variables: the
// same signature with every type variable a Go type parameter, converting to
// and from the boxed form.
func (e *emitter) forward(fd *fundef) string {
	h := e.headerOf(fd.sig, fd.dicts, nil, fd.where)
	f := &tfn{e: e, env: h.env, eff: h.eff, span: fd.span, stmt: fd.span}
	b := &block{}
	f.openScope(b)
	c := &callee{sig: fd.sig, dicts: dictRefs(fd.dicts), fd: fd}
	f.instantiate(c, varTypes(fd.sig.vars), "", fd.ident)
	ps := append([]param(nil), h.hidden...)
	var names []string
	for i, t := range fd.sig.fn.Params {
		n := "p" + itoa(i)
		ps, names = append(ps, param{n, e.gt(h.env, t)}), append(names, n)
	}
	b.add("return " + f.through(c, names, fd.sig.fn))
	return e.topDirective(fd.span) + "func " + fd.ident + typeParamDecl(h.tps) + "(" + paramList(ps) + ") " +
		e.gt(h.env, fd.sig.fn.Result) + " {\n" + b.String() + "\n}"
}

// through calls c with variables that have the types of ft in f's scope,
// and returns the result as ft has it.
func (f *tfn) through(c *callee, names []string, ft *types.Func) string {
	args := make([]string, len(names))
	for i, n := range names {
		args[i] = f.e.conv(n, view{ft.Params[i], f.env}, c.param(i))
	}
	return f.e.conv(f.invoke(c, args), c.result(), view{ft.Result, f.env})
}

// defaultCallee is the class's default method as an instance method calls
// it: with the instance's own dictionary first.
func (f *tfn) defaultCallee(fd *fundef) *callee {
	d := fd.dflt
	info := d.in.Info
	n := len(d.in.Context)
	self := &core.DictInst{ID: info.ID, Module: f.e.m.Name, Args: dictRefs(fd.dicts[:n]), TypeArgs: varTypes(info.Vars), Derived: info.Type}
	c := &callee{
		sig: f.e.sigOf(&types.Scheme{
			Vars:        append([]*types.Var{d.class.Param}, d.method.Scheme.Vars...),
			Constraints: append([]types.Constraint{{Class: d.class.Name, Type: d.class.Param}}, d.method.Scheme.Constraints...),
			Type:        d.method.Scheme.Type,
		}),
		dicts: append([]core.Dict{self}, dictRefs(fd.dicts[n:])...),
		fd:    f.e.byKey[defaultKey(d.class.Name, d.method.Name)],
	}
	f.instantiate(c, d.targs, f.e.qual(d.class.Name.Module), core.DefaultMethodIdent(f.e.name(d.class.Name), d.method.Name))
	return c
}
