package opt

// Calls and handlers in reduction: inlining, and copies of functions for the
// functions and handlers they are given.

import (
	"fmt"
	"slices"
	"strings"

	"kelp/internal/core"
	"kelp/internal/types"
)

const (
	inlineSize        = 25  // always inlined
	inlineKnownSize   = 120 // inlined where a handler or function is known
	inlineOnceSize    = 200 // inlined when there is no other use
	maxDepth          = 40  // of inlining
	maxFunction       = 4000
	maxFunctionNarrow = 60 // in a module whose handlers are not followed (reduce)
)

// target is a function that is called and known.
type target struct {
	name   types.QName // for the name of a copy
	params []*core.Var
	body   core.Expr
	typ    *types.Func
	ctx    *ctx // where it is written: empty for a top-level function
	clo    *closure
	def    *core.Def
}

// fallback gives up on a known handler: the program is reduced again with the
// match left as it is.
func (r *reducer) fallback(h *handlerVal) {
	if h == nil {
		fail("an operation without its handler")
	}
	r.again = true
	if key := r.written[h.origin]; key != "" {
		r.asNative[key] = true
		return
	}
	r.dynamic[h.origin] = true
}

// atHand requires the residual code at c to have the handler that c's
// operations of the label reach.
func (r *reducer) atHand(c *ctx, label types.Type) { r.manyAtHand(c, need{label, 1}) }

// need is how many handlers of a label some code takes, the nearest first.
type need struct {
	label types.Type
	count int
}

// needs counts the labels of a row.
func needs(row types.Type) []need {
	var out []need
	for _, l := range labelsOf(row) { // equal ones stand together
		if n := len(out); n > 0 && typeKey(out[n-1].label) == typeKey(l) {
			out[n-1].count++
			continue
		}
		out = append(out, need{l, 1})
	}
	return out
}

func (r *reducer) manyAtHand(c *ctx, n need) {
	k := typeKey(n.label)
	e, scope := c.ev[k], c.scope[k]
	missing := false
	for i := range n.count {
		switch {
		case e == nil:
			fail("no handler for %s", types.TypeString(n.label))
		case e.static != nil:
			r.fallback(e.static)
			missing = true
		case missing: // the others follow it, once it is there
		case i >= len(scope) || scope[i] != e.dyn:
			// The arm of a known handler runs where another handler of the same
			// effect is in between.
			r.fallback(c.clause)
		}
		e = e.next
	}
}

func (r *reducer) allAtHand(c *ctx, row types.Type) {
	for _, n := range needs(row) {
		r.manyAtHand(c, n)
	}
}

// ---------------------------------------------------------------------------
// Calls

func (r *reducer) call(x *core.Call, c *ctx, b *builder, k kont) {
	info := c.info(x)
	switch fn := x.Fn.(type) {
	case *core.DictApp, *core.Method:
		// Only for code that is still polymorphic at some type.
		args := r.atoms(c, b, r.evalAll(x.Args, c, b))
		r.allAtHand(c, c.typ(core.TypeOf(fn)))
		k.leaf(r, c, r.let(b, &core.Call{Info: info, Fn: r.dictFn(fn, c), Args: args, Literal: x.Literal}), b)
		return
	}
	f := r.eval(x.Fn, c, b)
	vs := r.evalAll(x.Args, c, b)
	if b.done {
		return
	}
	if f.lam == nil {
		r.allAtHand(c, f.typ)
		k.leaf(r, c, r.let(b, &core.Call{Info: info, Fn: r.atom(c, b, f), Args: r.atoms(c, b, vs)}), b)
		return
	}
	if g := f.lam.global; g != nil {
		r.callGlobal(x, g, vs, c, b, k)
		return
	}
	lam := f.lam.lam
	t := &target{
		name: types.QName{Module: r.in.Name, Name: "fn"}, params: lam.Params, body: lam.Body,
		typ: f.lam.ctx.typ(lam.Type).(*types.Func), ctx: f.lam.ctx, clo: f.lam,
	}
	if f.lam.rec != nil {
		t.name.Name = f.lam.rec.Name
	}
	if f.lam.rec == nil && c.depth < maxDepth && c.fn.size < r.largest && r.size(lam.Body) <= inlineKnownSize {
		r.inlineCall(x, t, vs, c, b, k)
		return
	}
	r.outline(x, t, vs, c, b, k)
}

// dictFn copies a function that takes dictionaries.
func (r *reducer) dictFn(x core.Expr, c *ctx) core.Expr {
	if app, ok := x.(*core.DictApp); ok {
		if g, ok := app.Fn.(*core.Global); ok {
			r.request(g.Name)
		}
	}
	cl := newCloner(r.ids)
	cl.types, cl.span = c.types, c.span
	return cl.clone(x)
}

func (r *reducer) callGlobal(x *core.Call, g *core.Global, vs []*val, c *ctx, b *builder, k kont) {
	d := r.def(g)
	if d.Native && (r.knownItems(x, g, vs, c, b, k) || !r.unfused[x] && r.fuse(x, g, vs, c, b, k)) {
		return
	}
	r.callDef(x, g, d, vs, c, b, k)
}

