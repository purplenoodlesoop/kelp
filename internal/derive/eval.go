package derive

import (
	"math"
	"slices"

	"kelp/internal/core"
	"kelp/internal/types"
)

// limit is how many steps the evaluation of one method may take. What needs
// more goes through the views at run time.
const limit = 200000

type evaluator struct {
	x     *expander
	self  *self // set while values of the type are not taken apart
	steps int
}

func (e *evaluator) step() {
	if e.steps++; e.steps > limit {
		giveUp("the code becomes too large")
	}
}

func (e *evaluator) fresh(name string, t types.Type) *core.Var {
	e.x.vars++
	return &core.Var{Name: name, ID: e.x.vars, Type: t}
}

func localVal(v *core.Var) *val {
	return &val{typ: v.Type, atom: &core.Local{Info: core.Info{Type: v.Type}, Var: v}}
}

func litVal(l *core.Lit) *val { return &val{typ: l.Type, atom: l} }

func stringVal(at core.Info, s string) *val {
	return litVal(&core.Lit{Info: core.Info{Span: at.Span, Type: types.String}, Kind: core.LitString, Str: s})
}

func boolVal(at core.Info, v bool) *val {
	return litVal(&core.Lit{Info: core.Info{Span: at.Span, Type: types.Bool}, Kind: core.LitBool, Bool: v})
}

// let binds x and returns the variable.
func (e *evaluator) let(b *builder, x core.Expr) *val {
	info := core.Info{Span: core.SpanOf(x), Type: core.TypeOf(x)}
	v := e.fresh("t", info.Type)
	b.add(&core.Let{Span: info.Span, Pat: &core.PVar{Info: info, Var: v}, Value: x})
	return localVal(v)
}

// later makes a value that is built only if something needs it whole.
func (e *evaluator) later(b *builder, info core.Info, v *val) *val {
	v.typ = info.Type
	v.stub = &core.Let{Span: info.Span, Pat: &core.PVar{Info: info}}
	b.add(v.stub)
	return v
}

// atom returns an expression for v that can stand anywhere after the place
// where v was made.
func (e *evaluator) atom(b *builder, v *val) core.Expr {
	if v.atom == nil {
		if isView(v.typ) {
			giveUp("a view is used as a whole")
		}
		pv := v.stub.Pat.(*core.PVar)
		pv.Var = e.fresh("t", v.typ)
		v.atom = &core.Local{Info: pv.Info, Var: pv.Var}
		switch {
		case v.con != nil:
			v.stub.Value = e.build(b, v.con)
		case v.lam != nil:
			v.stub.Value = e.lambda(v.lam)
		default:
			v.stub.Value = e.append(b, v)
		}
	}
	switch a := v.atom.(type) {
	case *core.Local:
		n := *a
		return &n
	case *core.Lit:
		n := *a
		return &n
	case *core.Global:
		n := *a
		return &n
	}
	return v.atom
}

func (e *evaluator) atoms(b *builder, vs []*val) []core.Expr {
	out := make([]core.Expr, len(vs))
	for i, v := range vs {
		out[i] = e.atom(b, v)
	}
	return out
}

func (e *evaluator) build(b *builder, con *conVal) core.Expr {
	fs := e.atoms(b, con.fields)
	switch n := con.node.(type) {
	case *core.Construct:
		y := *n
		y.Args = fs
		return &y
	case *core.Tuple:
		return &core.Tuple{Info: n.Info, Elems: fs}
	case *core.Array:
		return &core.Array{Info: n.Info, Elems: fs}
	case *core.Record:
		y := &core.Record{Info: n.Info}
		for i, f := range n.Fields {
			y.Fields = append(y.Fields, core.Field{Label: f.Label, Value: fs[i]})
		}
		return y
	}
	giveUp("a value of an unknown form")
	return nil
}

// lambda writes a known function out.
func (e *evaluator) lambda(f *closure) core.Expr {
	info := f.c.info(f.lam)
	y := &core.Lambda{Info: info}
	c := f.c
	for _, p := range f.lam.Params {
		v := e.fresh(p.Name, c.typ(p.Type))
		y.Params = append(y.Params, v)
		c = c.with(p, localVal(v))
	}
	body := c.info(f.lam.Body)
	if f.back != nil {
		ft := *types.Resolve(info.Type).(*types.Func)
		ft.Result = f.back.own(f.result)
		y.Type, body.Type = &ft, ft.Result
	}
	y.Body = e.region(body, func(b *builder, k kont) {
		if f.back != nil {
			k = &backK{e: e, from: f.back.from, declared: f.result, param: f.back.param, k: k}
		}
		e.evalK(f.lam.Body, c, b, k)
	})
	return y
}

// append joins the parts of a string or array.
func (e *evaluator) append(b *builder, v *val) core.Expr {
	info := v.stub.Pat.(*core.PVar).Info
	head, _ := types.HeadName(v.typ)
	d := &core.DictInst{ID: types.InstanceID{Class: types.AppendClass, Head: head}, Module: types.PreludeModule}
	if _, args := types.Spine(v.typ); len(args) > 0 {
		d.TypeArgs = args
	}
	x := e.atom(b, v.cat[0])
	ft := &types.Func{Params: []types.Type{v.typ, v.typ}, Result: v.typ, Effects: types.PureRow()}
	for _, p := range v.cat[1:] {
		x = &core.Call{Info: info, Fn: &core.Method{Info: core.Info{Span: info.Span, Type: ft}, Dict: d, Class: types.AppendClass, Name: types.Operators["++"].Method},
			Args: []core.Expr{x, e.atom(b, p)}}
	}
	return x
}

