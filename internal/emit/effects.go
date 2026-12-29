package emit

// Effects (doc/typed-representation.md, section 6). A handler is a struct of
// clause functions. A top-level function takes a pointer to one per effect of
// its row, and a *rt.Ctx for its row variable; a function value takes a
// *rt.Ctx that holds the handlers of all its effects, found by effect and
// handler type.
//
// Go has no operations and so no handler: it never shows in Go types. Async
// has no operations either, but its handler carries the scope and the
// cancellation (rt.H_Async), and where one is in scope operations, Go calls and
// loops check for cancellation (SPEC.md section 15).
//
// A handler may be used by a task or by a function Go calls. It then has to
// be made anew for the cancellation of its new user (rt/share.go), which the
// Rebind method declared here and the Shared of each handler are for.

import (
	"slices"
	"strings"

	"kelp/internal/core"
	"kelp/internal/types"
)

// rtEffects are the effects whose handler types live in the runtime,
// because the runtime builds or calls those handlers.
var rtEffects = map[types.QName]bool{types.StateEffect: true, types.TestEffect: true, types.AsyncEffect: true, types.BenchEffect: true}

func effectHasHandler(q types.QName) bool { return q != types.GoEffect }

var asyncLabel = &types.Con{Name: types.AsyncEffect, Kind: types.KEffect}

// async returns the Async handler in scope, or "" where there is none.
func (f *tfn) async() string {
	for eff := f.eff; eff != nil; eff = eff.outer {
		for _, en := range eff.entries {
			if headOf(en.label) == types.AsyncEffect {
				return en.use()
			}
		}
	}
	return f.around
}

// aroundFor returns the Async handler that the local function v may use from
// the code around it.
func (f *tfn) aroundFor(v *core.Var) string {
	if !f.e.confined[v] {
		return ""
	}
	return f.async()
}

// checkpoint ends a cancelled task here, in code that requires Async.
func (f *tfn) checkpoint(b *block) {
	if a := f.async(); a != "" {
		f.add(b, a+".Check()")
	}
}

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
	if q == types.AsyncEffect {
		return "*" + e.rt("H_Async")
	}
	info := e.effectOf(q)
	_, targs := e.instEnv(env, info.Params, args, nil)
	if rtEffects[q] {
		return "*" + e.rt(core.HandlerIdent(q.Name)+typeArgList(targs))
	}
	return "*" + e.qual(q.Module) + core.HandlerIdent(q.Name) + typeArgList(targs)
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
	var fields, guards []string
	usesBase := ""
	if len(info.Ops) == 0 {
		usesBase = "_ = b\n"
	}
	for _, op := range info.Ops {
		oenv := e.opEnv(env, info, varTypes(info.Params), op)
		var ps []string
		for _, k := range e.opKeys(op) {
			if k != keyNone {
				ps = append(ps, "string")
			}
		}
		for _, p := range op.Params {
			ps = append(ps, e.gt(oenv, p))
		}
		res := e.gt(oenv, op.Result)
		fields = append(fields, core.OpField(op.Name)+" func("+strings.Join(ps, ", ")+") "+res)
		as := make([]string, len(ps))
		for i := range ps {
			as[i] = "p" + itoa(i)
			ps[i] = as[i] + " " + ps[i]
		}
		guards = append(guards, core.OpField(op.Name)+": func("+strings.Join(ps, ", ")+") "+res+" {\ns.Check("+quote(info.Name.Name)+
			")\nreturn b."+core.OpField(op.Name)+"("+strings.Join(as, ", ")+")\n},")
	}
	id := core.HandlerIdent(info.Name.Name)
	fields = append(fields, "S *"+e.rt("Shared"))
	self := id + typeArgList(params)
	return "// " + id + " is a handler of effect " + info.Name.Name + ".\ntype " + id + typeParamDecl(params) +
		" struct {\n" + strings.Join(fields, "\n") + "\n}\n\n" +
		"// Rebind returns the handler for a task or a call from Go (rt/share.go).\nfunc (h *" + self + ") Rebind(a *" +
		e.rt("H_Async") + ") any {\ns, b, ok := " + e.rt("Crossing") + "(h, h.S, a)\nif !ok {\nreturn h\n}\n" + usesBase +
		"return &" + self + "{\n" + strings.Join(append(guards, "S: s,"), "\n") + "\n}\n}"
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
		en.lazy.use()
	}
	return en.expr
}

