package opt

// Reduction (doc/typed-representation.md, sections 6 and 8). The program is
// evaluated as far as it is known, and what remains is the new program:
//
//   - functions given as arguments and handlers are followed to where they are
//     called: a function that gets some has a copy for them, with what they
//     capture as further parameters (outline.go). An operation of a known handler
//     is the code of its arm, and abort leaves a Catch, or returns when it is in
//     a function called from there;
//   - small functions are inlined, and library functions into the location of
//     the call;
//   - a match on a known variant is the arm.
//
// The order of evaluation stays: every step that is not a variable or literal
// is bound by a let of its own, where it was. Go puts them back together.
//
// A handler cannot be followed into a function that is not known: a value from
// a data structure, a Go callback. When the reducer comes to such a place it
// notes that the match handles as in a development build, and begins again.

import (
	"maps"
	"slices"

	"kelp/internal/core"
	"kelp/internal/scc"
	"kelp/internal/types"
)

type reducer struct {
	ids  *supply
	in   *core.Module
	out  *core.Module
	defs map[types.QName]*core.Def
	made map[string]*core.Def
	// dynamic are the handling matches that stay as they are.
	dynamic map[*core.Handle]bool
	// asNative are the natives with a copy in core (library.go) that stay
	// natives because the handler in it cannot be followed; written has the
	// native of each such handler.
	asNative map[string]bool
	written  map[*core.Handle]string
	again    bool
	// For cells.go: the copy of runState that each _cellNew of the library is in,
	// and those that made the cells of the result.
	cellsOf  map[*core.Call]string
	cellFrom map[*core.Var]string
	tasks    *bool // see hasTasks

	effects   map[types.QName]*types.EffectInfo
	recursive map[types.QName]bool
	uses      map[types.QName]int
	copies    map[types.QName]int
	numbers   map[any]int // of source nodes, in keys
	sizes     map[core.Expr]int
	free      map[core.Expr][]*core.Var
	onlyCalls map[callKey]bool
	exits     map[int]*types.DataInfo
	library   map[string]*core.Def
	budget    int
	narrow    bool // see reduce
	changing  *changing
	largest   int // of a function that others are inlined into

	// For fusion: the calls whose arrays are made after all, the pipes with a
	// stage that is not total, how often the source uses a variable, and arms
	// that are repeated for every value that reaches them.
	unfused   map[*core.Call]bool
	pending   []*val
	varUses   map[*core.Var]int
	repeat    map[core.Expr]bool
	totals    map[totalKey]bool
	nativeSet map[types.QName]bool
}

// reduce returns the reduced program and the numbers it left. m is not
// changed.
func reduce(m *core.Module) (*core.Module, *supply) {
	dynamic, asNative, unfused := map[*core.Handle]bool{}, map[string]bool{}, map[*core.Call]bool{}
	ids := &supply{vars: 1 << 20, handles: 1 << 20} // apart from those of m
	numbers := map[any]int{}                        // the same every time, for asNative
	narrow, steps, largest := false, 200000+2000*len(m.Defs), maxFunction
	if !m.Whole {
		steps, largest = moduleSteps(m), maxFunction
	}
	change := newChanging(m.ForeignData, m.Data)
	for rounds := 0; ; rounds++ {
		r := &reducer{
			changing: change,
			ids:      ids, in: m, defs: map[types.QName]*core.Def{}, made: map[string]*core.Def{}, dynamic: dynamic,
			asNative: asNative, written: map[*core.Handle]string{}, cellsOf: map[*core.Call]string{}, cellFrom: map[*core.Var]string{},
			effects: map[types.QName]*types.EffectInfo{}, recursive: map[types.QName]bool{}, uses: map[types.QName]int{},
			copies: map[types.QName]int{}, numbers: numbers, sizes: map[core.Expr]int{}, free: map[core.Expr][]*core.Var{},
			onlyCalls: map[callKey]bool{}, exits: map[int]*types.DataInfo{}, library: map[string]*core.Def{}, budget: steps, narrow: narrow, largest: largest,
			unfused: unfused, varUses: map[*core.Var]int{}, repeat: map[core.Expr]bool{}, totals: map[totalKey]bool{},
			out: &core.Module{
				Name: m.Name, Whole: m.Whole, Optimized: m.Optimized, File: m.File, Imports: m.Imports, Fields: m.Fields, Effects: m.Effects, Tests: m.Tests, Benches: m.Benches,
				ForeignData: m.ForeignData, ForeignEffects: m.ForeignEffects, ForeignClasses: m.ForeignClasses,
			},
		}
		before := len(dynamic) + len(asNative) + len(unfused)
		large := r.try()
		if r.again && len(dynamic)+len(asNative)+len(unfused) > before {
			continue
		}
		if large && !m.Whole && !narrow {
			// Followed into its own code and small functions only, the module stays
			// near its size. The rest is called in the modules that have it.
			narrow = true
			steps *= 5
			largest = maxFunctionNarrow
			clear(dynamic)
			clear(asNative)
			clear(unfused)
			continue
		}
		if large || r.again || rounds > 100 {
			return m, ids // correct, and as fast as specialization made it
		}
		if shared := r.sharedCells(); len(shared) > 0 {
			for key := range shared {
				if key == "" || asNative[key] {
					fail("a cell without its State")
				}
				asNative[key] = true
			}
			continue
		}
		tidy(r.out)
		return r.out, ids
	}
}

