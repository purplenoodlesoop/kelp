package emit

// Expressions in the typed representation.

import (
	"regexp"
	"strconv"
	"strings"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/types"
)

// tfn compiles expressions inside one Go function body of the typed
// representation.
type tfn struct {
	e   *temitter
	env *tenv
	eff *effEnv
	// self is the top-level Def whose self tail calls become a loop;
	// loopVars hold its current arguments.
	self     *core.Def
	loopVars []string
	span     diag.Span
}

func (f *tfn) add(b *block, stmt string) { b.add(f.e.directive(f.span) + stmt) }

func (f *tfn) at(s diag.Span) diag.Span {
	old := f.span
	if s.IsValid() {
		f.span = s
	}
	return old
}

func (f *tfn) gtOf(x core.Expr) string { return f.e.gt(f.env, core.TypeOf(x)) }

// sub returns a compiler for a nested Go function with its own effect
// scope.
func (f *tfn) sub(eff *effEnv) *tfn {
	return &tfn{e: f.e, env: f.env, eff: eff, span: f.span}
}

func (f *tfn) apply(b *block, g gexpr, k cont) {
	switch k.kind {
	case kRet:
		f.add(b, "return "+g.code)
	case kAssign:
		f.add(b, k.name+" = "+g.code)
	default:
		f.add(b, "_ = "+g.code)
	}
}

func (f *tfn) spill(b *block, g gexpr) gexpr {
	t := f.e.temp()
	f.add(b, t+" := "+g.code)
	return pure(t, g.typ)
}

func (f *tfn) atom(b *block, g gexpr) gexpr {
	if isIdent(g.code) {
		return g
	}
	return f.spill(b, g)
}

// values compiles expressions evaluated left to right, spilling earlier
// effectful ones when a later one needs statements.
func (f *tfn) values(b *block, es []core.Expr) []gexpr {
	out := make([]gexpr, len(es))
	for i, x := range es {
		sub := &block{}
		g := f.expr(sub, x)
		if len(sub.stmts) > 0 {
			for j := 0; j < i; j++ {
				if !out[j].pure {
					out[j] = f.spill(b, out[j])
				}
			}
			b.add(sub.stmts...)
		}
		out[i] = g
	}
	return out
}

// bodyOf compiles e as the body of a Go function returning its value,
// with a context holding every handler built once at the start when the
// body needs one.
func (f *tfn) bodyOf(x core.Expr) string {
	b := &block{}
	done := f.scopeCtx(b, x)
	f.tail(b, x, cont{kind: kRet})
	done()
	return b.String()
}

// scopeCtx starts an effect scope: when its body passes the full context
// somewhere and some handler is not already in the scope's context, the
// context is built once into a variable.
//
// The returned function, called once the scope's code is complete, removes
// the variable again if nothing used it.
func (f *tfn) scopeCtx(b *block, x core.Expr) func(pending ...string) {
	need := false
	for _, en := range f.eff.entries {
		if !en.inCtx {
			need = true
		}
	}
	if !need || !f.e.needsCtx(x) {
		return func(...string) {}
	}
	v := f.e.temp()
	idx := len(b.stmts)
	f.add(b, v+" := "+f.buildCtx())
	f.eff = &effEnv{entries: f.eff.entries, ctx: f.eff.ctx, full: v}
	return func(pending ...string) {
		re := regexp.MustCompile(`\b` + v + `\b`)
		if !re.MatchString(strings.Join(append(append([]string{}, b.stmts[idx+1:]...), pending...), "\n")) {
			b.stmts = append(b.stmts[:idx], b.stmts[idx+1:]...)
		}
	}
}

