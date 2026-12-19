package emit

import (
	"sort"
	"strconv"
	"strings"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/types"
)

// fnCtx compiles expressions inside one Go function body.
type fnCtx struct {
	e *emitter
	// self is the top-level Def whose body is being compiled when its self
	// tail calls become a loop; loopVars hold its current arguments.
	self     *core.Def
	loopVars []string
	// inst is the instance whose dictionary is being built, so that a
	// recursive reference to the same dictionary reuses it.
	inst *instCtx
	// span is the span of the innermost expression being compiled, for
	// //line directives.
	span diag.Span
}

type instCtx struct {
	id      types.InstanceID
	context []*core.DictVar
	self    string
}

type contKind int

const (
	kRet     contKind = iota // return the value
	kAssign                  // assign the value to name
	kDiscard                 // evaluate for effects only
)

// cont says what to do with the value of an expression in tail position
// of a statement sequence.
type cont struct {
	kind contKind
	name string
}

// add appends a statement prefixed with a //line directive for the
// current span.
func (f *fnCtx) add(b *block, stmt string) {
	b.add(f.e.directive(f.span) + stmt)
}

func (f *fnCtx) at(s diag.Span) diag.Span {
	old := f.span
	if s.IsValid() {
		f.span = s
	}
	return old
}

// sub returns a compiler for a nested Go function (a lambda, a clause, a
// handle body): self tail calls do not cross it.
func (f *fnCtx) sub() *fnCtx { return &fnCtx{e: f.e, inst: f.inst, span: f.span} }

// bodyOf compiles e as the body of a Go function returning its value.
func (f *fnCtx) bodyOf(e core.Expr) string {
	b := &block{}
	f.tail(b, e, cont{kind: kRet})
	return b.String()
}

// closure compiles a Kelp function value with the given dictionary and
// value parameters.
func (f *fnCtx) closure(dicts []*core.DictVar, params []*core.Var, body core.Expr) string {
	ps := []string{"ctx *" + f.e.rt("Ctx")}
	for _, d := range dicts {
		ps = append(ps, dictParam(d)+" any")
	}
	for _, p := range params {
		ps = append(ps, f.e.local(p)+" any")
	}
	return "func(" + strings.Join(ps, ", ") + ") any {\n" + f.sub().bodyOf(body) + "\n}"
}

func (f *fnCtx) apply(b *block, g gexpr, k cont) {
	switch k.kind {
	case kRet:
		f.add(b, "return "+g.code)
	case kAssign:
		f.add(b, k.name+" = "+g.code)
	default:
		f.add(b, "_ = "+g.code)
	}
}

// spill binds g to a fresh temporary.
func (f *fnCtx) spill(b *block, g gexpr) gexpr {
	t := f.e.temp()
	f.add(b, t+" := "+g.code)
	return pure(t, g.typ)
}

// atom returns g as an identifier, spilling it when it is not one.
func (f *fnCtx) atom(b *block, g gexpr) gexpr {
	if isIdent(g.code) {
		return g
	}
	return f.spill(b, g)
}

