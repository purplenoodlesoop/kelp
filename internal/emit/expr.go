package emit

// Expressions. Every expression compiles to Go code of the type its Kelp type
// has in the scope at hand (tfn.view), or, through exprAs, to the form some
// declaration expects.

import (
	"math"
	"strconv"
	"strings"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/types"
)

type diagSpan = diag.Span

// tfn compiles expressions inside one Go function body.
type tfn struct {
	e   *emitter
	env *tenv
	eff *effEnv
	// span is where the code being compiled comes from; stmt is where the
	// Go statement it belongs to does.
	span, stmt diag.Span
	// ret renders the return of a value; nil for a plain return.
	ret func(code string) string
	// fd is the function whose body this is, and loop the local function, when
	// calls in tail position may jump (loops.go).
	fd   *fundef
	loop *localLoop
	// around is the Async handler of the code around a local function that
	// runs only there (confined.go), or "".
	around string
	// exits is the Go call being compiled when its error is a value, and calm is set
	// in one that a cancelled task does not end at.
	exits *core.GoCall
	calm  bool
	// self is the derived instance whose dictionary, selfDict, is being
	// filled (derived.go).
	self     *core.Instance
	selfDict string
}

func (f *tfn) view(x core.Expr) view { return view{core.TypeOf(x), f.env} }

// add adds a statement with its source position.
func (f *tfn) add(b *block, stmt string) { b.add(f.e.directive(f.span) + stmt) }

func (f *tfn) at(s diag.Span) diag.Span {
	old := f.span
	if s.IsValid() {
		f.span, f.e.where = s, s
	}
	return old
}

// open is the parenthesis that opens the arguments of a call, with the
// position of the source just before it. Go gives a call the line of that
// parenthesis, and code before it may span lines (go/format spreads a struct
// type, as of a tuple, over several) or carry the positions of other calls, so
// nothing may come between the two. A call with no span of its own has that of
// the code being compiled.
func (f *tfn) open(s diag.Span) string {
	if !s.IsValid() {
		s = f.span
	}
	return strings.TrimSuffix(f.e.directive(s), " ") + "("
}

// sub returns a compiler for a nested Go function.
func (f *tfn) sub(env *tenv, eff *effEnv) *tfn {
	return &tfn{e: f.e, env: env, eff: eff, span: f.span, stmt: f.stmt, self: f.self, selfDict: f.selfDict}
}

type contKind int

const (
	kRet     contKind = iota // return the value
	kAssign                  // assign the value to name
	kDiscard                 // evaluate for effects only
)

// cont says what to do with the value of an expression that ends a
// sequence of statements.
type cont struct {
	kind contKind
	name string
}

func (f *tfn) apply(b *block, g gexpr, k cont) {
	switch k.kind {
	case kRet:
		if f.ret != nil {
			f.add(b, f.ret(g.code))
			return
		}
		f.add(b, "return "+g.code)
	case kAssign:
		f.add(b, k.name+" = "+g.code)
	default:
		if g.code != "struct{}{}" {
			f.add(b, "_ = "+g.code)
		}
	}
}

func (f *tfn) spill(b *block, g gexpr) gexpr {
	t := f.e.temp()
	f.add(b, t+" := "+g.code)
	return pure(t)
}

func (f *tfn) atom(b *block, g gexpr) gexpr {
	if isIdent(g.code) {
		return g
	}
	return f.spill(b, g)
}

// sequence compiles n expressions evaluated left to right: when a later one
// needs statements, the earlier ones that have effects are evaluated first.
func (f *tfn) sequence(b *block, n int, compile func(b *block, i int) gexpr) []gexpr {
	out := make([]gexpr, n)
	for i := range out {
		sub := &block{}
		g := compile(sub, i)
		if len(sub.stmts) > 0 {
			for j := range i {
				if !out[j].pure {
					out[j] = f.spill(b, out[j])
				}
			}
			b.stmts = append(b.stmts, sub.stmts...)
		}
		out[i] = g
	}
	return out
}

// values compiles expressions in their own forms.
func (f *tfn) values(b *block, es []core.Expr) []gexpr {
	return f.sequence(b, len(es), func(b *block, i int) gexpr { return f.expr(b, es[i]) })
}