// tooLarge ends a reduction whose result grows without end.
type tooLarge struct{}

// try runs the reducer and reports whether the result became too large.
func (r *reducer) try() (large bool) {
	defer func() {
		if x := recover(); x != nil {
			if _, ok := x.(tooLarge); !ok {
				panic(x)
			}
			large = true
		}
	}()
	r.run()
	return false
}

func (r *reducer) run() {
	for _, d := range r.in.Defs {
		r.defs[d.Name] = d
	}
	for _, c := range r.in.Classes {
		for _, d := range c.Defaults {
			r.defs[d.Name] = d
		}
	}
	for _, es := range [][]*types.EffectInfo{r.in.ForeignEffects, r.in.Effects} {
		for _, e := range es {
			r.effects[e.Name] = e
		}
	}
	r.findRecursive()
	if r.narrow {
		for _, d := range r.in.Defs {
			if away(r.home(), d.Name) && !d.Native && r.size(d.Body) > inlineSize && !r.changing.function(d) {
				r.defs[d.Name] = &core.Def{Name: d.Name, Scheme: d.Scheme, Native: true, Elsewhere: true}
			}
		}
	}
	for _, d := range r.in.Defs {
		r.countUses(d.Params, d.Body)
	}
	// Code that is still polymorphic stays as it is.
	kept := func(x core.Expr) {
		core.Walk(x, func(x core.Expr) {
			if g, ok := x.(*core.Global); ok {
				r.request(g.Name)
			}
		})
	}
	r.out.Classes, r.out.Instances = r.in.Classes, r.in.Instances
	for _, c := range r.in.Classes {
		for _, d := range c.Defaults {
			kept(d.Body)
		}
	}
	for _, in := range r.in.Instances {
		for _, m := range in.Methods {
			kept(m.Body)
		}
		if in.Derived != nil {
			kept(in.Derived.To)
			kept(in.Derived.From)
		}
	}
	for _, q := range r.in.Roots {
		r.request(q)
	}
	for _, b := range r.in.Benches {
		r.request(b.Def)
	}
	for _, t := range r.in.Tests {
		r.request(t.Def)
	}
	r.settlePending()
	r.out.Roots = r.in.Roots
	r.out.Data = append(r.out.Data, r.in.Data...)
	for _, n := range slices.Sorted(maps.Keys(r.exits)) {
		r.out.Data = append(r.out.Data, r.exits[n])
	}
}

func (r *reducer) findRecursive() {
	index := map[types.QName]int{}
	for i, d := range r.in.Defs {
		index[d.Name] = i
	}
	g := scc.New(len(r.in.Defs))
	for i, d := range r.in.Defs {
		if d.Body == nil {
			continue
		}
		core.Walk(d.Body, func(x core.Expr) {
			if x, ok := x.(*core.Global); ok {
				r.uses[x.Name]++
				if j, ok := index[x.Name]; ok {
					g.Add(i, j, 0)
				}
			}
		})
	}
	comp := g.Components()
	for i, d := range r.in.Defs {
		r.recursive[d.Name] = g.Cyclic(i, comp)
	}
}

