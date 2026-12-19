package emit

import (
	"strconv"

	"kelp/internal/core"
	"kelp/internal/diag"
)

// trivial reports whether p matches anything and binds nothing used.
func (e *emitter) trivial(p core.Pattern) bool {
	switch p := p.(type) {
	case *core.PWild:
		return true
	case *core.PVar:
		return !e.used[p.Var]
	case *core.PLit:
		return p.Lit != nil && p.Lit.Kind == core.LitUnit
	case *core.PTuple:
		for _, x := range p.Elems {
			if !e.trivial(x) {
				return false
			}
		}
		return true
	case *core.PRecord:
		for _, x := range p.Fields {
			if !e.trivial(x.Pat) {
				return false
			}
		}
		return true
	}
	return false
}

// binds reports whether p binds a used variable.
func (e *emitter) binds(p core.Pattern) bool {
	switch p := p.(type) {
	case *core.PVar:
		return e.used[p.Var]
	case *core.PCtor:
		for _, x := range p.Args {
			if e.binds(x) {
				return true
			}
		}
	case *core.PTuple:
		for _, x := range p.Elems {
			if e.binds(x) {
				return true
			}
		}
	case *core.PRecord:
		for _, x := range p.Fields {
			if e.binds(x.Pat) {
				return true
			}
		}
	}
	return false
}

// irrefutable reports whether p matches every value of its type.
func (e *emitter) irrefutable(p core.Pattern) bool {
	switch p := p.(type) {
	case *core.PWild, *core.PVar:
		return true
	case *core.PLit:
		return p.Lit != nil && p.Lit.Kind == core.LitUnit
	case *core.PCtor:
		if e.ctors[p.Data] != 1 {
			return false
		}
		for _, x := range p.Args {
			if !e.irrefutable(x) {
				return false
			}
		}
		return true
	case *core.PTuple:
		for _, x := range p.Elems {
			if !e.irrefutable(x) {
				return false
			}
		}
		return true
	case *core.PRecord:
		for _, x := range p.Fields {
			if !e.irrefutable(x.Pat) {
				return false
			}
		}
		return true
	}
	return false
}

// pat emits code that tests subj against p and binds its variables, then
// calls inner to emit the code that runs on a match, into the innermost
// block. When sure is set the pattern is known to match (a let), so no
// test is emitted.
func (f *fnCtx) pat(b *block, p core.Pattern, subj gexpr, sure bool, inner func(*block)) {
	e := f.e
	switch p := p.(type) {
	case *core.PWild:
		inner(b)
	case *core.PVar:
		if e.used[p.Var] {
			if subj.typ == "" {
				b.add(e.local(p.Var) + " := " + subj.code)
			} else {
				b.add("var " + e.local(p.Var) + " any = " + subj.code)
			}
		}
		inner(b)
	case *core.PLit:
		if p.Lit == nil {
			e.fail("literal pattern without literal")
		}
		var test string
		switch l := p.Lit; l.Kind {
		case core.LitUnit:
			inner(b)
			return
		case core.LitBool:
			test = assertTo(subj, "bool")
			if !l.Bool {
				test = "!" + paren(test)
			}
		case core.LitInt:
			test = assertTo(subj, "int32") + " == " + strconv.FormatInt(l.Int, 10)
		case core.LitInt64:
			test = assertTo(subj, "int64") + " == " + strconv.FormatInt(l.Int, 10)
		case core.LitFloat:
			test = assertTo(subj, "float64") + " == " + formatFloat(l.Float)
		case core.LitString:
			test = assertTo(subj, "string") + " == " + quote(l.Str)
		default:
			e.fail("unknown literal pattern kind %d", l.Kind)
		}
		if sure {
			inner(b)
			return
		}
		ib := &block{}
		inner(ib)
		b.add("if " + test + " {\n" + ib.String() + "\n}")
	case *core.PCtor:
		id := e.qual(p.Data.Module) + core.CtorIdent(p.Ctor)
		t := id
		if len(p.Args) > 0 {
			t = "*" + id
		}
		need := false
		for _, a := range p.Args {
			if !e.trivial(a) {
				need = true
			}
		}
		sure = sure || e.ctors[p.Data] == 1
		if subj.typ == t {
			sure = true
		}
		if sure && !need {
			inner(b)
			return
		}
		var v string
		ib := &block{}
		if need {
			v = e.temp()
			subs := make([]gexpr, len(p.Args))
			for i := range p.Args {
				subs[i] = pure(v+".F"+itoa(i), "")
			}
			if sure {
				b.add(v + " := " + assertTo(subj, t))
				f.pats(b, p.Args, subs, inner)
				return
			}
			f.pats(ib, p.Args, subs, inner)
			b.add("if " + v + ", ok := " + assertTo(subj, t) + "; ok {\n" + ib.String() + "\n}")
			return
		}
		inner(ib)
		x := paren(subj.code)
		if subj.typ != "" {
			x = "any(" + subj.code + ")"
		}
		b.add("if _, ok := " + x + ".(" + t + "); ok {\n" + ib.String() + "\n}")
	case *core.PTuple:
		if e.trivial(p) {
			inner(b)
			return
		}
		v := e.temp()
		b.add(v + " := " + assertTo(subj, "rt.Tuple"))
		e.needRT = true
		subs := make([]gexpr, len(p.Elems))
		for i := range p.Elems {
			subs[i] = pure(v+"["+itoa(i)+"]", "")
		}
		f.pats(b, p.Elems, subs, inner)
	case *core.PRecord:
		if e.trivial(p) {
			inner(b)
			return
		}
		v := e.temp()
		b.add(v + " := " + assertTo(subj, "*"+e.rt("Record")))
		var ps []core.Pattern
		var subs []gexpr
		for _, fl := range p.Fields {
			ps = append(ps, fl.Pat)
			subs = append(subs, pure(f.field(pure(v, "*rt.Record"), core.TypeOf(p), fl.Label), ""))
		}
		f.pats(b, ps, subs, inner)
	default:
		e.fail("unknown pattern %T", p)
	}
}

