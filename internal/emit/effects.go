package emit

// Effects (doc/typed-representation.md, section 6). A handler is a struct of
// clause functions. A top-level function takes a pointer to one per effect of
// its row, and a *rt.Ctx for its row variable; a function value takes a
// *rt.Ctx that holds the handlers of all its effects, found by effect and
// handler type.
//
// Go and Async have no operations and so no handler: they never show in Go
// types. When tasks exist, Async will carry the scope (SPEC.md section 15)
// and stops being skipped here (effectHasHandler).

import (
	"strings"

	"kelp/internal/core"
	"kelp/internal/types"
)

// rtEffects are the effects whose handler types live in the runtime,
// because the runtime builds or calls those handlers.
var rtEffects = map[types.QName]bool{types.StateEffect: true, types.TestEffect: true, types.BenchEffect: true}

func effectHasHandler(q types.QName) bool { return q != types.GoEffect && q != types.AsyncEffect }

// effectLabel splits an effect label into its effect and arguments.
func effectLabel(l types.Type) (types.QName, []types.Type) {
	head, args := types.Spine(l)
	if c, ok := head.(*types.Con); ok {
		return c.Name, args
	}
	return types.QName{}, nil
}

func headOf(l types.Type) types.QName { q, _ := effectLabel(l); return q }

func labelOf(q types.QName, args []types.Type) types.Type {
	return types.Apply(&types.Con{Name: q, Kind: types.KEffect}, args...)
}

// rowSplit returns the labels of a row that have handlers, in order, and
// its row variable (nil when closed).
func rowSplit(r *types.EffectRow) ([]types.Type, types.Type) {
	if r == nil {
		return nil, nil
	}
	var labels []types.Type
	for _, l := range r.Labels {
		if effectHasHandler(headOf(l)) {
			labels = append(labels, l)
		}
	}
	if r.Tail == nil {
		return labels, nil
	}
	tail := types.Resolve(r.Tail)
	if t, ok := tail.(*types.EffectRow); ok {
		more, rest := rowSplit(t)
		return append(labels, more...), rest
	}
	return labels, tail
}

func (e *emitter) effectOf(q types.QName) *types.EffectInfo {
	info := e.effects[q]
	if info == nil {
		e.fail("no descriptor for effect %s", q)
	}
	return info
}

// handlerType renders the Go type of the handler of an effect label.
func (e *emitter) handlerType(env *tenv, label types.Type) string {
	q, args := effectLabel(label)
	info := e.effectOf(q)
	_, targs := e.instEnv(env, info.Params, args, nil)
	name := core.HandlerIdent(q.Name) + typeArgList(targs)
	if rtEffects[q] {
		return "*" + e.rt(name)
	}
	return "*" + e.qual(q.Module) + name
}

// get looks the handler of a label up in a context; push adds one. env is
// the scope the label is written in.
func (e *emitter) get(env *tenv, label types.Type, ctx string) string {
	return e.rt("Get") + "[" + e.handlerType(env, label) + "](" + ctx + ", " + quote(core.EffectKey(headOf(label))) + ", " + e.labelKey(env, label) + ")"
}

func (e *emitter) push(ctx string, label types.Type, key, handler string) string {
	return e.rt("Push") + "(" + ctx + ", " + quote(core.EffectKey(headOf(label))) + ", " + key + ", " + handler + ")"
}

// opEnv is the environment of an operation's declared types in the handler
// struct: the effect's parameters are the label's arguments, the operation's
// own variables are boxed.
func (e *emitter) opEnv(caller *tenv, info *types.EffectInfo, args []types.Type, op *types.OpInfo) *tenv {
	env, _ := e.instEnv(caller, info.Params, args, nil)
	for _, v := range op.Vars {
		env.vars[v] = binding{goType: "any", boxed: true}
	}
	return env
}