// callDef calls a definition, or its copy in core.
func (r *reducer) callDef(x *core.Call, g *core.Global, d *core.Def, vs []*val, c *ctx, b *builder, k kont) {
	info := c.info(x)
	if d.Native && slices.ContainsFunc(vs, func(v *val) bool { return v.lam != nil }) {
		if l := r.libraryCopy(d, g.TypeArgs, x); l != nil {
			d = l
		}
	}
	if d.Native || len(d.Scheme.Vars) > 0 {
		fn := r.atom(c, b, &val{atom: g}).(*core.Global)
		r.allAtHand(c, types.Subst(d.Scheme.Type, subst(d.Scheme.Vars, g.TypeArgs)))
		y := &core.Call{Info: info, Fn: fn, Args: r.atoms(c, b, vs), Literal: x.Literal}
		if x.Literal != nil || g.Name == preludeName("unreachable") {
			y.Span = x.Span // the location is an argument
			if _, named := x.Fn.(*core.Global); !named {
				y.Span = g.Span // that of the function value
			}
		}
		if g.Name == rememberName && vs[1].lam != nil && vs[1].lam.lam != nil {
			y.Args[1] = r.lambda(vs[1].lam, nil) // where updateInPlace looks for it
		}
		v := r.let(b, y)
		if key, ok := r.cellsOf[x]; ok {
			r.cellFrom[v.atom.(*core.Local).Var] = key
		}
		k.leaf(r, c, v, b)
		return
	}
	t := &target{name: d.Name, params: d.Params, body: d.Body, typ: d.Scheme.Type.(*types.Func), ctx: &ctx{calm: !requiresAsync(d.Scheme.Type)}, def: d}
	if !r.recursive[d.Name] && c.depth < maxDepth && c.fn.size < r.largest && x.Literal == nil {
		size := r.size(d.Body)
		known := slices.ContainsFunc(vs, func(v *val) bool { return v.lam != nil || v.con != nil || v.pipe != nil && v.atom == nil })
		for _, l := range labelsOf(t.typ) {
			if e := c.ev[typeKey(l)]; e != nil && e.static != nil {
				known = true
			}
		}
		if size <= inlineSize || known && size <= inlineKnownSize || r.uses[d.Name] == 1 && size <= inlineOnceSize {
			r.inlineCall(x, t, vs, c, b, k)
			return
		}
	}
	r.outline(x, t, vs, c, b, k)
}

// inside is the context of a function called from c: its own variables, the
// handlers of its row as they are at the call, and the residual function at c.
func (r *reducer) inside(x *core.Call, t *target, c *ctx) *ctx {
	n := *t.ctx
	n.fn, n.scope, n.clause, n.depth = c.fn, c.scope, c.clause, c.depth+1
	n.calm = n.calm && !requiresAsync(t.typ)
	n.ev = map[string]*evid{}
	for _, l := range labelsOf(t.typ) {
		k := typeKey(l)
		if n.ev[k] = c.ev[k]; n.ev[k] == nil {
			fail("no handler for %s in a call of %s", types.TypeString(l), t.name)
		}
	}
	if t.clo != nil && c.ev[asyncKey] != nil {
		n.ev[asyncKey] = c.ev[asyncKey]
	}
	if t.def != nil && inLibrary(t.def.Span) {
		if s := c.span(x.Span); !inLibrary(s) {
			n.at = &s
		}
	}
	return &n
}

func (r *reducer) inlineCall(x *core.Call, t *target, vs []*val, c *ctx, b *builder, k kont) {
	n := r.inside(x, t, c)
	for i, p := range t.params {
		n = n.with(p, vs[i])
	}
	r.evalK(t.body, n, b, k)
}

// ---------------------------------------------------------------------------
// Copies for known functions and handlers

// remap makes the context of a copy: what is known moves into it, and what is
// not becomes a parameter. key identifies everything that is known.
type remap struct {
	r      *reducer
	from   *ctx
	b      *builder
	fn     *fnState
	key    strings.Builder
	params []*core.Var
	args   []core.Expr
	places map[*core.Var]int  // of residual variables among the parameters
	dyn    map[string][]*evid // handlers that the copy takes, as they are at the call, nearest first
	labels []types.Type       // theirs, in order
	given  map[string][]int   // their numbers in the copy
	hands  map[*handlerVal]*handlerVal
	outer  []*handlerVal // the handlers of fn.conv as they are at the call
	stack  []any
}

func (r *reducer) number(x any) string {
	n, ok := r.numbers[x]
	if !ok {
		n = len(r.numbers) + 1
		r.numbers[x] = n
	}
	return itoa(n)
}

// unknown passes v as a parameter.
func (m *remap) unknown(name string, v *val) *val {
	x := m.r.atom(m.from, m.b, v)
	if l, ok := x.(*core.Local); ok {
		if i, ok := m.places[l.Var]; ok {
			fmt.Fprintf(&m.key, "=%d", i)
			return localVal(m.params[i])
		}
		m.places[l.Var] = len(m.params)
	}
	p := m.r.fresh(name, v.typ)
	m.params, m.args = append(m.params, p), append(m.args, x)
	m.key.WriteString("*")
	return localVal(p)
}

