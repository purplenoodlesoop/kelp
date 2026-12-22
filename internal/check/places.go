package check

import (
	"slices"
	"strings"

	"kelp/internal/diag"
	"kelp/internal/types"
)

// A function such as try takes one effect out of those of the function it is
// given, whose type is fn[Fail<e>, r](). When that function has two failures,
// either could be the e, and r the other. Taking the first would be a choice
// that the program does not show, so a place whose type arguments are unknown
// waits (types.Supply.SubRowDeferred), and what decides it is, in this order:
// that only one effect can reach it; a type that is stated or expected; and
// that the context allows only one of them to go on. Otherwise it is an error
// (SPEC.md section 7, "Several effects of one name").

// place is an effect of unknown type in the row of a function that a call, or
// the building of a value, takes.
type place struct {
	label  types.Type
	row    *types.EffectRow // it and the row variable beside it
	span   diag.Span        // the call
	name   string           // the called function
	result types.Type       // nil when it is not a call
}

// openPlaces notes the places among the parameters of a call, before its
// arguments are checked. The result is to be called after them: it decides the places that
// one effect alone can reach, so that what follows knows their types.
func (c *checker) openPlaces(b *body, span diag.Span, params []types.Type, result types.Type, name string) func() {
	first, waiting, unknown := len(b.places), len(b.deferred), len(b.unknownRows)
	for _, t := range params {
		pf, ok := types.Resolve(t).(*types.Func)
		if !ok || pf.Effects == nil {
			continue
		}
		row := types.ZonkRow(pf.Effects)
		if row.Tail == nil || !isMetaType(row.Tail) {
			continue // a second effect of the name has nowhere else to go
		}
		for _, l := range row.Labels {
			if len(types.FreeMetas(l)) > 0 {
				b.places = append(b.places, &place{label: l, row: pf.Effects, span: span, name: name, result: result})
			}
		}
	}
	mine := b.places[first:len(b.places):len(b.places)]
	if len(mine) == 0 {
		return func() {}
	}
	return func() {
		c.retryRows(b)
		// More effects may come out of what is still open inside the arguments.
		for _, d := range b.deferred[min(waiting, len(b.deferred)):] {
			if d != nil && !d.noType && d.unknown() {
				return
			}
		}
		for _, r := range b.unknownRows[unknown:] {
			if isMetaType(r) {
				return
			}
		}
		for _, p := range b.places[first+len(mine):] {
			if len(types.FreeMetas(p.label)) > 0 && len(c.reachPlace(b, p)) > 0 {
				return
			}
		}
		for _, p := range mine {
			if ls := c.reachPlace(b, p); len(ls) == 1 && len(types.FreeMetas(ls[0])) == 0 {
				_ = c.supply.Unify(p.label, ls[0])
				c.retryRows(b)
			}
		}
	}
}

// reachPlace lists the different effects that wait and could be the one of the
// place.
func (c *checker) reachPlace(b *body, at *place) []types.Type {
	q, _ := labelQName(at.label)
	var out []types.Type
	for _, p := range b.pending {
		sup := types.ZonkRow(p.sup)
		if p.done || !containsType(sup.Labels, at.label) {
			continue
		}
		closed := sup.Tail == nil || !isMetaType(sup.Tail)
		for _, l := range types.ZonkRow(p.row).Labels {
			if closed && containsType(sup.Labels, l) {
				continue // it has a place of its own
			}
			if lq, _ := labelQName(l); lq == q && types.Compatible(l, at.label) && !types.Equal(l, at.label) && !containsType(out, l) && !c.excluded(at.label, l) {
				out = append(out, l)
			}
		}
	}
	// Of several, one that the function names itself has its place there: the
	// Fail<f> of mapError passes through.
	if named := func(l types.Type) bool { return containsType(at.row.Labels, l) }; !allOf(out, named) {
		out = slices.DeleteFunc(out, named)
	}
	return out
}

func allOf(ts []types.Type, f func(types.Type) bool) bool {
	return !slices.ContainsFunc(ts, func(t types.Type) bool { return !f(t) })
}

// excluded reports whether the place has the type of a number literal where l has
// one that is no number: Ok(Err(-1)) says that the failure is a number.
func (c *checker) excluded(label, l types.Type) bool {
	args := typeArgs(l)
	for i, a := range typeArgs(label) {
		if m, ok := types.Resolve(a).(*types.Meta); ok && i < len(args) && c.notLiteral(m, args[i]) {
			return true
		}
	}
	return false
}

