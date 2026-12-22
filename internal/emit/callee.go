package emit

// Calls of functions known by name: top-level functions, class methods at a
// known instance, and methods in a dictionary.
//
// Go parameters come in this order: the handlers of the row's effects, the
// *rt.Ctx of its row variable, the dictionaries, then the Kelp parameters.

import (
	"strings"

	"kelp/internal/core"
	"kelp/internal/types"
)

// sig is a declaration's scheme, split for the calling convention.
type sig struct {
	vars   []*types.Var
	cons   []types.Constraint
	typ    types.Type
	fn     *types.Func // nil for a constant
	labels []types.Type
	tail   types.Type
}

func (e *emitter) sigOf(sc *types.Scheme) *sig {
	if sc == nil || sc.Type == nil {
		e.fail("missing scheme")
	}
	s := &sig{vars: sc.Vars, cons: sc.Constraints, typ: sc.Type}
	if f, ok := sc.Type.(*types.Func); ok {
		s.fn = f
		s.labels, s.tail = rowSplit(f.Effects)
	}
	return s
}

// subst maps the declaration's variables to type arguments.
func (s *sig) subst(args []types.Type) map[*types.Var]types.Type {
	m := map[*types.Var]types.Type{}
	for i, v := range s.vars {
		if i < len(args) {
			m[v] = args[i]
		}
	}
	return m
}

// callee is a function known by name, instantiated for one use.
type callee struct {
	name  string // with its Go type arguments
	targs []string
	sig   *sig
	// env renders the declared types as the callee's Go code has them.
	env   *tenv
	sub   map[*types.Var]types.Type
	dicts []core.Dict
	// fd is the declaration, when it is in this module.
	fd *fundef
	// field marks a method taken from a dictionary, which takes a context for
	// all its effects.
	field bool
	// first are arguments before all others.
	first []string
	// captured are the arguments for what a lifted function captures, before
	// its own.
	captured []string
}

func (c *callee) result() view     { return view{c.sig.fn.Result, c.env} }
func (c *callee) param(i int) view { return view{c.sig.fn.Params[i], c.env} }

// resolve returns the function an expression names, or nil when it is not
// one known by name.
func (f *tfn) resolve(x core.Expr) *callee {
	var dicts []core.Dict
	if app, ok := x.(*core.DictApp); ok {
		x, dicts = app.Fn, app.Dicts
	}
	switch x := x.(type) {
	case *core.Local:
		l := f.e.lifted[x.Var]
		if l == nil {
			return nil
		}
		c := &callee{sig: l.fd.sig, dicts: dictRefs(l.fd.dicts), fd: l.fd}
		f.instantiate(c, varTypes(c.sig.vars), "", l.fd.ident)
		for _, v := range l.captures {
			c.captured = append(c.captured, f.e.local(v))
		}
		return c
	case *core.Global:
		if x.Arity < 0 {
			return nil
		}
		c := &callee{sig: f.e.sigOf(x.Scheme), dicts: dicts, fd: f.e.byKey[globalKey(x.Name)]}
		if c.sig.fn == nil {
			f.e.fail("%s is called but is not a function", x.Name)
		}
		f.instantiate(c, x.TypeArgs, f.e.qual(x.Name.Module), globalIdent(x.Name))
		if f.e.natives[x.Name] {
			// One function less for Go to inline in every operator.
			c.name = f.e.rt(types.NativeName(x.Name)) + typeArgList(c.targs)
		}
		if x.Name == unreachableName {
			// The native takes the location of the call; no function stands
			// between them.
			c.name = f.e.rt(types.NativeName(x.Name)) + typeArgList(c.targs)
			c.first = []string{f.e.spanCode(x.Span)}
			c.fd = nil
		}
		return c
	case *core.Method:
		return f.resolveMethod(x, dicts)
	}
	return nil
}

var unreachableName = types.QName{Module: types.PreludeModule, Name: "unreachable"}

// instantiate sets the environment, substitution and name of c.
func (f *tfn) instantiate(c *callee, targs []types.Type, qual, ident string) {
	var erased []bool
	if c.fd != nil {
		erased = c.fd.erased
		if anyOf(erased) {
			ident = core.ErasedIdent(ident)
		}
	}
	c.env, c.targs = f.e.instEnv(f.env, c.sig.vars, targs, erased)
	c.sub = c.sig.subst(targs)
	c.name = qual + ident + typeArgList(c.targs)
}

