package derive

import (
	"kelp/internal/core"
	"kelp/internal/types"
)

// A method of two values of a type with n variants could have an arm for each
// of the n*n pairs. Nearly all are of different variants, for which == is False
// and compare says which comes first. So the variants are compared first, and
// the fields only where they are the same.

// fewVariants is up to how many variants every pair has its arm.
const fewVariants = 4

// apart is what a method returns for two different variants: the first when the
// one on the left is declared earlier, the second when it is later.
type apart [2]core.Expr

// variantsApart evaluates a method for all pairs of different variants, given
// the arms of the function that makes the view. The view of variant i is i
// times OtherCase and then IsCase, and code that goes through both of two values
// comes to the end of the shorter one first. It is run up to there, once for each
// variant on each side, with the rest of the longer one left open. nil means that
// it looks at that rest or at a field, or that the result is no constant or not
// the same one everywhere; each pair then has to be evaluated by itself.
func (e *evaluator) variantsApart(info core.Info, view types.Type, arms []*core.Arm, call func(l, r *val, b *builder, k kont)) (out *apart) {
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(unknown); !ok {
				panic(r)
			}
			out = nil
		}
	}()
	out = &apart{}
	key := [2]string{}
	for i, a := range arms[:len(arms)-1] {
		for side := range out {
			x := clean(e.region(info, func(b *builder, k kont) {
				c, _ := e.pattern(a.Pat, &ctx{})
				ends, goesOn := e.eval(a.Body, c, b), e.x.beyond(view, i)
				if side == 0 {
					call(ends, goesOn, b, k)
				} else {
					call(goesOn, ends, b, k)
				}
			}))
			k := constant(x)
			if k == "" || i > 0 && k != key[side] {
				return nil
			}
			out[side], key[side] = x, k
		}
	}
	return out
}

// beyond is the view of some variant after the one at index.
func (x *expander) beyond(view types.Type, index int) *val {
	v := x.caseVal(view, index+1, nil)
	// caseVal ends with IsCase, in the place of which nothing is known.
	at := v
	for range index + 1 {
		at = at.con.fields[0]
	}
	last := at.con.fields[0]
	at.con.fields[0] = &val{typ: last.typ}
	return v
}

// number is the place of a value's variant in the declaration.
func (e *evaluator) number(b *builder, info core.Info, x core.Expr, arms []*core.Arm) core.Expr {
	at := core.Info{Span: info.Span, Type: types.Int}
	m := &core.Match{Info: at, Scrutinee: x}
	for i, a := range arms {
		_, pat := e.pattern(a.Pat, &ctx{})
		p, ok := pat.(*core.PCtor)
		if !ok {
			giveUp("a variant that is not matched as one")
		}
		for j, f := range p.Args {
			p.Args[j] = &core.PWild{Info: core.Info{Span: core.SpanOf(f), Type: core.TypeOf(f)}}
		}
		m.Arms = append(m.Arms, &core.Arm{Span: a.Span, Pat: p, Body: &core.Lit{Info: at, Kind: core.LitInt, Int: int64(i)}})
	}
	return e.atom(b, e.let(b, m))
}

// compareVariants ends b with the result for l and r when their variants differ,
// and returns where to go on when they are the same one.
func (e *evaluator) compareVariants(info core.Info, l, r *core.Var, arms []*core.Arm, res *apart, b *builder) *builder {
	e.x.module(types.PreludeModule)
	cmp := e.x.def(types.QName{Module: types.PreludeModule, Name: "_intCmp"})
	if cmp == nil {
		giveUp("the prelude cannot compare numbers")
	}
	at := func(t types.Type) core.Info { return core.Info{Span: info.Span, Type: t} }
	x, y := e.number(b, info, e.atom(b, localVal(l)), arms), e.number(b, info, e.atom(b, localVal(r)), arms)
	m := &core.Match{Info: at(b.node.Type), Scrutinee: &core.Call{Info: at(types.Int),
		Fn: &core.Global{Info: at(cmp.Scheme.Type), Name: cmp.Name, Arity: len(cmp.Params), Scheme: cmp.Scheme}, Args: []core.Expr{x, y}}}
	same := newBuilder(m.Info)
	for i, n := range []int64{-1, 1} {
		lit := &core.Lit{Info: at(types.Int), Kind: core.LitInt, Int: n}
		m.Arms = append(m.Arms, &core.Arm{Span: info.Span, Pat: &core.PLit{Info: lit.Info, Lit: lit}, Body: res[i]})
	}
	m.Arms = append(m.Arms, &core.Arm{Span: info.Span, Pat: &core.PWild{Info: at(types.Int)}, Body: same.node})
	b.finish(m)
	return same
}

// twoOfType returns the places of the two parameters of a method that have the
// type itself, when there are two.
func twoOfType(params []types.Type, isParam func(types.Type) bool) (l, r int, ok bool) {
	var at []int
	for i, p := range params {
		if isParam(p) {
			at = append(at, i)
		}
	}
	if len(at) != 2 {
		return 0, 0, false
	}
	return at[0], at[1], true
}

// sameVariant writes the arms for two values of the same variant, which open
// evaluates with the views of both. other is the result for two different ones,
// or nil when that is decided.
func (e *evaluator) sameVariant(info core.Info, l, r *core.Var, arms []*core.Arm, other core.Expr, b *builder, open func(l, r *val, b *builder)) {
	at := core.Info{Span: info.Span, Type: b.node.Type}
	m := &core.Match{Info: at, Scrutinee: e.atom(b, localVal(l))}
	b.finish(m)
	for _, a := range arms {
		c, pat := e.pattern(a.Pat, &ctx{})
		outer := newBuilder(at)
		m.Arms = append(m.Arms, &core.Arm{Span: a.Span, Pat: pat, Body: outer.node})
		left := e.eval(a.Body, c, outer)
		inner := &core.Match{Info: at, Scrutinee: e.atom(outer, localVal(r))}
		outer.finish(inner)
		c, pat = e.pattern(a.Pat, &ctx{})
		both := newBuilder(at)
		inner.Arms = append(inner.Arms, &core.Arm{Span: a.Span, Pat: pat, Body: both.node})
		open(left, e.eval(a.Body, c, both), both)
		if other != nil {
			inner.Arms = append(inner.Arms, &core.Arm{Span: a.Span, Pat: &core.PWild{Info: core.Info{Span: a.Span, Type: r.Type}}, Body: again(other)})
		}
	}
}

// again copies a constant (constant).
func again(x core.Expr) core.Expr {
	switch x := x.(type) {
	case *core.Lit:
		y := *x
		return &y
	case *core.Construct:
		y := *x
		return &y
	}
	return x
}