// value moves v into the copy, as a known function when calls says that the
// copy only calls it.
func (m *remap) value(name string, v *val, calls bool) *val {
	if v.lam == nil || !calls {
		return m.unknown(name, v)
	}
	if g := v.lam.global; g != nil {
		m.key.WriteString("G" + g.Name.String() + "<" + typeKeys(g.TypeArgs) + ">")
		return v
	}
	lam := v.lam.lam
	if slices.Contains(m.stack, any(lam)) {
		return m.unknown(name, v) // it captures another of itself
	}
	m.stack = append(m.stack, lam)
	defer func() { m.stack = m.stack[:len(m.stack)-1] }()
	m.key.WriteString("L" + m.r.number(lam) + "{")
	n := &closure{lam: lam, rec: v.lam.rec, ctx: m.context(v.lam.ctx, m.r.freeVars(lam), []core.Expr{lam.Body}, v.lam.rec)}
	m.key.WriteString("}")
	return &val{typ: v.typ, lam: n}
}

// context moves the parts of a context that bodies use.
func (m *remap) context(c *ctx, free []*core.Var, bodies []core.Expr, self *core.Var) *ctx {
	n := &ctx{fn: m.fn, at: c.at, types: c.types, clause: c.clause, calm: c.calm, ev: map[string]*evid{}, aborts: map[int]*abortTarget{}}
	if c.at != nil {
		m.key.WriteString("@" + c.at.String())
	}
	for _, v := range free {
		if v == self {
			continue
		}
		old := c.env.get(v)
		if old == nil {
			fail("the variable %s/%d has no value for a copy", v.Name, v.ID)
		}
		calls := old.lam != nil && !slices.ContainsFunc(bodies, func(x core.Expr) bool { return !m.r.calledOnly(x, v) })
		n = n.with(v, m.value(v.Name, old, calls))
	}
	if len(c.types) > 0 {
		var ks []string
		for v, t := range c.types {
			ks = append(ks, typeKey(v)+"="+typeKey(t))
		}
		slices.Sort(ks)
		m.key.WriteString("[" + strings.Join(ks, ",") + "]")
	}
	for _, x := range bodies {
		for _, id := range freeAborts(x) {
			if t := c.aborts[id]; t != nil && t.static != nil && (len(m.stack) == 0 || m.stack[len(m.stack)-1] != any(t.static.origin)) {
				m.r.fallback(t.static)
			}
		}
	}
	return n
}

// evidence moves the handlers of a label that c has.
func (m *remap) evidence(c *ctx, n need) *evid {
	e := c.ev[typeKey(n.label)]
	var all []*evid
	for range n.count {
		if e == nil {
			fail("no handler for %s for a copy", types.TypeString(n.label))
		}
		all = append(all, m.oneEvidence(e, n.label))
		e = e.next
	}
	for i := len(all) - 1; i > 0; i-- {
		all[i-1].next = all[i]
	}
	return all[0]
}

func (m *remap) oneEvidence(e *evid, label types.Type) *evid {
	k := typeKey(label)
	if e.static != nil {
		m.key.WriteString("!" + k + ":")
		h := m.handler(e.static)
		if h == nil {
			return &evid{label: label}
		}
		return &evid{label: label, static: h}
	}
	at := slices.IndexFunc(m.dyn[k], func(old *evid) bool { return old.dyn == e.dyn })
	if at < 0 {
		// The copy gets the handlers that the caller has at hand, in their order,
		// so also those that stand before this one.
		scope := m.from.scope[k]
		if at = slices.Index(scope, e.dyn); at < 0 {
			m.r.fallback(m.from.clause)
			return &evid{label: label, dyn: e.dyn}
		}
		for _, dyn := range scope[len(m.dyn[k]) : at+1] {
			m.r.ids.handles++
			m.dyn[k], m.given[k], m.labels = append(m.dyn[k], &evid{label: label, dyn: dyn}), append(m.given[k], m.r.ids.handles), append(m.labels, label)
		}
	}
	m.key.WriteString("?" + itoa(at))
	return &evid{label: label, dyn: m.given[k][at]}
}

func (m *remap) handler(h *handlerVal) *handlerVal {
	if n, ok := m.hands[h]; ok {
		m.key.WriteString("~" + m.r.number(h.origin) + "." + itoa(h.index))
		return n
	}
	if slices.Contains(m.stack, any(h.origin)) {
		m.r.fallback(h) // an arm that reaches another handler of the same match
		return nil
	}
	m.stack = append(m.stack, h.origin)
	defer func() { m.stack = m.stack[:len(m.stack)-1] }()
	n := &handlerVal{origin: h.origin, index: h.index, aborts: h.aborts, fn: m.fn}
	m.hands[h] = n
	m.key.WriteString("H" + m.r.number(h.origin) + "." + itoa(h.index) + "{")
	var free []*core.Var
	var bodies []core.Expr
	for _, cl := range h.clauses() {
		for _, v := range m.r.freeVars(cl.Body) {
			if !slices.Contains(cl.Params, v) && !slices.Contains(free, v) {
				free = append(free, v)
			}
		}
		bodies = append(bodies, cl.Body)
	}
	n.ctx = m.context(h.ctx, free, bodies, nil)
	take := m.r.performed(bodies, h.ctx)
	if h.ctx.ev[asyncKey] != nil && !slices.ContainsFunc(take, func(n need) bool { return typeKey(n.label) == asyncKey }) {
		take = append(take, need{asyncLabel, 1})
	}
	for _, t := range take {
		if h.ctx.ev[typeKey(t.label)] != nil {
			n.ctx.ev[typeKey(t.label)] = m.evidence(h.ctx, t)
		}
	}
	m.key.WriteString("}")
	if h.aborts {
		m.fn.conv = append(m.fn.conv, n)
		m.outer = append(m.outer, h)
		n.k, n.wrap = &convK{fn: m.fn, i: len(m.fn.conv) - 1}, m.fn.catch
	}
	return n
}