// handlerDecl declares the handler struct of an effect of this module.
func (e *emitter) handlerDecl(info *types.EffectInfo) string {
	env := newEnv(nil)
	params := env.bind(info.Params, nil)
	var fields []string
	for _, op := range info.Ops {
		oenv := e.opEnv(env, info, varTypes(info.Params), op)
		var ps []string
		for _, k := range e.opKeys(op) {
			if k {
				ps = append(ps, "string")
			}
		}
		for _, p := range op.Params {
			ps = append(ps, e.gt(oenv, p))
		}
		fields = append(fields, core.OpField(op.Name)+" func("+strings.Join(ps, ", ")+") "+e.gt(oenv, op.Result))
	}
	id := core.HandlerIdent(info.Name.Name)
	return "// " + id + " is a handler of effect " + info.Name.Name + ".\ntype " + id + typeParamDecl(params) +
		" struct {\n" + strings.Join(fields, "\n") + "\n}"
}

// effEntry is one handler in scope.
type effEntry struct {
	label types.Type
	// key identifies the label's types in a context.
	key string
	// expr is the Go expression of the handler; lazy, when set, is the
	// declaration it needs.
	expr string
	lazy *lazy
}

func (en *effEntry) use() string {
	if en.lazy != nil {
		en.lazy.used = true
	}
	return en.expr
}

// effEnv is the effect environment of a Go scope: the handlers it adds,
// innermost first, on top of an outer scope.
type effEnv struct {
	outer   *effEnv
	entries []*effEntry
	// ctx is the *rt.Ctx the scope starts from, when it has no outer scope.
	ctx string
	// inCtx: the entries are already in ctx (a function value's own).
	inCtx bool
	// full is the variable that holds the context with every handler,
	// declared when something needs it.
	full *lazy
}

// openScope makes room in b for the context of the scope f.eff, built at
// most once and only if something passes it on.
func (f *tfn) openScope(b *block) {
	if len(f.eff.entries) > 0 && !f.eff.inCtx {
		f.eff.full = &lazy{name: f.e.temp()}
		b.lazy(f.eff.full)
	}
}

// ctx returns a context holding every handler in scope.
func (f *tfn) ctx() string { return f.e.ctxOf(f.eff) }

func (e *emitter) ctxOf(eff *effEnv) string {
	if eff.full != nil && eff.full.used {
		return eff.full.name
	}
	base := eff.ctx
	if eff.outer != nil {
		base = e.ctxOf(eff.outer)
	}
	if len(eff.entries) == 0 || eff.inCtx {
		return base
	}
	if eff.full == nil {
		e.fail("effect scope was not opened")
	}
	for i := len(eff.entries) - 1; i >= 0; i-- {
		base = e.push(base, eff.entries[i].label, eff.entries[i].key, eff.entries[i].use())
	}
	eff.full.used = true
	eff.full.text = eff.full.name + " := " + base
	return eff.full.name
}

// handler returns the handler an operation of label reaches: the innermost
// one in scope of the same effect with the same type arguments.
func (f *tfn) handler(label types.Type) string {
	for eff := f.eff; eff != nil; eff = eff.outer {
		for _, en := range eff.entries {
			if headOf(en.label) == headOf(label) && types.Equal(types.Zonk(en.label), types.Zonk(label)) {
				return en.use()
			}
		}
	}
	f.e.fail("no handler in scope for %s", types.TypeString(label))
	return ""
}

// ctxFor returns the context to pass where a callee has a row variable
// instantiated to t.
func (f *tfn) ctxFor(t types.Type) string {
	switch r := types.Resolve(t).(type) {
	case *types.EffectRow:
		if labels, tail := rowSplit(r); len(labels) == 0 && tail == nil {
			return "nil"
		}
	case *types.Var:
	default:
		f.e.fail("row type argument %s is not a row", types.TypeString(t))
	}
	return f.ctx()
}