func (f *tfn) tail(b *block, x core.Expr, k cont) {
	if x == nil {
		f.e.fail("missing expression")
	}
	defer func(old diag.Span) { f.span = old }(f.at(core.SpanOf(x)))
	switch x := x.(type) {
	case *core.Block:
		f.stmts(b, x.Stmts)
		f.tail(b, x.Result, k)
	case *core.If:
		c := f.expr(b, x.Cond)
		tb, eb := &block{}, &block{}
		f.tail(tb, x.Then, k)
		f.tail(eb, x.Else, k)
		f.add(b, "if "+cond(c.code)+" {\n"+tb.String()+"\n} else {\n"+eb.String()+"\n}")
	case *core.Match:
		f.match(b, x, k)
	case *core.Call:
		if k.kind == kRet && f.isSelfCall(x) {
			args := f.values(b, x.Args)
			if len(args) > 0 {
				f.add(b, strings.Join(f.loopVars, ", ")+" = "+strings.Join(codes(args), ", "))
			}
			f.add(b, "continue")
			return
		}
		f.apply(b, f.expr(b, x), k)
	default:
		f.apply(b, f.expr(b, x), k)
	}
}

func (f *tfn) stmts(b *block, ss []core.Stmt) {
	for _, s := range ss {
		switch s := s.(type) {
		case *core.Let:
			old := f.at(s.Span)
			f.let(b, s)
			f.span = old
		case *core.Do:
			f.tail(b, s.X, cont{kind: kDiscard})
		default:
			f.e.fail("unknown statement %T", s)
		}
	}
}

func (f *tfn) let(b *block, l *core.Let) {
	switch p := l.Pat.(type) {
	case *core.PVar:
		if !f.e.used[p.Var] {
			f.tail(b, l.Value, cont{kind: kDiscard})
			return
		}
		name := f.e.local(p.Var)
		if isControl(l.Value) {
			f.add(b, "var "+name+" "+f.gtOf(l.Value))
			f.tail(b, l.Value, cont{kind: kAssign, name: name})
			return
		}
		g := f.expr(b, l.Value)
		f.add(b, name+" := "+g.code)
		return
	case *core.PWild:
		f.tail(b, l.Value, cont{kind: kDiscard})
		return
	}
	if !f.e.binds(l.Pat) {
		f.tail(b, l.Value, cont{kind: kDiscard})
		return
	}
	g := f.atom(b, f.expr(b, l.Value))
	f.pat(b, l.Pat, g, true, func(*block) {})
}

func (f *tfn) expr(b *block, x core.Expr) gexpr {
	if x == nil {
		f.e.fail("missing expression")
	}
	defer func(old diag.Span) { f.span = old }(f.at(core.SpanOf(x)))
	switch x := x.(type) {
	case *core.Lit:
		return f.lit(x)
	case *core.Local:
		return pure(f.e.local(x.Var), "")
	case *core.Global:
		return f.globalValue(x, nil)
	case *core.DictApp:
		switch fn := x.Fn.(type) {
		case *core.Global:
			return f.globalValue(fn, x.Dicts)
		case *core.Method:
			return f.methodValue(b, fn, x.Dicts, core.TypeOf(x))
		}
		f.e.fail("dictionary application to %T", x.Fn)
	case *core.Method:
		return f.methodValue(b, x, nil, core.TypeOf(x))
	case *core.Call:
		return f.call(b, x)
	case *core.Perform:
		return f.perform(b, x)
	case *core.GoCall:
		return f.goCall(b, x)
	case *core.GoRead:
		return f.goRead(b, x)
	case *core.Construct:
		return f.construct(b, x)
	case *core.Lambda:
		ft, ok := types.Resolve(core.TypeOf(x)).(*types.Func)
		if !ok {
			f.e.fail("lambda without a function type")
		}
		return pure(f.lambda(x.Params, ft, x.Body), "")
	case *core.Block:
		f.stmts(b, x.Stmts)
		return f.expr(b, x.Result)
	case *core.If, *core.Match:
		t := f.e.temp()
		f.add(b, "var "+t+" "+f.gtOf(x))
		f.tail(b, x, cont{kind: kAssign, name: t})
		return pure(t, "")
	case *core.BoolOp:
		return f.boolOp(b, x)
	case *core.Tuple:
		vs := f.values(b, x.Elems)
		return gexpr{code: f.gtOf(x) + "{" + strings.Join(codes(vs), ", ") + "}", pure: allPure(vs)}
	case *core.Array:
		vs := f.values(b, x.Elems)
		return gexpr{code: f.gtOf(x) + "{" + strings.Join(codes(vs), ", ") + "}", pure: allPure(vs)}
	case *core.Record:
		return f.record(b, x)
	case *core.Select:
		r := f.expr(b, x.Record)
		return gexpr{code: f.field(r, core.TypeOf(x.Record), x.Label), pure: r.pure}
	case *core.Update:
		return f.update(b, x)
	case *core.Handle:
		return f.handle(b, x)
	case *core.Abort:
		fr, ok := f.e.frames[x.Handle]
		if !ok {
			f.e.fail("abort of handle #%d outside its clauses", x.Handle)
		}
		v := f.expr(b, x.Value)
		return impure(f.e.rt("Abort")+"["+f.gtOf(x)+"]("+fr+", "+v.code+")", "")
	}
	f.e.fail("unknown expression %T", x)
	return gexpr{}
}