// outline calls a copy of t for what is known of its arguments and handlers,
// which is t itself when nothing is.
func (r *reducer) outline(x *core.Call, t *target, vs []*val, c *ctx, b *builder, k kont) {
	r.ids.handles++
	m := &remap{
		r: r, from: c, b: b, fn: &fnState{catch: r.ids.handles}, places: map[*core.Var]int{}, dyn: map[string][]*evid{}, given: map[string][]int{},
		hands: map[*handlerVal]*handlerVal{},
	}
	n := &ctx{calm: t.ctx.calm}
	if t.clo != nil {
		v := m.value("fn", &val{typ: t.typ, lam: t.clo}, true)
		if v.lam == nil {
			fail("a function that cannot be copied")
		}
		n = v.lam.ctx
		if t.clo.rec != nil {
			n = n.with(t.clo.rec, v)
		}
		m.places = map[*core.Var]int{} // parameters are assigned anew in a loop
	}
	n.fn = m.fn
	n.calm = n.calm && !requiresAsync(t.typ)
	n.ev = map[string]*evid{}
	known := m.key.Len() > 0
	for i, p := range t.params {
		if vs[i].lam != nil && r.calledOnly(t.body, p) {
			n = n.with(p, m.value(p.Name, vs[i], true))
			known = true
			continue
		}
		m.places = map[*core.Var]int{}
		n = n.with(p, m.unknown(p.Name, vs[i]))
	}
	for _, l := range needs(t.typ) {
		k := typeKey(l.label)
		for e := c.ev[k]; e != nil; e = e.next {
			known = known || e.static != nil
		}
		n.ev[k] = m.evidence(c, l)
	}
	if t.clo != nil && c.ev[asyncKey] != nil && n.ev[asyncKey] == nil {
		n.ev[asyncKey] = m.evidence(c, need{asyncLabel, 1}) // its loops check for cancellation
	}
	if r.again && len(m.key.String()) > 1<<16 {
		return
	}
	var d *core.Def
	if !known && t.def != nil && !(away(r.home(), t.def.Name) && r.changing.function(t.def)) {
		r.request(t.def.Name)
		d = r.made[t.def.Name.String()]
	} else {
		d = r.copy(t, m, n)
	}
	r.finishCall(x, t, m, d, c, b, k)
}

func (r *reducer) copy(t *target, m *remap, n *ctx) *core.Def {
	key := t.name.String() + "|" + m.key.String()
	result := t.typ.Result
	if len(m.fn.conv) > 0 {
		m.fn.exits = r.exitType(t.typ.Result, m.outer)
		result = m.fn.exits
	}
	if d := r.made[key]; d != nil {
		return d
	}
	r.copies[t.name]++
	name := localName(r.home(), t.name)
	name.Name += "@" + itoa(r.copies[t.name])
	row := &types.EffectRow{Labels: append([]types.Type(nil), m.labels...)}
	for _, l := range canonicalRow(t.typ.Effects).Labels {
		if plainEffect(l) {
			row.Labels = append(row.Labels, l)
		}
	}
	ft := &types.Func{Result: result, Effects: canonicalRow(row)}
	for _, p := range m.params {
		ft.Params = append(ft.Params, p.Type)
	}
	d := &core.Def{Name: name, Span: core.SpanOf(t.body), Scheme: types.Mono(ft), Params: m.params}
	r.made[key] = d
	r.out.Defs = append(r.out.Defs, d)
	n.scope = m.given
	info := core.Info{Span: core.SpanOf(t.body), Type: result}
	body := r.region(info, func(b *builder, k *retK) {
		k.fn = m.fn
		r.evalK(t.body, n, b, k)
	})
	if len(m.fn.conv) > 0 {
		body = &core.Catch{Info: info, ID: m.fn.catch, Body: body}
	}
	d.Body = body
	return d
}

func (r *reducer) finishCall(x *core.Call, t *target, m *remap, d *core.Def, c *ctx, b *builder, k kont) {
	ft := d.Scheme.Type.(*types.Func)
	info := core.Info{Span: c.span(x.Span), Type: ft.Result}
	call := &core.Call{Info: info, Fn: &core.Global{Info: core.Info{Span: info.Span, Type: ft}, Name: d.Name, Arity: len(ft.Params), Scheme: d.Scheme}, Args: m.args, Literal: x.Literal}
	if x.Literal != nil {
		call.Span = x.Span
	}
	if len(m.fn.conv) == 0 {
		k.leaf(r, c, r.let(b, call), b)
		return
	}
	if rk, ok := k.(*retK); ok && rk.fn != nil && rk.fn == c.fn && slices.Equal(rk.fn.conv, m.outer) && typeKey(rk.typ) == typeKey(ft.Result) {
		// The result, or the abort, is that of this function too.
		b.finish(call)
		return
	}
	v := r.let(b, call)
	arm := func(tag int, t types.Type) (*val, *builder, *core.Arm) {
		p := r.fresh("x", t)
		pi := core.Info{Span: info.Span, Type: t}
		data := r.exits[len(m.outer)]
		_, targs := types.Spine(ft.Result)
		ab := newBuilder(core.Info{Span: info.Span, Type: k.out()})
		return localVal(p), ab, &core.Arm{Span: info.Span, Body: ab.node, Pat: &core.PCtor{
			Info: info, Data: data.Name, Ctor: data.Ctors[tag].Name, Tag: tag, TypeArgs: targs, Args: []core.Pattern{&core.PVar{Info: pi, Var: p}},
		}}
	}
	y := &core.Match{Info: core.Info{Span: info.Span, Type: k.out()}, Scrutinee: v.atom}
	rv, rb, ra := arm(0, t.typ.Result)
	y.Arms = append(y.Arms, ra)
	var evs []*val
	var ebs []*builder
	for i, h := range m.outer {
		ev, eb, ea := arm(i+1, h.typ())
		y.Arms, evs, ebs = append(y.Arms, ea), append(evs, ev), append(ebs, eb)
	}
	b.finish(y)
	k.leaf(r, c, rv, rb)
	for i, h := range m.outer {
		r.exit(h, c, ebs[i], func(b *builder, k kont) { k.leaf(r, c, evs[i], b) })
	}
}