// appended is the value of x ++ y, with neighbouring literals joined.
func (e *evaluator) appended(b *builder, info core.Info, x, y *val) *val {
	parts := func(v *val) []*val {
		if v.cat != nil && v.atom == nil {
			return v.cat
		}
		return []*val{v}
	}
	empty := func(v *val) bool {
		l, ok := v.atom.(*core.Lit)
		return ok && l.Kind == core.LitString && l.Str == "" || v.con != nil && len(v.con.fields) == 0
	}
	var out []*val
	for _, p := range append(slices.Clone(parts(x)), parts(y)...) {
		if empty(p) {
			continue
		}
		if n := len(out); n > 0 {
			last := out[n-1]
			l, ok1 := last.atom.(*core.Lit)
			m, ok2 := p.atom.(*core.Lit)
			if ok1 && ok2 {
				out[n-1] = stringVal(l.Info, l.Str+m.Str)
				continue
			}
			if last.atom == nil && p.atom == nil && last.con != nil && p.con != nil {
				out[n-1] = e.later(b, info, &val{con: &conVal{node: &core.Array{Info: info}, fields: append(slices.Clone(last.con.fields), p.con.fields...)}})
				continue
			}
		}
		out = append(out, p)
	}
	switch len(out) {
	case 0:
		return x
	case 1:
		return out[0]
	}
	return e.later(b, info, &val{cat: out})
}

// region evaluates a block on its own.
func (e *evaluator) region(info core.Info, eval func(b *builder, k kont)) core.Expr {
	b, k := newBuilder(info), &holesK{typ: info.Type}
	root := b.node // b goes on in the branch that returns, when only one does
	eval(b, k)
	k.close(e)
	return root
}

// inline evaluates to a value in b, with a block of its own only when the
// value comes out of several branches.
func (e *evaluator) inline(info core.Info, b *builder, eval func(b *builder, k kont)) *val {
	in, k := newBuilder(info), &holesK{typ: info.Type}
	in.done = b.done
	root := in.node
	eval(in, k)
	if len(k.holes) > 1 {
		k.close(e)
		return e.let(b, root)
	}
	for _, s := range root.Stmts {
		b.add(s)
	}
	if len(k.holes) == 1 && k.holes[0].b.node == root {
		return k.holes[0].v
	}
	if root.Result != nil {
		b.finish(e.retype(root.Result, b.node.Type))
	}
	if len(k.holes) == 1 {
		// The other branches do not return: what follows goes into this one.
		*b = *k.holes[0].b
		return k.holes[0].v
	}
	return &val{typ: info.Type, atom: &core.Local{Info: info, Var: e.fresh("never", info.Type)}}
}

// retype changes the type of an expression, in place, none of whose finished
// branches returns.
func (e *evaluator) retype(x core.Expr, t types.Type) core.Expr {
	switch x := x.(type) {
	case nil:
		return nil
	case *core.Block:
		x.Type, x.Result = t, e.retype(x.Result, t)
		return x
	case *core.If:
		x.Type, x.Then, x.Else = t, e.retype(x.Then, t), e.retype(x.Else, t)
		return x
	case *core.Match:
		x.Type = t
		for _, a := range x.Arms {
			a.Body = e.retype(a.Body, t)
		}
		return x
	case *core.Abort:
		x.Type = t
		return x
	case *core.Perform:
		if i := e.x.neverPerform(x); i >= 0 {
			x.Type, x.TypeArgs = t, slices.Clone(x.TypeArgs)
			x.TypeArgs[i] = t
			return x
		}
	case *core.Call:
		if g, ok := x.Fn.(*core.Global); ok {
			if i := neverReturns(g); i >= 0 {
				n := *g
				n.TypeArgs = slices.Clone(g.TypeArgs)
				n.TypeArgs[i] = t
				ft := *types.Resolve(g.Type).(*types.Func)
				ft.Result = t
				n.Type = &ft
				x.Type, x.Fn = t, &n
				return x
			}
		}
	}
	giveUp("an expression that does not return")
	return nil
}

// neverReturns returns the index of the type variable that is the result of
// a function and nothing it gets, or -1: no value of every type exists, so
// such a function does not return.
func neverReturns(g *core.Global) int {
	ft, ok := g.Scheme.Type.(*types.Func)
	if !ok || len(g.Scheme.Constraints) > 0 {
		return -1
	}
	return onlyResult(ft.Result, ft.Params, g.Scheme.Vars)
}

func onlyResult(result types.Type, params []types.Type, vars []*types.Var) int {
	v, ok := types.Resolve(result).(*types.Var)
	if !ok {
		return -1
	}
	for _, p := range params {
		if slices.Contains(types.FreeVars(p), v) {
			return -1
		}
	}
	return slices.Index(vars, v)
}

func (e *evaluator) evalAll(xs []core.Expr, c *ctx, b *builder) []*val {
	out := make([]*val, len(xs))
	for i, x := range xs {
		out[i] = e.eval(x, c, b)
	}
	return out
}

