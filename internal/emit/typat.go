package emit

// Pattern matching in the typed representation: arms are tried in order as
// nested tests on the variant layouts (doc/typed-representation.md,
// section 3).

import (
	"strconv"

	"kelp/internal/core"
	"kelp/internal/types"
)

// tIrrefutable reports whether p matches every value of its type.
func (e *temitter) tIrrefutable(p core.Pattern) bool {
	switch p := p.(type) {
	case *core.PWild, *core.PVar:
		return true
	case *core.PLit:
		return p.Lit != nil && p.Lit.Kind == core.LitUnit
	case *core.PCtor:
		if d := e.data[p.Data]; d == nil || len(d.Ctors) != 1 {
			return false
		}
		for _, x := range p.Args {
			if !e.tIrrefutable(x) {
				return false
			}
		}
		return true
	case *core.PTuple:
		for _, x := range p.Elems {
			if !e.tIrrefutable(x) {
				return false
			}
		}
		return true
	case *core.PRecord:
		for _, x := range p.Fields {
			if !e.tIrrefutable(x.Pat) {
				return false
			}
		}
		return true
	}
	return false
}

// pat emits code testing subj against p and binding its variables, then
// calls inner to emit the code that runs on a match. When sure is set the
// pattern is known to match.
func (f *tfn) pat(b *block, p core.Pattern, subj gexpr, sure bool, inner func(*block)) {
	e := f.e
	test := func(cond string) {
		if sure || cond == "" {
			inner(b)
			return
		}
		ib := &block{}
		inner(ib)
		b.add("if " + condParen(cond) + " {\n" + ib.String() + "\n}")
	}
	switch p := p.(type) {
	case *core.PWild:
		inner(b)
	case *core.PVar:
		if e.used[p.Var] {
			b.add(e.local(p.Var) + " := " + subj.code)
		}
		inner(b)
	case *core.PLit:
		if p.Lit == nil {
			e.fail("literal pattern without literal")
		}
		switch l := p.Lit; l.Kind {
		case core.LitUnit:
			inner(b)
		case core.LitBool:
			if l.Bool {
				test(subj.code)
			} else {
				test("!" + paren(subj.code))
			}
		case core.LitInt, core.LitInt64:
			test(paren(subj.code) + " == " + strconv.FormatInt(l.Int, 10))
		case core.LitFloat:
			test(paren(subj.code) + " == " + formatFloat(l.Float))
		case core.LitString:
			test(paren(subj.code) + " == " + quote(l.Str))
		default:
			e.fail("unknown literal pattern kind %d", l.Kind)
		}
	case *core.PCtor:
		d := e.data[p.Data]
		if d == nil {
			e.fail("no descriptor for type %s", p.Data)
		}
		l := e.layoutOf(p.Data)
		single := len(d.Ctors) == 1
		var cond string
		switch l.kind {
		case layoutEnum:
			if !single {
				var targs []string
				for i, prm := range d.Params {
					if isStar(prm.Kind) && i < len(p.TypeArgs) {
						targs = append(targs, e.gt(f.env, p.TypeArgs[i]))
					}
				}
				cond = paren(subj.code) + " == " + e.qual(p.Data.Module) + core.DataIdent(p.Data.Name) + typeArgList(targs) + "(" + itoa(p.Tag) + ")"
			}
		case layoutValue:
			if l.tagged {
				cond = paren(subj.code) + ".Tag == " + itoa(p.Tag)
			}
		case layoutPtr:
			switch {
			case l.nilCtor == p.Tag:
				cond = paren(subj.code) + " == nil"
			case l.nilCtor >= 0 && l.tagged:
				cond = paren(subj.code) + " != nil && " + paren(subj.code) + ".Tag == " + itoa(p.Tag)
			case l.nilCtor >= 0:
				cond = paren(subj.code) + " != nil"
			case l.tagged:
				cond = paren(subj.code) + ".Tag == " + itoa(p.Tag)
			}
		}
		subs := f.ctorFields(p, subj)
		args := func(ib *block) { f.pats(ib, p.Args, subs, inner) }
		if sure || cond == "" {
			args(b)
			return
		}
		ib := &block{}
		args(ib)
		b.add("if " + condParen(cond) + " {\n" + ib.String() + "\n}")
	case *core.PTuple:
		subs := make([]gexpr, len(p.Elems))
		for i := range p.Elems {
			subs[i] = pure(paren(subj.code)+".F"+itoa(i), "")
		}
		f.pats(b, p.Elems, subs, inner)
	case *core.PRecord:
		rt, ok := types.Resolve(core.TypeOf(p)).(*types.Record)
		if !ok {
			e.fail("record pattern of a non-record type")
		}
		var ps []core.Pattern
		var subs []gexpr
		for _, fl := range p.Fields {
			ps = append(ps, fl.Pat)
			subs = append(subs, pure(f.field(subj, rt, fl.Label), ""))
		}
		f.pats(b, ps, subs, inner)
	default:
		e.fail("unknown pattern %T", p)
	}
}

// condParen wraps a condition holding a composite literal brace.
func condParen(c string) string { return cond(c) }

// pats matches several subjects in order.
func (f *tfn) pats(b *block, ps []core.Pattern, subjs []gexpr, inner func(*block)) {
	if len(ps) == 0 {
		inner(b)
		return
	}
	f.pat(b, ps[0], subjs[0], false, func(ib *block) { f.pats(ib, ps[1:], subjs[1:], inner) })
}