// typ is the type of the handling match, and so of the values of aborts.
func (h *handlerVal) typ() types.Type { return h.ctx.typ(h.origin.Type) }

// exit ends b with an abort to a known handler, whose value value makes.
func (r *reducer) exit(h *handlerVal, c *ctx, b *builder, value func(b *builder, k kont)) {
	if h.fn != c.fn {
		// From inside a function of its own the Catch is out of reach.
		r.fallback(h)
	}
	value(b.child(h.wrap, h.k.out()), h.k)
}

// exitType is what a function returns that may abort to handlers: a variant
// for its own result and one for the value of each handler.
func (r *reducer) exitType(result types.Type, hs []*handlerVal) types.Type {
	n := len(hs)
	d := r.exits[n]
	if d == nil {
		d = &types.DataInfo{Name: types.QName{Module: r.home(), Name: "Program.Exit" + itoa(n)}}
		for i := range n + 1 {
			name, v := "Done", &types.Var{Name: "r", ID: 0, Kind: types.KStar}
			if i > 0 {
				name, v = "Exit"+itoa(i), &types.Var{Name: "e" + itoa(i), ID: i, Kind: types.KStar}
			}
			d.Params = append(d.Params, v)
			d.Ctors = append(d.Ctors, &types.CtorInfo{Name: name, Tag: i, Fields: []types.Type{v}})
		}
		r.exits[n] = d
	}
	args := []types.Type{result}
	for _, h := range hs {
		args = append(args, h.typ())
	}
	return types.Apply(d.Con(), args...)
}

func (r *reducer) exitValue(fn *fnState, tag int, x core.Expr) core.Expr {
	d := r.exits[len(fn.conv)]
	_, targs := types.Spine(fn.exits)
	return &core.Construct{Info: core.Info{Span: core.SpanOf(x), Type: fn.exits}, Data: d.Name, Ctor: d.Ctors[tag].Name, Tag: tag, Args: []core.Expr{x}, TypeArgs: targs}
}

// ---------------------------------------------------------------------------
// Handlers

func handleAborts(h *core.Handle, i int) bool {
	for _, cl := range h.Effects[i].Clauses {
		if slices.Contains(freeAborts(cl.Body), h.ID) {
			return true
		}
	}
	return false
}

func (r *reducer) handle(x *core.Handle, c *ctx, b *builder, k kont) {
	if r.dynamic[x] {
		r.handleAsIs(x, c, b, k)
		return
	}
	info := core.Info{Span: c.span(x.Span), Type: k.out()}
	r.ids.handles++
	id := r.ids.handles
	n := *c
	n.ev = map[string]*evid{}
	for l, e := range c.ev {
		n.ev[l] = e
	}
	for i, h := range x.Effects {
		l := c.typ(effectLabel(h.Effect, h.TypeArgs))
		n.ev[typeKey(l)] = &evid{label: l, static: &handlerVal{origin: x, index: i, ctx: c, aborts: handleAborts(x, i), fn: c.fn, k: k, wrap: id}, next: c.ev[typeKey(l)]}
	}
	cb := newBuilder(info)
	if slices.ContainsFunc(x.Effects, func(h *core.Handler) bool { return handleAborts(x, slices.Index(x.Effects, h)) }) {
		b.finish(&core.Catch{Info: info, ID: id, Body: cb.node})
	} else {
		if b.wrap == 0 {
			cb.tail = b
		}
		b.finish(cb.node)
	}
	if x.Return == nil {
		r.evalK(x.Body, &n, cb, k)
		return
	}
	p := &core.PVar{Info: core.Info{Span: x.Return.Span, Type: x.Return.Param.Type}, Var: x.Return.Param}
	arm := &core.Arm{Span: x.Return.Span, Pat: p, Body: x.Return.Body}
	r.match(info, []*core.Arm{arm}, c, cb, k, nil, func(b *builder, k kont) { r.evalK(x.Body, &n, b, k) })
}