func (f *tfn) lit(l *core.Lit) gexpr {
	switch l.Kind {
	case core.LitInt:
		return pure("int32("+strconv.FormatInt(l.Int, 10)+")", "int32")
	case core.LitInt64:
		return pure("int64("+strconv.FormatInt(l.Int, 10)+")", "int64")
	case core.LitFloat:
		return pure("float64("+formatFloat(l.Float)+")", "float64")
	case core.LitString:
		return pure(quote(l.Str), "string")
	case core.LitBool:
		return pure(strconv.FormatBool(l.Bool), "bool")
	case core.LitUnit:
		return pure("struct{}{}", "struct{}")
	}
	f.e.fail("unknown literal kind %d", l.Kind)
	return gexpr{}
}

// lambda compiles a function value: a Go func taking the context, whose
// effects are looked up in it.
func (f *tfn) lambda(params []*core.Var, ft *types.Func, body core.Expr) string {
	labels, _ := rowSplit(ft.Effects)
	eff := &effEnv{entries: f.e.ctxEntries(f.env, labels, "ctx"), ctx: "ctx"}
	g := f.sub(eff)
	ps := []string{"ctx *" + f.e.rt("Ctx")}
	for i, p := range params {
		var t types.Type = p.Type
		if i < len(ft.Params) {
			t = ft.Params[i]
		}
		ps = append(ps, f.e.local(p)+" "+f.e.gt(f.env, t))
	}
	return "func(" + strings.Join(ps, ", ") + ") " + f.e.gt(f.env, ft.Result) + " {\n" + g.bodyOf(body) + "\n}"
}

// globalValue compiles a reference to a top-level Def that is not called
// directly: a constant is computed, a function becomes a function value.
func (f *tfn) globalValue(g *core.Global, dicts []core.Dict) gexpr {
	s := f.e.sigOf(g.Scheme)
	sub := s.subst(g.TypeArgs)
	id := f.e.qual(g.Name.Module) + globalIdent(g.Name) + f.callTypeArgs(s, sub)
	ds := f.dictArgs(dicts)
	if s.fn == nil || g.Arity < 0 {
		return impure(id+"("+joinArgs(ds, f.callEvidence(s, sub))+")", "")
	}
	inst, ok := types.Resolve(types.Subst(s.fn, sub)).(*types.Func)
	if !ok {
		f.e.fail("function %s instantiated to a non-function", g.Name)
	}
	// The adapter takes the context, looks the callee's handlers up there,
	// and passes the context on as the callee's row tail.
	var hs []string
	for _, l := range s.labels {
		il := types.Subst(l, sub)
		q, _, _ := effectLabel(il)
		hs = append(hs, f.e.rt("Get")+"["+f.e.handlerType(f.env, il)+"](ctx, "+quote(core.EffectKey(q))+")")
	}
	if s.tail != nil {
		hs = append(hs, "ctx")
	}
	typed, boxed, hkt := f.callEnvs(g.Scheme.Vars, g.TypeArgs)
	ps := []string{"ctx *" + f.e.rt("Ctx")}
	var as []string
	for i, p := range inst.Params {
		t := f.e.temp()
		ps = append(ps, t+" "+f.e.gt(f.env, p))
		if hkt {
			as = append(as, f.e.conv(t, s.fn.Params[i], typed, boxed, true))
		} else {
			as = append(as, t)
		}
	}
	call := id + "(" + joinArgs(hs, ds, f.callEvidence(s, sub), as) + ")"
	if hkt {
		call = f.e.conv(call, s.fn.Result, typed, boxed, false)
	}
	code := "func(" + strings.Join(ps, ", ") + ") " + f.e.gt(f.env, inst.Result) + " {\nreturn " + call + "\n}"
	return pure(code, "")
}