// effEnv is the effect environment of a Go scope: the handlers it adds,
// innermost first, on top of an outer scope.
type effEnv struct {
	outer   *effEnv
	entries []*effEntry
	// ctx is the *rt.Ctx the scope starts from, when it has no outer scope;
	// ctxDecl, when set, is the declaration it needs.
	ctx     string
	ctxDecl *lazy
	// inCtx: the entries are already in ctx (a function value's own).
	inCtx bool
	// full is the variable that holds the context with every handler,
	// declared when something needs it.
	full *lazy
	// parts names the other contexts made of these handlers, by their code;
	// more declares them.
	parts map[string]string
	more  *lazy
}

// openScope makes room in b for the context of the scope f.eff, built at
// most once and only if something passes it on.
func (f *tfn) openScope(b *block) {
	if len(f.eff.entries) > 0 && !f.eff.inCtx {
		f.eff.full = &lazy{name: f.e.temp()}
		b.lazy(f.eff.full)
	}
	f.eff.parts, f.eff.more = map[string]string{}, &lazy{}
	b.lazy(f.eff.more)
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
	} else if eff.ctxDecl != nil {
		eff.ctxDecl.use()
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
	if en := f.eff.nearest(label, nil); en != nil {
		return en.use()
	}
	if headOf(label) == types.AsyncEffect && f.around != "" {
		return f.around
	}
	f.e.fail("no handler in scope for %s", types.TypeString(label))
	return ""
}

// nearest returns the innermost handler of label that is not taken, or nil.
func (eff *effEnv) nearest(label types.Type, taken []*effEntry) *effEntry {
	label = types.Zonk(label)
	for en := range eff.all() {
		if headOf(en.label) == headOf(label) && types.Equal(en.label, label) && !slices.Contains(taken, en) {
			return en
		}
	}
	return nil
}

// all goes through the handlers in scope, innermost first.
func (eff *effEnv) all() func(func(*effEntry) bool) {
	return func(yield func(*effEntry) bool) {
		for ; eff != nil; eff = eff.outer {
			for _, en := range eff.entries {
				if !yield(en) {
					return
				}
			}
		}
	}
}

// ctxFor returns the context to pass where a callee has a row variable
// instantiated to t. The effects that t names are served by the nearest
// handlers in scope after those in taken, which serve the effects that the
// callee names itself. A row variable in t stands for effects of whoever
// called this function: they are not for the handlers in scope, so those are
// left out (SPEC.md section 7, "Handlers and row variables").
func (f *tfn) ctxFor(t types.Type, taken []*effEntry) string {
	labels, tail := []types.Type(nil), types.Type(nil)
	switch r := types.Resolve(t).(type) {
	case *types.EffectRow:
		labels, tail = rowSplit(r)
	case *types.Var:
		tail = r
	default:
		f.e.fail("row type argument %s is not a row", types.TypeString(t))
	}
	if len(labels) == 0 && tail == nil {
		return "nil"
	}
	var serve []*effEntry
	for _, l := range labels {
		if en := f.eff.nearest(l, append(slices.Clone(taken), serve...)); en != nil && headOf(l) != types.AsyncEffect {
			serve = append(serve, en)
		}
	}
	// The callee finds a handler by the text of its types. Without a row
	// variable a handler that no text can lead to does no harm.
	out := map[*effEntry]bool{}
	inScope := slices.Collect(f.eff.all())
	for i, en := range inScope {
		if headOf(en.label) == types.AsyncEffect || slices.Contains(serve, en) {
			continue // the innermost scope is everyone's
		}
		out[en] = tail != nil || slices.ContainsFunc(serve, func(s *effEntry) bool {
			return sameText(en.label, s.label) && slices.Contains(inScope[i:], s)
		})
	}
	return f.part(out, serve)
}

// sameText reports whether two labels can have the same text at run time,
// where a type variable stands for some type.
func sameText(a, b types.Type) bool {
	if headOf(a) != headOf(b) {
		return false
	}
	return types.Compatible(unknowns(a), unknowns(b))
}

