package opt

// Fusion (doc/typed-representation.md, R7). An array that map, filter,
// filterMap, flatMap or _build makes with a known, pure function is not made
// where it is written but remembered as a pipe: a source and the stages its
// items go through. When the only use of the array is a loop over it, the
// stages become part of that loop; at any other use the array is made where it
// was written, by one loop for all stages.
//
// Fused stages run item by item instead of one array after the other. That
// can be seen only when two of them may crash or not end, or when one does and
// something else happens in between or the loop ends early. So a pipe has at
// most one stage that is not total (total.go), and one that has such a stage is
// fused only with a total use that comes right after it.

import (
	"slices"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/types"
)

type stageKind uint8

const (
	mapStage stageKind = iota
	filterStage
	filterMapStage // change, keep, value as in Std.Array._filterMap
	flatMapStage
)

type stage struct {
	kind stageKind
	fns  []*val
	// span is that of the call that asked for the stage: a crash in a function
	// of the library is reported there.
	span diag.Span
	item types.Type // of the items that come out
}

type pipe struct {
	// The source is an array, or the numbers below count.
	items, count *val
	stages       []stage
	partial      bool // a stage is not total
	used         bool // fused with its use
	call         *core.Call
	fn           *core.Global
	args         []*val
	c            *ctx
}

func (p *pipe) source() types.Type {
	if p.count != nil {
		return types.Int
	}
	return elemOf(p.items.typ)
}

func (p *pipe) has(k stageKind) bool {
	return slices.ContainsFunc(p.stages, func(s stage) bool { return s.kind == k })
}

var stageOf = map[string]stageKind{
	"Std.Prelude._arrayMap": mapStage, "Std.Array.filter": filterStage, "Std.Array._filterMap": filterMapStage, "Std.Prelude._arrayFlatMap": flatMapStage,
}

func pureFn(v *val) bool {
	fn, ok := types.Resolve(v.typ).(*types.Func)
	if !ok {
		return false
	}
	row := canonicalRow(fn.Effects)
	return len(row.Labels) == 0 && row.Tail == nil
}

// fuse handles a call of an array native that makes, extends or uses a pipe.
func (r *reducer) fuse(x *core.Call, g *core.Global, vs []*val, c *ctx, b *builder, k kont) bool {
	name := g.Name.String()
	info := c.info(x)
	if name == "Std.Prelude._arrayFold" {
		p := vs[0].pipe
		if vs[2].lam == nil || p == nil || vs[0].atom != nil {
			return false
		}
		if p.partial && !(pureFn(vs[2]) && r.totalFn(vs[2].lam) && r.next(vs[0], b)) {
			return false
		}
		r.use(vs[0])
		r.runFold(x, g, p, vs[1], vs[2], c, b, k)
		return true
	}
	if name == "Std.Array.length" || name == "Std.Prelude._arrayLength" {
		p := vs[0].pipe
		if p == nil || vs[0].atom != nil || p.partial || p.has(filterStage) || p.has(filterMapStage) || p.has(flatMapStage) {
			return false
		}
		r.use(vs[0])
		if p.count != nil {
			k.leaf(r, c, p.count, b)
			return true
		}
		r.evalNative(x, g.Name, []types.Type{p.source()}, []*val{p.items}, c, b, k)
		return true
	}
	p := &pipe{call: x, fn: g, args: vs, c: c}
	var fns []*val
	kind, isStage := stageOf[name]
	switch {
	case isStage:
		fns = vs[1:]
	case name == "Std.Array._build":
		p.count, fns = vs[0], vs[1:]
	default:
		return false
	}
	for _, f := range fns {
		if f.lam == nil || !pureFn(f) {
			return false
		}
	}
	// What keep and value do is known: they look at the result of change.
	total := r.totalFn(fns[0].lam)
	p.partial = !total
	if isStage {
		p.items = vs[0]
		if from := vs[0].pipe; from != nil && vs[0].atom == nil && (!from.partial || total && r.next(vs[0], b)) {
			r.use(vs[0])
			p.items, p.count, p.partial = from.items, from.count, from.partial || !total
			p.stages = slices.Clone(from.stages)
		} else {
			r.atom(c, b, vs[0])
		}
	}
	p.stages = append(p.stages, stage{kind, fns, info.Span, elemOf(info.Type)})
	v := r.later(b, "t", info, &val{pipe: p})
	if p.partial {
		r.pending = append(r.pending, v)
	}
	k.leaf(r, c, v, b)
	return true
}