// eval evaluates x to a value; what has to run is added to b.
func (e *evaluator) eval(x core.Expr, c *ctx, b *builder) *val {
	e.step()
	switch x := x.(type) {
	case *core.Lit:
		y := *x
		y.Info = c.info(x)
		return litVal(&y)
	case *core.Local:
		return c.get(x.Var)
	case *core.Global:
		y := *x
		y.Info, y.TypeArgs = c.info(x), c.typList(x.TypeArgs)
		if x.Arity >= 0 {
			return &val{typ: y.Type, atom: &y}
		}
		e.noView(y.TypeArgs)
		return e.let(b, &y)
	case *core.DictApp, *core.Method:
		return e.let(b, e.function(x, c))
	case *core.Construct:
		y := *x
		y.Info, y.TypeArgs = c.info(x), c.typList(x.TypeArgs)
		return e.later(b, y.Info, &val{con: &conVal{&y, e.evalAll(x.Args, c, b)}})
	case *core.Tuple:
		info := c.info(x)
		return e.later(b, info, &val{con: &conVal{&core.Tuple{Info: info}, e.evalAll(x.Elems, c, b)}})
	case *core.Array:
		info := c.info(x)
		return e.later(b, info, &val{con: &conVal{&core.Array{Info: info}, e.evalAll(x.Elems, c, b)}})
	case *core.Record:
		y, vs := &core.Record{Info: c.info(x)}, []*val(nil)
		for _, f := range x.Fields {
			vs = append(vs, e.eval(f.Value, c, b))
			y.Fields = append(y.Fields, core.Field{Label: f.Label})
		}
		return e.later(b, y.Info, &val{con: &conVal{y, vs}})
	case *core.Lambda:
		return e.later(b, c.info(x), &val{lam: &closure{lam: x, c: c}})
	case *core.CaseView:
		return e.caseView(x, c, b)
	case *core.Select:
		rec := e.eval(x.Record, c, b)
		if rec.con != nil {
			return rec.con.fields[e.fieldIndex(rec.con, x.Label)]
		}
		return e.let(b, &core.Select{Info: c.info(x), Record: e.atom(b, rec), Label: x.Label, Data: x.Data})
	case *core.Update:
		rec := e.eval(x.Record, c, b)
		if rec.con != nil {
			vs := slices.Clone(rec.con.fields)
			for _, f := range x.Fields {
				vs[e.fieldIndex(rec.con, f.Label)] = e.eval(f.Value, c, b)
			}
			return e.later(b, c.info(x), &val{con: &conVal{rec.con.node, vs}})
		}
		y := &core.Update{Info: c.info(x), Record: e.atom(b, rec), Data: x.Data}
		for _, f := range x.Fields {
			y.Fields = append(y.Fields, core.Field{Label: f.Label, Value: e.atom(b, e.eval(f.Value, c, b))})
		}
		return e.let(b, y)
	case *core.BoolOp:
		if x.Op == core.Not {
			v := e.eval(x.X, c, b)
			if l, ok := v.atom.(*core.Lit); ok {
				return boolVal(x.Info, !l.Bool)
			}
			return e.let(b, &core.BoolOp{Info: c.info(x), Op: core.Not, X: e.atom(b, v)})
		}
	case *core.Handle:
		return e.let(b, e.handle(x, c))
	case *core.GoCall, *core.GoRead, *core.GoBuild:
		giveUp("Go values")
	}
	return e.inline(c.info(x), b, func(b *builder, k kont) { e.evalK(x, c, b, k) })
}

func (e *evaluator) fieldIndex(con *conVal, label string) int {
	switch n := con.node.(type) {
	case *core.Record:
		for i, f := range n.Fields {
			if f.Label == label {
				return i
			}
		}
	case *core.Construct:
		if d := e.x.data[n.Data]; d != nil {
			return d.Ctors[n.Tag].FieldIndex(label)
		}
	}
	giveUp("no field %s", label)
	return 0
}

// evalK evaluates x at the end of b and hands its value to k.
func (e *evaluator) evalK(x core.Expr, c *ctx, b *builder, k kont) {
	if b.done {
		return
	}
	e.step()
	switch x := x.(type) {
	case *core.Block:
		e.block(x, 0, c, b, k)
		return
	case *core.Construct:
		if len(x.Args) > 0 && isView(c.typ(x.Type)) {
			e.construct(x, nil, c, b, k)
			return
		}
	case *core.If:
		e.branch(x.Info, e.eval(x.Cond, c, b), b, k,
			func(b *builder) { e.evalK(x.Then, c, b, k) }, func(b *builder) { e.evalK(x.Else, c, b, k) })
		return
	case *core.BoolOp:
		if x.Op != core.Not {
			rest := func(b *builder) { e.evalK(x.Y, c, b, k) }
			fixed := func(b *builder) { k.leaf(e, boolVal(x.Info, x.Op == core.Or), b) }
			if x.Op == core.And {
				e.branch(x.Info, e.eval(x.X, c, b), b, k, rest, fixed)
			} else {
				e.branch(x.Info, e.eval(x.X, c, b), b, k, fixed, rest)
			}
			return
		}
	case *core.Match:
		e.match(x, c, b, k)
		return
	case *core.CaseSwitch:
		e.caseSwitch(x, c, b, k)
		return
	case *core.Call:
		e.call(x, c, b, k)
		return
	case *core.Perform:
		args := e.atoms(b, e.evalAll(x.Args, c, b))
		y := *x
		y.Info, y.Args, y.TypeArgs = c.info(x), args, c.typList(x.TypeArgs)
		e.result(&y, b, k)
		return
	case *core.Abort:
		v := e.eval(x.Value, c, b)
		id, ok := c.aborts[x.Handle]
		if !ok {
			giveUp("abort without its handler")
		}
		b.finish(&core.Abort{Info: core.Info{Span: x.Span, Type: b.node.Type}, Handle: id, Value: e.atom(b, v)})
		return
	}
	v := e.eval(x, c, b)
	if !b.done {
		k.leaf(e, v, b)
	}
}

// block evaluates a block from its i-th step on. When a step gives a view in
// several branches, what follows is evaluated in each.
func (e *evaluator) block(x *core.Block, i int, c *ctx, b *builder, k kont) {
	for ; i < len(x.Stmts); i++ {
		if l, ok := x.Stmts[i].(*core.Let); ok && !l.Rec && isView(c.typ(core.TypeOf(l.Value))) {
			e.evalK(l.Value, c, b, &thenK{typ: c.typ(core.TypeOf(l.Value)), then: func(v *val, b *builder) {
				w, n := e.test(l.Pat, v, c)
				if w != yes {
					giveUp("a view is matched by a binding")
				}
				e.block(x, i+1, n, b, k)
			}})
			return
		}
		c = e.stmt(x.Stmts[i], c, b)
		if b.done {
			return
		}
	}
	e.evalK(x.Result, c, b, k)
}