// request makes sure that the program has the definition q itself.
func (r *reducer) request(q types.QName) {
	d := r.defs[q]
	if away(r.home(), q) && (d == nil || !d.Native || d.Elsewhere) {
		if d != nil {
			r.made[q.String()] = d
		}
		return // its package has it
	}
	if d == nil {
		fail("no definition of %s", q)
	}
	if r.made[q.String()] != nil {
		return
	}
	n := *d
	r.made[q.String()] = &n
	r.out.Defs = append(r.out.Defs, &n)
	if d.Native {
		return
	}
	if len(d.Scheme.Vars) > 0 || len(d.Dicts) > 0 {
		core.Walk(d.Body, func(x core.Expr) {
			if g, ok := x.(*core.Global); ok {
				r.request(g.Name)
			}
		})
		return
	}
	c := &ctx{fn: &fnState{}, ev: map[string]*evid{}, scope: map[string][]int{}}
	result := d.Scheme.Type
	if fn, ok := types.Resolve(d.Scheme.Type).(*types.Func); ok {
		result = fn.Result
		r.openRow(c, labelsOf(fn))
	}
	c, n.Params = r.params(c, d.Params)
	n.Body = r.region(core.Info{Span: core.SpanOf(d.Body), Type: result}, func(b *builder, k *retK) {
		k.fn = c.fn
		r.evalK(d.Body, c, b, k)
	})
}

// openRow gives residual code handlers of its own for the labels, in front of
// those it has. Of equal labels the first is the nearest.
func (r *reducer) openRow(c *ctx, labels []types.Type) {
	for _, l := range slices.Backward(labels) {
		r.ids.handles++
		k := typeKey(l)
		c.ev[k] = &evid{label: l, dyn: r.ids.handles, next: c.ev[k]}
		c.scope[k] = append([]int{r.ids.handles}, c.scope[k]...)
	}
}

// params makes variables of the residual program for parameters.
func (r *reducer) params(c *ctx, ps []*core.Var) (*ctx, []*core.Var) {
	out := make([]*core.Var, len(ps))
	for i, p := range ps {
		out[i] = r.fresh(p.Name, c.typ(p.Type))
		c = c.with(p, localVal(out[i]))
	}
	return c, out
}

func (r *reducer) fresh(name string, t types.Type) *core.Var {
	r.ids.vars++
	return &core.Var{Name: name, ID: r.ids.vars, Type: t}
}

func localVal(v *core.Var) *val {
	return &val{typ: v.Type, atom: &core.Local{Info: core.Info{Type: v.Type}, Var: v}}
}

func litVal(l *core.Lit) *val { return &val{typ: l.Type, atom: l} }

// let binds x, whatever it is, and returns the variable.
func (r *reducer) let(b *builder, x core.Expr) *val {
	v := r.fresh("t", core.TypeOf(x))
	info := core.Info{Span: core.SpanOf(x), Type: v.Type}
	b.add(&core.Let{Span: info.Span, Pat: &core.PVar{Info: info, Var: v}, Value: x})
	return localVal(v)
}

// later makes a value that is only built if something needs it whole.
func (r *reducer) later(b *builder, name string, info core.Info, v *val) *val {
	x := r.fresh(name, info.Type)
	v.typ = info.Type
	v.stub = &core.Let{Span: info.Span, Pat: &core.PVar{Info: info, Var: x}}
	b.add(v.stub)
	return v
}