// use takes the only use of a pipe.
func (r *reducer) use(v *val) {
	if v.pipe.used {
		// Seen twice after all.
		r.unfused[v.pipe.call] = true
		r.again = true
	}
	v.pipe.used = true
}

// next reports whether nothing that can be seen happens between the place
// where v is made and the end of b.
func (r *reducer) next(v *val, b *builder) bool {
	t := &tidier{native: r.natives()}
	for i := len(b.node.Stmts) - 1; i >= 0; i-- {
		switch s := b.node.Stmts[i].(type) {
		case *core.Let:
			if s == v.stub {
				return true
			}
			if s.Value == nil {
				if slices.ContainsFunc(r.pending, func(p *val) bool { return p.stub == s && !p.pipe.used }) {
					return false
				}
				continue
			}
			if !t.pure(s.Value) {
				return false
			}
		case *core.Do:
			if !t.pure(s.X) {
				return false
			}
		}
	}
	return false
}

func (r *reducer) natives() map[types.QName]bool {
	if r.nativeSet == nil {
		r.nativeSet = map[types.QName]bool{}
		for q, d := range r.defs {
			if d.Native {
				r.nativeSet[q] = true
			}
		}
	}
	return r.nativeSet
}

// settlePending makes the arrays that were not used but whose making can be
// seen.
func (r *reducer) settlePending() {
	for i := 0; i < len(r.pending); i++ {
		if v := r.pending[i]; v.atom == nil && !v.pipe.used {
			r.atom(v.pipe.c, nil, v)
		}
	}
	r.pending = nil
}

// makeArray evaluates a pipe to the array, at its place.
func (r *reducer) makeArray(v *val) core.Expr {
	p := v.pipe
	if p.used {
		r.unfused[p.call] = true
		r.again = true
		return &core.Array{Info: core.Info{Span: v.stub.Span, Type: v.typ}}
	}
	c := p.c
	return r.region(core.Info{Span: v.stub.Span, Type: v.typ}, func(b *builder, k *retK) {
		if len(p.stages) == 1 && (p.count == nil || p.fn.Name.Name == "_build") {
			r.callDef(p.call, p.fn, r.defs[p.fn.Name], p.args, c, b, k)
			return
		}
		r.collect(p, elemOf(v.typ), c, b, k)
	})
}

// evalNative calls a native, or its copy in core.
func (r *reducer) evalNative(x *core.Call, q types.QName, targs []types.Type, vs []*val, c *ctx, b *builder, k kont) {
	w := &writer{r: r, at: x.Span}
	d := w.nativeDef(q)
	sub := subst(d.Scheme.Vars, targs)
	ft := canonical(types.Subst(d.Scheme.Type, sub)).(*types.Func)
	info := core.Info{Span: x.Span, Type: ft}
	g := &core.Global{Info: info, Name: d.Name, Arity: len(ft.Params), TypeArgs: targs, Scheme: d.Scheme}
	y := &core.Call{Info: core.Info{Span: x.Span, Type: ft.Result}, Fn: g}
	r.callDef(y, g, d, vs, c, b, k)
}