// construct evaluates the parts of a view, each of which can be a view that
// comes out of several branches.
func (e *evaluator) construct(x *core.Construct, vs []*val, c *ctx, b *builder, k kont) {
	if b.done {
		return
	}
	if len(vs) == len(x.Args) {
		y := *x
		y.Info, y.TypeArgs = c.info(x), c.typList(x.TypeArgs)
		k.leaf(e, e.later(b, y.Info, &val{con: &conVal{&y, vs}}), b)
		return
	}
	a := x.Args[len(vs)]
	next := func(v *val, b *builder) { e.construct(x, append(slices.Clone(vs), v), c, b, k) }
	if t := c.typ(core.TypeOf(a)); isView(t) {
		e.evalK(a, c, b, &thenK{typ: t, then: next})
		return
	}
	next(e.eval(a, c, b), b)
}

// result hands on the value of a call that stays.
func (e *evaluator) result(x core.Expr, b *builder, k kont) {
	var targs []types.Type
	never := false
	switch x := x.(type) {
	case *core.Call:
		fn := x.Fn
		if app, ok := fn.(*core.DictApp); ok {
			fn = app.Fn
		}
		if g, ok := fn.(*core.Global); ok {
			targs, never = slices.Clone(g.TypeArgs), neverReturns(g) >= 0
			if never {
				targs[neverReturns(g)] = types.Unit
			}
		}
	case *core.Perform:
		targs, never = slices.Clone(x.TypeArgs), e.x.neverPerform(x) >= 0
		if never {
			targs[e.x.neverPerform(x)] = types.Unit
		}
	}
	e.noView(targs)
	if never {
		b.finish(e.retype(x, b.node.Type))
		return
	}
	e.noView([]types.Type{core.TypeOf(x)})
	k.leaf(e, e.let(b, x), b)
}

func (e *evaluator) noView(ts []types.Type) {
	if anyView(ts) {
		giveUp("a view is given to code that is not known")
	}
}

func (e *evaluator) branch(at core.Info, cond *val, b *builder, k kont, then, els func(b *builder)) {
	if b.done {
		return
	}
	if l, ok := cond.atom.(*core.Lit); ok {
		if l.Bool {
			then(b)
		} else {
			els(b)
		}
		return
	}
	info := core.Info{Span: at.Span, Type: b.node.Type}
	tb, eb := newBuilder(info), newBuilder(info)
	b.finish(&core.If{Info: info, Cond: e.atom(b, cond), Then: tb.node, Else: eb.node})
	then(tb)
	els(eb)
}

func (e *evaluator) stmt(s core.Stmt, c *ctx, b *builder) *ctx {
	switch s := s.(type) {
	case *core.Do:
		v := e.eval(s.X, c, b)
		_ = v
	case *core.Let:
		if s.Rec {
			// A function that calls itself stays one.
			pv := s.Pat.(*core.PVar)
			v := e.fresh(pv.Var.Name, c.typ(pv.Var.Type))
			c = c.with(pv.Var, localVal(v))
			b.add(&core.Let{Span: s.Span, Pat: &core.PVar{Info: core.Info{Span: pv.Span, Type: v.Type}, Var: v}, Value: e.lambda(&closure{lam: s.Value.(*core.Lambda), c: c}), Rec: true})
			return c
		}
		v := e.eval(s.Value, c, b)
		if b.done {
			return c
		}
		if w, n := e.test(s.Pat, v, c); w == yes {
			return n
		}
		n, pat := e.pattern(s.Pat, c)
		b.add(&core.Let{Span: s.Span, Pat: pat, Value: e.atom(b, v)})
		return n
	}
	return c
}

func (e *evaluator) handle(x *core.Handle, c *ctx) core.Expr {
	e.x.handles++
	info := c.info(x)
	y := &core.Handle{Info: info, ID: e.x.handles}
	body := func(x core.Expr, c *ctx) core.Expr {
		return e.region(c.info(x), func(b *builder, k kont) { e.evalK(x, c, b, k) })
	}
	y.Body = body(x.Body, c)
	in := *c
	in.aborts = map[int]int{x.ID: y.ID}
	for k, v := range c.aborts {
		in.aborts[k] = v
	}
	for _, h := range x.Effects {
		n := &core.Handler{Effect: h.Effect, TypeArgs: c.typList(h.TypeArgs)}
		e.noView(n.TypeArgs)
		for _, cl := range h.Clauses {
			m, cc := &core.Clause{Span: cl.Span, Op: cl.Op, Index: cl.Index}, &in
			for _, p := range cl.Params {
				v := e.fresh(p.Name, c.typ(p.Type))
				m.Params, cc = append(m.Params, v), cc.with(p, localVal(v))
			}
			m.Body = body(cl.Body, cc)
			n.Clauses = append(n.Clauses, m)
		}
		y.Effects = append(y.Effects, n)
	}
	if r := x.Return; r != nil {
		v := e.fresh(r.Param.Name, c.typ(r.Param.Type))
		y.Return = &core.ReturnClause{Span: r.Span, Param: v, Body: body(r.Body, c.with(r.Param, localVal(v)))}
	}
	return y
}

// ---------------------------------------------------------------------------
// Calls