// atom returns an expression for v that can stand anywhere after the place
// where v was made.
func (r *reducer) atom(c *ctx, b *builder, v *val) core.Expr {
	if v.atom != nil {
		switch a := v.atom.(type) {
		case *core.Local:
			n := *a
			return &n
		case *core.Lit:
			n := *a
			return &n
		case *core.Global:
			r.request(a.Name)
			n := *a
			return &n
		}
		return v.atom
	}
	if v.stub == nil {
		// A value that came with a copy of a function: built here, and again
		// where it is needed next, which this place may not come before.
		n := *v
		return r.atom(c, b, r.later(b, "t", core.Info{Span: b.node.Span, Type: v.typ}, &n))
	}
	pv := v.stub.Pat.(*core.PVar)
	v.atom = &core.Local{Info: pv.Info, Var: pv.Var}
	switch {
	case v.con != nil:
		fs := make([]core.Expr, len(v.con.fields))
		for i, f := range v.con.fields {
			fs[i] = r.atom(c, b, f)
		}
		switch n := v.con.node.(type) {
		case *core.Construct:
			y := *n
			y.Args = fs
			v.stub.Value = &y
		case *core.Tuple:
			v.stub.Value = &core.Tuple{Info: n.Info, Elems: fs}
		case *core.Array:
			v.stub.Value = &core.Array{Info: n.Info, Elems: fs}
		case *core.Record:
			y := &core.Record{Info: n.Info}
			for i, f := range n.Fields {
				y.Fields = append(y.Fields, core.Field{Label: f.Label, Value: fs[i]})
			}
			v.stub.Value = y
		}
	case v.lam != nil:
		v.stub.Rec = v.lam.rec != nil
		v.stub.Value = r.lambda(v.lam, pv.Var)
	case v.pipe != nil:
		v.stub.Value = r.makeArray(v)
	default:
		fail("a value that is not known")
	}
	n := *v.atom.(*core.Local)
	return &n
}

// lambda is the function of the residual program for a known one.
func (r *reducer) lambda(f *closure, self *core.Var) core.Expr {
	c := *f.ctx
	t := c.typ(f.lam.Type).(*types.Func)
	c.fn, c.ev, c.scope = &fnState{}, map[string]*evid{}, map[string][]int{}
	r.openRow(&c, labelsOf(t))
	in := &c
	if f.rec != nil {
		in = in.with(f.rec, localVal(self))
	}
	y := &core.Lambda{Info: core.Info{Span: c.span(f.lam.Span), Type: t}}
	in, y.Params = r.params(in, f.lam.Params)
	y.Body = r.region(core.Info{Span: c.span(core.SpanOf(f.lam.Body)), Type: t.Result}, func(b *builder, k *retK) { r.evalK(f.lam.Body, in, b, k) })
	return y
}

// ---------------------------------------------------------------------------
// Continuations

// kont is what happens to the value of an expression at the end of a block.
type kont interface {
	// out is the type of what comes of it.
	out() types.Type
	// leaf ends b with the value v.
	leaf(r *reducer, c *ctx, v *val, b *builder)
}

type hole struct {
	v *val
	b *builder
	c *ctx
}

// retK makes the value that of the block.
type retK struct {
	typ types.Type
	// fn is set for the end of a function, which may be one that returns an
	// exit type.
	fn     *fnState
	leaves []hole
	// more is set when values also come from a match that handles as in a
	// development build.
	more bool
}

func (k *retK) out() types.Type { return k.typ }

func (k *retK) leaf(r *reducer, c *ctx, v *val, b *builder) {
	if b.done {
		return
	}
	k.leaves = append(k.leaves, hole{v, b, c})
	// Nothing more goes to b until region decides what to do with it.
}

func (k *retK) close(r *reducer) {
	for _, h := range k.leaves {
		x := r.atom(h.c, h.b, h.v)
		if k.fn != nil && len(k.fn.conv) > 0 {
			x = r.exitValue(k.fn, 0, x)
		}
		h.b.finish(x)
	}
	k.leaves = nil
}

// convK makes the value the one a function returns for the known handler with
// the number i in its convention.
type convK struct {
	fn *fnState
	i  int
}

func (k *convK) out() types.Type { return k.fn.exits }

func (k *convK) leaf(r *reducer, c *ctx, v *val, b *builder) {
	b.finish(r.exitValue(k.fn, k.i+1, r.atom(c, b, v)))
}

// matchK takes the value apart. Its arms are evaluated when all values that
// reach them are known (reducer.match).
type matchK struct {
	typ   types.Type
	holes []hole
}