// loopFor writes the function that does the work of the stages for one item:
// its parameters are the first of ps, the item, and the rest of ps. last ends
// it with an item that passed all stages.
func (r *reducer) loopFor(p *pipe, c *ctx, row *types.EffectRow, acc *core.Var, more []*core.Var, last, all func(w *writer, acc, item core.Expr) core.Expr, env []*val, vars []*core.Var) *val {
	n := *c
	in := &n
	for i, v := range vars {
		in = in.with(v, env[i])
	}
	w := &writer{r: r, at: p.stages[0].span}
	fnVars := make([][]*core.Var, len(p.stages))
	for i, s := range p.stages {
		for _, f := range s.fns {
			v := r.fresh("f", f.typ)
			fnVars[i] = append(fnVars[i], v)
			in = in.with(v, f)
		}
	}
	var from func(i int, acc, x *core.Var) core.Expr
	from = func(i int, acc, x *core.Var) core.Expr {
		if i == len(p.stages) {
			w.at = p.stages[len(p.stages)-1].span
			return last(w, w.use(acc), w.use(x))
		}
		s := p.stages[i]
		fs := fnVars[i]
		w.at = s.span
		switch s.kind {
		case mapStage:
			y := w.v("item", s.item)
			set := w.let(y, w.call(w.use(fs[0]), w.use(x)))
			return w.block(from(i+1, acc, y), set)
		case filterStage:
			test := w.call(w.use(fs[0]), w.use(x))
			info := w.info(acc.Type)
			return &core.If{Info: info, Cond: test, Then: from(i+1, acc, x), Else: w.use(acc)}
		case filterMapStage:
			o := w.v("o", types.Resolve(fs[0].Type).(*types.Func).Result)
			y := w.v("item", s.item)
			set := w.let(o, w.call(w.use(fs[0]), w.use(x)))
			keep := w.call(w.use(fs[1]), w.use(o))
			take := w.let(y, w.call(w.use(fs[2]), w.use(o)))
			info := w.info(acc.Type)
			rest := from(i+1, acc, y)
			return w.block(&core.If{Info: info, Cond: keep, Then: w.block(rest, take), Else: w.use(acc)}, set)
		}
		// flatMap: a fold inside, over the array that the function returns.
		// Each of its branches goes on by itself, since a short array is known there.
		ys, y, in := w.v("items", arrayOf(s.item)), w.v("item", s.item), w.v("out", acc.Type)
		each := w.call(w.use(fs[0]), w.use(x))
		info := w.info(ys.Type)
		r.varUses[ys] = 1
		at := w.at
		var inner core.Expr
		if all != nil && i == len(p.stages)-1 {
			inner = all(w, w.use(acc), w.use(ys))
		} else {
			step := &core.Lambda{Info: w.info(&types.Func{Params: []types.Type{acc.Type, s.item}, Result: acc.Type, Effects: row}), Params: []*core.Var{in, y}}
			step.Body = from(i+1, in, y)
			w.at = at
			inner = w.fold(s.item, acc.Type, row, w.use(ys), w.use(acc), step)
		}
		r.repeat[inner] = true
		return &core.Match{Info: w.info(acc.Type), Scrutinee: each, Arms: []*core.Arm{{Span: at, Pat: &core.PVar{Info: info, Var: ys}, Body: inner}}}
	}
	x := r.fresh("item", p.source())
	lam := &core.Lambda{Info: core.Info{Span: w.at}, Params: append([]*core.Var{acc, x}, more...)}
	lam.Body = from(0, acc, x)
	ft := &types.Func{Result: acc.Type, Effects: row}
	for _, v := range lam.Params {
		ft.Params = append(ft.Params, v.Type)
	}
	lam.Type = ft
	return &val{typ: ft, lam: &closure{lam: lam, ctx: in}}
}

// fold is a call of _arrayFold.
func (w *writer) fold(item, out types.Type, row *types.EffectRow, items, initial, step core.Expr) core.Expr {
	d := w.nativeDef(preludeName("_arrayFold"))
	ft := &types.Func{Params: []types.Type{arrayOf(item), out, core.TypeOf(step)}, Result: out, Effects: row}
	return &core.Call{Info: w.info(out), Args: []core.Expr{items, initial, step}, Fn: &core.Global{
		Info: w.info(ft), Name: d.Name, Arity: 3, TypeArgs: foldArgs(d, item, out, row), Scheme: d.Scheme,
	}}
}

// foldArgs orders the type arguments of _arrayFold as its declaration does.
func foldArgs(d *core.Def, item, out types.Type, row *types.EffectRow) []types.Type {
	ft := d.Scheme.Type.(*types.Func)
	args := make([]types.Type, len(d.Scheme.Vars))
	for i, v := range d.Scheme.Vars {
		switch {
		case isRow(v.Kind):
			args[i] = row
		case types.Resolve(elemOf(ft.Params[0])) == types.Type(v):
			args[i] = item
		default:
			args[i] = out
		}
	}
	return args
}