// function resolves the dictionaries of a function that is called or used as
// a value and stays.
func (e *evaluator) function(x core.Expr, c *ctx) core.Expr {
	switch x := x.(type) {
	case *core.DictApp:
		return &core.DictApp{Info: c.info(x), Fn: e.function(x.Fn, c), Dicts: e.x.dictList(x.Dicts, c)}
	case *core.Method:
		y := *x
		y.Info, y.TypeArgs, y.Dict = c.info(x), c.typList(x.TypeArgs), e.x.dict(x.Dict, c)
		e.noView(y.TypeArgs)
		e.noView([]types.Type{y.Type})
		return &y
	case *core.Global:
		y := *x
		y.Info, y.TypeArgs = c.info(x), c.typList(x.TypeArgs)
		return &y
	}
	giveUp("a function of an unknown form")
	return nil
}

func (e *evaluator) call(x *core.Call, c *ctx, b *builder, k kont) {
	fn, own := x.Fn, []core.Dict(nil)
	if app, ok := fn.(*core.DictApp); ok {
		fn, own = app.Fn, app.Dicts
	}
	switch f := fn.(type) {
	case *core.Method:
		if e.callMethod(x, f, own, c, b, k) {
			return
		}
		e.stay(x, e.function(x.Fn, c), e.evalAll(x.Args, c, b), c, b, k)
		return
	case *core.Global:
		args := e.evalAll(x.Args, c, b)
		if b.done {
			return
		}
		e.callGlobal(x, x.Fn, f, c.typList(f.TypeArgs), own, args, c, b, k)
		return
	}
	v := e.eval(fn, c, b)
	args := e.evalAll(x.Args, c, b)
	if b.done {
		return
	}
	if v.lam != nil {
		in := v.lam.c
		if v.lam.back != nil {
			k = &backK{e: e, from: v.lam.back.from, declared: v.lam.result, param: v.lam.back.param, k: k}
		}
		for i, p := range v.lam.lam.Params {
			in = in.with(p, args[i])
		}
		e.evalK(v.lam.lam.Body, in, b, k)
		return
	}
	if g, ok := v.atom.(*core.Global); ok {
		e.callGlobal(x, g, g, g.TypeArgs, nil, args, &ctx{module: c.module}, b, k)
		return
	}
	e.stay(x, e.atom(b, v), args, c, b, k)
}

// stay keeps a call.
func (e *evaluator) stay(x *core.Call, fn core.Expr, args []*val, c *ctx, b *builder, k kont) {
	if b.done {
		return
	}
	y := &core.Call{Info: core.Info{Span: x.Span, Type: c.typ(x.Type)}, Fn: fn, Args: e.atoms(b, args)}
	e.result(y, b, k)
}

// small is the size up to which a function is evaluated for the sake of a
// value it takes apart, such as a label, or a function it calls.
const small = 30

// callGlobal calls a function by name. One of the same module as the code
// that calls it is evaluated when it gets a view, and a small one that does not
// call itself also when it gets a value whose parts are known or a function.
func (e *evaluator) callGlobal(x *core.Call, whole core.Expr, g *core.Global, targs []types.Type, own []core.Dict, args []*val, c *ctx, b *builder, k kont) {
	into, parts := anyView(targs), false
	for _, a := range args {
		parts = parts || a.atom == nil && (a.con != nil || a.lam != nil)
	}
	if (into || parts) && g.Name.Module == c.module {
		d := e.x.def(g.Name)
		if !into && d != nil && (d.Body == nil || size(d.Body) > small || e.x.recursive(d)) {
			d = nil
		}
		if d != nil && d.Body != nil && len(d.Params) == len(args) {
			in := &ctx{types: map[*types.Var]types.Type{}, fields: e.x.m.Fields, dicts: map[*core.DictVar]core.Dict{}, module: c.module}
			for i, v := range d.Scheme.Vars {
				in.types[v] = targs[i]
			}
			for i, v := range d.Dicts {
				in.dicts[v] = e.x.dict(own[i], c)
			}
			for i, p := range d.Params {
				in = in.with(p, args[i])
			}
			e.evalK(d.Body, in, b, k)
			return
		}
	}
	e.stay(x, e.function(whole, c), args, c, b, k)
}

// callMethod evaluates a call of a method whose instance is known and is
// about views, and a few that are known for literals. It reports whether
// it did.
func (e *evaluator) callMethod(x *core.Call, m *core.Method, own []core.Dict, c *ctx, b *builder, k kont) bool {
	d := e.x.dict(m.Dict, c)
	if l, ok := d.(*core.DictKnown); ok {
		k.leaf(e, e.eval(l.Label, &ctx{}, b), b)
		return true
	}
	inst, ok := d.(*core.DictInst)
	if !ok {
		return false
	}
	if in := e.x.instance(inst); in != nil {
		args := e.evalAll(x.Args, c, b)
		if b.done {
			return true
		}
		if !e.callSelf(x, m, inst, own, args, c, b, k) {
			e.inInstance(inst, in, m.Index, c.typList(m.TypeArgs), e.x.dictList(own, c), args, b, k)
		}
		return true
	}
	if inst.ID.Class.Module != types.PreludeModule || len(x.Args) != 2 {
		return false
	}
	args := e.evalAll(x.Args, c, b)
	if b.done {
		return true
	}
	if v := e.known(inst, m.Name, args, c.info(x), b); v != nil {
		k.leaf(e, v, b)
		return true
	}
	e.stay(x, e.function(x.Fn, c), args, c, b, k)
	return true
}

// self is the instance that is being written out.
type self struct {
	in    *core.Instance
	class *types.ClassInfo
	view  *core.DictInst // the instance for its view
}