// dictArgs compiles dictionary arguments.
func (f *tfn) dictArgs(ds []core.Dict) []string {
	out := make([]string, len(ds))
	for i, d := range ds {
		out[i] = f.dict(d)
	}
	return out
}

// dict compiles a dictionary expression.
func (f *tfn) dict(d core.Dict) string {
	switch d := d.(type) {
	case *core.DictRef:
		if d.Var == nil {
			f.e.fail("dictionary reference without variable")
		}
		return dictParam(d.Var)
	case *core.DictInst:
		module := d.Module
		if module == "" {
			module = d.ID.Class.Module
		}
		id := f.e.qual(module) + core.InstanceIdent(d.ID)
		targs := f.kindStarArgs(d.TypeArgs)
		if len(d.Args) == 0 && len(targs) == 0 {
			return id
		}
		return id + typeArgList(targs) + "(" + strings.Join(f.dictArgs(d.Args), ", ") + ")"
	case *core.DictSuper:
		return f.dict(d.Of) + ".S" + itoa(d.Index)
	}
	f.e.fail("unknown dictionary %T", d)
	return ""
}

// kindStarArgs renders the type arguments of kind * (an instance's or a
// method's variables whose kinds are only known from the arguments).
func (f *tfn) kindStarArgs(ts []types.Type) []string {
	var out []string
	for _, t := range ts {
		if isStar(types.KindOf(t)) {
			out = append(out, f.e.gt(f.env, t))
		}
	}
	return out
}

// dictConstraint returns the class and type of a dictionary expression, as
// far as it is known (instances have no type here).
func (f *tfn) dictConstraint(d core.Dict) (types.QName, types.Type) {
	switch d := d.(type) {
	case *core.DictRef:
		return d.Var.Constraint.Class, d.Var.Constraint.Type
	case *core.DictSuper:
		_, t := f.dictConstraint(d.Of)
		info := f.e.classes[d.Class]
		if info == nil || d.Index >= len(info.Supers) {
			f.e.fail("bad superclass projection of %s", d.Class)
		}
		return info.Supers[d.Index].Class, t
	case *core.DictInst:
		return d.ID.Class, nil
	}
	return types.QName{}, nil
}

func (f *tfn) call(b *block, c *core.Call) gexpr {
	g := f.callInner(b, c)
	if lit, ok := outOfRangeLiteral(c); ok {
		// Num.fromInt of an integer literal that does not fit in Int: the
		// target type is only known at run time, so a range failure there
		// reports the literal's location.
		t := f.gtOf(c)
		_ = lit
		return impure(f.e.rt("Literal")+"["+t+"]("+f.e.spanCode(c.Span)+", func() "+t+" { return "+g.code+" })", "")
	}
	return g
}

// outOfRangeLiteral recognises Num.fromInt applied to an Int64 literal
// that does not fit in the narrowest integer type (Int, 32 bits).
func outOfRangeLiteral(c *core.Call) (*core.Lit, bool) {
	var m *core.Method
	switch fn := c.Fn.(type) {
	case *core.Method:
		m = fn
	case *core.DictApp:
		m, _ = fn.Fn.(*core.Method)
	}
	if m == nil || m.Class != types.NumClass || m.Name != types.FromInt.Method || len(c.Args) != 1 {
		return nil, false
	}
	l, ok := c.Args[0].(*core.Lit)
	if !ok || l.Kind != core.LitInt64 {
		return nil, false
	}
	return l, l.Int < -1<<31 || l.Int > 1<<31-1
}