// unknowns replaces the variables of a type by types that match any other.
func unknowns(t types.Type) types.Type {
	sub := map[*types.Var]types.Type{}
	for _, v := range types.FreeVars(t) {
		sub[v] = &types.Meta{Kind: v.Kind}
	}
	return types.Subst(t, sub)
}

// part returns the context that holds the handlers in scope but those in out.
// Among handlers with one text, those in serve come first and in that order.
func (f *tfn) part(out map[*effEntry]bool, serve []*effEntry) string {
	// Handlers are taken out of a context nearest first. Where one that is to
	// stay stands in the way or in the wrong order, all of its text are taken
	// out and put back.
	back := map[*effEntry]bool{}
	inScope := slices.Collect(f.eff.all())
	for i, en := range inScope {
		for _, further := range inScope[i+1:] {
			at, to := slices.Index(serve, en), slices.Index(serve, further)
			if at >= 0 && sameText(en.label, further.label) && (out[further] || to >= 0 && to < at) {
				back[en] = true
				if to >= 0 {
					back[further] = true
				}
			}
		}
	}
	for changed := true; changed; {
		changed = false
		for _, a := range serve {
			for _, b := range serve {
				if back[a] && !back[b] && sameText(a.label, b.label) {
					back[b], changed = true, true
				}
			}
		}
	}
	gone := map[*effEntry]bool{}
	for _, en := range inScope {
		gone[en] = out[en] || back[en]
	}
	code := f.e.without(f.eff, gone)
	for _, en := range slices.Backward(serve) {
		if back[en] {
			code = f.e.push(code, en.label, en.key, en.use())
		}
	}
	if !strings.Contains(code, "(") || f.eff.more == nil {
		return code
	}
	name := f.eff.parts[code]
	if name == "" {
		name = f.e.temp()
		f.eff.parts[code] = name
		if f.eff.more.used {
			f.eff.more.text += "\n"
		}
		f.eff.more.used = true
		f.eff.more.text += name + " := " + code
	}
	return name
}

// without returns the context of a scope without the handlers in gone.
func (e *emitter) without(eff *effEnv, gone map[*effEntry]bool) string {
	whole := true
	for en := range eff.all() {
		whole = whole && !gone[en]
	}
	if whole {
		return e.ctxOf(eff)
	}
	ctx := eff.ctx
	if eff.outer != nil {
		ctx = e.without(eff.outer, gone)
	} else if eff.ctxDecl != nil {
		eff.ctxDecl.use()
	}
	if eff.inCtx {
		for _, en := range eff.entries {
			if gone[en] {
				ctx = e.rt("Without") + "(" + ctx + ", " + quote(core.EffectKey(headOf(en.label))) + ", " + en.key + ")"
			}
		}
		return ctx
	}
	for _, en := range slices.Backward(eff.entries) {
		if !gone[en] {
			ctx = e.push(ctx, en.label, en.key, en.use())
		}
	}
	return ctx
}

// valueScope is the effect scope of a function value of type ft: its
// handlers are looked up in its context, each at most once per call.
func (f *tfn) valueScope(b *block, ft *types.Func) *effEnv {
	if !needsCtx(ft) {
		return &effEnv{ctx: "nil"}
	}
	eff := &effEnv{ctx: "ctx", inCtx: true}
	labels, _ := rowSplit(ft.Effects)
	for i, l := range labels {
		// Handlers with one text come in the order of the row.
		from := "ctx"
		for _, before := range labels[:i] {
			if sameText(before, l) {
				from = f.e.rt("Without") + "(" + from + ", " + quote(core.EffectKey(headOf(before))) + ", " + f.e.labelKey(f.env, before) + ")"
			}
		}
		name := f.e.temp()
		z := &lazy{name: name, text: name + " := " + f.e.get(f.env, l, from)}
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
		measure, action := "MeasureAsync", p.Args[0]
		if lam, ok := action.(*core.Lambda); ok && !usesAsync(lam.Body) {
			plain, ft := *lam, *lam.Type.(*types.Func)
			ft.Effects = &types.EffectRow{Labels: []types.Type{&types.Con{Name: types.GoEffect, Kind: types.KEffect}}}
			plain.Type = &ft
			measure, action = "Measure", &plain
		} else {
			f.e.crosses = true
		}
		return impure(f.e.rt(measure) + f.open(p.Span) + f.handler(labelOf(p.Effect, args)) + ", " + f.expr(b, action).code + ")")
	}
	env := f.e.opEnv(f.env, info, args, op)
	cs := append(f.keyArgs(f.e.opKeys(op), p.TypeArgs[len(info.Params):]), codes(f.args(b, p.Args, op.Params, env))...)
	if p.Effect == types.TestEffect {
		cs = append(cs, f.e.spanCode(p.Span))
	}
	h := f.handler(labelOf(p.Effect, args))
	if a := f.async(); a != "" {
		h = f.e.rt("Checked") + "(" + a + ", " + h + ")"
	}
	call := h + "." + core.OpField(op.Name) + f.open(p.Span) + strings.Join(cs, ", ") + ")"
	return impure(f.e.conv(call, view{op.Result, env}, f.view(p)))
}

