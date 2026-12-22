package emit

// Pattern matching: arms are tried in order as nested tests on the layouts
// of declared types (layout.go).

import (
	"strconv"
	"strings"

	"kelp/internal/core"
)

// irrefutable reports whether p matches every value of its type.
func (e *emitter) irrefutable(p core.Pattern) bool {
	switch p := p.(type) {
	case *core.PWild, *core.PVar:
		return true
	case *core.PLit:
		return p.Lit != nil && p.Lit.Kind == core.LitUnit
	case *core.PCtor:
		if d := e.dataOf(p.Data); len(d.Ctors) != 1 {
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

// pat emits code testing subj against p and binding its variables, then
// calls inner to emit the code that runs on a match. When sure is set the
// pattern is known to match.
func (f *tfn) pat(b *block, p core.Pattern, subj gexpr, sure bool, inner func(*block)) {
	e := f.e
	test := func(c string) {
		if sure || c == "" {
			inner(b)
			return
		}
		ib := &block{}
		inner(ib)
		b.add("if " + cond(c) + " {\n" + ib.String() + "\n}")
	}
	if _, isVar := p.(*core.PVar); !isVar && !e.trivial(p) && strings.Contains(subj.code, "(") {
		// A converted value that may be looked at more than once.
		t := e.temp()
		b.add(t+" := "+subj.code, "_ = "+t)
		subj = pure(t)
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
		case core.LitInt, core.LitInt32:
			test(paren(subj.code) + " == " + strconv.FormatInt(l.Int, 10))
		case core.LitNumber:
			test(paren(subj.code) + " == " + numberText(l))
		case core.LitChar:
			test(paren(subj.code) + " == " + charText(l))
		case core.LitString:
			test(paren(subj.code) + " == " + quote(l.Str))
		default:
			e.fail("unknown literal pattern kind %d", l.Kind)
		}
	case *core.PCtor:
		subs := f.ctorFields(p, subj)
		c := f.ctorTest(p, subj.code)
		if c != "" && sure {
			// The other variants would need a value of Never.
			b.add("if !(" + c + ") {\n" + f.unreachable(core.SpanOf(p)) + "\n}")
			c = ""
		}
		if c != "" {
			ib := &block{}
			f.pats(ib, p.Args, subs, false, inner)
			b.add("if " + cond(c) + " {\n" + ib.String() + "\n}")
			return
		}
		f.pats(b, p.Args, subs, sure, inner)
	case *core.PTuple:
		subs := make([]gexpr, len(p.Elems))
		for i := range p.Elems {
			subs[i] = pure(paren(subj.code) + ".F" + itoa(i))
		}
		f.pats(b, p.Elems, subs, sure, inner)
	case *core.PRecord:
		ps, subs := make([]core.Pattern, len(p.Fields)), make([]gexpr, len(p.Fields))
		for i, fl := range p.Fields {
			ps[i], subs[i] = fl.Pat, pure(paren(subj.code)+"."+fieldName(fl.Label))
		}
		f.pats(b, ps, subs, sure, inner)
	default:
		e.fail("unknown pattern %T", p)
	}
}

// unreachable is the statement at a point the checker has proved is never
// reached.
func (f *tfn) unreachable(s diagSpan) string {
	return "panic(" + f.e.rt("Unreachable") + "[any](" + quote(spanString(s)) + "))"
}

// ctorTest is the condition that a value is of the pattern's variant, or ""
// when it always is.
func (f *tfn) ctorTest(p *core.PCtor, subj string) string {
	l := f.e.layoutOf(p.Data)
	subj = paren(subj)
	tag := itoa(p.Tag)
	if len(f.e.dataOf(p.Data).Ctors) == 1 {
		return ""
	}
	switch {
	case l.kind == layoutEnum:
		return subj + " == " + tag
	case l.nilCtor == p.Tag:
		return subj + " == nil"
	case l.nilCtor >= 0 && l.tagged:
		return subj + " != nil && " + subj + ".Tag == " + tag
	case l.nilCtor >= 0:
		return subj + " != nil"
	}
	return subj + ".Tag == " + tag
}

// ctorFields returns the fields of a variant pattern's subject, in the forms
// their patterns have.
func (f *tfn) ctorFields(p *core.PCtor, subj gexpr) []gexpr {
	d := f.e.dataOf(p.Data)
	if p.Tag >= len(d.Ctors) || len(d.Ctors[p.Tag].Fields) != len(p.Args) {
		f.e.fail("malformed pattern of %s", p.Data)
	}
	env, _ := f.e.instEnv(f.env, d.Params, p.TypeArgs, f.e.layoutOf(p.Data).erased)
	subs := make([]gexpr, len(p.Args))
	for i, a := range p.Args {
		if f.e.trivial(a) {
			continue
		}
		code := paren(subj.code) + "." + ctorField(d, p.Tag, i)
		subs[i] = pure(f.e.conv(code, view{d.Ctors[p.Tag].Fields[i], env}, view{core.TypeOf(a), f.env}))
	}
	return subs
}

// pats matches several subjects in order.
func (f *tfn) pats(b *block, ps []core.Pattern, subjs []gexpr, sure bool, inner func(*block)) {
	if len(ps) == 0 {
		inner(b)
		return
	}
	f.pat(b, ps[0], subjs[0], sure, func(ib *block) { f.pats(ib, ps[1:], subjs[1:], sure, inner) })
}

// match compiles a match whose value goes to k. The checker has proved the
// arms exhaustive.
func (f *tfn) match(b *block, m *core.Match, k cont) {
	e := f.e
	if len(m.Arms) == 0 {
		// A match on a type without values.
		f.add(b, "_ = "+f.expr(b, m.Scrutinee).code)
		f.add(b, f.unreachable(m.Span))
		return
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
			if !e.irrefutable(p) {
				return false
			}
		}
		return true
	}
	matchAll := func(bb *block, ps []core.Pattern, inner func(*block)) {
		f.pats(bb, ps, subjs, irref(ps), inner)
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
		f.add(b, f.unreachable(m.Span))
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
		sw.add(f.unreachable(m.Span))
	}
	f.add(b, "switch {\ndefault:\n"+sw.String()+"\n}")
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