// pats matches several subjects in order.
func (f *fnCtx) pats(b *block, ps []core.Pattern, subjs []gexpr, inner func(*block)) {
	if len(ps) == 0 {
		inner(b)
		return
	}
	f.pat(b, ps[0], subjs[0], false, func(ib *block) { f.pats(ib, ps[1:], subjs[1:], inner) })
}

// match compiles a match: arms are tried in order, each a nest of tests;
// in return position every arm returns, otherwise the arms sit in a
// "switch { default: }" that each matching arm leaves with break.
func (f *fnCtx) match(b *block, m *core.Match, k cont) {
	e := f.e
	if len(m.Arms) == 0 {
		e.fail("match without arms")
	}
	// Patterns per arm, against a list of subjects. A tuple literal
	// scrutinee matched by tuple patterns is not built: its elements are
	// the subjects.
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
			if !e.irrefutable(p) {
				return false
			}
		}
		return true
	}
	where := quote(spanString(m.Span))
	if k.kind == kRet {
		for i, a := range m.Arms {
			old := f.at(a.Span)
			body := a.Body
			f.pats(b, armPats[i], subjs, func(ib *block) { f.tail(ib, body, k) })
			f.span = old
			if irref(armPats[i]) {
				return
			}
		}
		f.add(b, "return "+e.rt("Unreachable")+"("+where+")")
		return
	}
	if irref(armPats[0]) {
		old := f.at(m.Arms[0].Span)
		f.pats(b, armPats[0], subjs, func(ib *block) { f.tail(ib, m.Arms[0].Body, k) })
		f.span = old
		return
	}
	sw := &block{}
	complete := false
	for i, a := range m.Arms {
		old := f.at(a.Span)
		body := a.Body
		last := irref(armPats[i])
		f.pats(sw, armPats[i], subjs, func(ib *block) {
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
		sw.add(e.rt("Unreachable") + "(" + where + ")")
	}
	f.add(b, "switch {\ndefault:\n"+sw.String()+"\n}")
}

// tupleArms reports whether every arm pattern is a tuple pattern of n
// elements or matches anything without binding.
func (e *emitter) tupleArms(arms []*core.Arm, n int) bool {
	for _, a := range arms {
		switch p := a.Pat.(type) {
		case *core.PTuple:
			if len(p.Elems) != n {
				return false
			}
		case *core.PWild:
		case *core.PVar:
			if e.used[p.Var] {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func spanString(s diag.Span) string {
	if !s.IsValid() {
		return s.File
	}
	return s.String()
}