// usesAsync reports whether evaluating x may need a scope: it mentions a
// function that requires Async, or a Go function that takes a context.
func usesAsync(x core.Expr) bool {
	found := false
	walkExpr(x, func(x core.Expr) {
		if c, ok := x.(*core.GoCall); ok && c.Obj.Func.Context {
			found = true
		}
		if ft, ok := types.Resolve(orUnit(core.TypeOf(x))).(*types.Func); ok {
			labels, tail := rowSplit(ft.Effects)
			found = found || tail != nil || requiresAsync(labels)
		}
	})
	return found
}

var failName = types.QName{Module: types.PreludeModule, Name: "fail"}

// frame is the abort target of a handling match being compiled.
type frame struct {
	name string // the *rt.Frame variable
	typ  string // the Go type of the match
	// tail is set when the match is in tail position and may jump: a value
	// of abort with a tail call of its own is then one too.
	tail  *tfn
	later []laterValue
	decl  *lazy        // the declaration of the frame
	body  *core.Clause // the clause being compiled
}

// laterValue is the value of an abort evaluated after unwinding: one that
// jumps, or that performs something or may crash, which comes after the cleanup
// of what is abandoned: that can neither cancel nor catch it.
type laterValue struct {
	value core.Expr
	env   *tenv
	// vars are the variables it needs from the arm, and typ the Go struct
	// that carries them.
	vars []string
	typ  string
}