// args compiles expressions in the forms that types have in env.
func (f *tfn) args(b *block, es []core.Expr, ts []types.Type, env *tenv) []gexpr {
	if len(es) != len(ts) {
		f.e.fail("%d arguments for %d parameters", len(es), len(ts))
	}
	return f.sequence(b, len(es), func(b *block, i int) gexpr { return f.exprAs(b, es[i], view{ts[i], env}) })
}

// exprAs compiles x in the form want. Functions written in place are
// compiled in that form directly, without a wrapper.
func (f *tfn) exprAs(b *block, x core.Expr, want view) gexpr {
	if _, isFunc := types.Resolve(core.TypeOf(x)).(*types.Func); isFunc {
		if w := f.e.norm(want); w.kind == shFunc {
			defer func(old diag.Span) { f.span = old }(f.at(core.SpanOf(x)))
			switch x := x.(type) {
			case *core.Lambda:
				return pure(f.lambda(x, w, nil, ""))
			case *core.Global, *core.DictApp, *core.Method:
				if c := f.resolve(x); c != nil {
					return pure(f.funcValue(c, core.TypeOf(x).(*types.Func), w))
				}
			}
		}
	}
	g := f.expr(b, x)
	return gexpr{code: f.e.conv(g.code, f.view(x), want), pure: g.pure}
}

func (f *tfn) tail(b *block, x core.Expr, k cont) {
	if x == nil {
		f.e.fail("missing expression")
	}
	old, oldStmt := f.at(core.SpanOf(x)), f.stmt
	f.stmt = f.span
	defer func() { f.span, f.stmt = old, oldStmt }()
	x = f.e.early(x)
	switch x := x.(type) {
	case *core.Block:
		f.stmts(b, x.Stmts)
		f.tail(b, x.Result, k)
		return
	case *core.If:
		c := f.expr(b, x.Cond)
		tb, eb := &block{}, &block{}
		f.tail(tb, x.Then, k)
		f.tail(eb, x.Else, k)
		head := "if " + cond(c.code) + " {\n" + tb.String() + "\n}"
		if len(eb.stmts) > 0 {
			head += " else {\n" + eb.String() + "\n}"
		}
		f.add(b, head)
		return
	case *core.Match:
		f.match(b, x, k)
		return
	case *core.CaseSwitch:
		f.caseSwitch(b, x, k)
		return
	case *core.Handle:
		f.handle(b, x, k)
		return
	case *core.Catch:
		f.catch(b, x, k)
		return
	case *core.Exit:
		f.exit(b, x)
		return
	case *core.BoolOp:
		// The right operand is in tail position.
		if k.kind == kRet && x.Op != core.Not && f.hasJump(x) {
			c, short := f.expr(b, x.X), "false"
			test := "!" + paren(c.code)
			if x.Op == core.Or {
				test, short = c.code, "true"
			}
			sb := &block{}
			f.apply(sb, pure(short), k)
			f.add(b, "if "+cond(test)+" {\n"+sb.String()+"\n}")
			f.tail(b, x.Y, k)
			return
		}
	case *core.Call:
		if k.kind == kRet && f.jump(b, x) {
			return
		}
	}
	f.apply(b, f.expr(b, x), k)
}

func (f *tfn) stmts(b *block, ss []core.Stmt) {
	for _, s := range ss {
		switch s := s.(type) {
		case *core.Let:
			old, oldStmt := f.at(s.Span), f.stmt
			f.stmt = f.span
			f.let(b, s)
			f.span, f.stmt = old, oldStmt
		case *core.Do:
			f.tail(b, s.X, cont{kind: kDiscard})
		default:
			f.e.fail("unknown statement %T", s)
		}
	}
}

func isControl(x core.Expr) bool {
	switch x.(type) {
	case *core.If, *core.Match, *core.Block, *core.Handle, *core.Catch, *core.Exit:
		return true
	}
	return false
}