func (k *matchK) out() types.Type { return k.typ }
func (k *matchK) leaf(r *reducer, c *ctx, v *val, b *builder) {
	if !b.done {
		k.holes = append(k.holes, hole{v, b, c})
	}
}

// region evaluates a block on its own.
func (r *reducer) region(info core.Info, eval func(b *builder, k *retK)) core.Expr {
	b, k := newBuilder(info), &retK{typ: info.Type}
	eval(b, k)
	k.close(r)
	return b.node
}

// inline evaluates to a value in b, with a block of its own only when the
// value comes out of several branches.
func (r *reducer) inline(info core.Info, b *builder, eval func(b *builder, k *retK)) *val {
	in, k := newBuilder(info), &retK{typ: info.Type}
	in.done = b.done
	eval(in, k)
	if len(k.leaves) == 1 && !k.more {
		// One value, at the end of blocks that follow each other.
		var chain []*builder
		for n := k.leaves[0].b; n != nil; n = n.tail {
			chain = append(chain, n)
		}
		if chain[len(chain)-1] == in {
			for i := len(chain) - 1; i >= 0; i-- {
				for _, s := range chain[i].node.Stmts {
					b.add(s)
				}
			}
			return k.leaves[0].v
		}
	}
	never := len(k.leaves) == 0 && !k.more
	k.close(r)
	if never {
		for _, s := range in.node.Stmts {
			b.add(s)
		}
		if in.node.Result != nil {
			b.leave(in.node.Result)
		}
		return &val{typ: info.Type, atom: &core.Local{Info: info, Var: r.fresh("never", info.Type)}}
	}
	return r.let(b, in.node)
}

// ---------------------------------------------------------------------------
// Evaluation

func (r *reducer) evalAll(xs []core.Expr, c *ctx, b *builder) []*val {
	out := make([]*val, len(xs))
	for i, x := range xs {
		out[i] = r.eval(x, c, b)
	}
	return out
}

// evalParts evaluates what a new value holds. Arrays are made, since the
// value may be taken apart several times.
func (r *reducer) evalParts(xs []core.Expr, c *ctx, b *builder) []*val {
	vs := r.evalAll(xs, c, b)
	for _, v := range vs {
		if v.pipe != nil {
			r.atom(c, b, v)
		}
	}
	return vs
}

func (r *reducer) atoms(c *ctx, b *builder, vs []*val) []core.Expr {
	if vs == nil {
		return nil
	}
	out := make([]core.Expr, len(vs))
	for i, v := range vs {
		out[i] = r.atom(c, b, v)
	}
	return out
}