// runFold evaluates _arrayFold over a pipe.
func (r *reducer) runFold(x *core.Call, g *core.Global, p *pipe, initial, step *val, c *ctx, b *builder, k kont) {
	sf := types.Resolve(step.typ).(*types.Func)
	row := canonicalRow(sf.Effects)
	f := r.fresh("step", step.typ)
	acc := r.fresh("out", sf.Result)
	span := c.span(x.Span)
	do := r.loopFor(p, c, row, acc, nil, func(w *writer, acc, item core.Expr) core.Expr {
		w.at = span
		return w.call(w.use(f), acc, item)
	}, nil, []*val{step}, []*core.Var{f})
	if p.count != nil {
		r.evalNative(x, preludeName("_countFold"), []types.Type{sf.Result, row}, []*val{p.count, initial, do}, c, b, k)
		return
	}
	d := r.defs[g.Name]
	r.evalNative(x, g.Name, foldArgs(d, p.source(), sf.Result, row), []*val{p.items, initial, do}, c, b, k)
}

// collect evaluates a pipe of several stages to an array.
func (r *reducer) collect(p *pipe, item types.Type, c *ctx, b *builder, k kont) {
	pure := types.PureRow()
	x := *p.call
	x.Span = c.span(x.Span)
	from := p.source()
	if !p.has(filterStage) && !p.has(filterMapStage) && !p.has(flatMapStage) {
		// One function after the other.
		v, w := r.fresh("item", from), &writer{r: r}
		in := c
		cur := core.Expr(nil)
		for i, s := range p.stages {
			w.at = s.span
			if i == 0 {
				cur = w.use(v)
			}
			f := r.fresh("f", s.fns[0].typ)
			in = in.with(f, s.fns[0])
			cur = w.call(w.use(f), cur)
		}
		ft := &types.Func{Params: []types.Type{from}, Result: item, Effects: pure}
		lam := &core.Lambda{Info: core.Info{Span: x.Span, Type: ft}, Params: []*core.Var{v}, Body: cur}
		f := &val{typ: ft, lam: &closure{lam: lam, ctx: in}}
		if p.count != nil {
			r.evalNative(&x, types.QName{Module: "Std.Array", Name: "_build"}, []types.Type{item}, []*val{p.count, f}, c, b, k)
			return
		}
		d := w.nativeDef(preludeName("_arrayMap"))
		mt := d.Scheme.Type.(*types.Func)
		args := make([]types.Type, len(d.Scheme.Vars))
		for i, v := range d.Scheme.Vars {
			switch {
			case isRow(v.Kind):
				args[i] = pure
			case types.Resolve(elemOf(mt.Params[0])) == types.Type(v):
				args[i] = from
			default:
				args[i] = item
			}
		}
		r.evalNative(&x, d.Name, args, []*val{p.items, f}, c, b, k)
		return
	}
	out, room := r.fresh("out", arrayOf(item)), r.fresh("room", types.Int)
	flat := p.has(flatMapStage)
	do := r.loopFor(p, c, pure, out, []*core.Var{room}, func(w *writer, acc, it core.Expr) core.Expr {
		if flat {
			return w.native("_arrayPush", item, acc, it)
		}
		return w.native("_arrayAdd", item, acc, it, w.use(room))
	}, func(w *writer, acc, items core.Expr) core.Expr { return w.native("_arrayAddAll", item, acc, items) }, nil, nil)
	name, src := "_arrayCollect", p.items
	targs := []types.Type{from, item}
	if p.count != nil {
		name, src, targs = "_countCollect", p.count, targs[1:]
	}
	r.evalNative(&x, preludeName(name), targs, []*val{src, do}, c, b, k)
}