// values compiles expressions that are evaluated left to right. When a
// later expression needs statements, earlier effectful expressions are
// spilled first so that evaluation order is preserved.
func (f *fnCtx) values(b *block, es []core.Expr) []gexpr {
	out := make([]gexpr, len(es))
	for i, e := range es {
		sub := &block{}
		g := f.expr(sub, e)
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

func codes(gs []gexpr) []string {
	out := make([]string, len(gs))
	for i, g := range gs {
		out[i] = g.code
	}
	return out
}

func allPure(gs []gexpr) bool {
	for _, g := range gs {
		if !g.pure {
			return false
		}
	}
	return true
}

func isControl(e core.Expr) bool {
	switch e.(type) {
	case *core.If, *core.Match, *core.Block:
		return true
	}
	return false
}

// tail compiles e in a position whose value is consumed by k.
func (f *fnCtx) tail(b *block, e core.Expr, k cont) {
	if e == nil {
		f.e.fail("missing expression")
	}
	defer func(old diag.Span) { f.span = old }(f.at(core.SpanOf(e)))
	switch e := e.(type) {
	case *core.Block:
		f.stmts(b, e.Stmts)
		f.tail(b, e.Result, k)
	case *core.If:
		c := f.expr(b, e.Cond)
		tb, eb := &block{}, &block{}
		f.tail(tb, e.Then, k)
		f.tail(eb, e.Else, k)
		f.add(b, "if "+cond(boolCode(c))+" {\n"+tb.String()+"\n} else {\n"+eb.String()+"\n}")
	case *core.Match:
		f.match(b, e, k)
	case *core.Call:
		if k.kind == kRet && f.isSelfCall(e) {
			args := f.values(b, e.Args)
			if len(args) > 0 {
				f.add(b, strings.Join(f.loopVars, ", ")+" = "+strings.Join(codes(args), ", "))
			}
			f.add(b, "continue")
			return
		}
		f.apply(b, f.expr(b, e), k)
	default:
		f.apply(b, f.expr(b, e), k)
	}
}

func (f *fnCtx) stmts(b *block, ss []core.Stmt) {
	for _, s := range ss {
		switch s := s.(type) {
		case *core.Let:
			old := f.at(s.Span)
			f.let(b, s)
			f.span = old
		case *core.Do:
			f.tail(b, s.X, cont{kind: kDiscard})
		case *core.Assert:
			old := f.at(s.Span)
			f.assert(b, s)
			f.span = old
		default:
			f.e.fail("unknown statement %T", s)
		}
	}
}

func (f *fnCtx) let(b *block, l *core.Let) {
	switch p := l.Pat.(type) {
	case *core.PVar:
		if !f.e.used[p.Var] {
			f.tail(b, l.Value, cont{kind: kDiscard})
			return
		}
		name := f.e.local(p.Var)
		if isControl(l.Value) {
			f.add(b, "var "+name+" any")
			f.tail(b, l.Value, cont{kind: kAssign, name: name})
			return
		}
		g := f.expr(b, l.Value)
		if g.typ == "" {
			f.add(b, name+" := "+g.code)
		} else {
			f.add(b, "var "+name+" any = "+g.code)
		}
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

// expr compiles e to a Go expression, emitting any statements it needs
// into b.
func (f *fnCtx) expr(b *block, e core.Expr) gexpr {
	if e == nil {
		f.e.fail("missing expression")
	}
	defer func(old diag.Span) { f.span = old }(f.at(core.SpanOf(e)))
	switch e := e.(type) {
	case *core.Lit:
		return f.e.lit(e)
	case *core.Local:
		return pure(f.e.local(e.Var), "")
	case *core.Global:
		return f.global(e)
	case *core.DictApp:
		return f.dictAppValue(b, e)
	case *core.Method:
		return pure(f.methodField(f.dict(e.Dict), e.Class, e.Index), "")
	case *core.Call:
		return f.call(b, e)
	case *core.Perform:
		return f.perform(b, e)
	case *core.GoCall:
		return f.goCall(b, e)
	case *core.GoRead:
		return f.goRead(b, e)
	case *core.Construct:
		return f.construct(b, e)
	case *core.Lambda:
		return pure(f.closure(nil, e.Params, e.Body), f.e.funcType(len(e.Params)))
	case *core.Block:
		f.stmts(b, e.Stmts)
		return f.expr(b, e.Result)
	case *core.If, *core.Match:
		t := f.e.temp()
		f.add(b, "var "+t+" any")
		f.tail(b, e, cont{kind: kAssign, name: t})
		return pure(t, "")
	case *core.BoolOp:
		return f.boolOp(b, e)
	case *core.Tuple:
		if len(e.Elems) < 2 {
			f.e.fail("tuple of %d elements", len(e.Elems))
		}
		vs := f.values(b, e.Elems)
		return gexpr{code: f.e.rt("Tuple") + "{" + strings.Join(codes(vs), ", ") + "}", typ: "rt.Tuple", pure: allPure(vs)}
	case *core.Array:
		vs := f.values(b, e.Elems)
		return gexpr{code: "[]any{" + strings.Join(codes(vs), ", ") + "}", typ: "[]any", pure: allPure(vs)}
	case *core.Record:
		return f.record(b, e)
	case *core.Select:
		r := f.expr(b, e.Record)
		return gexpr{code: f.field(r, core.TypeOf(e.Record), e.Label), pure: r.pure}
	case *core.Update:
		return f.update(b, e)
	case *core.Handle:
		return f.handle(b, e)
	case *core.Abort:
		fr, ok := f.e.frames[e.Handle]
		if !ok {
			f.e.fail("abort of handle #%d outside its clauses", e.Handle)
		}
		v := f.expr(b, e.Value)
		return impure(f.e.rt("Abort")+"("+fr+", "+v.code+")", "")
	}
	f.e.fail("unknown expression %T", e)
	return gexpr{}
}

func (e *emitter) lit(l *core.Lit) gexpr {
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
	e.fail("unknown literal kind %d", l.Kind)
	return gexpr{}
}

func (f *fnCtx) global(g *core.Global) gexpr {
	if g.Dicts > 0 {
		f.e.fail("global %s with %d dictionaries used without DictApp", g.Name, g.Dicts)
	}
	id := f.e.qual(g.Name.Module) + globalIdent(g.Name)
	if g.Arity < 0 {
		return impure(id+"()", "")
	}
	return pure(id, f.e.funcType(g.Arity))
}

// dicts compiles dictionary arguments.
func (f *fnCtx) dicts(ds []core.Dict) []string {
	out := make([]string, len(ds))
	for i, d := range ds {
		out[i] = f.dict(d).code
	}
	return out
}

func (f *fnCtx) dict(d core.Dict) gexpr {
	switch d := d.(type) {
	case *core.DictRef:
		if d.Var == nil {
			f.e.fail("dictionary reference without variable")
		}
		return pure(dictParam(d.Var), "")
	case *core.DictInst:
		dt := f.e.dictType(d.ID.Class)
		if in := f.inst; in != nil && in.id == d.ID && len(d.Args) == len(in.context) {
			same := true
			for i, a := range d.Args {
				r, ok := a.(*core.DictRef)
				if !ok || r.Var != in.context[i] {
					same = false
				}
			}
			if same {
				return pure(in.self, dt)
			}
		}
		module := d.Module
		if module == "" {
			module = d.ID.Class.Module
		}
		id := f.e.qual(module) + core.InstanceIdent(d.ID)
		if len(d.Args) == 0 {
			return pure(id, dt)
		}
		return pure(id+"("+strings.Join(f.dicts(d.Args), ", ")+")", dt)
	case *core.DictSuper:
		of := f.dict(d.Of)
		return pure(assertTo(of, f.e.dictType(d.Class))+".S"+itoa(d.Index), "")
	}
	f.e.fail("unknown dictionary %T", d)
	return gexpr{}
}

func (f *fnCtx) methodField(d gexpr, class types.QName, index int) string {
	return assertTo(d, f.e.dictType(class)) + ".M" + itoa(index)
}

// callValue calls a function value g with args.
func (f *fnCtx) callValue(g gexpr, args []string) string {
	ft := f.e.funcType(len(args))
	return assertTo(g, ft) + "(ctx" + joinPre(args) + ")"
}

func (f *fnCtx) call(b *block, c *core.Call) gexpr {
	n := len(c.Args)
	switch fn := c.Fn.(type) {
	case *core.Global:
		if fn.Dicts == 0 && fn.Arity >= 0 {
			if fn.Arity != n {
				f.e.fail("call of %s (arity %d) with %d arguments", fn.Name, fn.Arity, n)
			}
			args := f.values(b, c.Args)
			return impure(f.e.qual(fn.Name.Module)+globalIdent(fn.Name)+"(ctx"+joinPre(codes(args))+")", "")
		}
	case *core.DictApp:
		switch g := fn.Fn.(type) {
		case *core.Global:
			if g.Arity >= 0 {
				if g.Arity != n {
					f.e.fail("call of %s (arity %d) with %d arguments", g.Name, g.Arity, n)
				}
				ds := f.dicts(fn.Dicts)
				args := f.values(b, c.Args)
				return impure(f.e.qual(g.Name.Module)+globalIdent(g.Name)+"(ctx"+joinPre(ds)+joinPre(codes(args))+")", "")
			}
		case *core.Method:
			field := f.methodField(f.dict(g.Dict), g.Class, g.Index)
			ds := f.dicts(fn.Dicts)
			args := f.values(b, c.Args)
			all := append(ds, codes(args)...)
			return impure(paren(field)+".("+f.e.funcType(len(all))+")(ctx"+joinPre(all)+")", "")
		}
	case *core.Method:
		field := f.methodField(f.dict(fn.Dict), fn.Class, fn.Index)
		args := f.values(b, c.Args)
		return impure(f.callValue(pure(field, ""), codes(args)), "")
	}
	vs := f.values(b, append([]core.Expr{c.Fn}, c.Args...))
	return impure(f.callValue(vs[0], codes(vs[1:])), "")
}

// dictAppValue compiles a DictApp that is not called: a function with its
// dictionaries supplied, or a value computed from them.
func (f *fnCtx) dictAppValue(b *block, d *core.DictApp) gexpr {
	ds := make([]string, len(d.Dicts))
	for i, x := range d.Dicts {
		g := f.dict(x)
		if !isIdent(g.code) {
			g = f.spill(b, g)
		}
		ds[i] = g.code
	}
	switch fn := d.Fn.(type) {
	case *core.Global:
		id := f.e.qual(fn.Name.Module) + globalIdent(fn.Name)
		if fn.Arity < 0 {
			return impure(id+"("+strings.Join(ds, ", ")+")", "")
		}
		ps, args := f.e.tempParams(fn.Arity)
		return pure("func(ctx *"+f.e.rt("Ctx")+joinPre(ps)+") any {\nreturn "+id+"(ctx"+joinPre(ds)+joinPre(args)+")\n}",
			f.e.funcType(fn.Arity))
	case *core.Method:
		field := f.methodField(f.dict(fn.Dict), fn.Class, fn.Index)
		if ft, ok := types.Resolve(core.TypeOf(d)).(*types.Func); ok {
			ps, args := f.e.tempParams(len(ft.Params))
			all := append(append([]string{}, ds...), args...)
			return pure("func(ctx *"+f.e.rt("Ctx")+joinPre(ps)+") any {\nreturn "+paren(field)+".("+f.e.funcType(len(all))+")(ctx"+joinPre(all)+")\n}",
				f.e.funcType(len(ft.Params)))
		}
		sig := "func(" + strings.TrimPrefix(strings.Repeat(", any", len(ds)), ", ") + ") any"
		return impure(paren(field)+".("+sig+")("+strings.Join(ds, ", ")+")", "")
	}
	f.e.fail("dictionary application to %T", d.Fn)
	return gexpr{}
}

// tempParams returns n fresh parameter declarations and their names.
func (e *emitter) tempParams(n int) (decls, names []string) {
	for i := 0; i < n; i++ {
		t := e.temp()
		decls = append(decls, t+" any")
		names = append(names, t)
	}
	return decls, names
}

func (f *fnCtx) perform(b *block, p *core.Perform) gexpr {
	args := f.values(b, p.Args)
	key := quote(core.EffectKey(p.Effect))
	if len(args) <= 3 {
		return impure(f.e.rt("Perform"+itoa(len(args)))+"(ctx, "+key+", "+itoa(p.Index)+joinPre(codes(args))+")", "")
	}
	for i := range args {
		if !args[i].pure {
			args[i] = f.spill(b, args[i])
		}
	}
	outer, clause := f.e.temp(), f.e.temp()
	f.add(b, outer+", "+clause+" := "+f.e.rt("Lookup")+"(ctx, "+key+", "+itoa(p.Index)+")")
	return impure(clause+".("+f.e.funcType(len(args))+")("+outer+joinPre(codes(args))+")", "")
}

func (f *fnCtx) construct(b *block, c *core.Construct) gexpr {
	id := f.e.qual(c.Data.Module) + core.CtorIdent(c.Ctor)
	if len(c.Args) == 0 {
		return pure(id+"{}", id)
	}
	vs := f.values(b, c.Args)
	fs := make([]string, len(vs))
	for i, v := range vs {
		fs[i] = "F" + itoa(i) + ": " + v.code
	}
	return gexpr{code: "&" + id + "{" + strings.Join(fs, ", ") + "}", typ: "*" + id, pure: allPure(vs)}
}

func (f *fnCtx) boolOp(b *block, o *core.BoolOp) gexpr {
	x := f.expr(b, o.X)
	if o.Op == core.Not {
		return gexpr{code: "!" + paren(boolCode(x)), typ: "bool", pure: x.pure}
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
		return gexpr{code: paren(boolCode(x)) + op + paren(boolCode(y)), typ: "bool", pure: x.pure && y.pure}
	}
	t := f.e.temp()
	f.add(b, t+" := "+boolCode(x))
	test := t
	if o.Op == core.Or {
		test = "!" + t
	}
	yb.add(t + " = " + boolCode(y))
	f.add(b, "if "+test+" {\n"+yb.String()+"\n}")
	return pure(t, "bool")
}

// recordLabels returns the sorted labels of a closed record type.
func recordLabels(t types.Type) ([]string, bool) {
	r, ok := types.Resolve(t).(*types.Record)
	if !ok {
		return nil, false
	}
	var ls []string
	for {
		for _, fl := range r.Fields {
			ls = append(ls, fl.Label)
		}
		if r.Tail == nil {
			break
		}
		next, ok := types.Resolve(r.Tail).(*types.Record)
		if !ok {
			return nil, false
		}
		r = next
	}
	sort.Strings(ls)
	return ls, true
}

func indexOf(ls []string, l string) int {
	for i, x := range ls {
		if x == l {
			return i
		}
	}
	return -1
}

// field reads a record field.
func (f *fnCtx) field(r gexpr, t types.Type, label string) string {
	rec := assertTo(r, "*"+f.e.rt("Record"))
	if ls, ok := recordLabels(t); ok {
		if i := indexOf(ls, label); i >= 0 {
			return rec + ".Values[" + itoa(i) + "]"
		}
	}
	return rec + ".Get(" + quote(label) + ")"
}

func (f *fnCtx) record(b *block, r *core.Record) gexpr {
	es := make([]core.Expr, len(r.Fields))
	for i, fl := range r.Fields {
		es[i] = fl.Value
	}
	vs := f.values(b, es)
	type lv struct {
		label string
		v     gexpr
	}
	fs := make([]lv, len(vs))
	sorted := true
	for i, v := range vs {
		fs[i] = lv{r.Fields[i].Label, v}
		if i > 0 && fs[i-1].label > fs[i].label {
			sorted = false
		}
	}
	if !sorted {
		for i := range fs {
			if !fs[i].v.pure {
				fs[i].v = f.spill(b, fs[i].v)
			}
		}
		sort.Slice(fs, func(i, j int) bool { return fs[i].label < fs[j].label })
	}
	ls := make([]string, len(fs))
	cs := make([]string, len(fs))
	for i, x := range fs {
		ls[i], cs[i] = x.label, x.v.code
	}
	return gexpr{
		code: "&" + f.e.rt("Record") + "{Labels: " + f.e.labels(ls) + ", Values: []any{" + strings.Join(cs, ", ") + "}}",
		typ:  "*rt.Record",
		pure: allPure(vs),
	}
}

func (f *fnCtx) update(b *block, u *core.Update) gexpr {
	es := []core.Expr{u.Record}
	for _, fl := range u.Fields {
		es = append(es, fl.Value)
	}
	vs := f.values(b, es)
	for i := range vs {
		if !vs[i].pure {
			vs[i] = f.spill(b, vs[i])
		}
	}
	t := f.e.temp()
	f.add(b, t+" := "+assertTo(vs[0], "*"+f.e.rt("Record"))+".Copy()")
	ls, closed := recordLabels(core.TypeOf(u.Record))
	for i, fl := range u.Fields {
		if j := indexOf(ls, fl.Label); closed && j >= 0 {
			f.add(b, t+".Values["+itoa(j)+"] = "+vs[i+1].code)
		} else {
			f.add(b, t+".Set("+quote(fl.Label)+", "+vs[i+1].code+")")
		}
	}
	return pure(t, "*rt.Record")
}

func (f *fnCtx) handle(b *block, h *core.Handle) gexpr {
	fr := f.e.temp()
	f.add(b, fr+" := "+f.e.rt("NewFrame")+"(ctx)")
	f.e.frames[h.ID] = fr
	for _, hd := range h.Effects {
		cl := make([]string, len(hd.Clauses))
		for _, c := range hd.Clauses {
			if c.Index < 0 || c.Index >= len(cl) || cl[c.Index] != "" {
				f.e.fail("handle #%d: clause %s of %s has index %d", h.ID, c.Op, hd.Effect, c.Index)
			}
			old := f.at(c.Span)
			cl[c.Index] = f.closure(nil, c.Params, c.Body)
			f.span = old
		}
		f.add(b, fr+".On("+quote(core.EffectKey(hd.Effect))+joinPre(cl)+")")
	}
	ret := "nil"
	if h.Return != nil {
		ret = f.closure(nil, []*core.Var{h.Return.Param}, h.Return.Body)
	}
	return impure(fr+".Handle("+f.closure(nil, nil, h.Body)+", "+ret+")", "")
}

func (f *fnCtx) assert(b *block, a *core.Assert) {
	sp := f.e.spanCode(a.Span)
	if a.Eq == nil {
		if a.Cond == nil {
			f.e.fail("assert without condition")
		}
		c := f.expr(b, a.Cond)
		f.add(b, "if !"+paren(boolCode(c))+" {\n"+f.e.rt("AssertFail")+"("+quote(a.Source)+", "+sp+")\n}")
		return
	}
	vs := f.values(b, []core.Expr{a.Eq.Left, a.Eq.Right})
	l, r := f.atom(b, vs[0]), f.atom(b, vs[1])
	// eq is method 0 of Eq and show method 0 of Show (doc/architecture.md,
	// "Prelude contract").
	eq := paren(f.methodField(f.dict(a.Eq.Eq), types.EqClass, 0)) + ".(" + f.e.funcType(2) + ")(ctx, " + l.code + ", " + r.code + ").(bool)"
	fail := f.e.rt("AssertFail") + "(" + quote(a.Source) + ", " + sp + ")"
	if a.Eq.Show != nil {
		show := paren(f.methodField(f.dict(a.Eq.Show), types.ShowClass, 0)) + ".(" + f.e.funcType(1) + ")"
		fail = f.e.rt("AssertEqFail") + "(" + quote(a.Source) + ", " + sp + ", " +
			show + "(ctx, " + l.code + ").(string), " + show + "(ctx, " + r.code + ").(string))"
	}
	f.add(b, "if !"+eq+" {\n"+fail+"\n}")
}

// ---------------------------------------------------------------------------
// Self tail calls

func (f *fnCtx) isSelfCall(c *core.Call) bool {
	d := f.self
	if d == nil || len(c.Args) != len(d.Params) {
		return false
	}
	return isSelfCallOf(d, c)
}

func isSelfCallOf(d *core.Def, c *core.Call) bool {
	switch fn := c.Fn.(type) {
	case *core.Global:
		return fn.Name == d.Name && len(d.Dicts) == 0
	case *core.DictApp:
		g, ok := fn.Fn.(*core.Global)
		if !ok || g.Name != d.Name || len(fn.Dicts) != len(d.Dicts) {
			return false
		}
		for i, x := range fn.Dicts {
			r, ok := x.(*core.DictRef)
			if !ok || r.Var != d.Dicts[i] {
				return false
			}
		}
		return true
	}
	return false
}

// hasSelfTail reports whether e has a call of d in tail position.
func (f *fnCtx) hasSelfTail(d *core.Def, e core.Expr) bool {
	switch e := e.(type) {
	case *core.Block:
		return f.hasSelfTail(d, e.Result)
	case *core.If:
		return f.hasSelfTail(d, e.Then) || f.hasSelfTail(d, e.Else)
	case *core.Match:
		for _, a := range e.Arms {
			if f.hasSelfTail(d, a.Body) {
				return true
			}
		}
	case *core.Call:
		return len(e.Args) == len(d.Params) && isSelfCallOf(d, e)
	}
	return false
}

// ---------------------------------------------------------------------------
// Variable uses

// countUses records every variable that is referenced, so that bindings
// of unused variables can be dropped (Go rejects unused locals).
func (e *emitter) countUses() {
	m := e.m
	for _, c := range m.Classes {
		for _, d := range c.Defaults {
			e.usesIn(d.Body)
		}
	}
	for _, in := range m.Instances {
		for _, mi := range in.Methods {
			e.usesIn(mi.Body)
		}
	}
	for _, d := range m.Defs {
		e.usesIn(d.Body)
	}
	for _, t := range m.Tests {
		e.usesIn(t.Body)
	}
}

func (e *emitter) usesIn(x core.Expr) {
	switch x := x.(type) {
	case nil:
	case *core.Local:
		e.used[x.Var] = true
	case *core.DictApp:
		e.usesIn(x.Fn)
	case *core.Call:
		e.usesIn(x.Fn)
		e.usesAll(x.Args)
	case *core.Perform:
		e.usesAll(x.Args)
	case *core.GoCall:
		e.usesIn(x.Recv)
		e.usesAll(x.Args)
	case *core.GoRead:
		e.usesIn(x.Recv)
	case *core.Construct:
		e.usesAll(x.Args)
	case *core.Lambda:
		e.usesIn(x.Body)
	case *core.Block:
		for _, s := range x.Stmts {
			switch s := s.(type) {
			case *core.Let:
				e.usesIn(s.Value)
			case *core.Do:
				e.usesIn(s.X)
			case *core.Assert:
				e.usesIn(s.Cond)
				if s.Eq != nil {
					e.usesIn(s.Eq.Left)
					e.usesIn(s.Eq.Right)
				}
			}
		}
		e.usesIn(x.Result)
	case *core.If:
		e.usesIn(x.Cond)
		e.usesIn(x.Then)
		e.usesIn(x.Else)
	case *core.Match:
		e.usesIn(x.Scrutinee)
		for _, a := range x.Arms {
			e.usesIn(a.Body)
		}
	case *core.BoolOp:
		e.usesIn(x.X)
		e.usesIn(x.Y)
	case *core.Tuple:
		e.usesAll(x.Elems)
	case *core.Array:
		e.usesAll(x.Elems)
	case *core.Record:
		for _, fl := range x.Fields {
			e.usesIn(fl.Value)
		}
	case *core.Select:
		e.usesIn(x.Record)
	case *core.Update:
		e.usesIn(x.Record)
		for _, fl := range x.Fields {
			e.usesIn(fl.Value)
		}
	case *core.Handle:
		e.usesIn(x.Body)
		for _, h := range x.Effects {
			for _, c := range h.Clauses {
				e.usesIn(c.Body)
			}
		}
		if x.Return != nil {
			e.usesIn(x.Return.Body)
		}
	case *core.Abort:
		e.usesIn(x.Value)
	}
}

func (e *emitter) usesAll(xs []core.Expr) {
	for _, x := range xs {
		e.usesIn(x)
	}
}