// callSelf keeps the call of a method of the instance that is being written
// out with a whole value of the type, and reports whether it did.
func (e *evaluator) callSelf(x *core.Call, m *core.Method, d *core.DictInst, own []core.Dict, args []*val, c *ctx, b *builder, k kont) bool {
	s := e.self
	if s == nil || d.ID != s.view.ID || !slices.EqualFunc(d.TypeArgs, s.view.TypeArgs, types.Equal) {
		return false
	}
	targs := c.typList(m.TypeArgs)
	declared := s.class.Methods[m.Index].Scheme.Type.(*types.Func)
	mentions := func(t types.Type) bool { return slices.Contains(types.FreeVars(t), s.class.Param) }
	isParam := func(t types.Type) bool { return types.Resolve(t) == types.Type(s.class.Param) }
	if anyView(targs) || mentions(declared.Result) && !isParam(declared.Result) {
		return false
	}
	ft := *types.Resolve(c.typ(m.Type)).(*types.Func)
	ft.Params = slices.Clone(ft.Params)
	for i, p := range declared.Params {
		if isParam(p) && args[i].whole != nil {
			ft.Params[i] = s.in.Info.Type
		} else if mentions(p) {
			return false
		}
	}
	view := ft.Result
	if isParam(declared.Result) {
		ft.Result = s.in.Info.Type
	}
	dict := &core.DictInst{ID: s.in.Info.ID, Module: e.x.m.Name, Derived: s.in.Info.Type}
	for _, v := range s.in.Info.Vars {
		dict.TypeArgs = append(dict.TypeArgs, v)
	}
	for _, v := range s.in.Context {
		dict.Args = append(dict.Args, &core.DictRef{Var: v})
	}
	info := core.Info{Span: core.SpanOf(x.Fn), Type: &ft}
	var fn core.Expr = &core.Method{Info: info, Dict: dict, Class: m.Class, Name: m.Name, Index: m.Index, TypeArgs: targs}
	if len(own) > 0 {
		fn = &core.DictApp{Info: info, Fn: fn, Dicts: e.x.dictList(own, c)}
	}
	y := &core.Call{Info: core.Info{Span: x.Span, Type: ft.Result}, Fn: fn}
	for i, a := range args {
		if isParam(declared.Params[i]) {
			y.Args = append(y.Args, a.whole)
		} else {
			y.Args = append(y.Args, e.atom(b, a))
		}
	}
	if isParam(declared.Result) {
		k.leaf(e, &val{typ: view, whole: e.let(b, y).atom}, b)
	} else {
		e.result(y, b, k)
	}
	return true
}

// known computes what the methods of the prelude's instances give for known
// values.
func (e *evaluator) known(d *core.DictInst, method string, args []*val, info core.Info, b *builder) *val {
	x, y := args[0], args[1]
	l, ok1 := x.atom.(*core.Lit)
	m, ok2 := y.atom.(*core.Lit)
	lits := ok1 && ok2 && l.Kind == m.Kind
	switch d.ID.Class {
	case types.AppendClass:
		if d.ID.Head == types.String.Name || d.ID.Head == types.Array.Name {
			return e.appended(b, info, x, y)
		}
	case types.EqClass:
		var same bool
		switch {
		case lits && l.Kind == core.LitString && d.ID.Head == types.String.Name:
			same = l.Str == m.Str
		case d.Derived != nil && x.con != nil && y.con != nil && len(x.con.fields) == 0 && len(y.con.fields) == 0:
			same = tagOf(x) == tagOf(y)
		case d.Derived != nil && x.con != nil && y.con != nil && tagOf(x) != tagOf(y):
			same = false
		default:
			return nil
		}
		switch method {
		case "eq":
			return boolVal(info, same)
		case "neq":
			return boolVal(info, !same)
		}
	case types.NumClass:
		if method == "add" && lits && l.Kind == core.LitInt && d.ID.Head == types.Int.Name && d.As == nil {
			return litVal(&core.Lit{Info: info, Kind: core.LitInt, Int: l.Int + m.Int})
		}
	}
	return nil
}

func tagOf(v *val) int {
	if n, ok := v.con.node.(*core.Construct); ok {
		return n.Tag
	}
	return 0
}

// inInstance evaluates method index of an instance with the arguments.
func (e *evaluator) inInstance(d *core.DictInst, in *core.Instance, index int, targs []types.Type, own []core.Dict, args []*val, b *builder, k kont) {
	c := e.x.within(d, in)
	mi := in.Methods[index]
	class := e.x.classIn(c.module, d.ID.Class)
	params, body := mi.Params, mi.Body
	dvars := mi.Dicts
	if mi.Default {
		// The class's own definition, for the type of the instance.
		def := e.x.dflt(d.ID.Class, mi.Name)
		if def == nil {
			giveUp("no default for %s", mi.Name)
		}
		self := core.Dict(d)
		c = &ctx{types: map[*types.Var]types.Type{def.Scheme.Vars[0]: c.typ(in.Info.Type)}, fields: e.x.m.Fields, dicts: map[*core.DictVar]core.Dict{def.Dicts[0]: self}, module: d.ID.Class.Module}
		for i, v := range def.Scheme.Vars[1:] {
			c.types[v] = targs[i]
		}
		params, body, dvars = def.Params, def.Body, def.Dicts[1:]
	} else {
		for i, v := range class.Methods[index].Scheme.Vars {
			c.types[v] = targs[i]
		}
	}
	for i, v := range dvars {
		c.dicts[v] = own[i]
	}
	for i, p := range params {
		c = c.with(p, args[i])
	}
	e.evalK(body, c, b, k)
}

// ---------------------------------------------------------------------------
// Matches

type verdict int

const (
	no verdict = iota
	yes
	maybe
)