// valueScope is the effect scope of a function value of type ft: its
// handlers are looked up in its context, each at most once per call.
func (f *tfn) valueScope(b *block, ft *types.Func) *effEnv {
	if !needsCtx(ft) {
		return &effEnv{ctx: "nil"}
	}
	eff := &effEnv{ctx: "ctx", inCtx: true}
	labels, _ := rowSplit(ft.Effects)
	for _, l := range labels {
		name := f.e.temp()
		z := &lazy{name: name, text: name + " := " + f.e.get(f.env, l, "ctx")}
		b.lazy(z)
		eff.entries = append(eff.entries, &effEntry{label: l, key: f.e.labelKey(f.env, l), expr: name, lazy: z})
	}
	return eff
}

// perform compiles an effect operation.
func (f *tfn) perform(b *block, p *core.Perform) gexpr {
	info := f.e.effectOf(p.Effect)
	if p.Index >= len(info.Ops) || len(p.TypeArgs) < len(info.Params) {
		f.e.fail("malformed operation %s of %s", p.Op, p.Effect)
	}
	op := info.Ops[p.Index]
	args := p.TypeArgs[:len(info.Params)]
	if p.Effect == types.BenchEffect {
		// The action is passed in its own type, so that the runner can call it
		// without boxing its result.
		call := f.e.rt("Measure") + f.open(p.Span) + f.handler(labelOf(p.Effect, args)) + ", " + f.expr(b, p.Args[0]).code + ")"
		return impure(call)
	}
	env := f.e.opEnv(f.env, info, args, op)
	cs := append(f.keyArgs(f.e.opKeys(op), p.TypeArgs[len(info.Params):]), codes(f.args(b, p.Args, op.Params, env))...)
	if p.Effect == types.TestEffect {
		cs = append(cs, f.e.spanCode(p.Span))
	}
	call := f.handler(labelOf(p.Effect, args)) + "." + core.OpField(op.Name) + f.open(p.Span) + strings.Join(cs, ", ") + ")"
	return impure(f.e.conv(call, view{op.Result, env}, f.view(p)))
}

// frame is the abort target of a handling match being compiled.
type frame struct {
	name string // the *rt.Frame variable
	typ  string // the Go type of the match
	// tail is set when the match is in tail position and may jump: a value
	// of abort with a tail call of its own is then evaluated after unwinding,
	// so that it is one too.
	tail  *tfn
	sel   *lazy
	later []laterValue
	decls *block
	body  *core.Clause // the clause being compiled
}

// laterValue is the value of an abort evaluated after unwinding.
type laterValue struct {
	value core.Expr
	env   *tenv
	vars  [][2]string // name in the value, variable that carries it
}