func (f *tfn) let(b *block, l *core.Let) {
	if !f.e.binds(l.Pat) {
		f.tail(b, l.Value, cont{kind: kDiscard})
		return
	}
	p, ok := l.Pat.(*core.PVar)
	if !ok {
		f.bindPat(b, l.Pat, f.atom(b, f.expr(b, l.Value)))
		return
	}
	if f.e.lifted[p.Var] != nil {
		return
	}
	name := f.e.local(p.Var)
	if lam, ok := l.Value.(*core.Lambda); ok && l.Rec {
		// The lambda refers to its own name, which Go has in scope only after
		// a declaration of its own.
		v := f.view(lam)
		f.add(b, "var "+name+" "+f.e.gv(v))
		f.add(b, name+" = "+f.lambda(lam, f.e.norm(v), p.Var, f.aroundFor(p.Var)))
		b.add("_ = " + name)
		return
	}
	if lam, ok := l.Value.(*core.Lambda); ok {
		f.add(b, name+" := "+f.lambda(lam, f.e.norm(f.view(lam)), nil, f.aroundFor(p.Var)))
		return
	}
	if isControl(f.e.early(l.Value)) {
		f.add(b, "var "+name+" "+f.e.gv(f.view(l.Value)))
		f.tail(b, l.Value, cont{kind: kAssign, name: name})
		return
	}
	f.add(b, name+" := "+f.expr(b, l.Value).code)
}

func (f *tfn) expr(b *block, x core.Expr) gexpr {
	if x == nil {
		f.e.fail("missing expression")
	}
	defer func(old diag.Span) { f.span = old }(f.at(core.SpanOf(x)))
	if f.e.clips[x] {
		g := f.unclipped(b, x)
		return gexpr{code: f.e.rt("Clip") + "(" + g.code + ")", pure: g.pure}
	}
	return f.unclipped(b, x)
}

// unclipped is expr without what grow.go asks for.
func (f *tfn) unclipped(b *block, x core.Expr) gexpr {
	x = f.e.early(x)
	switch x := x.(type) {
	case *core.Lit:
		return pure(f.lit(x))
	case *core.Local:
		return pure(f.e.local(x.Var))
	case *core.Global:
		if x.Arity < 0 {
			return f.constant(x, nil)
		}
		return f.exprAs(b, x, f.view(x))
	case *core.DictApp:
		if g, ok := x.Fn.(*core.Global); ok && g.Arity < 0 {
			return f.constant(g, x.Dicts)
		}
		return f.exprAs(b, x, f.view(x))
	case *core.Method:
		return f.exprAs(b, x, f.view(x))
	case *core.Call:
		return f.call(b, x)
	case *core.Perform:
		return f.perform(b, x)
	case *core.GoCall:
		return f.goCall(b, x)
	case *core.GoBuild:
		return f.goBuild(b, x)
	case *rawExpr:
		return pure(x.code)
	case *core.GoRead:
		return f.goRead(b, x)
	case *core.Construct:
		return f.construct(b, x)
	case *core.CaseView:
		return f.caseView(b, x)
	case *core.Lambda:
		return pure(f.lambda(x, f.e.norm(f.view(x)), nil, ""))
	case *core.Block:
		f.stmts(b, x.Stmts)
		return f.expr(b, x.Result)
	case *core.If, *core.Match, *core.Handle, *core.Catch:
		t := f.e.temp()
		f.add(b, "var "+t+" "+f.e.gv(f.view(x)))
		f.tail(b, x, cont{kind: kAssign, name: t})
		return pure(t)
	case *core.BoolOp:
		return f.boolOp(b, x)
	case *core.Tuple:
		return f.aggregate(b, x, x.Elems, nil)
	case *core.Array:
		el := f.e.norm(f.view(x)).args[0]
		vs := f.sequence(b, len(x.Elems), func(b *block, i int) gexpr { return f.exprAs(b, x.Elems[i], el) })
		return gexpr{code: f.e.gv(f.view(x)) + "{" + strings.Join(codes(vs), ", ") + "}", pure: allPure(vs)}
	case *core.Record:
		es, labels := make([]core.Expr, len(x.Fields)), make([]string, len(x.Fields))
		for i, fl := range x.Fields {
			es[i], labels[i] = fl.Value, fieldName(fl.Label)+": "
		}
		return f.aggregate(b, x, es, labels)
	case *core.Select:
		r := f.expr(b, x.Record)
		name, from := f.fieldOf(x.Record, x.Data, x.Label)
		return gexpr{code: f.e.conv(paren(r.code)+"."+name, from, f.view(x)), pure: r.pure}
	case *core.Update:
		return f.update(b, x)
	case *core.Abort:
		return f.abort(b, x)
	case *core.Exit:
		f.exit(b, x)
		return pure("*new(" + f.e.gv(f.view(x)) + ")") // never reached
	case *core.Checkpoint:
		f.checkpoint(b)
		return pure("struct{}{}")
	case *core.Prim:
		if x.Op == "+" && isString(x.Type) {
			return f.joined(b, x)
		}
		vs := f.values(b, []core.Expr{x.X, x.Y})
		return gexpr{code: "(" + paren(vs[0].code) + " " + x.Op + " " + paren(vs[1].code) + ")", pure: allPure(vs)}
	case *core.Convert:
		v := f.expr(b, x.X)
		return gexpr{code: f.e.gv(f.view(x)) + "(" + v.code + ")", pure: v.pure}
	}
	f.e.fail("unknown expression %T", x)
	return gexpr{}
}