// knownItems evaluates an array native whose array is known item by item.
func (r *reducer) knownItems(x *core.Call, g *core.Global, vs []*val, c *ctx, b *builder, k kont) bool {
	items := func(v *val) ([]*val, bool) {
		if v.con == nil {
			return nil, false
		}
		_, ok := v.con.node.(*core.Array)
		return v.con.fields, ok
	}
	w := &writer{r: r, at: c.span(x.Span)}
	switch g.Name.String() {
	case "Std.Prelude._arrayLength", "Std.Array.length":
		if xs, ok := items(vs[0]); ok {
			k.leaf(r, c, litVal(w.int(int64(len(xs))).(*core.Lit)), b)
			return true
		}
	case "Std.Prelude._arrayAddAll":
		xs, ok := items(vs[1])
		if !ok || len(xs) > 4 {
			return false
		}
		out := vs[0]
		for _, v := range xs {
			y := w.native("_arrayPush", v.typ).(*core.Call)
			r.request(preludeName("_arrayPush"))
			y.Args = []core.Expr{r.atom(c, b, out), r.atom(c, b, v)}
			out = r.let(b, y)
		}
		k.leaf(r, c, out, b)
		return true
	case "Std.Prelude._arrayFold":
		xs, ok := items(vs[0])
		if !ok || vs[2].lam == nil || len(xs) > 1 && (len(xs) > 4 || vs[2].lam.lam == nil || r.deepSize(vs[2].lam.lam.Body, inlineKnownSize)*len(xs) > inlineKnownSize) {
			return false
		}
		if len(xs) == 0 {
			k.leaf(r, c, vs[1], b)
			return true
		}
		f, acc := r.fresh("f", vs[2].typ), r.fresh("out", vs[1].typ)
		in := c.with(f, vs[2]).with(acc, vs[1])
		cur := w.use(acc)
		for _, v := range xs {
			it := r.fresh("item", v.typ)
			in = in.with(it, v)
			cur = w.call(w.use(f), cur, w.use(it))
		}
		r.evalK(cur, in, b, k)
		return true
	}
	return false
}

// deepSize is the size of x with the functions that it calls, up to a limit.
func (r *reducer) deepSize(x core.Expr, limit int) int {
	n := r.size(x)
	core.Walk(x, func(x core.Expr) {
		if g, ok := x.(*core.Global); ok && n <= limit {
			if d := r.defs[g.Name]; d != nil && d.Body != nil {
				if r.recursive[g.Name] {
					n = limit + 1
				} else {
					n += r.deepSize(d.Body, limit-n)
				}
			}
		}
	})
	return n
}

// countUses counts the uses of the variables that code binds. A use inside a
// function or an arm counts as several, since that may run more than once.
func (r *reducer) countUses(params []*core.Var, x core.Expr) {
	if x == nil {
		return
	}
	at := map[*core.Var]int{}
	var visit func(x core.Expr, depth int)
	bind := func(depth int, vs ...*core.Var) {
		for _, v := range vs {
			at[v] = depth
		}
	}
	pat := func(p core.Pattern, depth int) {
		core.EachPattern(p, func(p core.Pattern) {
			if v := core.BoundVar(p); v != nil {
				bind(depth, v)
			}
		})
	}
	visit = func(x core.Expr, depth int) {
		switch x := x.(type) {
		case *core.Local:
			r.varUses[x.Var]++
			if at[x.Var] != depth {
				r.varUses[x.Var]++
			}
			return
		case *core.Lambda:
			bind(depth+1, x.Params...)
			visit(x.Body, depth+1)
			return
		case *core.Block:
			for _, s := range x.Stmts {
				if l, ok := s.(*core.Let); ok {
					pat(l.Pat, depth)
				}
			}
		case *core.Match:
			for _, a := range x.Arms {
				pat(a.Pat, depth)
			}
		case *core.Handle:
			visit(x.Body, depth)
			for _, h := range x.Effects {
				for _, cl := range h.Clauses {
					bind(depth+1, cl.Params...)
					visit(cl.Body, depth+1)
				}
			}
			if x.Return != nil {
				bind(depth, x.Return.Param)
				visit(x.Return.Body, depth)
			}
			return
		}
		core.Children(x, func(x core.Expr) { visit(x, depth) })
	}
	bind(0, params...)
	visit(x, 0)
}
