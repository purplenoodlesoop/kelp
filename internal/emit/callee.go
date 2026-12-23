package emit

// Calls of functions known by name: top-level functions, class methods at a
// known instance, and methods in a dictionary.
//
// Go parameters come in this order: the handlers of the row's effects, the
// *rt.Ctx of its row variable, the dictionaries, the keys of type variables
// (keys.go), then the Kelp parameters.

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
	// keyed marks the variables whose identity is passed along (keys.go).
	keyed []keyMark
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
	s.keyed = markVars(s.vars, e.keyVars(s.cons, s.typ))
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
	// native is the Go name of a native, without its package.
	native string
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
		f.instantiate(c, x.TypeArgs, f.e.qual(x.Name.Module), f.e.globalIdent(x.Name))
		if f.e.natives[x.Name] {
			// One function less for Go to inline in every operator.
			c.native = types.NativeName(x.Name)
			c.name = f.e.rt(c.native) + typeArgList(c.targs)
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
	if !ok || e.viaDict(di, m.Index) {
		c := &callee{sig: e.sigOf(mi.Scheme), dicts: dicts, field: true}
		c.sig.keyed = e.methodKeys(mi)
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
	} else if in := di.Info; in != nil {
		c.sig = e.methodSig(class, mi, in.Vars, in.Context, constraintClasses(in.Context), in.Type)
	} else {
		// A derived instance of another module: its variables are not known here,
		// only what they stand for.
		vars := make([]*types.Var, len(di.TypeArgs))
		for i, t := range di.TypeArgs {
			vars[i] = &types.Var{Name: "i" + itoa(i), Kind: types.KindOf(t)}
		}
		c.sig = e.methodSig(class, mi, vars, nil, f.dictClasses(di.Args), e.headType(di.ID.Head, varTypes(vars)))
	}
	targs := append(append([]types.Type(nil), di.TypeArgs...), m.TypeArgs...)
	f.instantiate(c, targs, e.qual(instModule(di)), core.InstanceMethodIdent(di.ID, mi.Name))
	return c
}

// methodSig is the signature of an instance's method function: the
// instance's variables then the method's own, its context then the method's
// own constraints, and the method's type at the instance's type. classes are
// those of the context, which are known also where the context is not.
func (e *emitter) methodSig(class *types.ClassInfo, mi *types.MethodInfo, vars []*types.Var, context []types.Constraint, classes []types.QName, t types.Type) *sig {
	sub := map[*types.Var]types.Type{class.Param: t}
	s := e.sigOf(&types.Scheme{
		Vars:        append(append([]*types.Var(nil), vars...), mi.Scheme.Vars...),
		Constraints: append(append([]types.Constraint(nil), context...), types.SubstConstraints(mi.Scheme.Constraints, sub)...),
		Type:        types.Subst(mi.Scheme.Type, sub),
	})
	keyed := e.instKeyed(class, t, classes)
	for i := range vars {
		s.keyed[i] = keyed
	}
	return s
}

func constraintClasses(cs []types.Constraint) []types.QName {
	out := make([]types.QName, len(cs))
	for i, c := range cs {
		out[i] = c.Class
	}
	return out
}

// dictClasses returns the classes of dictionaries.
func (f *tfn) dictClasses(ds []core.Dict) []types.QName {
	out := make([]types.QName, len(ds))
	for i, d := range ds {
		switch d := d.(type) {
		case *core.DictRef:
			out[i] = d.Var.Constraint.Class
		case *core.DictInst:
			out[i] = d.ID.Class
		case *core.DictSuper:
			out[i] = f.e.classOf(d.Class).Supers[d.Index].Class
		case *core.DictKnown:
			out[i] = types.KnownClass
		}
	}
	return out
}

// instTakesArgs reports whether an instance's dictionary is made by a
// function rather than held in a variable: it has type variables of kind *,
// a context, or keys.
func instTakesArgs(stars, context int, keyed keyMark) bool {
	return stars > 0 || context > 0 || keyed != keyNone
}