func (f *tfn) resolveMethod(m *core.Method, dicts []core.Dict) *callee {
	e := f.e
	class := e.classOf(m.Class)
	if m.Index >= len(class.Methods) {
		e.fail("unknown method %d of class %s", m.Index, m.Class)
	}
	mi := class.Methods[m.Index]
	di, ok := m.Dict.(*core.DictInst)
	if !ok || e.derived(di.ID) != nil {
		c := &callee{sig: e.sigOf(mi.Scheme), dicts: dicts, field: true}
		c.sub = c.sig.subst(m.TypeArgs)
		t := f.dictFor(m.Dict)
		c.sub[class.Param] = t
		c.env = newEnv(nil)
		if isStar(class.Param.Kind) {
			c.env.vars[class.Param] = binding{goType: e.gt(f.env, t)}
		} else {
			c.env.vars[class.Param] = binding{boxed: true}
		}
		for _, v := range mi.Scheme.Vars {
			c.env.vars[v] = binding{goType: "any", boxed: true}
		}
		c.name = f.dict(m.Dict) + ".M" + itoa(m.Index)
		return c
	}
	key := methodKey(di.ID, mi.Name)
	c := &callee{dicts: append(append([]core.Dict(nil), di.Args...), dicts...), fd: e.byKey[key]}
	if c.fd != nil {
		c.sig = c.fd.sig
	} else {
		// An instance of another module: its variables are not known here, only
		// what they stand for.
		vars := make([]*types.Var, len(di.TypeArgs))
		for i, t := range di.TypeArgs {
			vars[i] = &types.Var{Name: "i" + itoa(i), Kind: types.KindOf(t)}
		}
		c.sig = e.methodSig(class, mi, vars, nil, e.headType(di.ID.Head, varTypes(vars)))
	}
	targs := append(append([]types.Type(nil), di.TypeArgs...), m.TypeArgs...)
	f.instantiate(c, targs, e.qual(instModule(di)), core.InstanceMethodIdent(di.ID, mi.Name))
	return c
}

// methodSig is the signature of an instance's method function: the
// instance's variables then the method's own, its context then the method's
// own constraints, and the method's type at the instance's type.
func (e *emitter) methodSig(class *types.ClassInfo, mi *types.MethodInfo, vars []*types.Var, context []types.Constraint, t types.Type) *sig {
	sub := map[*types.Var]types.Type{class.Param: t}
	return e.sigOf(&types.Scheme{
		Vars:        append(append([]*types.Var(nil), vars...), mi.Scheme.Vars...),
		Constraints: append(append([]types.Constraint(nil), context...), types.SubstConstraints(mi.Scheme.Constraints, sub)...),
		Type:        types.Subst(mi.Scheme.Type, sub),
	})
}

// instTakesArgs reports whether an instance's dictionary is made by a
// function rather than held in a variable: it has type variables of kind *,
// or a context.
func instTakesArgs(stars, context int) bool { return stars > 0 || context > 0 }

func stars(vs []*types.Var) int {
	n := 0
	for _, v := range vs {
		if isStar(v.Kind) {
			n++
		}
	}
	return n
}

func instModule(d *core.DictInst) string {
	if d.Module != "" {
		return d.Module
	}
	return d.ID.Class.Module
}

// headType applies an instance's head constructor to type arguments.
func (e *emitter) headType(head types.QName, args []types.Type) types.Type {
	if len(args) >= 2 && head == types.TupleHead(len(args)) {
		return &types.Tuple{Elems: args}
	}
	var con *types.Con
	if d := builtinNames[head]; d != nil {
		con = d.Con()
	} else if d := e.data[head]; d != nil {
		con = d.Con()
	} else {
		ks := make([]types.Kind, len(args))
		for i, a := range args {
			ks[i] = types.KindOf(a)
		}
		con = &types.Con{Name: head, Kind: types.Arrow(types.KStar, ks...)}
	}
	return types.Apply(con, args...)
}

// dictFor returns the type a dictionary is for.
func (f *tfn) dictFor(d core.Dict) types.Type {
	switch d := d.(type) {
	case *core.DictRef:
		if d.Var != nil {
			return d.Var.Constraint.Type
		}
	case *core.DictSuper:
		return f.dictFor(d.Of)
	case *core.DictKnown:
		return d.Type
	case *core.DictInst:
		if in := f.e.derived(d.ID); in != nil {
			sub := map[*types.Var]types.Type{}
			for i, v := range in.Info.Vars {
				sub[v] = d.TypeArgs[i]
			}
			return types.Subst(in.Info.Type, sub)
		}
		return f.e.headType(d.ID.Head, d.TypeArgs)
	}
	f.e.fail("malformed dictionary %T", d)
	return nil
}

func (e *emitter) classOf(q types.QName) *types.ClassInfo {
	info := e.classes[q]
	if info == nil {
		e.fail("no descriptor for class %s", q)
	}
	return info
}

// dictType is the Go type of a dictionary for a constraint.
func (e *emitter) dictType(env *tenv, c types.Constraint) string {
	name := "*" + e.qual(c.Class.Module) + core.DictTypeIdent(c.Class.Name)
	if isStar(e.classOf(c.Class).Param.Kind) {
		return name + "[" + e.gt(env, c.Type) + "]"
	}
	return name
}