// handleAsIs keeps a handling match, whose operations are performed out of
// sight.
func (r *reducer) handleAsIs(x *core.Handle, c *ctx, b *builder, k kont) {
	rk, ok := k.(*retK)
	if !ok {
		info := core.Info{Span: c.span(x.Span), Type: c.typ(x.Type)}
		v := r.inline(info, b, func(b *builder, k *retK) { r.handleAsIs(x, c, b, k) })
		if !b.done {
			k.leaf(r, c, v, b)
		}
		return
	}
	rk.more = true
	r.ids.handles++
	y := &core.Handle{Info: core.Info{Span: c.span(x.Span), Type: rk.typ}, ID: r.ids.handles, Calm: c.calm}
	n := *c
	n.fn, n.ev, n.scope = &fnState{}, map[string]*evid{}, map[string][]int{}
	for l, e := range c.ev {
		n.ev[l] = e
	}
	for l, e := range c.scope {
		n.scope[l] = e
	}
	for _, h := range x.Effects {
		hd := &core.Handler{Effect: h.Effect, TypeArgs: c.typList(h.TypeArgs)}
		l := effectLabel(h.Effect, hd.TypeArgs)
		r.openRow(&n, []types.Type{l})
		for _, cl := range h.Clauses {
			cc := *c
			cc.fn = &fnState{}
			cc.aborts = map[int]*abortTarget{}
			for i, t := range c.aborts {
				cc.aborts[i] = t
			}
			cc.aborts[x.ID] = &abortTarget{dyn: y.ID, k: k}
			in, ps := r.params(&cc, cl.Params)
			body := r.region(core.Info{Span: c.span(core.SpanOf(cl.Body)), Type: c.typ(core.TypeOf(cl.Body))}, func(b *builder, k *retK) { r.evalK(cl.Body, in, b, k) })
			hd.Clauses = append(hd.Clauses, &core.Clause{Span: c.span(cl.Span), Op: cl.Op, Index: cl.Index, Params: ps, Body: body})
		}
		y.Effects = append(y.Effects, hd)
	}
	bt := c.typ(core.TypeOf(x.Body))
	y.Body = r.region(core.Info{Span: c.span(core.SpanOf(x.Body)), Type: bt}, func(b *builder, k *retK) { r.evalK(x.Body, &n, b, k) })
	switch {
	case x.Return != nil:
		in, ps := r.params(c, []*core.Var{x.Return.Param})
		rb := newBuilder(core.Info{Span: c.span(core.SpanOf(x.Return.Body)), Type: rk.typ})
		y.Return = &core.ReturnClause{Span: c.span(x.Return.Span), Param: ps[0], Body: rb.node}
		b.finish(y)
		r.evalK(x.Return.Body, in, rb, k)
	case rk.fn != nil && len(rk.fn.conv) > 0:
		p := r.fresh("t", bt)
		y.Return = &core.ReturnClause{Span: y.Span, Param: p, Body: r.exitValue(rk.fn, 0, localVal(p).atom)}
		b.finish(y)
	default:
		b.finish(y)
	}
}

func (r *reducer) abort(x *core.Abort, c *ctx, b *builder) {
	t := c.aborts[x.Handle]
	if t == nil {
		fail("an abort without its handler")
	}
	if t.static != nil {
		r.exit(t.static, c, b, func(b *builder, k kont) { r.evalK(x.Value, c, b, k) })
		return
	}
	info := c.info(x)
	vb := newBuilder(core.Info{Span: c.span(core.SpanOf(x.Value)), Type: t.k.out()})
	info.Type = b.node.Type
	b.leave(&core.Abort{Info: info, Handle: t.dyn, Value: vb.node})
	r.evalK(x.Value, c, vb, t.k)
}

func (r *reducer) perform(x *core.Perform, c *ctx, b *builder, k kont) {
	info := c.info(x)
	eff := r.effects[x.Effect]
	targs := c.typList(x.TypeArgs)
	label := effectLabel(x.Effect, targs[:len(eff.Params)])
	e := c.ev[typeKey(label)]
	if e == nil {
		fail("no handler for %s", types.TypeString(label))
	}
	vs := r.evalAll(x.Args, c, b)
	if b.done {
		return
	}
	h := e.static
	if h != nil && (c.depth >= 4*maxDepth || c.fn.size > 4*r.largest) {
		r.fallback(h)
		return
	}
	if h == nil {
		r.atHand(c, label)
		y := *x
		y.Info, y.TypeArgs, y.Args = info, targs, r.atoms(c, b, vs)
		if x.Effect == types.TestEffect {
			y.Span = x.Span // an argument
		}
		if x.Effect == types.BenchEffect && vs[0].lam != nil && vs[0].lam.lam != nil {
			y.Args = []core.Expr{r.lambda(vs[0].lam, nil)} // compiled in place
		}
		k.leaf(r, c, r.let(b, &y), b)
		return
	}
	if c.ev[asyncKey] != nil && !c.calm {
		b.add(&core.Do{X: &core.Checkpoint{Info: core.Info{Span: info.Span, Type: types.Unit}}})
	}
	var cl *core.Clause
	for _, l := range h.clauses() {
		if l.Index == x.Index {
			cl = l
		}
	}
	n := *h.ctx
	n.fn, n.scope, n.clause, n.depth = c.fn, c.scope, h, c.depth+1
	n.aborts = map[int]*abortTarget{}
	for i, t := range h.ctx.aborts {
		n.aborts[i] = t
	}
	n.aborts[h.origin.ID] = &abortTarget{static: h}
	// The arm's variables for those of the operation.
	op := eff.Ops[x.Index]
	if len(op.Vars) > 0 {
		s := subst(append(append([]*types.Var(nil), eff.Params...), op.Vars...), targs)
		n.types = map[*types.Var]types.Type{}
		for v, t := range h.ctx.types {
			n.types[v] = t
		}
		own := map[*types.Var]types.Type{}
		for _, v := range op.Vars {
			own[v] = nil
		}
		eargs := subst(eff.Params, targs)
		match(types.Subst(op.Result, eargs), core.TypeOf(cl.Body), own)
		for i, p := range cl.Params {
			match(types.Subst(op.Params[i], eargs), p.Type, own)
		}
		for v, t := range own {
			if t, ok := t.(*types.Var); ok {
				n.types[t] = s[v]
			}
		}
	}
	in := &n
	for i, p := range cl.Params {
		in = in.with(p, vs[i])
	}
	r.evalK(cl.Body, in, b, k)
}