// match compiles a match (see the boxed emitter's match for the shape).
func (f *tfn) match(b *block, m *core.Match, k cont) {
	e := f.e
	if len(m.Arms) == 0 {
		e.fail("match without arms")
	}
	var subjs []gexpr
	armPats := make([][]core.Pattern, len(m.Arms))
	if tup, ok := m.Scrutinee.(*core.Tuple); ok && e.tupleArms(m.Arms, len(tup.Elems)) {
		n := len(tup.Elems)
		for i, a := range m.Arms {
			if pt, ok := a.Pat.(*core.PTuple); ok {
				armPats[i] = pt.Elems
			} else {
				armPats[i] = make([]core.Pattern, n)
				for j := range armPats[i] {
					armPats[i][j] = &core.PWild{}
				}
			}
		}
		vs := f.values(b, tup.Elems)
		for j, v := range vs {
			inspected := false
			for i := range m.Arms {
				if !e.trivial(armPats[i][j]) {
					inspected = true
				}
			}
			switch {
			case !inspected:
				f.add(b, "_ = "+v.code)
			case isIdent(v.code):
			default:
				v = f.spill(b, v)
			}
			vs[j] = v
		}
		subjs = vs
	} else {
		s := f.expr(b, m.Scrutinee)
		allTrivial := true
		for i, a := range m.Arms {
			armPats[i] = []core.Pattern{a.Pat}
			if !e.trivial(a.Pat) {
				allTrivial = false
			}
		}
		if allTrivial {
			f.add(b, "_ = "+s.code)
		} else if !isIdent(s.code) {
			s = f.spill(b, s)
		}
		subjs = []gexpr{s}
	}
	irref := func(ps []core.Pattern) bool {
		for _, p := range ps {
			if !e.tIrrefutable(p) {
				return false
			}
		}
		return true
	}
	where := quote(spanString(m.Span))
	matchAll := func(bb *block, ps []core.Pattern, inner func(*block)) {
		if irref(ps) {
			f.patsSure(bb, ps, subjs, inner)
			return
		}
		f.pats(bb, ps, subjs, inner)
	}
	if k.kind == kRet {
		for i, a := range m.Arms {
			old := f.at(a.Span)
			body := a.Body
			matchAll(b, armPats[i], func(ib *block) { f.tail(ib, body, k) })
			f.span = old
			if irref(armPats[i]) {
				return
			}
		}
		f.add(b, "panic("+e.rt("Unreachable")+"[any]("+where+"))")
		return
	}
	if irref(armPats[0]) {
		old := f.at(m.Arms[0].Span)
		matchAll(b, armPats[0], func(ib *block) { f.tail(ib, m.Arms[0].Body, k) })
		f.span = old
		return
	}
	sw := &block{}
	complete := false
	for i, a := range m.Arms {
		old := f.at(a.Span)
		body := a.Body
		last := irref(armPats[i])
		matchAll(sw, armPats[i], func(ib *block) {
			f.tail(ib, body, k)
			if !last {
				ib.add("break")
			}
		})
		f.span = old
		if last {
			complete = true
			break
		}
	}
	if !complete {
		sw.add(e.rt("Unreachable") + "[any](" + where + ")")
	}
	f.add(b, "switch {\ndefault:\n"+sw.String()+"\n}")
}

// patsSure matches irrefutable patterns: bindings only, no tests.
func (f *tfn) patsSure(b *block, ps []core.Pattern, subjs []gexpr, inner func(*block)) {
	if len(ps) == 0 {
		inner(b)
		return
	}
	f.patSureDeep(b, ps[0], subjs[0], func(ib *block) { f.patsSure(ib, ps[1:], subjs[1:], inner) })
}

func (f *tfn) patSureDeep(b *block, p core.Pattern, subj gexpr, inner func(*block)) {
	switch p := p.(type) {
	case *core.PCtor:
		f.patsSure(b, p.Args, f.ctorFields(p, subj), inner)
	case *core.PTuple:
		subs := make([]gexpr, len(p.Elems))
		for i := range p.Elems {
			subs[i] = pure(paren(subj.code)+".F"+itoa(i), "")
		}
		f.patsSure(b, p.Elems, subs, inner)
	case *core.PRecord:
		rt := types.Resolve(core.TypeOf(p)).(*types.Record)
		var ps []core.Pattern
		var subs []gexpr
		for _, fl := range p.Fields {
			ps = append(ps, fl.Pat)
			subs = append(subs, pure(f.field(subj, rt, fl.Label), ""))
		}
		f.patsSure(b, ps, subs, inner)
	default:
		f.pat(b, p, subj, true, inner)
	}
}

// ctorFields returns the fields of a variant pattern's subject, unboxing
// the fields whose type is a higher-kinded parameter's application.
func (f *tfn) ctorFields(p *core.PCtor, subj gexpr) []gexpr {
	subs := make([]gexpr, len(p.Args))
	d := f.e.data[p.Data]
	typed, boxed, hkt := f.callEnvs(d.Params, p.TypeArgs)
	for i := range p.Args {
		code := paren(subj.code) + "." + ctorField(p.Ctor, i)
		if hkt && p.Tag < len(d.Ctors) && i < len(d.Ctors[p.Tag].Fields) {
			code = f.e.conv(code, d.Ctors[p.Tag].Fields[i], typed, boxed, false)
		}
		subs[i] = pure(code, "")
	}
	return subs
}