// handle compiles a handling match whose value goes to k.
func (f *tfn) handle(b *block, h *core.Handle, k cont) {
	e := f.e
	rt := e.gv(f.view(h))
	aborts := handleAborts(h)
	fr := &frame{typ: rt, decls: b}
	if aborts {
		fr.name = e.temp()
		if k.kind == kRet && f.jumps() {
			fr.tail = f
			fr.sel = &lazy{name: e.temp()}
			fr.sel.text = "var " + fr.sel.name + " int"
			b.lazy(fr.sel)
		}
		f.add(b, fr.name+" := &"+e.rt("Frame")+"["+rt+"]{}")
		e.frames[h.ID] = fr
	}
	eff := &effEnv{outer: f.eff}
	for _, hd := range h.Effects {
		info := e.effectOf(hd.Effect)
		label := labelOf(hd.Effect, hd.TypeArgs)
		cl := make([]string, len(info.Ops))
		for _, c := range hd.Clauses {
			if c.Index < 0 || c.Index >= len(cl) || cl[c.Index] != "" {
				e.fail("handle #%d: clause %s of %s has index %d", h.ID, c.Op, hd.Effect, c.Index)
			}
			old := f.at(c.Span)
			fr.body = c
			cl[c.Index] = core.OpField(c.Op) + ": " + f.clause(info, hd.TypeArgs, info.Ops[c.Index], c)
			f.span = old
		}
		for i := range cl {
			if cl[i] == "" {
				e.fail("handle #%d: no clause for %s.%s", h.ID, hd.Effect, info.Ops[i].Name)
			}
		}
		name := e.temp()
		// A handler the computation never uses is not declared.
		z := &lazy{name: name, text: name + " := &" + e.handlerType(f.env, label)[1:] + "{\n" + strings.Join(cl, ",\n") + ",\n}"}
		if len(cl) == 0 {
			z.text = name + " := &" + e.handlerType(f.env, label)[1:] + "{}"
		}
		b.lazy(z)
		eff.entries = append(eff.entries, &effEntry{label: label, key: e.labelKey(f.env, label), expr: name, lazy: z})
	}
	inner := f.sub(f.env, eff)
	if !aborts {
		// Without abort the computation runs in place.
		inner.openScope(b)
		f.returned(b, h, inner.expr(b, h.Body), k)
		return
	}
	body := &block{}
	inner.openScope(body)
	inner.tail(body, h.Body, cont{kind: kRet})
	bt := e.gv(f.view(h.Body))
	v, ok := e.temp(), e.temp()
	call := e.rt("Handle") + "(" + fr.name + ", func() " + bt + " {\n" + body.String() + "\n})"
	keep := h.Return == nil || e.used[h.Return.Param]
	if !keep || k.kind == kDiscard && h.Return == nil {
		v = "_"
	}
	f.add(b, v+", "+ok+" := "+call)
	ab := &block{}
	if len(fr.later) > 0 {
		var cases []string
		for i, l := range fr.later {
			cb := &block{}
			g := *f
			g.env = l.env
			for _, x := range l.vars {
				cb.add(x[0] + " := " + x[1])
			}
			g.tail(cb, l.value, k)
			cases = append(cases, "case "+itoa(i+1)+":\n"+cb.String())
		}
		ab.add("switch " + fr.sel.name + " {\n" + strings.Join(cases, "\n") + "\n}")
	}
	if k.kind != kDiscard {
		f.apply(ab, impure(fr.name+".Value"), k)
	}
	if k.kind == kRet {
		f.add(b, "if !"+ok+" {\n"+ab.String()+"\n}")
		f.returned(b, h, pure(v), k)
		return
	}
	rb := &block{}
	f.returned(rb, h, pure(v), k)
	switch {
	case len(ab.stmts) == 0 && len(rb.stmts) == 0:
		f.add(b, "_ = "+ok)
	case len(ab.stmts) == 0:
		f.add(b, "if "+ok+" {\n"+rb.String()+"\n}")
	default:
		f.add(b, "if "+ok+" {\n"+rb.String()+"\n} else {\n"+ab.String()+"\n}")
	}
}

// returned hands the normal result v of a handled computation to the
// result arms, or to k when there are none. They run where the match is
// written, outside its handlers.
func (f *tfn) returned(b *block, h *core.Handle, v gexpr, k cont) {
	if h.Return == nil {
		if v.code != "_" {
			f.apply(b, v, k)
		}
		return
	}
	p := h.Return.Param
	switch {
	case f.e.used[p]:
		f.add(b, f.e.local(p)+" := "+v.code)
	case v.code != "_":
		f.add(b, "_ = "+v.code)
	}
	defer func(old diagSpan) { f.span = old }(f.at(h.Return.Span))
	f.tail(b, h.Return.Body, k)
}