// ---------------------------------------------------------------------------
// Go calls

var goFailure = effectLabel(types.FailEffect, []types.Type{types.GoError})

// catches returns the known handler of the error of a Go call.
func (r *reducer) catches(x *core.GoCall, c *ctx) *handlerVal {
	if x.Obj.Func == nil || !x.Obj.Func.Error {
		return nil
	}
	e := c.ev[typeKey(goFailure)]
	if e == nil {
		fail("no handler for the error of %s", x.Obj)
	}
	return e.static
}

func (r *reducer) goArgs(x *core.GoCall, c *ctx, b *builder) []*val {
	var vs []*val
	if x.Recv != nil {
		vs = append(vs, r.eval(x.Recv, c, b))
	}
	return append(vs, r.evalAll(x.Args, c, b)...)
}

func goObject(o *types.GoObject, c *ctx) *types.GoObject {
	cl := cloner{types: c.types}
	return cl.object(o)
}

// givenToGo requires the handlers of a function that Go is given: they go with
// it.
func (r *reducer) givenToGo(c *ctx, t types.Type) {
	for _, fn := range functionsIn(t) {
		for _, n := range needs(fn) {
			// An error or a scope may come from the plan of the call instead.
			if c.ev[typeKey(n.label)] != nil {
				r.manyAtHand(c, n)
			}
		}
	}
}

// functionsIn lists the function types in t that Go can call when it gets a
// value of type t: t itself, or those in its slices, maps and structs.
func functionsIn(t types.Type) []*types.Func {
	var out []*types.Func
	switch t := types.Resolve(t).(type) {
	case *types.Func:
		return []*types.Func{t}
	case *types.App:
		_, args := types.Spine(t)
		for _, a := range args {
			out = append(out, functionsIn(a)...)
		}
	case *types.Tuple:
		for _, e := range t.Elems {
			out = append(out, functionsIn(e)...)
		}
	case *types.Record:
		for _, f := range t.Fields {
			out = append(out, functionsIn(f.Type)...)
		}
	}
	return out
}

func (r *reducer) goNode(x *core.GoCall, info core.Info, c *ctx, b *builder, vs []*val) *core.GoCall {
	y := &core.GoCall{Info: info, Obj: goObject(x.Obj, c), Optional: x.Optional, Calm: c.calm}
	for _, v := range vs {
		r.givenToGo(c, v.typ)
	}
	if x.Obj.Func.Context {
		r.atHand(c, asyncLabel)
	}
	as := r.atoms(c, b, vs)
	if x.Recv != nil {
		y.Recv, as = as[0], as[1:]
	}
	y.Args = as
	return y
}

func (r *reducer) goCall(x *core.GoCall, c *ctx, b *builder, k kont) {
	h := r.catches(x, c)
	vs := r.goArgs(x, c, b)
	if b.done {
		return
	}
	info := c.info(x)
	if h == nil {
		if x.Obj.Func != nil && x.Obj.Func.Error {
			r.atHand(c, goFailure)
		}
		k.leaf(r, c, r.let(b, r.goNode(x, info, c, b, vs)), b)
		return
	}
	// The error is a value, and raise is performed with it here.
	r.exitType(types.Unit, []*handlerVal{h})
	d := r.exits[1]
	y := r.goNode(x, info, c, b, vs)
	y.Exits = d
	targs := []types.Type{info.Type, types.GoError}
	y.Type = types.Apply(d.Con(), targs...)
	v := r.let(b, y)
	arm := func(tag int) (*core.Var, *builder, *core.Arm) {
		p := r.fresh("x", targs[tag])
		ab := newBuilder(core.Info{Span: info.Span, Type: k.out()})
		return p, ab, &core.Arm{Span: info.Span, Body: ab.node, Pat: &core.PCtor{
			Info: core.Info{Span: info.Span, Type: y.Type}, Data: d.Name, Ctor: d.Ctors[tag].Name, Tag: tag, TypeArgs: targs,
			Args: []core.Pattern{&core.PVar{Info: core.Info{Span: info.Span, Type: targs[tag]}, Var: p}},
		}}
	}
	okV, okB, okA := arm(0)
	errV, errB, errA := arm(1)
	b.finish(&core.Match{Info: core.Info{Span: info.Span, Type: k.out()}, Scrutinee: v.atom, Arms: []*core.Arm{okA, errA}})
	k.leaf(r, c, localVal(okV), okB)
	src := &core.Var{Name: "error", Type: types.GoError}
	r.perform(&core.Perform{
		Info: core.Info{Span: x.Span, Type: core.TypeOf(x)}, Effect: types.FailEffect, Op: "raise", TypeArgs: []types.Type{types.GoError, core.TypeOf(x)},
		Args: []core.Expr{&core.Local{Info: core.Info{Span: x.Span, Type: types.GoError}, Var: src}},
	}, c.with(src, localVal(errV)), errB, k)
}