// joined is a string made of several in one step, so that Go allocates it once.
// The digits of an Int in it are written to the stack first.
func (f *tfn) joined(b *block, x *core.Prim) gexpr {
	var parts, args []core.Expr
	var flat func(x core.Expr)
	flat = func(x core.Expr) {
		if p, ok := x.(*core.Prim); ok && p.Op == "+" {
			flat(p.X)
			flat(p.Y)
			return
		}
		parts, args = append(parts, x), append(args, x)
		if c, ok := x.(*core.Call); ok {
			if g, ok := c.Fn.(*core.Global); ok && g.Name == intShowName {
				args[len(args)-1] = c.Args[0]
			}
		}
	}
	flat(x)
	vs := f.values(b, args)
	code := make([]string, len(vs))
	for i, v := range vs {
		code[i] = paren(v.code)
		if parts[i] != args[i] {
			digits := f.e.temp()
			f.add(b, "var "+digits+" [20]byte")
			code[i] = "string(" + f.e.rt("AppendInt") + "(" + digits + "[:0], " + v.code + "))"
		}
	}
	return gexpr{code: "(" + strings.Join(code, " + ") + ")", pure: allPure(vs)}
}

var intShowName = types.QName{Module: types.PreludeModule, Name: "_intShow"}

// catchTarget is where the exits of a core.Catch go.
type catchTarget struct {
	k     cont
	label string
	used  bool
}

// catch compiles a core.Catch: a labelled switch that its exits break out of,
// or nothing at all where they return.
func (f *tfn) catch(b *block, x *core.Catch, k cont) {
	t := &catchTarget{k: k, label: "X_" + itoa(x.ID)}
	f.e.catches[x.ID] = t
	body := &block{}
	f.tail(body, x.Body, k)
	if !t.used {
		b.stmts = append(b.stmts, body.stmts...)
		return
	}
	b.add(t.label + ":\nswitch {\ndefault:\n" + body.String() + "\n}")
}

func (f *tfn) exit(b *block, x *core.Exit) {
	t := f.e.catches[x.ID]
	if t == nil {
		f.e.fail("exit of catch #%d outside of it", x.ID)
	}
	f.tail(b, x.Value, t.k)
	if t.k.kind != kRet {
		t.used = true
		b.add("break " + t.label)
	}
}

func (f *tfn) aggregate(b *block, x core.Expr, es []core.Expr, labels []string) gexpr {
	vs := f.values(b, es)
	fs := codes(vs)
	for i := range labels {
		fs[i] = labels[i] + fs[i]
	}
	return gexpr{code: f.e.gv(f.view(x)) + "{" + strings.Join(fs, ", ") + "}", pure: allPure(vs)}
}

func (f *tfn) lit(l *core.Lit) string {
	switch l.Kind {
	case core.LitInt:
		return "int64(" + strconv.FormatInt(l.Int, 10) + ")"
	case core.LitInt32:
		return "int32(" + strconv.FormatInt(l.Int, 10) + ")"
	case core.LitFloat:
		if l.Float == 0 && math.Signbit(l.Float) {
			return f.e.rt("NegativeZero") + "()" // the Go constant -0.0 is 0
		}
		return "float64(" + formatFloat(l.Float) + ")"
	case core.LitNumber:
		return f.e.gt(f.env, l.Type) + "(" + numberText(l) + ")"
	case core.LitChar:
		return f.e.rt("Char") + "(" + charText(l) + ")"
	case core.LitString:
		return quote(l.Str)
	case core.LitBool:
		return strconv.FormatBool(l.Bool)
	case core.LitUnit:
		return "struct{}{}"
	}
	f.e.fail("unknown literal kind %d", l.Kind)
	return ""
}

// numberText writes the value of a core.LitNumber.
func numberText(l *core.Lit) string {
	switch {
	case l.Number.Float:
		return formatFloat(l.Float)
	case !l.Number.Signed:
		return strconv.FormatUint(uint64(l.Int), 10)
	}
	return strconv.FormatInt(l.Int, 10)
}