func (f *tfn) callInner(b *block, c *core.Call) gexpr {
	switch fn := c.Fn.(type) {
	case *core.Global:
		if fn.Arity >= 0 && fn.Dicts == 0 {
			return f.directCall(b, fn, nil, c.Args)
		}
	case *core.DictApp:
		switch g := fn.Fn.(type) {
		case *core.Global:
			if g.Arity >= 0 {
				return f.directCall(b, g, fn.Dicts, c.Args)
			}
		case *core.Method:
			return f.methodCall(b, g, fn.Dicts, c.Args)
		}
	case *core.Method:
		return f.methodCall(b, fn, nil, c.Args)
	}
	vs := f.values(b, append([]core.Expr{c.Fn}, c.Args...))
	ft, ok := types.Resolve(core.TypeOf(c.Fn)).(*types.Func)
	if !ok {
		f.e.fail("call of a value that is not a function")
	}
	ctx := "nil"
	if rowNeedsCtx(ft.Effects) {
		ctx = f.fullCtx()
	}
	return impure(paren(vs[0].code)+"("+joinArgs([]string{ctx}, codes(vs[1:]))+")", "")
}

func (f *tfn) directCall(b *block, g *core.Global, dicts []core.Dict, args []core.Expr) gexpr {
	s := f.e.sigOf(g.Scheme)
	if s.fn == nil || len(s.fn.Params) != len(args) {
		f.e.fail("call of %s with %d arguments", g.Name, len(args))
	}
	sub := s.subst(g.TypeArgs)
	vs := f.values(b, args)
	id := f.e.qual(g.Name.Module) + globalIdent(g.Name) + f.callTypeArgs(s, sub)
	cs := codes(vs)
	typed, boxed, hkt := f.callEnvs(g.Scheme.Vars, g.TypeArgs)
	if hkt {
		for i := range cs {
			cs[i] = f.e.conv(cs[i], s.fn.Params[i], typed, boxed, true)
		}
	}
	call := id + "(" + joinArgs(f.callHandlers(s, sub), f.dictArgs(dicts), f.callEvidence(s, sub), cs) + ")"
	if hkt {
		call = f.e.conv(call, s.fn.Result, typed, boxed, false)
	}
	return impure(call, "")
}

func (f *tfn) perform(b *block, p *core.Perform) gexpr {
	info := f.e.effects[p.Effect]
	if info == nil || p.Index >= len(info.Ops) {
		f.e.fail("unknown operation %s of %s", p.Op, p.Effect)
	}
	op := info.Ops[p.Index]
	args := f.values(b, p.Args)
	np := len(info.Params)
	if len(p.TypeArgs) < np+len(op.Vars) {
		f.e.fail("perform of %s.%s with %d type arguments", p.Effect, p.Op, len(p.TypeArgs))
	}
	typed, boxed := f.opEnvs(info, op, p.TypeArgs)
	cs := make([]string, len(args))
	for i, a := range args {
		cs[i] = f.e.conv(a.code, op.Params[i], typed, boxed, true)
	}
	if p.Effect == types.TestEffect {
		cs = append(cs, f.e.spanCode(p.Span))
	}
	label := types.Apply(&types.Con{Name: p.Effect, Kind: types.KStar}, p.TypeArgs[:np]...)
	call := f.handler(label) + "." + core.OpField(op.Name) + "(" + strings.Join(cs, ", ") + ")"
	return impure(f.e.conv(call, op.Result, typed, boxed, false), "")
}