// otherPlace finds a place that is not the parameter of a call and that several
// known effects can reach: in a type argument, or in the row of a function that
// fails with a value of unknown type.
func (c *checker) otherPlace(b *body) *place {
	for _, p := range b.pending {
		sup := types.ZonkRow(p.sup)
		if p.done {
			continue
		}
		for _, l := range sup.Labels {
			if len(types.FreeMetas(l)) == 0 {
				continue
			}
			if at := (&place{label: l, row: p.sup, span: p.at}); len(c.reachPlace(b, at)) > 1 {
				return at
			}
		}
	}
	return nil
}

// fitPlace decides a place at the end of a body.
func (c *checker) fitPlace(b *body, at *place) {
	if len(types.FreeMetas(at.label)) == 0 {
		return
	}
	var cands, fit []types.Type
	for _, l := range c.reachPlace(b, at) {
		for _, m := range types.FreeMetas(l) {
			if d := c.literalDefault(m); d != nil {
				m.Ref = d
			}
		}
		if len(types.FreeMetas(l)) > 0 {
			setErrors(typeArgs(at.label)) // reported as an effect that is not known
			return
		}
		if !containsType(cands, l) {
			cands = append(cands, l)
		}
	}
	for _, l := range cands {
		if c.othersGoOn(b, at, cands, l) {
			fit = append(fit, l)
		}
	}
	if len(fit) == 0 {
		fit = cands // no choice works: the effect left over is reported
		if len(fit) > 1 {
			fit = fit[:1]
		}
	}
	switch len(fit) {
	case 0:
	case 1:
		_ = c.supply.Unify(at.label, fit[0])
	default:
		c.ambiguousPlace(at, fit)
		setErrors(typeArgs(at.label))
	}
}

func typeArgs(t types.Type) []types.Type {
	_, args := types.Spine(t)
	return args
}

// othersGoOn reports whether the context of the call allows the effects among
// cands other than taken.
func (c *checker) othersGoOn(b *body, at *place, cands []types.Type, taken types.Type) bool {
	for _, l := range cands {
		if !types.Equal(l, taken) && !allowed(b, types.ZonkRow(at.row).Tail, l, 0) {
			return false
		}
	}
	return true
}

// allowed reports whether an effect in the open row rest has a place wherever
// that row is included, going outwards through rows that are open themselves.
func allowed(b *body, rest, l types.Type, depth int) bool {
	for _, p := range b.pending {
		if p.done || rest == nil || types.ZonkRow(p.row).Tail != rest {
			continue
		}
		sup := types.ZonkRow(p.sup)
		if slices.ContainsFunc(sup.Labels, func(o types.Type) bool { return types.Compatible(l, o) }) {
			continue
		}
		if sup.Tail == nil || !isMetaType(sup.Tail) {
			return false
		}
		if sup.Tail != rest && depth < len(b.pending) && !allowed(b, sup.Tail, l, depth+1) {
			return false
		}
	}
	return true
}

// ambiguousPlace reports a place that several effects fit, with the type that
// would decide it.
func (c *checker) ambiguousPlace(at *place, fit []types.Type) {
	var shown []string
	for _, l := range fit {
		shown = append(shown, c.show(l)[0])
	}
	q, _ := labelQName(at.label)
	if at.result == nil {
		c.add(diag.Errorf(CodeAmbiguousEffect, at.span, "it is not known which %s is meant here: %s", c.qualify(q), strings.Join(shown, " or ")).
			WithNote("state the type of the value, as in `Type value = ...`"))
		return
	}
	name := at.name
	if name == "" {
		name = "this call"
	}
	d := diag.Errorf(CodeAmbiguousEffect, at.span, "it is not known which %s %s takes: %s", c.qualify(q), name, strings.Join(shown, " or "))
	// What the types would be with the first one.
	args, chosen := typeArgs(at.label), typeArgs(fit[0])
	var bound []*types.Meta
	for i, a := range args {
		if m, ok := types.Resolve(a).(*types.Meta); ok && i < len(chosen) {
			m.Ref = chosen[i]
			bound = append(bound, m)
		}
	}
	result, first := c.show(at.result)[0], c.show(chosen[0])[0]
	for _, m := range bound {
		m.Ref = nil
	}
	decides := false
	for _, m := range types.FreeMetas(at.result) {
		for _, b := range bound {
			decides = decides || m == b
		}
	}
	if decides && !strings.Contains(result, "?") {
		d = d.WithNote("state the type of the result: `%s result = ...`", result)
	} else {
		d = d.WithNote("state the type where the program uses it, as in a parameter: `(%s value) -> ...`", first)
	}
	c.add(d.WithNote("the other one is passed on"))
}