// charText writes a core.LitChar as a Go rune literal. Brackets and quotes are
// escaped, for the functions that look for them in Go code (util.go).
func charText(l *core.Lit) string {
	if strings.ContainsRune("()[]{}\"'`\\", rune(l.Int)) {
		return "'\\x" + strconv.FormatInt(l.Int, 16) + "'"
	}
	return strconv.QuoteRuneToASCII(rune(l.Int))
}

// closeFunc ends a function literal inside an expression and restores the
// position of the statement for the code after it.
func (f *tfn) closeFunc() string { return "\n}" + f.e.directive(f.stmt) }

// param declares parameter v of a nested function whose argument arrives in
// the form from, and returns its Go name. b is the function's body.
func (f *tfn) param(b *block, v *core.Var, from view) string {
	name, own := f.e.local(v), view{v.Type, f.env}
	if f.e.gv(from) == f.e.gv(own) {
		return name
	}
	t := f.e.temp()
	if f.e.used[v] {
		b.add(name + " := " + f.e.conv(t, from, own))
	}
	return t
}

// lambda compiles a function value in the form want. self is its own name
// when it calls itself, and around the Async handler it may use from outside.
func (f *tfn) lambda(x *core.Lambda, want shape, self *core.Var, around string) string {
	ft, ok := types.Resolve(x.Type).(*types.Func)
	if !ok || len(ft.Params) != len(x.Params) {
		f.e.fail("lambda without a function type of its arity")
	}
	b := &block{}
	g := f.sub(f.env, nil)
	g.around = around
	g.eff = g.valueScope(b, ft)
	g.openScope(b)
	res, to := view{ft.Result, f.env}, view{want.fn.Result, want.env}
	if f.e.gv(res) != f.e.gv(to) {
		g.ret = func(code string) string { return "return " + f.e.conv(code, res, to) }
	}
	loops := false
	if self != nil {
		f.e.eachTailCall(x.Body, func(c *core.Call) {
			if l, ok := c.Fn.(*core.Local); ok && l.Var == self {
				loops = true
			}
		})
	}
	body := b
	if loops {
		body = &block{}
		g.loop = &localLoop{v: self}
		f.e.growLoop(x.Params, x.Body, func(c *core.Call) bool {
			l, ok := c.Fn.(*core.Local)
			return ok && l.Var == self
		})
	}
	ps := make([]string, len(x.Params))
	for i, v := range x.Params {
		from := view{want.fn.Params[i], want.env}
		name := ""
		if loops {
			// See modeLoop in funs.go. A local function is compiled in its own
			// form, so the variables need no conversion.
			name = f.e.temp()
			g.loop.vars = append(g.loop.vars, name)
			if f.e.used[v] {
				body.add(f.e.local(v) + " := " + name)
			}
		} else {
			name = g.param(b, v, from)
		}
		ps[i] = name + " " + f.e.gv(from)
	}
	g.checkpoint(body)
	g.tail(body, x.Body, cont{kind: kRet})
	if loops {
		f.e.clipParams(b, x.Params, g.loop.vars)
		b.add("for {\n" + body.String() + "\n}")
	}
	if needsCtx(want.fn) {
		ps = append([]string{"ctx *" + f.e.rt("Ctx")}, ps...)
	}
	return "func(" + strings.Join(ps, ", ") + ") " + f.e.gv(to) + " {\n" + b.String() + f.closeFunc()
}

// funcValue compiles a function known by name, of type ft, as a value of
// the form want.
func (f *tfn) funcValue(c *callee, ft *types.Func, want shape) string {
	b := &block{}
	g := f.sub(f.env, nil)
	g.eff = g.valueScope(b, ft)
	g.openScope(b)
	from, to := c.result(), view{want.fn.Result, want.env}
	same := !needsCtx(want.fn) && f.e.gv(from) == f.e.gv(to)
	ps := f.e.funcParams(want, "p")
	args := make([]string, len(want.fn.Params))
	for i, t := range want.fn.Params {
		a := view{t, want.env}
		same = same && f.e.gv(a) == f.e.gv(c.param(i))
		args[i] = f.e.conv("p"+itoa(i), a, c.param(i))
	}
	hidden := g.hidden(c)
	if same && len(hidden) == 0 {
		return c.name
	}
	call := c.name + f.open(f.span) + strings.Join(append(hidden, args...), ", ") + ")"
	g.add(b, "return "+f.e.conv(call, from, to))
	return "func(" + strings.Join(ps, ", ") + ") " + f.e.gv(to) + " {\n" + b.String() + f.closeFunc()
}