// opEnvs returns the environments in which an operation's declared types
// render as the typed values at a perform (effect parameters and the
// operation's own variables instantiated) and as the handler's field
// (own variables boxed).
func (f *tfn) opEnvs(info *types.EffectInfo, op *types.OpInfo, targs []types.Type) (*tenv, *tenv) {
	typed, boxed := newEnv(f.env), newEnv(f.env)
	np := len(info.Params)
	for i, v := range info.Params {
		if isStar(v.Kind) {
			g := f.e.gt(f.env, targs[i])
			typed.vars[v], boxed.vars[v] = g, g
		}
	}
	for i, v := range op.Vars {
		if isStar(v.Kind) {
			typed.vars[v] = f.e.gt(f.env, targs[np+i])
			boxed.vars[v] = "any"
		}
	}
	return typed, boxed
}

func (f *tfn) construct(b *block, c *core.Construct) gexpr {
	d := f.e.data[c.Data]
	if d == nil {
		f.e.fail("no descriptor for type %s", c.Data)
	}
	l := f.e.layoutOf(c.Data)
	var targs []string
	for i, p := range d.Params {
		if isStar(p.Kind) && i < len(c.TypeArgs) {
			targs = append(targs, f.e.gt(f.env, c.TypeArgs[i]))
		}
	}
	name := f.e.qual(c.Data.Module) + core.DataIdent(c.Data.Name) + typeArgList(targs)
	// Fields of a higher-kinded parameter's type are boxed.
	conv := func(vs []gexpr) []gexpr { return vs }
	if typed, boxed, hkt := f.callEnvs(d.Params, c.TypeArgs); hkt && c.Tag < len(d.Ctors) {
		fields := d.Ctors[c.Tag].Fields
		conv = func(vs []gexpr) []gexpr {
			for i := range vs {
				if i < len(fields) {
					vs[i] = gexpr{code: f.e.conv(vs[i].code, fields[i], typed, boxed, true), pure: vs[i].pure}
				}
			}
			return vs
		}
	}
	switch l.kind {
	case layoutEnum:
		return pure(name+"("+itoa(c.Tag)+")", "")
	case layoutValue:
		vs := conv(f.values(b, c.Args))
		var fs []string
		if l.tagged {
			fs = append(fs, "Tag: "+itoa(c.Tag))
		}
		for i, v := range vs {
			fs = append(fs, ctorField(c.Ctor, i)+": "+v.code)
		}
		return gexpr{code: name + "{" + strings.Join(fs, ", ") + "}", pure: allPure(vs)}
	}
	if len(c.Args) == 0 {
		if l.nilCtor == c.Tag {
			return pure("(*"+name+")(nil)", "")
		}
		if !l.generic {
			return pure(f.e.qual(c.Data.Module)+core.CtorIdent(c.Ctor), "")
		}
		return pure("&"+name+"{Tag: "+itoa(c.Tag)+"}", "")
	}
	vs := conv(f.values(b, c.Args))
	var fs []string
	if l.tagged {
		fs = append(fs, "Tag: "+itoa(c.Tag))
	}
	for i, v := range vs {
		fs = append(fs, ctorField(c.Ctor, i)+": "+v.code)
	}
	return gexpr{code: "&" + name + "{" + strings.Join(fs, ", ") + "}", pure: allPure(vs)}
}

func (f *tfn) boolOp(b *block, o *core.BoolOp) gexpr {
	x := f.expr(b, o.X)
	if o.Op == core.Not {
		return gexpr{code: "!" + paren(x.code), typ: "bool", pure: x.pure}
	}
	op := " && "
	if o.Op == core.Or {
		op = " || "
	} else if o.Op != core.And {
		f.e.fail("unknown boolean operator %d", o.Op)
	}
	yb := &block{}
	y := f.expr(yb, o.Y)
	if len(yb.stmts) == 0 {
		return gexpr{code: paren(x.code) + op + paren(y.code), typ: "bool", pure: x.pure && y.pure}
	}
	t := f.e.temp()
	f.add(b, t+" := "+x.code)
	test := t
	if o.Op == core.Or {
		test = "!" + t
	}
	yb.add(t + " = " + y.code)
	f.add(b, "if "+test+" {\n"+yb.String()+"\n}")
	return pure(t, "bool")
}