// handle compiles a handling match whose value goes to k.
func (f *tfn) handle(b *block, h *core.Handle, k cont) {
	e := f.e
	rt := e.gv(f.view(h))
	aborts := handleAborts(h)
	fr := &frame{typ: rt}
	if aborts {
		fr.name = e.temp()
		if k.kind == kRet && f.jumps() {
			fr.tail = f
		}
		// The first handler that is made in place shares the frame's allocation.
		fr.decl = &lazy{name: fr.name, used: true, text: fr.name + " := &" + e.rt("Frame") + "[" + rt + "]{}"}
		b.lazy(fr.decl)
		e.frames[h.ID] = fr
	}
	eff := &effEnv{outer: f.eff}
	enter := e.rt("Enter")
	if aborts {
		enter = fr.name + ".Enter"
	}
	live := &lazy{name: e.temp()}
	live.text = live.name + " := " + enter + "()"
	b.lazy(live)
	for _, hd := range h.Effects {
		info := e.effectOf(hd.Effect)
		label := labelOf(hd.Effect, hd.TypeArgs)
		arms, outer := f.armScope()
		cl := make([]string, len(info.Ops))
		for _, c := range hd.Clauses {
			if c.Index < 0 || c.Index >= len(cl) || cl[c.Index] != "" {
				e.fail("handle #%d: clause %s of %s has index %d", h.ID, c.Op, hd.Effect, c.Index)
			}
			old := f.at(c.Span)
			fr.body = c
			cl[c.Index] = core.OpField(c.Op) + ": " + f.clause(info, hd.TypeArgs, info.Ops[c.Index], c, arms, h.Calm)
			f.span = old
		}
		for i := range cl {
			if cl[i] == "" {
				e.fail("handle #%d: no clause for %s.%s", h.ID, hd.Effect, info.Ops[i].Name)
			}
		}
		name := e.temp()
		// A handler the computation never uses is not declared. Go still wants a
		// use of the variables that only its arms have.
		z := &lazy{name: name, without: f.mention(hd.Clauses)}
		z.decide = func() string {
			live.use()
			return f.makeHandler(name, e.handlerType(f.env, label), live.name, cl, outer, fr)
		}
		b.lazy(z)
		eff.entries = append(eff.entries, &effEntry{label: label, key: e.labelKey(f.env, label), expr: name, lazy: z})
	}
	inner := f.sub(f.env, eff)
	inner.around = f.around
	if !aborts {
		body := &block{}
		inner.openScope(body)
		inner.tail(body, h.Body, cont{kind: kRet})
		code := "func() " + e.gv(f.view(h.Body)) + " {\n" + body.String() + f.closeFunc()
		if live.used {
			code = e.rt("Within") + "(" + live.name + ", " + code + ")"
		} else { // nothing uses the handlers
			code += "()"
		}
		f.returned(b, h, impure(code), k)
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
			if len(l.vars) > 0 {
				t := e.temp()
				cb.add(t + " := " + fr.name + ".Vars().(" + l.typ + ")")
				for i, x := range l.vars {
					cb.add(x + " := " + t + ".V" + itoa(i))
				}
			}
			g.tail(cb, l.value, k)
			cases = append(cases, "case "+itoa(i+1)+":\n"+cb.String())
		}
		if k.kind != kRet {
			db := &block{}
			if k.kind != kDiscard {
				f.apply(db, impure(fr.name+".Value"), k)
			}
			cases = append(cases, "default:\n"+db.String())
		}
		ab.add("switch " + fr.name + ".Sel() {\n" + strings.Join(cases, "\n") + "\n}")
	}
	if k.kind == kRet || k.kind != kDiscard && len(fr.later) == 0 {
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

// mention uses the variables from outside that arms have, and does nothing else.
func (f *tfn) mention(arms []*core.Clause) string {
	var vars []*core.Var
	for _, c := range arms {
		for _, v := range freeLocals(&core.Lambda{Params: c.Params, Body: c.Body}) {
			if l := f.e.lifted[v]; l != nil {
				vars = append(vars, l.captures...)
			} else {
				vars = append(vars, v)
			}
		}
	}
	var out []string
	seen := map[*core.Var]bool{}
	for _, v := range vars {
		if !seen[v] {
			seen[v] = true
			out = append(out, "_ = "+f.e.local(v))
		}
	}
	return strings.Join(out, "\n")
}

// outerUse is a handler, or the context, that the arms of a handler use
// from outside: param is its name in the arms and typ its Go type, and code
// gives the expression for it where the match is written.
type outerUse struct {
	param *lazy
	typ   string
	code  func() string
	ctx   bool
}

// armScope is the effect scope of the arms of a handler: the handlers in
// scope where the match is written, each under a name of its own, so that the
// handler can be made again with others in their place.
func (f *tfn) armScope() (*effEnv, []*outerUse) {
	e := f.e
	arms := &effEnv{ctx: "nil", inCtx: true}
	var outer []*outerUse
	start := "nil"
	for eff := f.eff; eff != nil; eff = eff.outer {
		for _, en := range eff.entries {
			p := &lazy{name: e.temp()}
			outer = append(outer, &outerUse{param: p, typ: e.handlerType(f.env, en.label), code: en.use})
			arms.entries = append(arms.entries, &effEntry{label: en.label, key: en.key, expr: p.name, lazy: p})
		}
		start = eff.ctx
	}
	if len(arms.entries) > 0 || start != "nil" {
		p := &lazy{name: e.temp()}
		outer = append(outer, &outerUse{param: p, typ: "*" + e.rt("Ctx"), code: f.ctx, ctx: true})
		arms.ctx, arms.ctxDecl = p.name, p
	}
	return arms, outer
}

// makeHandler declares handler name of Go type typ with the given clauses.
func (f *tfn) makeHandler(name, typ, live string, clauses []string, outer []*outerUse, fr *frame) string {
	e := f.e
	lit := func(more ...string) string {
		fs := append(append([]string(nil), clauses...), more...)
		return "&" + typ[1:] + fieldLines(fs)
	}
	var ps []param
	var args, again []string
	for _, o := range outer {
		if !o.param.used {
			continue
		}
		ps = append(ps, param{o.param.name, o.typ})
		x := o.code()
		args = append(args, x)
		if o.ctx {
			if x != "nil" {
				x += ".Rebind(a)"
			}
		} else {
			x = e.rt("Rebind") + "(" + x + ", a)"
		}
		again = append(again, x)
	}
	if len(ps) == 0 {
		made := lit("S: " + live + ".Shared(nil)")
		if fr.decl == nil {
			return name + " := " + made
		}
		both := e.temp()
		fr.decl.text = both + " := &" + e.rt("Framed") + "[" + fr.typ + ", " + typ[1:] + "]{}\n" + fr.name + " := &" + both + ".Frame"
		fr.decl = nil
		return name + " := &" + both + ".Handler\n*" + name + " = " + made[1:]
	}
	mk := e.temp()
	return mk + " := func(" + paramList(ps) + ") " + typ + " {\nreturn " + lit() + "\n}\n" +
		name + " := " + mk + "(" + strings.Join(args, ", ") + ")\n" +
		"if " + live + " != nil {\n" + name + ".S = " + live + ".Shared(func(a *" + e.rt("H_Async") + ") any {\nreturn " +
		mk + "(" + strings.Join(again, ", ") + ")\n})\n}"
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
func (f *tfn) clause(info *types.EffectInfo, targs []types.Type, op *types.OpInfo, c *core.Clause, arms *effEnv, calm bool) string {
	e := f.e
	oenv := e.opEnv(f.env, info, targs, op)
	g := f.sub(rigidEnv(f.env), arms)
	b := &block{}
	var ps []string
	for i, k := range e.opKeys(op) {
		if k == keyNone {
			continue
		}
		name := "TK_" + itoa(i) + "_" + itoa(c.Index)
		ps = append(ps, name+" string")
		for j, p := range op.Params {
			if j < len(c.Params) {
				if v := counterpart(op.Vars[i], p, c.Params[j].Type); v != nil {
					g.env.vars[v] = binding{goType: "any", boxed: true, key: name, keyFields: k == keyFields}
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
	if !calm {
		g.checkpoint(b)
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
	if fr.tail != nil && fr.tail.hasJump(x.Value) || !settled(x.Value) {
		l := laterValue{value: x.Value, env: f.env}
		var fields []string
		for i, v := range capturedFrom(fr.body, x.Value) {
			l.vars = append(l.vars, f.e.local(v))
			fields = append(fields, "V"+itoa(i)+" "+f.e.gt(f.env, v.Type))
		}
		l.typ = "struct{" + strings.Join(fields, "; ") + "}"
		fr.later = append(fr.later, l)
		vars := "nil"
		if len(l.vars) > 0 {
			vars = l.typ + "{" + strings.Join(l.vars, ", ") + "}"
		}
		return impure(f.e.rt("AbortLater") + "[" + f.e.gv(f.view(x)) + "](" + fr.name + ", " + itoa(len(fr.later)) + ", " + vars + ")")
	}
	value := f.expr(b, x.Value).code
	return impure(f.e.rt("Abort") + "[" + f.e.gv(f.view(x)) + "](" + fr.name + ", " + value + ")")
}

// settled reports whether evaluating x does nothing that anybody could notice:
// it performs nothing and cannot crash. What it fails with goes past the match
// in either case.
func settled(x core.Expr) bool {
	switch y := x.(type) {
	case *core.Lit, *core.Local, *core.Lambda:
		return true
	case *core.Global:
		return y.Arity > 0
	case *core.Construct, *core.Tuple, *core.Record, *core.Array, *core.Select, *core.Update, *core.Prim,
		*core.Convert, *core.If, *core.BoolOp, *core.Block, *core.Match, *core.Abort:
	case *core.Perform:
		if y.Effect != types.FailEffect {
			return false
		}
	case *core.Call:
		g, ok := y.Fn.(*core.Global)
		if !ok || g.Name != failName {
			return false
		}
	default:
		return false
	}
	ok := true
	core.Children(x, func(y core.Expr) { ok = ok && settled(y) })
	return ok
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
		case *types.Each:
			if b, ok := b.(*types.Each); ok {
				walk(a.Fun, b.Fun)
				walk(a.Of, b.Of)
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