// constant compiles a reference to a top-level constant.
func (f *tfn) constant(g *core.Global, dicts []core.Dict) gexpr {
	s := f.e.sigOf(g.Scheme)
	env, targs := f.e.instEnv(f.env, s.vars, g.TypeArgs, nil)
	ds := make([]string, len(dicts))
	for i, d := range dicts {
		ds[i] = f.dict(d)
	}
	ds = append(ds, f.keyArgs(s.keyed, g.TypeArgs)...)
	code := f.e.qual(g.Name.Module) + f.e.globalIdent(g.Name) + typeArgList(targs) + f.open(g.Span) + strings.Join(ds, ", ") + ")"
	return impure(f.e.conv(code, view{s.typ, env}, f.view(g)))
}

func (f *tfn) call(b *block, c *core.Call) gexpr {
	t := f.resolve(c.Fn)
	if t == nil {
		ft, ok := types.Resolve(core.TypeOf(c.Fn)).(*types.Func)
		if !ok || len(ft.Params) != len(c.Args) {
			f.e.fail("call of a value that is not a function of %d parameters", len(c.Args))
		}
		vs := f.values(b, append([]core.Expr{c.Fn}, c.Args...))
		as := codes(vs[1:])
		if needsCtx(ft) {
			as = append([]string{f.ctxFor(ft.Effects, nil)}, as...)
		}
		return impure(paren(vs[0].code) + f.open(c.Span) + strings.Join(as, ", ") + ")")
	}
	if len(t.first) > 0 {
		t.first = []string{f.e.spanCode(c.Span)}
	}
	var args []gexpr
	reads := onlyReads(c.Fn)
	f.e.reading(reads, func() { args = f.calleeArgs(b, t, c.Args) })
	if f.e.grows[c] {
		return impure(f.e.conv(f.e.rt("Grow")+"("+strings.Join(codes(args), ", ")+")", t.result(), f.view(c)))
	}
	if core.RunTimeLiteral(c) == nil {
		if x, ok := f.operator(b, t, args); ok {
			return gexpr{code: f.e.conv(x.code, t.result(), f.view(c)), pure: x.pure}
		}
	}
	code := f.invoke(t, codes(args))
	if l := core.RunTimeLiteral(c); l != nil {
		// The literal's type is known only at run time, so a range failure
		// there reports the literal's location.
		g := f.e.gv(t.result())
		fn, value := "Literal", strconv.FormatInt(l.Int, 10)
		if l.Kind == core.LitFloat {
			fn, value = "FloatLiteral", formatFloat(l.Float)
		}
		code = f.e.rt(fn) + "(" + f.e.spanCode(c.Span) + ", " + value + ", func() " + g + " { return " + code + " })"
	}
	return impure(f.e.conv(code, t.result(), f.view(c)))
}

// onlyReads reports whether a function is one of Std.Go that reads the Go
// container it is given and writes nothing to it.
func onlyReads(x core.Expr) bool {
	if a, ok := x.(*core.DictApp); ok {
		x = a.Fn
	}
	g, ok := x.(*core.Global)
	return ok && g.Name.Module == types.GoModule && !types.GoWrites[g.Name.Name]
}

// construct builds a value of a declared type.
func (f *tfn) construct(b *block, c *core.Construct) gexpr {
	e := f.e
	d, l := e.dataOf(c.Data), e.layoutOf(c.Data)
	if c.Tag >= len(d.Ctors) {
		e.fail("%s has no variant %d", c.Data, c.Tag)
	}
	ptr := e.gv(f.view(c))
	name := strings.TrimPrefix(ptr, "*")
	switch {
	case l.kind == layoutEnum:
		return pure(name + "(" + itoa(c.Tag) + ")")
	case l.kind == layoutPtr && len(c.Args) == 0:
		if l.nilCtor == c.Tag {
			return pure("(" + ptr + ")(nil)")
		}
		if !l.generic {
			return pure(e.qual(c.Data.Module) + core.CtorIdent(c.Ctor))
		}
		return pure("&" + name + "{Tag: " + itoa(c.Tag) + "}")
	}
	env, _ := e.instEnv(f.env, d.Params, c.TypeArgs, l.erased)
	vs := f.args(b, c.Args, d.Ctors[c.Tag].Fields, env)
	var fs []string
	if l.tagged {
		fs = append(fs, "Tag: "+itoa(c.Tag))
	}
	for i, v := range vs {
		fs = append(fs, ctorField(d, c.Tag, i)+": "+v.code)
	}
	code := name + "{" + strings.Join(fs, ", ") + "}"
	if l.kind == layoutPtr {
		code = "&" + code
	}
	return gexpr{code: code, pure: allPure(vs)}
}