// field reads a record field: directly for a closed record type, through
// the evidence of an open one.
func (f *tfn) field(r gexpr, t types.Type, label string) string {
	rec, ok := types.Resolve(t).(*types.Record)
	if !ok {
		f.e.fail("field %s of a non-record type %s", label, types.TypeString(t))
	}
	if _, tail := flatRecord(rec); tail != nil {
		return f.evidence(rec, label) + ".Get(" + r.code + ")"
	}
	return paren(r.code) + "." + fieldName(label)
}

func (f *tfn) record(b *block, r *core.Record) gexpr {
	es := make([]core.Expr, len(r.Fields))
	for i, fl := range r.Fields {
		es[i] = fl.Value
	}
	vs := f.values(b, es)
	fs := make([]string, len(vs))
	for i, v := range vs {
		fs[i] = fieldName(r.Fields[i].Label) + ": " + v.code
	}
	return gexpr{code: f.gtOf(r) + "{" + strings.Join(fs, ", ") + "}", pure: allPure(vs)}
}

func (f *tfn) update(b *block, u *core.Update) gexpr {
	es := []core.Expr{u.Record}
	for _, fl := range u.Fields {
		es = append(es, fl.Value)
	}
	vs := f.values(b, es)
	rt, ok := types.Resolve(core.TypeOf(u.Record)).(*types.Record)
	if !ok {
		f.e.fail("update of a non-record type")
	}
	if _, tail := flatRecord(rt); tail != nil {
		code := vs[0].code
		for i, fl := range u.Fields {
			code = f.evidence(rt, fl.Label) + ".Set(" + code + ", " + vs[i+1].code + ")"
		}
		return gexpr{code: code, pure: allPure(vs)}
	}
	for i := range vs {
		if !vs[i].pure {
			vs[i] = f.spill(b, vs[i])
		}
	}
	t := f.e.temp()
	f.add(b, t+" := "+vs[0].code)
	for i, fl := range u.Fields {
		f.add(b, t+"."+fieldName(fl.Label)+" = "+vs[i+1].code)
	}
	return pure(t, "")
}

// ---------------------------------------------------------------------------
// Handlers

func (f *tfn) handle(b *block, h *core.Handle) gexpr {
	aborts := handleAborts(h)
	var fr string
	if aborts {
		fr = f.e.temp()
		f.add(b, fr+" := &"+f.e.rt("Frame")+"{}")
		f.e.frames[h.ID] = fr
	}
	var entries []effEntry
	var decls [][2]string
	var declIdx []int
	for _, hd := range h.Effects {
		info := f.e.effects[hd.Effect]
		if info == nil {
			f.e.fail("no descriptor for effect %s", hd.Effect)
		}
		label := types.Apply(&types.Con{Name: hd.Effect, Kind: types.KStar}, hd.TypeArgs...)
		cl := make([]string, len(info.Ops))
		for _, c := range hd.Clauses {
			if c.Index < 0 || c.Index >= len(cl) || cl[c.Index] != "" {
				f.e.fail("handle #%d: clause %s of %s has index %d", h.ID, c.Op, hd.Effect, c.Index)
			}
			old := f.at(c.Span)
			cl[c.Index] = core.OpField(c.Op) + ": " + f.clause(info, hd.TypeArgs, info.Ops[c.Index], c)
			f.span = old
		}
		for i := range cl {
			if cl[i] == "" {
				f.e.fail("handle #%d: no clause for %s.%s", h.ID, hd.Effect, info.Ops[i].Name)
			}
		}
		hv := f.e.temp()
		ht := f.e.handlerType(f.env, label)
		decls = append(decls, [2]string{hv, ""})
		declIdx = append(declIdx, len(b.stmts))
		f.add(b, hv+" := &"+ht[1:]+"{"+strings.Join(cl, ", ")+"}")
		entries = append(entries, effEntry{effect: hd.Effect, label: label, expr: hv})
	}
	// A handler the computation never performs is dropped (Go rejects
	// unused variables).
	dropUnused := func(pending ...string) {
		for i := len(declIdx) - 1; i >= 0; i-- {
			idx, name := declIdx[i], decls[i][0]
			re := regexp.MustCompile(`\b` + name + `\b`)
			if !re.MatchString(strings.Join(append(append([]string{}, b.stmts[idx+1:]...), pending...), "\n")) {
				b.stmts = append(b.stmts[:idx], b.stmts[idx+1:]...)
			}
		}
	}
	rt := f.gtOf(h)
	inner := f.sub(f.eff.push(entries...))
	if !aborts {
		// Without abort the handled computation runs inline, in a new
		// effect scope; the return clause runs where the match is written.
		done := inner.scopeCtx(b, h.Body)
		v := inner.expr(b, h.Body)
		g := f.returnClause(b, h, v, rt)
		done(v.code, g.code)
		dropUnused(v.code, g.code)
		return g
	}
	body := &block{}
	done := inner.scopeCtx(body, h.Body)
	v := inner.expr(body, h.Body)
	g := f.returnClause(body, h, v, rt)
	body.add("return " + g.code)
	done()
	code := f.e.rt("Handle") + "(" + fr + ", func() " + rt + " {\n" + body.String() + "\n})"
	dropUnused(code)
	return impure(code, "")
}