// test matches a pattern with what is known of a value and binds its
// variables.
func (e *evaluator) test(p core.Pattern, v *val, c *ctx) (verdict, *ctx) {
	all := func(ps []core.Pattern, vs []*val) (verdict, *ctx) {
		out := yes
		for i, p := range ps {
			var w verdict
			if w, c = e.test(p, vs[i], c); w == no {
				return no, c
			} else if w == maybe {
				out = maybe
			}
		}
		return out, c
	}
	switch p := p.(type) {
	case *core.PWild:
		return yes, c
	case *core.PVar:
		return yes, c.with(p.Var, v)
	case *core.PAs:
		w, c := e.test(p.Pat, v, c)
		return w, c.with(p.Var, v)
	case *core.PLit:
		if p.Lit.Kind == core.LitUnit {
			return yes, c
		}
		l, ok := v.atom.(*core.Lit)
		if !ok {
			return maybe, c
		}
		if l.Int == p.Lit.Int && l.Str == p.Lit.Str && l.Bool == p.Lit.Bool && math.Float64bits(l.Float) == math.Float64bits(p.Lit.Float) {
			return yes, c
		}
		return no, c
	case *core.PCtor:
		if v.con == nil {
			return maybe, c
		}
		if tagOf(v) != p.Tag {
			return no, c
		}
		return all(p.Args, v.con.fields)
	case *core.PTuple:
		if v.con == nil {
			return maybe, c
		}
		return all(p.Elems, v.con.fields)
	case *core.PRecord:
		if v.con == nil {
			return maybe, c
		}
		var ps []core.Pattern
		var vs []*val
		for _, f := range p.Fields {
			ps, vs = append(ps, f.Pat), append(vs, v.con.fields[e.fieldIndex(v.con, f.Label)])
		}
		return all(ps, vs)
	case *core.PArray:
		if v.con == nil {
			return maybe, c
		}
		n := len(p.Elems)
		if len(v.con.fields) < n || !p.HasRest && len(v.con.fields) != n {
			return no, c
		}
		if p.Rest != nil {
			return maybe, c
		}
		before := n - p.After
		return all(p.Elems, append(v.con.fields[:before:before], v.con.fields[len(v.con.fields)-p.After:]...))
	case *core.POr:
		for _, a := range p.Alts {
			if w, n := e.test(a, v, c); w != no {
				return w, n
			}
		}
		return no, c
	}
	return maybe, c
}

// repeatable is the size up to which a match is repeated for every value
// that reaches it.
const repeatable = 12

func (e *evaluator) match(x *core.Match, c *ctx, b *builder, k kont) {
	st := c.typ(core.TypeOf(x.Scrutinee))
	mk := &holesK{typ: st}
	in := newBuilder(core.Info{Span: x.Span, Type: b.node.Type})
	root := in.node
	e.evalK(x.Scrutinee, c, in, mk)
	if len(mk.holes) > 1 && !isView(st) {
		// Every value goes to its arm where its variant is known, unless that
		// would repeat much.
		known := true
		for _, h := range mk.holes {
			known = known && (h.v.con != nil || isLit(h.v))
		}
		if !known || size(x)*len(mk.holes) > repeatable*4 {
			v := e.inline(core.Info{Span: x.Span, Type: st}, b, func(b *builder, k kont) { e.evalK(x.Scrutinee, c, b, k) })
			e.arms(x, 0, v, c, b, k)
			return
		}
	}
	if len(mk.holes) == 1 && mk.holes[0].b.node == root {
		for _, s := range root.Stmts {
			b.add(s)
		}
		e.arms(x, 0, mk.holes[0].v, c, b, k)
		return
	}
	b.finish(root)
	for _, h := range mk.holes {
		e.arms(x, 0, h.v, c, h.b, k)
	}
}

func isLit(v *val) bool { _, ok := v.atom.(*core.Lit); return ok }

func size(x core.Expr) int {
	n := 0
	core.Walk(x, func(core.Expr) { n++ })
	return n
}

// arms goes on with the arms of x from the i-th for the value v.
func (e *evaluator) arms(x *core.Match, i int, v *val, c *ctx, b *builder, k kont) {
	if b.done {
		return
	}
	for ; i < len(x.Arms); i++ {
		a := x.Arms[i]
		w, n := e.test(a.Pat, v, c)
		if w == no {
			continue
		}
		if w == maybe {
			break
		}
		if a.Guard == nil {
			e.evalK(a.Body, n, b, k)
			return
		}
		e.branch(core.Info{Span: core.SpanOf(a.Guard)}, e.eval(a.Guard, n, b), b, k,
			func(b *builder) { e.evalK(a.Body, n, b, k) }, func(b *builder) { e.arms(x, i+1, v, c, b, k) })
		return
	}
	info := core.Info{Span: x.Span, Type: b.node.Type}
	m := &core.Match{Info: info}
	var arms []*core.Arm
	for ; i < len(x.Arms); i++ {
		w, _ := e.test(x.Arms[i].Pat, v, c)
		if w != no {
			arms = append(arms, x.Arms[i])
		}
		if w == yes && x.Arms[i].Guard == nil {
			break
		}
	}
	if len(arms) == 0 {
		giveUp("no arm for a value")
	}
	sub := e.columns(arms, v, c)
	if len(sub.vals) == 1 {
		m.Scrutinee = e.atom(b, sub.vals[0])
	} else {
		t := &core.Tuple{Info: core.Info{Span: x.Span}}
		tt := &types.Tuple{}
		for _, v := range sub.vals {
			t.Elems, tt.Elems = append(t.Elems, e.atom(b, v)), append(tt.Elems, v.typ)
		}
		t.Type = tt
		m.Scrutinee = t
	}
	b.finish(m)
	for j, a := range arms {
		ac := sub.ctxs[j]
		var ps []core.Pattern
		for _, p := range sub.pats[j] {
			var q core.Pattern
			ac, q = e.pattern(p, ac)
			ps = append(ps, q)
		}
		y := &core.Arm{Span: a.Span}
		if len(ps) == 1 {
			y.Pat = ps[0]
		} else {
			y.Pat = &core.PTuple{Info: core.Info{Span: a.Span, Type: core.TypeOf(m.Scrutinee)}, Elems: ps}
		}
		if a.Guard != nil {
			y.Guard = e.region(core.Info{Span: core.SpanOf(a.Guard), Type: types.Bool}, func(b *builder, k kont) { e.evalK(a.Guard, ac, b, k) })
		}
		ab := newBuilder(info)
		y.Body = ab.node
		m.Arms = append(m.Arms, y)
		e.evalK(a.Body, ac, ab, k)
	}
}

