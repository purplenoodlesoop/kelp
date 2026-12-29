package opt

import (
	"math"

	"kelp/internal/core"
	"kelp/internal/types"
)

type verdict int

const (
	no verdict = iota
	yes
	maybe
)

// test matches a pattern with what is known of a value and binds its
// variables in c.
func (r *reducer) test(p core.Pattern, v *val, c *ctx) (verdict, *ctx) {
	all := func(ps []core.Pattern, vs []*val) (verdict, *ctx) {
		out := yes
		for i, p := range ps {
			var w verdict
			if w, c = r.test(p, vs[i], c); w == no {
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
		w, c := r.test(p.Pat, v, c)
		if v.pipe != nil {
			return maybe, c // two names for one array
		}
		return w, c.with(p.Var, v)
	case *core.PLit:
		if p.Lit.Kind == core.LitUnit {
			return yes, c
		}
		l, ok := v.atom.(*core.Lit)
		if !ok {
			return maybe, c
		}
		if sameLit(p.Lit, l) {
			return yes, c
		}
		return no, c
	case *core.PCtor:
		if v.con == nil {
			return maybe, c
		}
		if v.con.node.(*core.Construct).Tag != p.Tag {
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
			ps, vs = append(ps, f.Pat), append(vs, r.fieldOf(v, f.Label))
		}
		return all(ps, vs)
	case *core.PArray:
		if v.con == nil || p.HasRest && p.Rest != nil {
			return maybe, c
		}
		n, before := len(v.con.fields), len(p.Elems)-p.After
		if n < len(p.Elems) || n > len(p.Elems) && !p.HasRest {
			return no, c
		}
		return all(p.Elems, append(v.con.fields[:before:before], v.con.fields[n-p.After:]...))
	case *core.POr:
		for _, a := range p.Alts {
			if w, n := r.test(a, v, c); w != no {
				return w, n
			}
		}
		return no, c
	}
	return maybe, c
}

func sameLit(a, b *core.Lit) bool {
	return a.Int == b.Int && a.Str == b.Str && a.Bool == b.Bool && math.Float64bits(a.Float) == math.Float64bits(b.Float)
}

// bindPat binds an irrefutable pattern when the value is known far enough.
func (r *reducer) bindPat(p core.Pattern, v *val, c *ctx) (*ctx, bool) {
	w, n := r.test(p, v, c)
	return n, w == yes
}

// pattern copies a pattern, with variables of the residual program.
func (r *reducer) pattern(p core.Pattern, c *ctx) (*ctx, core.Pattern) {
	cl := newCloner(r.ids)
	cl.types, cl.span = c.types, c.span
	n := cl.pattern(p)
	seen := map[*core.Var]bool{}
	core.EachPattern(p, func(p core.Pattern) {
		if v := core.BoundVar(p); v != nil && !seen[v] {
			seen[v] = true
			c = c.with(v, localVal(cl.vars[v]))
		}
	})
	return c, n
}

// inlineArm is the size up to which an arm is repeated for every value that
// reaches it.
const inlineArm = 12

// match evaluates a match whose scrutinee is evaluated by scrut. Every value
// that comes out of the scrutinee, from each of its branches and from aborts,
// goes to its own arm where its variant is known. An arm that several values
// reach is repeated when it is small; otherwise it stands once, after the
// scrutinee, and the values leave the scrutinee's Catch to it.
func (r *reducer) match(info core.Info, arms []*core.Arm, c *ctx, b *builder, k kont, scrutinee types.Type, scrut func(b *builder, k kont)) {
	mk := &matchK{typ: k.out()}
	in := newBuilder(core.Info{Span: info.Span, Type: k.out()})
	scrut(in, mk)

	type choice struct {
		hole
		arm int // -1 when it is not known which
		c   *ctx
	}
	var cs []choice
	reach := make([]int, len(arms))
	for _, h := range mk.holes {
		ch := choice{hole: h, arm: -1}
		from := 0
		for i, a := range arms {
			w, n := r.test(a.Pat, h.v, c)
			if w == yes && a.Guard == nil {
				ch.arm, ch.c = i, n
				break
			}
			if w == no {
				if from == i {
					from++
				}
				continue
			}
			break
		}
		if ch.arm >= 0 {
			reach[ch.arm]++
		} else {
			for i := from; i < len(arms); i++ {
				reach[i]++
			}
		}
		cs = append(cs, ch)
	}
	joined := make([]*joinArm, len(arms))
	var joins []*joinArm
	for i, a := range arms {
		if reach[i] > 1 && r.size(a.Body) > inlineArm && !r.repeat[a.Body] {
			joined[i] = r.newJoin(a, c)
			joins = append(joins, joined[i])
		}
	}
	whole := 0
	if len(joins) > 0 {
		r.ids.handles++
		whole = r.ids.handles
	}
	for _, ch := range cs {
		if whole != 0 {
			ch.b.wrap = whole
		}
		if ch.arm >= 0 {
			if j := joined[ch.arm]; j != nil {
				j.enter(r, ch.c, ch.b)
				continue
			}
			r.evalK(arms[ch.arm].Body, ch.c, ch.b, k)
			continue
		}
		m := &core.Match{Info: core.Info{Span: info.Span, Type: k.out()}, Scrutinee: r.atom(ch.hole.c, ch.b, ch.v)}
		type later struct {
			body core.Expr
			c    *ctx
			b    *builder
			join *joinArm
		}
		var todo []later
		for i, a := range arms {
			if w, _ := r.test(a.Pat, ch.v, c); w == no {
				continue
			}
			ac, pat := r.pattern(a.Pat, c)
			y := &core.Arm{Span: c.span(a.Span), Pat: pat}
			if a.Guard != nil {
				gc := *ac
				gc.fn = &fnState{}
				y.Guard = r.region(core.Info{Span: c.span(core.SpanOf(a.Guard)), Type: types.Bool}, func(b *builder, k *retK) { r.evalK(a.Guard, &gc, b, k) })
			}
			ab := newBuilder(core.Info{Span: c.span(core.SpanOf(a.Body)), Type: k.out()})
			y.Body = ab.node
			m.Arms = append(m.Arms, y)
			todo = append(todo, later{a.Body, ac, ab, joined[i]})
		}
		if len(joins) == 0 {
			ch.b.finish(m)
		} else {
			// Every arm says itself where it goes on.
			ch.b.leave(m)
			for _, t := range todo {
				t.b.wrap = whole
			}
		}
		for _, t := range todo {
			if t.join != nil {
				t.join.enter(r, t.c, t.b)
			} else {
				r.evalK(t.body, t.c, t.b, k)
			}
		}
	}
	if len(joins) == 0 {
		if b.wrap == 0 {
			in.tail = b
		}
		b.finish(in.node)
		return
	}
	cur := in.node
	for i, j := range joins {
		n := newBuilder(core.Info{Span: info.Span, Type: k.out()})
		jc := j.open(r, n, cur)
		if i < len(joins)-1 {
			n.wrap = whole
		}
		r.evalK(j.arm.Body, jc, n, k)
		cur = n.node
	}
	b.finish(&core.Catch{Info: core.Info{Span: info.Span, Type: k.out()}, ID: whole, Body: cur})
}

// joinArm is an arm that several values reach.
type joinArm struct {
	arm  *core.Arm
	c    *ctx
	id   int
	vars []*core.Var // what the pattern binds
	typ  types.Type  // of what carries their values
}

func (r *reducer) newJoin(a *core.Arm, c *ctx) *joinArm {
	r.ids.handles++
	j := &joinArm{arm: a, c: c, id: r.ids.handles}
	seen := map[*core.Var]bool{}
	core.EachPattern(a.Pat, func(p core.Pattern) {
		if v := core.BoundVar(p); v != nil && !seen[v] {
			seen[v] = true
			j.vars = append(j.vars, v)
		}
	})
	ts := make([]types.Type, len(j.vars))
	for i, v := range j.vars {
		ts[i] = c.typ(v.Type)
	}
	switch len(ts) {
	case 0:
		j.typ = types.Unit
	case 1:
		j.typ = ts[0]
	default:
		j.typ = &types.Tuple{Elems: ts}
	}
	return j
}

// enter ends b by going to the arm with the values that c has for its
// variables.
func (j *joinArm) enter(r *reducer, c *ctx, b *builder) {
	info := core.Info{Span: b.node.Span, Type: j.typ}
	var x core.Expr
	switch len(j.vars) {
	case 0:
		x = &core.Lit{Info: info, Kind: core.LitUnit}
	case 1:
		x = r.atom(c, b, c.env.get(j.vars[0]))
	default:
		t := &core.Tuple{Info: info}
		for _, v := range j.vars {
			t.Elems = append(t.Elems, r.atom(c, b, c.env.get(v)))
		}
		x = t
	}
	b.leave(&core.Exit{Info: core.Info{Span: info.Span, Type: b.node.Type}, ID: j.id, Value: x})
}

// open begins the arm in b, after body, whose values enter it.
func (j *joinArm) open(r *reducer, b *builder, body core.Expr) *ctx {
	info := core.Info{Span: b.node.Span, Type: j.typ}
	catch := &core.Catch{Info: info, ID: j.id, Body: body}
	c := j.c
	switch len(j.vars) {
	case 0:
		b.add(&core.Do{X: catch})
	case 1:
		c = c.with(j.vars[0], r.let(b, catch))
	default:
		p := &core.PTuple{Info: info}
		for _, v := range j.vars {
			n := r.fresh(v.Name, c.typ(v.Type))
			p.Elems = append(p.Elems, &core.PVar{Info: core.Info{Span: info.Span, Type: n.Type}, Var: n})
			c = c.with(v, localVal(n))
		}
		b.add(&core.Let{Span: info.Span, Pat: p, Value: catch})
	}
	return c
}

func (r *reducer) size(x core.Expr) int {
	if n, ok := r.sizes[x]; ok {
		return n
	}
	n := 0
	core.Walk(x, func(core.Expr) { n++ })
	r.sizes[x] = n
	return n
}
