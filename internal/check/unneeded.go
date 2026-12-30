package check

import (
	"cmp"
	"maps"
	"slices"
	"strings"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// Effects in the brackets of a function that it does not need (SPEC.md section 7,
// "Effects that are not needed"). The effects of a body reach the function's row through its
// calls (body.calls), so an effect of the row is needed when a call outside of every
// lambda has it left over behind the matches around it. A call of a function of this
// module needs an effect only if that function does; so two that call each other, and
// nothing else with the effect, do not need it.

// need is an effect in the brackets of a function of this module: the label with this
// index, or the row variable behind the last one.
type need struct {
	td *topDef
	i  int
}

// evidence is a place that needs an effect if all of the effects in when are needed. In a
// guess it is not known whether anything does: the effect comes out of a
// function that is given on, and all that was seen of it are functions of this module.
type evidence struct {
	when  []need
	guess bool
}

type needs map[need][]evidence

// reference is a function of a module that a body names, with its type there.
type reference struct {
	q types.QName
	t types.Type
}

func (c *checker) referTo(b *body, q types.QName, t types.Type) {
	if f, ok := t.(*types.Func); ok && b != nil && f.Effects != nil && (len(f.Effects.Labels) > 0 || q.Module == c.name) {
		b.refs = append(b.refs, reference{q, t})
	}
}

// declaredRow lists the effects in the brackets of a function, the row variable last.
func declaredRow(td *topDef) []types.Type {
	f, ok := td.scheme.Type.(*types.Func)
	if !ok || f.Effects == nil {
		return nil
	}
	out := slices.Clone(f.Effects.Labels)
	if f.Effects.Tail != nil {
		out = append(out, f.Effects.Tail)
	}
	return out
}

// listedAs finds the effect l of a call among those in the brackets of the called
// function, td, where it may stand with type variables. There are several when they do not tell it
// apart, and none for a function without a body.
func listedAs(td *topDef, l types.Type) (out []need) {
	if td == nil || td.fn == nil || td.native {
		return nil
	}
	for i, o := range declaredRow(td) {
		if sameName(o, l) && types.Compatible(generic(o), l) {
			out = append(out, need{td, i})
		}
	}
	return out
}

// noteNeeds finds what the body of td, whose types are all known, needs of the effects in its
// brackets.
func (c *checker) noteNeeds(td *topDef, b *body) {
	own := declaredRow(td)
	if len(own) == 0 || td.fn.Reqs == nil {
		return
	}
	if c.needs == nil {
		c.needs = needs{}
	}
	at := func(t types.Type) (out []need) {
		for i, l := range own {
			if types.Equal(l, t) || len(types.FreeMetas(t)) > 0 && sameName(l, t) {
				out = append(out, need{td, i})
			}
		}
		return out
	}
	for i, l := range own {
		if b.callsGo && isEffect(l, types.GoEffect) {
			// What a Go function does is worked out for one system and one version.
			c.needs[need{td, i}] = []evidence{{}}
		}
	}
	for _, k := range b.calls {
		if k.row == nil {
			continue
		}
		left, ok := c.leftOver(b, k)
		if !ok {
			continue
		}
		for _, l := range left {
			for _, n := range at(l.label) {
				switch {
				case l.given:
					c.needs[n] = append(c.needs[n], c.whence(b, own[n.i], l.of)...)
				case len(l.of) == 0:
					c.needs[n] = append(c.needs[n], evidence{})
				default:
					for _, o := range l.of {
						c.needs[n] = append(c.needs[n], evidence{when: []need{o}})
					}
				}
			}
		}
	}
}

// asked is an effect that a call asks for. In a call of a function of this module it is one of
// those in its brackets, the row variable for an effect that comes out of what the
// function is given.
type asked struct {
	label types.Type
	of    []need
	given bool
}

// leftOver lists the effects of a call that no match around it handles; ok is
// false for a call inside a lambda, which performs nothing where it stands.
func (c *checker) leftOver(b *body, k *effectCall) (left []asked, ok bool) {
	var callee *topDef
	if g, is := bare(k.fn).(*core.Global); is && g.Name.Module == c.name {
		if d := c.defByName[g.Name.Name]; d != nil && d.fn != nil && !d.native && d.fn.Reqs != nil {
			callee = d
		}
	}
	for _, l := range k.row.Labels {
		l = types.Zonk(l)
		left = append(left, asked{label: l, of: listedAs(callee, l)})
	}
	if k.row.Tail != nil {
		rest := &types.EffectRow{Tail: k.row.Tail}
		var of []need
		if callee != nil {
			of = []need{{callee, len(declaredRow(callee)) - 1}}
		}
		labels, tail := rowParts(rest)
		if tail != nil {
			labels = append(slices.Clone(labels), tail)
		}
		for _, l := range labels {
			left = append(left, asked{label: l, of: of, given: true})
		}
	}
	for r := k.amb; r != b.declared; {
		for _, h := range r.Labels {
			all := runtimeEffect(h)
			for i := 0; i < len(left); i++ {
				if types.Equal(left[i].label, h) {
					left = slices.Delete(left, i, i+1)
					if i--; !all {
						break
					}
				}
			}
		}
		next, is := r.Tail.(*types.EffectRow)
		if !is {
			return nil, false
		}
		r = next
	}
	return left, true
}

// whence says where an effect comes from that a call has from what it is given: from anything
// in the body that performs it or is a value with a function that does. when is what the call
// needs itself. Where nothing like that is seen, it is a guess that nothing needs the effect.
func (c *checker) whence(b *body, label types.Type, when []need) []evidence {
	has := func(t types.Type) bool {
		return types.Equal(label, t) || len(types.FreeMetas(t)) > 0 && sameName(label, t)
	}
	sure := []evidence{{when: when}}
	out := []evidence{{when: when, guess: true}}
	for _, k := range b.calls {
		if k.row == nil {
			continue
		}
		var callee *topDef // of this module
		r := k.row
		switch fn := bare(k.fn).(type) {
		case *core.Global:
			r = types.PureRow() // its own are below
			if fn.Name.Module == c.name {
				callee = c.defByName[fn.Name.Name]
			}
		case *core.Method:
			r = &types.EffectRow{Labels: r.Labels}
		}
		if labels, tail := rowParts(r); slices.ContainsFunc(labels, has) || tail != nil && has(tail) {
			return sure
		}
		for _, a := range k.args {
			if y, ok := a.(*coerceExpr); ok {
				a = y.x
			}
			switch bare(a).(type) {
			case *core.Lambda, *core.Global:
				continue // seen by what is in it, or below
			}
			switch t := core.TypeOf(a); {
			case t == nil || !performsAnywhere(t, has):
			case callee == nil || callee.fn == nil || callee.native:
				return sure
			case !closedRow(callee.scheme):
				out = append(out, evidence{when: append(slices.Clone(when), need{callee, len(declaredRow(callee)) - 1})})
			}
		}
	}
	for _, r := range b.refs {
		for _, l := range r.t.(*types.Func).Effects.Labels {
			if l = types.Zonk(l); !has(l) {
				continue
			}
			var of []need
			if r.q.Module == c.name {
				of = listedAs(c.defByName[r.q.Name], l)
			}
			if len(of) == 0 {
				return sure
			}
			for _, n := range of {
				out = append(out, evidence{when: append(slices.Clone(when), n)})
			}
		}
	}
	return out
}

// performsAnywhere reports whether t has an effect that is wanted, in a function or as an
// argument of a type.
func performsAnywhere(t types.Type, wanted func(types.Type) bool) bool {
	in := func(ts ...types.Type) bool {
		return slices.ContainsFunc(ts, func(t types.Type) bool { return t != nil && performsAnywhere(t, wanted) })
	}
	switch t := types.Resolve(t).(type) {
	case *types.Func:
		return in(t.Result) || in(t.Params...) || t.Effects != nil && in(t.Effects)
	case *types.EffectRow:
		labels, tail := rowParts(t)
		return slices.ContainsFunc(labels, wanted) || tail != nil && wanted(tail)
	case *types.App:
		return in(t.Fun, t.Arg)
	case *types.Each:
		return in(t.Fun, t.Of)
	case *types.Tuple:
		return in(t.Elems...)
	case *types.Record:
		return slices.ContainsFunc(t.Fields, func(f types.Field) bool { return in(f.Type) })
	case *types.Var:
		return wanted(t) // an argument Route<r>
	}
	return false
}

// known lists what is needed for certain, or with guesses all that may be, when what is in stays
// is needed anyway.
func (ns needs) known(guesses bool, stays map[need]bool) map[need]bool {
	out := maps.Clone(stays)
	for more := true; more; {
		more = false
		for n, es := range ns {
			if !out[n] && slices.ContainsFunc(es, func(e evidence) bool {
				return (guesses || !e.guess) && !slices.ContainsFunc(e.when, func(w need) bool { return !out[w] })
			}) {
				out[n], more = true, true
			}
		}
	}
	return out
}

// staying is known together with what stays in the brackets although the function does not need
// it, beside what it does need in an alias: who calls it needs that, too. With goToo that counts for
// Go as well, though it is not to come by an alias.
func (c *checker) staying(guesses, goToo bool) (map[need]bool, []*surplus) {
	stays := map[need]bool{}
	for {
		needed := c.needs.known(guesses, stays)
		found := c.surplusOf(needed)
		before := len(stays)
		for _, td := range c.defs {
			if td.fn == nil {
				continue
			}
			i := slices.IndexFunc(found, func(s *surplus) bool { return s.td == td })
			for j, l := range declaredRow(td) {
				n := need{td, j}
				if (i < 0 || !slices.Contains(found[i].at, n)) && (goToo || needed[n] || !isEffect(l, types.GoEffect)) {
					stays[n] = true
				}
			}
		}
		if len(stays) == before {
			return needed, found
		}
	}
}

// proven marks a fix that needs no trial (Way): a function with fewer effects fits wherever it
// is used, and what else could be wrong was tried here.
type proven struct{}

// surplus is what the brackets of a function list and the function does not need.
type surplus struct {
	td    *topDef
	items []syntax.Type
	at    []need
}

// unneededEffects reports the effects that functions list and do not need, in a module
// without other errors.
func (c *checker) unneededEffects() {
	if c.needs == nil || c.cfg.loose {
		return
	}
	_, found := c.staying(false, true)
	_, sure := c.staying(true, true)
	for _, group := range c.together(c.withGuesses(found, sure)) {
		c.reportSurplus(group)
	}
	needed, _ := c.staying(true, false)
	c.goByAlias(needed)
}

// withGuesses returns found, where sure are those that rest on no guess: a guess is right when
// the module can do without the effects.
func (c *checker) withGuesses(found, sure []*surplus) []*surplus {
	isSure := func(s *surplus) bool {
		return slices.ContainsFunc(sure, func(o *surplus) bool { return o.td == s.td && len(o.items) == len(s.items) })
	}
	edits := func(ss []*surplus) (out []diag.TextEdit) {
		for _, s := range ss {
			out = append(out, c.without(s)...)
		}
		return out
	}
	if !slices.ContainsFunc(found, func(s *surplus) bool { return !isSure(s) }) || c.checksWith(edits(found)) {
		return found
	}
	var right []*surplus
	for _, group := range c.together(found) {
		if !slices.ContainsFunc(group, func(s *surplus) bool { return !isSure(s) }) || c.checksWith(edits(group)) {
			right = append(right, group...)
		}
	}
	if c.checksWith(edits(right)) {
		return right
	}
	return sure
}

// together joins those that need each other's effects: they are one mistake.
func (c *checker) together(found []*surplus) (groups [][]*surplus) {
	found = slices.Clone(found)
	for len(found) > 0 {
		group := []*surplus{found[0]}
		found = found[1:]
		for i := 0; i < len(group); i++ {
			found = slices.DeleteFunc(found, func(s *surplus) bool {
				if c.asks(s, group[i]) || c.asks(group[i], s) {
					group = append(group, s)
					return true
				}
				return false
			})
		}
		slices.SortStableFunc(group, func(a, b *surplus) int {
			return cmp.Compare(a.td.span.Start.Offset, b.td.span.Start.Offset)
		})
		groups = append(groups, group)
	}
	return groups
}

// asks reports whether s lists an effect because of one that o lists.
func (c *checker) asks(s, o *surplus) bool {
	return slices.ContainsFunc(s.at, func(n need) bool {
		return slices.ContainsFunc(c.needs[n], func(e evidence) bool {
			return slices.ContainsFunc(e.when, func(w need) bool { return slices.Contains(o.at, w) })
		})
	})
}

func (c *checker) surplusOf(needed map[need]bool) []*surplus {
	var out []*surplus
	for _, td := range c.defs {
		if !c.isHeld(td) {
			continue
		}
		s := &surplus{td: td}
		own := declaredRow(td)
		for _, it := range td.fn.Reqs.Items {
			var at []need
			for _, l := range c.effectsIn(td, it) {
				if i := slices.IndexFunc(own, func(o types.Type) bool { return types.Equal(o, l) }); i >= 0 {
					at = append(at, need{td, i})
				}
			}
			if len(at) == 0 || slices.ContainsFunc(at, func(n need) bool { return needed[n] || c.isMark(td, own[n.i]) }) {
				continue
			}
			s.items, s.at = append(s.items, it), append(s.at, at...)
		}
		if len(s.items) > 0 {
			out = append(out, s)
		}
	}
	return out
}

// isHeld reports whether td may list only what it needs. Nobody calls main, and any program may
// begin with main[Go, Async]; what library requires is what Go supplies.
func (c *checker) isHeld(td *topDef) bool {
	return td.fn != nil && !td.native && td.fn.Reqs != nil && td.fn.Body != nil && !isMain(td) && !(td.name == "library" && len(td.fn.Params) == 1)
}

// isMark reports whether an effect says something by being listed: that td is a test or a
// benchmark, that a cancelled task may stop in it (Async), or whatever an effect without operations
// stands for.
func (c *checker) isMark(td *topDef, l types.Type) bool {
	q, _ := labelQName(l)
	e := c.effectOf(q)
	return e != nil && len(e.Ops) == 0 && q != types.GoEffect ||
		td.isTest && q == types.TestEffect || td.isBench && q == types.BenchEffect
}

// effectsIn lists the effects that one entry of a function's brackets stands for: none for
// a class, several for an alias.
func (c *checker) effectsIn(td *topDef, it syntax.Type) []types.Type {
	row := c.convReqs(&syntax.Requirements{Items: []syntax.Type{it}}, td.tvs)
	if row.row != nil {
		return []types.Type{row.row}
	}
	return row.labels
}

// checksWith tries the module with some edits.
func (c *checker) checksWith(edits []diag.TextEdit) bool {
	src := c.mod.Text(diag.Span{End: c.mod.Span().End})
	p := &patch{old: []byte(src), text: src}
	edits = slices.Clone(edits)
	slices.SortStableFunc(edits, func(a, b diag.TextEdit) int { return cmp.Compare(b.Span.Start.Offset, a.Span.Start.Offset) })
	for _, e := range edits {
		if !p.apply(e.Span.Start.Offset, e.Span.End.Offset, e.NewText) {
			return false
		}
	}
	m, ds := syntax.Parse(c.file, []byte(p.text))
	if len(ds) > 0 {
		return false
	}
	cfg := *c.cfg
	cfg.loose = true
	_, ds = Check(&cfg, m)
	return !slices.ContainsFunc(ds, func(d diag.Diagnostic) bool { return !afterOthers(d) })
}

// without are the edits that take a surplus out of the brackets.
func (c *checker) without(s *surplus) []diag.TextEdit {
	reqs := s.td.fn.Reqs
	if len(s.items) == len(reqs.Items) {
		return []diag.TextEdit{{Span: reqs.Span()}}
	}
	return dropItems(reqs.Items, s.items)
}

// dropItems are the edits that take some, but not all entries out of a list in brackets.
func dropItems(items, drop []syntax.Type) []diag.TextEdit {
	var out []diag.TextEdit
	kept := false
	for i, it := range items {
		if !slices.Contains(drop, it) {
			kept = true
			continue
		}
		at := it.Span()
		if kept {
			at.Start = items[i-1].Span().End
		} else {
			at.End = items[i+1].Span().Start
		}
		if n := len(out); n > 0 && out[n-1].Span.End == at.Start {
			out[n-1].Span.End = at.End
		} else {
			out = append(out, diag.TextEdit{Span: at})
		}
	}
	return out
}

func (c *checker) reportSurplus(group []*surplus) {
	names := func(s *surplus) string {
		var out []string
		for _, it := range s.items {
			out = append(out, c.mod.Text(it.Span()))
		}
		return andJoin(out)
	}
	first := group[0]
	d := diag.Errorf(CodeUnneededEffect, first.items[0].Span(), "%s requires %s, which nothing in it needs", first.td.name, names(first))
	var edits []diag.TextEdit
	var from []string
	for i, s := range group {
		edits = append(edits, c.without(s)...)
		from = append(from, names(s)+" from the requirements of "+s.td.name)
		if i > 0 {
			d = d.WithRelated(s.items[0].Span(), "nor does %s need %s", s.td.name, names(s))
		}
	}
	d = d.WithFix("remove "+strings.Join(from, ", and "), edits...)
	d.Detail = proven{}
	c.add(d)
}

// goByAlias reports the aliases that bring Go to functions which need others of their
// effects, but not Go. An alias may be wider than what one function needs, except for Go, which says
// that anything may happen.
func (c *checker) goByAlias(needed map[need]bool) {
	type use struct {
		td *topDef
		it *syntax.TypeName
	}
	var names []string
	too, right := map[string][]use{}, map[string][]use{}
	for _, td := range c.defs {
		if td.fn == nil || td.fn.Reqs == nil {
			continue
		}
		own := declaredRow(td)
		i := slices.IndexFunc(own, func(l types.Type) bool { return isEffect(l, types.GoEffect) })
		for _, it := range td.fn.Reqs.Items {
			row := c.effectsIn(td, it)
			if i < 0 || len(row) < 2 || !slices.ContainsFunc(row, func(l types.Type) bool { return isEffect(l, types.GoEffect) }) {
				continue
			}
			name := it.(*syntax.TypeName)
			key := name.Name.String()
			if !slices.Contains(names, key) {
				names = append(names, key)
			}
			if c.isHeld(td) && !needed[need{td, i}] {
				if slices.ContainsFunc(row, func(l types.Type) bool {
					j := slices.IndexFunc(own, func(o types.Type) bool { return types.Equal(o, l) })
					return needed[need{td, j}] || c.isMark(td, l)
				}) {
					too[key] = append(too[key], use{td, name})
				}
			} else {
				right[key] = append(right[key], use{td, name})
			}
		}
	}
	for _, name := range names {
		us := too[name]
		if len(us) == 0 {
			continue
		}
		d := diag.Errorf(CodeUnneededEffect, us[0].it.Span(), "%s gets Go from %s, and nothing in it needs Go", us[0].td.name, name)
		for i, u := range us[1:] {
			if i == 3 {
				d = d.WithNote("and %d more functions like these", len(us)-4)
				break
			}
			d = d.WithRelated(u.it.Span(), "nor does %s need it", u.td.name)
		}
		d = d.WithNote("Go lets a function do anything, so an alias is not to bring it along: take it out of %s, and list it beside %s where it is needed", name, name)
		var edits []diag.TextEdit
		for _, decl := range c.mod.Decls {
			// Another module may need the Go of an alias that it sees.
			if t, ok := decl.(*syntax.TypeDecl); ok && syntax.IsPrivateName(name) && t.Kind == syntax.TypeRequirements && t.Name.Text == name {
				for i, it := range t.Reqs.Items {
					if n, ok := it.(*syntax.TypeName); ok && n.Name.String() == "Go" && len(t.Reqs.Items) > 1 {
						edits = dropItems(t.Reqs.Items, []syntax.Type{t.Reqs.Items[i]})
					}
				}
			}
		}
		if len(edits) > 0 {
			for _, u := range right[name] {
				if !slices.ContainsFunc(u.td.fn.Reqs.Items, func(it syntax.Type) bool {
					n, ok := it.(*syntax.TypeName)
					return ok && n.Name.String() == "Go"
				}) {
					edits = append(edits, c.insert(u.it.Span().End, ", Go"))
				}
			}
			if c.checksWith(edits) {
				d = d.WithFix("take Go out of "+name+", and add it where it is needed", edits...)
			}
		}
		d.Detail = proven{}
		c.add(d)
	}
}