// clause compiles an operation arm: a function of the handler field's type,
// running in the scope where the match is written.
func (f *tfn) clause(info *types.EffectInfo, targs []types.Type, op *types.OpInfo, c *core.Clause) string {
	e := f.e
	oenv := e.opEnv(f.env, info, targs, op)
	g := f.sub(rigidEnv(f.env), f.eff)
	b := &block{}
	var ps []string
	for i, k := range e.opKeys(op) {
		if !k {
			continue
		}
		name := "TK_" + itoa(i) + "_" + itoa(c.Index)
		ps = append(ps, name+" string")
		for j, p := range op.Params {
			if j < len(c.Params) {
				if v := counterpart(op.Vars[i], p, c.Params[j].Type); v != nil {
					g.env.vars[v] = binding{goType: "any", boxed: true, key: name}
				}
			}
		}
	}
	for i, p := range op.Params {
		name := "_"
		if i < len(c.Params) && e.used[c.Params[i]] {
			name = g.param(b, c.Params[i], view{p, oenv})
		}
		ps = append(ps, name+" "+e.gt(oenv, p))
	}
	if info.Name == types.TestEffect {
		ps = append(ps, "_ "+e.rt("Span"))
	}
	from, to := g.view(c.Body), view{op.Result, oenv}
	g.ret = func(code string) string { return "return " + e.conv(code, from, to) }
	g.tail(b, c.Body, cont{kind: kRet})
	return "func(" + strings.Join(ps, ", ") + ") " + e.gv(to) + " {\n" + b.String() + "\n}"
}

// abort compiles the abandonment of a handled computation.
func (f *tfn) abort(b *block, x *core.Abort) gexpr {
	fr := f.e.frames[x.Handle]
	if fr == nil {
		f.e.fail("abort of handle #%d outside its clauses", x.Handle)
	}
	value := ""
	if fr.tail != nil && fr.tail.hasJump(x.Value) {
		l := laterValue{value: x.Value, env: f.env}
		for _, v := range capturedFrom(fr.body, x.Value) {
			t := f.e.temp()
			fr.decls.add("var " + t + " " + f.e.gt(f.env, v.Type))
			f.add(b, t+" = "+f.e.local(v))
			l.vars = append(l.vars, [2]string{f.e.local(v), t})
		}
		fr.later = append(fr.later, l)
		fr.sel.used = true
		f.add(b, fr.sel.name+" = "+itoa(len(fr.later)))
		value = "*new(" + fr.typ + ")"
	} else {
		value = f.expr(b, x.Value).code
	}
	return impure(f.e.rt("Abort") + "[" + f.e.gv(f.view(x)) + "]" + f.open(core.SpanOf(x)) + fr.name + ", " + value + ")")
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

// counterpart finds the variable that stands in t where v stands in
// declared: the arm of an operation has variables of its own for those of the
// operation.
func counterpart(v *types.Var, declared, t types.Type) *types.Var {
	var found *types.Var
	var walk func(a, b types.Type)
	walk = func(a, b types.Type) {
		if found != nil || a == nil || b == nil {
			return
		}
		a, b = types.Resolve(a), types.Resolve(b)
		all := func(as, bs []types.Type) {
			for i := range min(len(as), len(bs)) {
				walk(as[i], bs[i])
			}
		}
		switch a := a.(type) {
		case *types.Var:
			if w, ok := b.(*types.Var); ok && a == v {
				found = w
			}
		case *types.App:
			if b, ok := b.(*types.App); ok {
				walk(a.Fun, b.Fun)
				walk(a.Arg, b.Arg)
			}
		case *types.Func:
			if b, ok := b.(*types.Func); ok {
				all(a.Params, b.Params)
				walk(a.Result, b.Result)
				walk(a.Effects, b.Effects)
			}
		case *types.Tuple:
			if b, ok := b.(*types.Tuple); ok {
				all(a.Elems, b.Elems)
			}
		case *types.Record:
			if b, ok := b.(*types.Record); ok {
				for i := range min(len(a.Fields), len(b.Fields)) {
					walk(a.Fields[i].Type, b.Fields[i].Type)
				}
			}
		case *types.EffectRow:
			if b, ok := b.(*types.EffectRow); ok {
				all(a.Labels, b.Labels)
				if a.Tail != nil && b.Tail != nil {
					walk(a.Tail, b.Tail)
				}
			}
		}
	}
	walk(declared, t)
	return found
}