// allKeyed returns a list of n marks, all the same.
func allKeyed(n int, keyed keyMark) []keyMark {
	out := make([]keyMark, n)
	for i := range out {
		out[i] = keyed
	}
	return out
}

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
	if n := len(args) - 1; n >= 0 && head == types.FuncHead(n) {
		return &types.Func{Params: args[:n], Result: args[n], Effects: &types.EffectRow{}}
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
		if d.As != nil {
			return d.As
		}
		if d.Derived != nil {
			return d.Derived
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
	name := "*" + e.qual(c.Class.Module) + core.DictTypeIdent(e.name(c.Class))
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
		keyed := e.instKeyed(e.classOf(d.ID.Class), f.instType(d, in), f.dictClasses(d.Args))
		if len(d.TypeArgs) == 0 {
			keyed = keyNone
		}
		keys := f.keyArgs(allKeyed(len(d.TypeArgs), keyed), d.TypeArgs)
		info, qual := d.Info, ""
		if in != nil {
			info = in.Info
		} else {
			qual = e.qual(instModule(d))
		}
		if info == nil {
			for _, a := range d.Args {
				as = append(as, f.dict(a))
			}
			vars := make([]*types.Var, len(d.TypeArgs))
			for i, t := range d.TypeArgs {
				vars[i] = &types.Var{Name: "i", Kind: types.KindOf(t)}
			}
			_, targs := e.instEnv(f.env, vars, d.TypeArgs, nil)
			if !instTakesArgs(len(targs), len(as), keyed) {
				return qual + ident
			}
			return qual + ident + typeArgList(targs) + "(" + strings.Join(append(as, keys...), ", ") + ")"
		}
		env, targs := e.instEnv(f.env, info.Vars, d.TypeArgs, erased)
		for i, a := range d.Args {
			c := info.Context[i]
			as = append(as, e.convDict(f.dict(a), c.Class, view{f.dictFor(a), f.env}, view{c.Type, env}))
		}
		if anyOf(erased) {
			ident = core.ErasedIdent(ident)
		}
		code := qual + ident + typeArgList(targs)
		if instTakesArgs(stars(info.Vars), len(info.Context), keyed) {
			code += "(" + strings.Join(append(as, keys...), ", ") + ")"
		}
		return e.convDict(code, d.ID.Class, view{info.Type, env}, view{f.dictFor(d), f.env})
	}
	e.fail("malformed dictionary %T", d)
	return ""
}

// instType is the head of an instance over variables: its own when it is
// declared in this module, ones that stand for them otherwise.
func (f *tfn) instType(d *core.DictInst, in *core.Instance) types.Type {
	if in != nil {
		return in.Info.Type
	}
	if d.Info != nil {
		return d.Info.Type
	}
	if d.Derived != nil && f.e.data[d.ID.Head] == nil {
		return d.Derived
	}
	vars := make([]types.Type, len(d.TypeArgs))
	for i, t := range d.TypeArgs {
		vars[i] = &types.Var{Name: "i" + itoa(i), Kind: types.KindOf(t)}
	}
	return f.e.headType(d.ID.Head, vars)
}

// hidden returns the arguments of c before its Kelp ones.
func (f *tfn) hidden(c *callee) []string {
	e := f.e
	out := append([]string(nil), c.first...)
	inst := func(t types.Type) types.Type { return types.Subst(t, c.sub) }
	// The effects that a callee names take the nearest handlers, in order, and
	// those of its row variable the ones after them.
	var taken []*effEntry
	// form converts a handler in scope to the form the callee has it in.
	form := func(l types.Type) string {
		il := inst(l)
		h, own, want := "", e.handlerType(f.env, il), e.handlerType(c.env, l)
		if en := f.eff.nearest(il, taken); en != nil && headOf(l) != types.AsyncEffect {
			taken, h = append(taken, en), en.use()
		} else {
			h = f.handler(il)
		}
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
				ctx = f.ctxFor(r, nil)
			}
			out = append(out, ctx)
		}
	default:
		for _, l := range c.sig.labels {
			out = append(out, form(l))
		}
		if c.sig.tail != nil {
			out = append(out, f.ctxFor(inst(c.sig.tail), taken))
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
	args := make([]types.Type, len(c.sig.vars))
	for i, v := range c.sig.vars {
		args[i] = c.sub[v]
	}
	return append(out, f.keyArgs(c.sig.keyed, args)...)
}

// invoke calls c with compiled arguments and returns the result in the form
// the callee gives it (see callee.result).
func (f *tfn) invoke(c *callee, args []string) string {
	return c.name + f.open(f.span) + strings.Join(append(f.hidden(c), args...), ", ") + ")"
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