// ---------------------------------------------------------------------------
// What code uses

// freeVars lists the variables x uses and does not bind.
func (r *reducer) freeVars(x core.Expr) []*core.Var {
	if vs, ok := r.free[x]; ok {
		return vs
	}
	bound, seen := map[*core.Var]bool{}, map[*core.Var]bool{}
	eachBound(x, func(v *core.Var) { bound[v] = true })
	out := []*core.Var{}
	core.Walk(x, func(x core.Expr) {
		if l, ok := x.(*core.Local); ok && !bound[l.Var] && !seen[l.Var] {
			seen[l.Var] = true
			out = append(out, l.Var)
		}
	})
	r.free[x] = out
	return out
}

// eachBound calls fn on every variable that x binds, at any depth.
func eachBound(x core.Expr, fn func(*core.Var)) {
	pat := func(p core.Pattern) {
		core.EachPattern(p, func(p core.Pattern) {
			if v := core.BoundVar(p); v != nil {
				fn(v)
			}
		})
	}
	core.Walk(x, func(x core.Expr) {
		switch x := x.(type) {
		case *core.Lambda:
			for _, v := range x.Params {
				fn(v)
			}
		case *core.Block:
			for _, s := range x.Stmts {
				if l, ok := s.(*core.Let); ok {
					pat(l.Pat)
				}
			}
		case *core.Match:
			for _, a := range x.Arms {
				pat(a.Pat)
			}
		case *core.Handle:
			for _, hd := range x.Effects {
				for _, c := range hd.Clauses {
					for _, v := range c.Params {
						fn(v)
					}
				}
			}
			if x.Return != nil {
				fn(x.Return.Param)
			}
		}
	})
}

// freeAborts lists the handles outside x that it aborts to.
func freeAborts(x core.Expr) []int {
	own := map[int]bool{}
	var out []int
	core.Walk(x, func(x core.Expr) {
		if h, ok := x.(*core.Handle); ok {
			own[h.ID] = true
		}
	})
	core.Walk(x, func(x core.Expr) {
		if a, ok := x.(*core.Abort); ok && !own[a.Handle] && !slices.Contains(out, a.Handle) {
			out = append(out, a.Handle)
		}
	})
	return out
}

// performed lists the effects that code may need handlers for: those of its
// operations and of the functions it calls.
func (r *reducer) performed(xs []core.Expr, c *ctx) []need {
	var out []need
	at := map[string]int{}
	add := func(l types.Type) {
		if l = c.typ(l); at[typeKey(l)] == 0 {
			out = append(out, need{l, 1})
			at[typeKey(l)] = len(out)
		}
	}
	row := func(t types.Type) {
		for _, n := range needs(c.typ(t)) {
			add(n.label)
			have := &out[at[typeKey(n.label)]-1]
			have.count = max(have.count, n.count)
		}
	}
	given := func(x core.Expr) {
		if x != nil {
			for _, fn := range functionsIn(core.TypeOf(x)) {
				row(fn)
			}
		}
	}
	for _, x := range xs {
		core.Walk(x, func(x core.Expr) {
			switch x := x.(type) {
			case *core.Perform:
				add(effectLabel(x.Effect, x.TypeArgs[:len(r.effects[x.Effect].Params)]))
			case *core.GoCall:
				if x.Obj.Func.Error {
					add(goFailure)
				}
				for _, a := range x.Args {
					given(a)
				}
			case *core.GoBuild:
				given(x.Base)
				for _, f := range x.Fields {
					given(f.Value)
				}
			case *core.Call:
				t := core.TypeOf(x.Fn)
				if g, ok := x.Fn.(*core.Global); ok {
					sc := r.def(g).Scheme
					t = types.Subst(sc.Type, subst(sc.Vars, g.TypeArgs))
				}
				row(t)
			}
		})
	}
	return out
}

type callKey struct {
	body core.Expr
	v    *core.Var
}

// calledOnly reports whether body only calls the function v, or passes it to
// functions that only call it.
func (r *reducer) calledOnly(body core.Expr, v *core.Var) bool {
	key := callKey{body, v}
	if ok, known := r.onlyCalls[key]; known {
		return ok
	}
	r.onlyCalls[key] = true // for a function that passes it to itself
	ok := true
	var visit func(x core.Expr)
	visit = func(x core.Expr) {
		switch x := x.(type) {
		case *core.Local:
			if x.Var == v {
				ok = false
			}
			return
		case *core.Call:
			var d *core.Def
			switch fn := x.Fn.(type) {
			case *core.Local:
			case *core.Global:
				d = r.def(fn)
				if d.Native {
					d = r.libraryCopy(d, fn.TypeArgs, x)
				}
			default:
				visit(x.Fn)
			}
			for i, a := range x.Args {
				if l, isLocal := a.(*core.Local); isLocal && l.Var == v && d != nil && len(d.Scheme.Vars) == 0 && r.calledOnly(d.Body, d.Params[i]) {
					continue
				}
				visit(a)
			}
			return
		}
		core.Children(x, visit)
	}
	visit(body)
	r.onlyCalls[key] = ok
	return ok
}