// eval evaluates x to a value; what has to run is added to b.
func (r *reducer) eval(x core.Expr, c *ctx, b *builder) *val {
	info := c.info(x)
	switch x := x.(type) {
	case *core.Lit:
		y := *x
		y.Info = info
		return litVal(&y)
	case *core.Local:
		v := c.env.get(x.Var)
		if v == nil {
			fail("the variable %s/%d has no value", x.Var.Name, x.Var.ID)
		}
		if v.pipe != nil && r.varUses[x.Var] != 1 {
			r.atom(c, b, v) // for all its uses
		}
		return v
	case *core.Global:
		y := *x
		y.Info, y.TypeArgs = info, c.typList(x.TypeArgs)
		if x.Arity >= 0 {
			return &val{typ: info.Type, atom: &y, lam: &closure{global: &y}}
		}
		r.request(x.Name)
		return r.let(b, &y)
	case *core.DictApp, *core.Method:
		return r.let(b, r.dictFn(x, c))
	case *core.GoCall:
		if r.catches(x, c) != nil {
			break
		}
		if x.Obj.Func != nil && x.Obj.Func.Error {
			r.atHand(c, goFailure)
		}
		vs := r.goArgs(x, c, b)
		return r.let(b, r.goNode(x, info, c, b, vs))
	case *core.GoBuild:
		cl := newCloner(r.ids)
		cl.types, cl.span = c.types, c.span
		y := cl.goBuild(x)
		if x.Base != nil {
			v := r.eval(x.Base, c, b)
			r.givenToGo(c, v.typ)
			y.Base = r.atom(c, b, v)
		}
		for i, f := range x.Fields {
			v := r.eval(f.Value, c, b)
			r.givenToGo(c, v.typ)
			y.Fields[i].Value = r.atom(c, b, v)
		}
		return r.let(b, y)
	case *core.GoRead:
		y := &core.GoRead{Info: info, Obj: goObject(x.Obj, c), Optional: x.Optional}
		if x.Recv != nil {
			y.Recv = r.atom(c, b, r.eval(x.Recv, c, b))
		}
		return r.let(b, y)
	case *core.Construct:
		y := *x
		y.Info, y.TypeArgs = info, c.typList(x.TypeArgs)
		return r.later(b, "t", info, &val{con: &conVal{node: &y, fields: r.evalParts(x.Args, c, b)}})
	case *core.Tuple:
		return r.later(b, "t", info, &val{con: &conVal{node: &core.Tuple{Info: info}, fields: r.evalParts(x.Elems, c, b)}})
	case *core.Record:
		y, vs := &core.Record{Info: info}, []*val(nil)
		for _, f := range x.Fields {
			vs = append(vs, r.evalParts([]core.Expr{f.Value}, c, b)...)
			y.Fields = append(y.Fields, core.Field{Label: f.Label})
		}
		return r.later(b, "t", info, &val{con: &conVal{node: y, fields: vs}})
	case *core.Array:
		return r.later(b, "t", info, &val{con: &conVal{node: &core.Array{Info: info}, fields: r.evalParts(x.Elems, c, b)}})
	case *core.Lambda:
		return r.later(b, "f", info, &val{lam: &closure{lam: x, ctx: c}})
	case *core.Select:
		rec := r.eval(x.Record, c, b)
		for rec.set != nil && rec.set[x.Label] == nil {
			rec = rec.from
		}
		if f := rec.set[x.Label]; f != nil {
			return f
		}
		if f := r.fieldOf(rec, x.Label); f != nil {
			return f
		}
		return r.let(b, &core.Select{Info: info, Record: r.atom(c, b, rec), Label: x.Label, Data: x.Data})
	case *core.Update:
		rec := r.eval(x.Record, c, b)
		if rec.con != nil {
			vs := append([]*val(nil), rec.con.fields...)
			for _, f := range x.Fields {
				vs[r.fieldIndex(rec.con, f.Label)] = r.evalParts([]core.Expr{f.Value}, c, b)[0]
			}
			return r.later(b, "t", info, &val{con: &conVal{node: rec.con.node, fields: vs}})
		}
		y, set := &core.Update{Info: info, Record: r.atom(c, b, rec), Data: x.Data}, map[string]*val{}
		for _, f := range x.Fields {
			v := r.eval(f.Value, c, b)
			y.Fields = append(y.Fields, core.Field{Label: f.Label, Value: r.atom(c, b, v)})
			set[f.Label] = v
		}
		v := r.let(b, y)
		v.from, v.set = rec, set
		return v
	case *core.Convert:
		v := r.eval(x.X, c, b)
		return r.let(b, &core.Convert{Info: info, X: r.atom(c, b, v)})
	case *core.Prim:
		l, rt := r.eval(x.X, c, b), r.eval(x.Y, c, b)
		return r.let(b, &core.Prim{Info: info, Op: x.Op, X: r.atom(c, b, l), Y: r.atom(c, b, rt)})
	case *core.BoolOp:
		if x.Op == core.Not {
			v := r.eval(x.X, c, b)
			if l, ok := v.atom.(*core.Lit); ok {
				return litVal(&core.Lit{Info: info, Kind: core.LitBool, Bool: !l.Bool})
			}
			return r.let(b, &core.BoolOp{Info: info, Op: core.Not, X: r.atom(c, b, v)})
		}
	}
	return r.inline(info, b, func(b *builder, k *retK) { r.evalK(x, c, b, k) })
}

func (r *reducer) fieldIndex(con *conVal, label string) int {
	switch n := con.node.(type) {
	case *core.Record:
		for i, f := range n.Fields {
			if f.Label == label {
				return i
			}
		}
	case *core.Construct:
		for _, ds := range [][]*types.DataInfo{r.in.Data, r.in.ForeignData} {
			for _, d := range ds {
				if d.Name == n.Data {
					return d.Ctors[n.Tag].FieldIndex(label)
				}
			}
		}
	}
	fail("no field %s", label)
	return 0
}