// split is a match on several values at once.
type split struct {
	vals []*val
	pats [][]core.Pattern // per arm
	ctxs []*ctx           // per arm
}

// columns takes a known tuple apart and leaves out the elements that every
// arm accepts.
func (e *evaluator) columns(arms []*core.Arm, v *val, c *ctx) *split {
	out := &split{vals: []*val{v}}
	for _, a := range arms {
		out.pats, out.ctxs = append(out.pats, []core.Pattern{a.Pat}), append(out.ctxs, c)
	}
	if v.con == nil {
		return out
	}
	if _, ok := v.con.node.(*core.Tuple); !ok {
		return out
	}
	for _, a := range arms {
		switch a.Pat.(type) {
		case *core.PTuple, *core.PWild:
		default:
			return out
		}
	}
	wide := &split{pats: make([][]core.Pattern, len(arms)), ctxs: slices.Clone(out.ctxs)}
	for j, f := range v.con.fields {
		col := make([]core.Pattern, len(arms))
		same := true
		ctxs := slices.Clone(wide.ctxs)
		for i, a := range arms {
			t, ok := a.Pat.(*core.PTuple)
			if !ok {
				col[i] = &core.PWild{Info: core.Info{Span: a.Span, Type: f.typ}}
				continue
			}
			col[i] = t.Elems[j]
			var w verdict
			w, ctxs[i] = e.test(t.Elems[j], f, ctxs[i])
			same = same && w == yes
		}
		if same {
			wide.ctxs = ctxs
			continue
		}
		wide.vals = append(wide.vals, f)
		for i := range arms {
			wide.pats[i] = append(wide.pats[i], col[i])
		}
	}
	if len(wide.vals) == 0 {
		return out
	}
	return wide
}

// pattern copies a pattern with variables of its own.
func (e *evaluator) pattern(p core.Pattern, c *ctx) (*ctx, core.Pattern) {
	bind := func(v *core.Var) *core.Var {
		if v == nil {
			return nil
		}
		if have := bound(c.env, v); have != nil {
			return have // bound by an alternative before
		}
		n := e.fresh(v.Name, c.typ(v.Type))
		c = c.with(v, localVal(n))
		return n
	}
	var copy func(p core.Pattern) core.Pattern
	list := func(ps []core.Pattern) []core.Pattern {
		out := make([]core.Pattern, len(ps))
		for i, p := range ps {
			out[i] = copy(p)
		}
		return out
	}
	copy = func(p core.Pattern) core.Pattern {
		info := core.Info{Span: core.SpanOf(p), Type: c.typ(core.TypeOf(p))}
		switch p := p.(type) {
		case *core.PWild:
			return &core.PWild{Info: info}
		case *core.PVar:
			return &core.PVar{Info: info, Var: bind(p.Var)}
		case *core.PLit:
			lit := *p.Lit
			lit.Type = info.Type
			return &core.PLit{Info: info, Lit: &lit}
		case *core.PCtor:
			y := *p
			y.Info, y.Args, y.TypeArgs = info, list(p.Args), c.typList(p.TypeArgs)
			return &y
		case *core.PTuple:
			return &core.PTuple{Info: info, Elems: list(p.Elems)}
		case *core.PRecord:
			y := &core.PRecord{Info: info}
			for _, f := range p.Fields {
				y.Fields = append(y.Fields, core.PField{Label: f.Label, Pat: copy(f.Pat)})
			}
			return y
		case *core.PAs:
			v := bind(p.Var)
			return &core.PAs{Info: info, Var: v, Pat: copy(p.Pat)}
		case *core.POr:
			return &core.POr{Info: info, Alts: list(p.Alts)}
		case *core.PArray:
			return &core.PArray{Info: info, Elems: list(p.Elems), HasRest: p.HasRest, After: p.After, Rest: bind(p.Rest)}
		}
		giveUp("a pattern of an unknown form")
		return nil
	}
	q := copy(p)
	return c, q
}

// bound returns the residual variable that a pattern already bound for v.
func bound(env *venv, v *core.Var) *core.Var {
	for ; env != nil; env = env.up {
		if env.v == v {
			if l, ok := env.val.atom.(*core.Local); ok {
				return l.Var
			}
		}
	}
	return nil
}

// caseView is the view of one variant (core.CaseView).
func (e *evaluator) caseView(x *core.CaseView, c *ctx, b *builder) *val {
	fields := e.eval(x.Fields, c, b)
	return e.x.caseVal(c.typ(x.Type), x.Index, fields)
}

func (e *evaluator) caseSwitch(x *core.CaseSwitch, c *ctx, b *builder, k kont) {
	v := e.eval(x.View, c, b)
	if v.con == nil {
		giveUp("a variant that is not known")
	}
	cases := v.con.fields[0]
	n := 0
	for {
		if cases.con == nil {
			giveUp("a variant that is not known")
		}
		if tagOf(cases) == 0 {
			break
		}
		cases = cases.con.fields[0]
		n++
	}
	a := x.Arms[n]
	e.evalK(a.Body, c.with(a.Var, cases.con.fields[0]), b, k)
}