// dict compiles a dictionary expression. One that is made by a function and
// depends on nothing in scope is made once.
func (f *tfn) dict(d core.Dict) string {
	e := f.e
	code := f.makeDict(d)
	if di, ok := d.(*core.DictInst); ok && f.self == nil && strings.HasSuffix(code, ")") && closedDict(di) {
		t := e.dictType(f.env, types.Constraint{Class: di.ID.Class, Type: f.dictFor(di)})
		cell := e.hoist(code, func(name string) string { return "var " + name + " " + e.rt("Lazy") + "[" + t + "]" })
		return cell + ".Get(func() " + t + " { return " + code + " })"
	}
	return code
}

func (f *tfn) makeDict(d core.Dict) string {
	e := f.e
	switch d := d.(type) {
	case *core.DictRef:
		if d.Var != nil {
			return core.LocalIdent(d.Var.Name, d.Var.ID)
		}
	case *core.DictSuper:
		return f.dict(d.Of) + ".S" + itoa(d.Index)
	case *core.DictKnown:
		return e.known(d)
	case *core.DictInst:
		if f.isSelf(d) {
			return f.selfDict
		}
		ident := core.InstanceIdent(d.ID)
		in := e.insts[d.ID]
		erased := e.instErased[d.ID]
		var as []string
		if in == nil {
			for _, a := range d.Args {
				as = append(as, f.dict(a))
			}
			vars := make([]*types.Var, len(d.TypeArgs))
			for i, t := range d.TypeArgs {
				vars[i] = &types.Var{Name: "i", Kind: types.KindOf(t)}
			}
			_, targs := e.instEnv(f.env, vars, d.TypeArgs, nil)
			if !instTakesArgs(len(targs), len(as)) {
				return e.qual(instModule(d)) + ident
			}
			return e.qual(instModule(d)) + ident + typeArgList(targs) + "(" + strings.Join(as, ", ") + ")"
		}
		env, targs := e.instEnv(f.env, in.Info.Vars, d.TypeArgs, erased)
		for i, a := range d.Args {
			c := in.Info.Context[i]
			as = append(as, e.convDict(f.dict(a), c.Class, view{f.dictFor(a), f.env}, view{c.Type, env}))
		}
		if anyOf(erased) {
			ident = core.ErasedIdent(ident)
		}
		code := ident + typeArgList(targs)
		if instTakesArgs(stars(in.Info.Vars), len(in.Info.Context)) {
			code += "(" + strings.Join(as, ", ") + ")"
		}
		return e.convDict(code, d.ID.Class, view{in.Info.Type, env}, view{f.dictFor(d), f.env})
	}
	e.fail("malformed dictionary %T", d)
	return ""
}

// hidden returns the arguments of c before its Kelp ones.
func (f *tfn) hidden(c *callee) []string {
	e := f.e
	out := append([]string(nil), c.first...)
	inst := func(t types.Type) types.Type { return types.Subst(t, c.sub) }
	// form converts a handler in scope to the form the callee has it in.
	form := func(l types.Type) string {
		il := inst(l)
		h, own, want := f.handler(il), e.handlerType(f.env, il), e.handlerType(c.env, l)
		if own == want {
			return h
		}
		return e.rt("Unbox") + "[" + want + "](" + h + ")"
	}
	switch {
	case c.field:
		if needsCtx(c.sig.fn) {
			ctx := "nil"
			if r, ok := inst(c.sig.fn.Effects).(*types.EffectRow); ok {
				ctx = f.ctxFor(r)
			}
			for _, l := range c.sig.labels {
				// A handler that is not looked at here must not be fetched.
				if e.handlerType(f.env, inst(l)) != e.handlerType(c.env, l) {
					ctx = e.push(ctx, l, form(l))
				}
			}
			out = append(out, ctx)
		}
	default:
		for _, l := range c.sig.labels {
			out = append(out, form(l))
		}
		if c.sig.tail != nil {
			out = append(out, f.ctxFor(inst(c.sig.tail)))
		}
	}
	for i, d := range c.dicts {
		code := f.dict(d)
		if i < len(c.sig.cons) {
			k := c.sig.cons[i]
			code = e.convDict(code, k.Class, view{f.dictFor(d), f.env}, view{k.Type, c.env})
		}
		out = append(out, code)
	}
	return out
}

// invoke calls c with compiled arguments and returns the result in the form
// the callee gives it (see callee.result).
func (f *tfn) invoke(c *callee, args []string) string {
	return c.name + "(" + strings.Join(append(f.hidden(c), args...), ", ") + ")"
}

// calleeArgs compiles the Kelp arguments of a call of c, in the forms it
// takes them.
func (f *tfn) calleeArgs(b *block, c *callee, args []core.Expr) []gexpr {
	n := len(c.captured)
	out := make([]gexpr, n, n+len(args))
	for i, v := range c.captured {
		out[i] = pure(v)
	}
	return append(out, f.args(b, args, c.sig.fn.Params[n:], c.env)...)
}