func (f *tfn) boolOp(b *block, o *core.BoolOp) gexpr {
	x := f.expr(b, o.X)
	if o.Op == core.Not {
		return gexpr{code: "!" + paren(x.code), pure: x.pure}
	}
	op := " && "
	if o.Op == core.Or {
		op = " || "
	}
	yb := &block{}
	y := f.expr(yb, o.Y)
	if len(yb.stmts) == 0 {
		return gexpr{code: paren(x.code) + op + paren(y.code), pure: x.pure && y.pure}
	}
	t := f.e.temp()
	f.add(b, t+" := "+x.code)
	test := t
	if o.Op == core.Or {
		test = "!" + t
	}
	yb.add(t + " = " + y.code)
	f.add(b, "if "+test+" {\n"+yb.String()+"\n}")
	return pure(t)
}

// fieldOf returns the Go field of a named field of the value of x, and the
// form it is held in. data is the declared type, zero for an anonymous
// record.
func (f *tfn) fieldOf(x core.Expr, data types.QName, label string) (string, view) {
	if data == (types.QName{}) {
		r := f.e.norm(f.view(x))
		for i, l := range r.labels {
			if l == label {
				return r.field(i), r.args[i]
			}
		}
		f.e.fail("no field %s in %s", label, types.TypeString(core.TypeOf(x)))
	}
	d := f.e.dataOf(data)
	c := d.Single()
	if c == nil || c.FieldIndex(label) < 0 {
		f.e.fail("no field %s in %s", label, data)
	}
	_, args := types.Spine(core.TypeOf(x))
	env, _ := f.e.instEnv(f.env, d.Params, args, f.e.layoutOf(data).erased)
	i := c.FieldIndex(label)
	return ctorField(d, c.Tag, i), view{c.Fields[i], env}
}

func (f *tfn) update(b *block, u *core.Update) gexpr {
	fields := make([]string, len(u.Fields))
	forms := make([]view, len(u.Fields))
	for i, fl := range u.Fields {
		fields[i], forms[i] = f.fieldOf(u.Record, u.Data, fl.Label)
	}
	vs := f.sequence(b, len(u.Fields)+1, func(b *block, i int) gexpr {
		if at, ok := u.Record.(*core.Call); ok && i == 0 && u.InPlace {
			vs := f.values(b, at.Args)
			return pure(vs[0].code + "[" + vs[1].code + "]")
		}
		if i == 0 {
			return f.expr(b, u.Record)
		}
		return f.exprAs(b, u.Fields[i-1].Value, forms[i-1])
	})
	pointer := u.Data != (types.QName{}) && f.e.layoutOf(u.Data).kind == layoutPtr
	t := f.e.temp()
	if _, item := u.Record.(*core.Call); u.InPlace && pointer && !item {
		// Nothing else can reach the record.
		f.add(b, t+" := "+vs[0].code)
		for i := range fields {
			f.add(b, t+"."+fields[i]+" = "+vs[i+1].code)
		}
		return pure(t)
	}
	if u.InPlace && !pointer {
		// The record is an item of an array that nothing else can reach.
		f.add(b, t+" := &"+vs[0].code)
	} else if pointer {
		f.add(b, t+" := *"+paren(vs[0].code))
	} else {
		f.add(b, t+" := "+vs[0].code)
	}
	var l []string
	for i := range fields {
		l = append(l, t+"."+fields[i])
	}
	f.add(b, strings.Join(l, ", ")+" = "+strings.Join(codes(vs[1:]), ", "))
	if u.InPlace {
		if pointer {
			f.add(b, vs[0].code+" = &"+t) // others may hold the old one
		}
		return pure("struct{}{}")
	}
	if pointer {
		return pure("&" + t)
	}
	return pure(t)
}