// returnClause applies the return clause, if any, to the handled
// computation's value v.
func (f *tfn) returnClause(b *block, h *core.Handle, v gexpr, rt string) gexpr {
	if h.Return == nil {
		return v
	}
	p := h.Return.Param
	if f.e.used[p] {
		f.add(b, f.e.local(p)+" := "+v.code)
	} else {
		f.add(b, "_ = "+v.code)
	}
	old := f.at(h.Return.Span)
	defer func() { f.span = old }()
	if isControl(h.Return.Body) {
		t := f.e.temp()
		f.add(b, "var "+t+" "+rt)
		f.tail(b, h.Return.Body, cont{kind: kAssign, name: t})
		return pure(t, "")
	}
	return f.expr(b, h.Return.Body)
}

// clause compiles an operation clause: a Go func of the handler field's
// type, running in the scope where the match is written.
func (f *tfn) clause(info *types.EffectInfo, targs []types.Type, op *types.OpInfo, c *core.Clause) string {
	ps, res := f.e.opSig(f.env, info, targs, op)
	env := newEnv(f.env)
	// The operation's own variables are rigid in the clause and boxed in
	// the field.
	for _, v := range op.Vars {
		if isStar(v.Kind) {
			env.vars[v] = "any"
		}
	}
	for _, p := range c.Params {
		for _, v := range types.FreeVars(p.Type) {
			if _, ok := env.lookup(v); !ok && isStar(v.Kind) {
				env.vars[v] = "any"
			}
		}
	}
	for _, v := range types.FreeVars(core.TypeOf(c.Body)) {
		if _, ok := env.lookup(v); !ok && isStar(v.Kind) {
			env.vars[v] = "any"
		}
	}
	g := &tfn{e: f.e, env: env, eff: f.eff, span: f.span}
	var decl []string
	for i := range ps {
		name := "_"
		if i < len(c.Params) {
			name = f.e.local(c.Params[i])
		}
		decl = append(decl, name+" "+ps[i])
	}
	return "func(" + strings.Join(decl, ", ") + ") " + res + " {\n" + g.bodyOf(c.Body) + "\n}"
}

// handleAborts reports whether some clause of h aborts to it.
func handleAborts(h *core.Handle) bool {
	found := false
	for _, hd := range h.Effects {
		for _, c := range hd.Clauses {
			walkExpr(c.Body, func(x core.Expr) {
				if a, ok := x.(*core.Abort); ok && a.Handle == h.ID {
					found = true
				}
			})
		}
	}
	return found
}

// ---------------------------------------------------------------------------
// Self tail calls

func (f *tfn) isSelfCall(c *core.Call) bool {
	d := f.self
	if d == nil || len(c.Args) != len(d.Params) {
		return false
	}
	return isSelfCallOf(d, c)
}