func (r *reducer) fieldOf(v *val, label string) *val {
	if v.con == nil {
		return nil
	}
	return v.con.fields[r.fieldIndex(v.con, label)]
}

func boolLit(info core.Info, v bool) *core.Lit {
	return &core.Lit{Info: core.Info{Span: info.Span, Type: types.Bool}, Kind: core.LitBool, Bool: v}
}

// evalK evaluates x at the end of b and hands its value to k.
func (r *reducer) evalK(x core.Expr, c *ctx, b *builder, k kont) {
	if b.done {
		return
	}
	c.fn.size++
	if r.budget--; r.budget < 0 {
		panic(tooLarge{})
	}
	switch x := x.(type) {
	case *core.Block:
		for _, s := range x.Stmts {
			c = r.stmt(s, c, b)
			if b.done {
				return
			}
		}
		r.evalK(x.Result, c, b, k)
	case *core.If:
		r.branch(x.Cond, x.Then, x.Else, c, b, k)
	case *core.BoolOp:
		info := c.info(x)
		switch x.Op {
		case core.And:
			r.branch(x.X, x.Y, boolLit(info, false), c, b, k)
			return
		case core.Or:
			r.branch(x.X, boolLit(info, true), x.Y, c, b, k)
			return
		}
		r.leaf(x, c, b, k)
	case *core.Match:
		arms := x.Arms
		r.match(c.info(x), arms, c, b, k, core.TypeOf(x.Scrutinee), func(b *builder, k kont) { r.evalK(x.Scrutinee, c, b, k) })
	case *core.Handle:
		r.handle(x, c, b, k)
	case *core.Call:
		r.call(x, c, b, k)
	case *core.Perform:
		r.perform(x, c, b, k)
	case *core.GoCall:
		r.goCall(x, c, b, k)
	case *core.Abort:
		r.abort(x, c, b)
	default:
		r.leaf(x, c, b, k)
	}
}

func (r *reducer) leaf(x core.Expr, c *ctx, b *builder, k kont) {
	v := r.eval(x, c, b)
	if !b.done {
		k.leaf(r, c, v, b)
	}
}

func (r *reducer) branch(cond, then, els core.Expr, c *ctx, b *builder, k kont) {
	v := r.eval(cond, c, b)
	if b.done {
		return
	}
	if l, ok := v.atom.(*core.Lit); ok {
		if l.Bool {
			r.evalK(then, c, b, k)
		} else {
			r.evalK(els, c, b, k)
		}
		return
	}
	info := core.Info{Span: c.span(core.SpanOf(cond)), Type: k.out()}
	x := r.atom(c, b, v)
	tb, eb := newBuilder(core.Info{Span: c.span(core.SpanOf(then)), Type: k.out()}), newBuilder(core.Info{Span: c.span(core.SpanOf(els)), Type: k.out()})
	b.finish(&core.If{Info: info, Cond: x, Then: tb.node, Else: eb.node})
	r.evalK(then, c, tb, k)
	r.evalK(els, c, eb, k)
}

func (r *reducer) stmt(s core.Stmt, c *ctx, b *builder) *ctx {
	switch s := s.(type) {
	case *core.Do:
		r.eval(s.X, c, b)
	case *core.Let:
		if s.Rec {
			v := s.Pat.(*core.PVar).Var
			lam := s.Value.(*core.Lambda)
			return c.with(v, r.later(b, v.Name, c.info(lam), &val{lam: &closure{lam: lam, rec: v, ctx: c}}))
		}
		v := r.eval(s.Value, c, b)
		if b.done {
			return c
		}
		if n, ok := r.bindPat(s.Pat, v, c); ok {
			return n
		}
		x := r.atom(c, b, v)
		n, pat := r.pattern(s.Pat, c)
		b.add(&core.Let{Span: c.span(s.Span), Pat: pat, Value: x})
		return n
	}
	return c
}
