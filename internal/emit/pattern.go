package emit

// Patterns on the layouts of declared types (layout.go): the tests and parts
// of a pattern, and patterns that bind without choosing. Matches with
// several arms are compiled in match.go.

import (
	"strings"

	"kelp/internal/core"
	"kelp/internal/types"
)

// bindPat binds the variables of a pattern that matches every value of its
// type, or would but for values of Never, to the parts of subj.
func (f *tfn) bindPat(b *block, p core.Pattern, subj gexpr) {
	e := f.e
	if _, isVar := p.(*core.PVar); !isVar && !e.trivial(p) {
		subj = f.settled(b, subj)
	}
	if v := e.boundVar(p); v != nil {
		b.add(e.local(v) + " := " + subj.code)
	}
	switch p := p.(type) {
	case *core.PWild, *core.PVar:
	case *core.PLit:
		if p.Lit == nil || p.Lit.Kind != core.LitUnit {
			e.fail("a literal in a pattern that has to match")
		}
	case *core.PAs:
		f.bindPat(b, p.Pat, subj)
	case *core.PCtor:
		if c := f.ctorTest(p.Data, p.Tag, subj.code); c != "" {
			// The other variants would need a value of Never.
			b.add("if !(" + c + ") {\n" + f.unreachable(core.SpanOf(p)) + "\n}")
		}
		ts := make([]types.Type, len(p.Args))
		for i, a := range p.Args {
			if !e.trivial(a) {
				ts[i] = core.TypeOf(a)
			}
		}
		for i, s := range f.ctorFields(p.Data, p.Tag, p.TypeArgs, subj, ts) {
			if ts[i] != nil {
				f.bindPat(b, p.Args[i], s)
			}
		}
	case *core.PTuple:
		for i, a := range p.Elems {
			f.bindPat(b, a, tuplePart(subj, i))
		}
	case *core.PRecord:
		for _, fl := range p.Fields {
			f.bindPat(b, fl.Pat, recordPart(subj, fl.Label))
		}
	case *core.PArray:
		// Only the empty array, of an element type without values.
	default:
		e.fail("unknown pattern %T in a binding", p)
	}
}

// settled gives a converted value, which may be looked at more than once, a
// name.
func (f *tfn) settled(b *block, subj gexpr) gexpr {
	if !strings.Contains(subj.code, "(") {
		return subj
	}
	t := f.e.temp()
	b.add(t+" := "+subj.code, "_ = "+t)
	return pure(t)
}

func tuplePart(subj gexpr, i int) gexpr { return pure(paren(subj.code) + ".F" + itoa(i)) }

func recordPart(subj gexpr, label string) gexpr {
	return pure(paren(subj.code) + "." + fieldName(label))
}

// unreachable is the statement at a point the checker has proved is never
// reached.
func (f *tfn) unreachable(s diagSpan) string {
	return "panic(" + f.e.rt("Unreachable") + "[any](" + quote(spanString(s)) + "))"
}

// ctorTest is the condition that a value is of variant tag, or "" when it
// always is.
func (f *tfn) ctorTest(data types.QName, tag int, subj string) string {
	l := f.e.layoutOf(data)
	subj = paren(subj)
	n := itoa(tag)
	if len(f.e.dataOf(data).Ctors) == 1 {
		return ""
	}
	switch {
	case l.kind == layoutEnum:
		return subj + " == " + n
	case l.nilCtor == tag:
		return subj + " == nil"
	case l.nilCtor >= 0 && l.tagged:
		return subj + " != nil && " + subj + ".Tag == " + n
	case l.nilCtor >= 0:
		return subj + " != nil"
	}
	return subj + ".Tag == " + n
}

// ctorFields returns the fields of a value of variant tag, each in the form
// of the type ts[i]; fields whose ts[i] is nil are left out.
func (f *tfn) ctorFields(data types.QName, tag int, targs []types.Type, subj gexpr, ts []types.Type) []gexpr {
	d := f.e.dataOf(data)
	if tag >= len(d.Ctors) || len(d.Ctors[tag].Fields) != len(ts) {
		f.e.fail("malformed pattern of %s", data)
	}
	env, _ := f.e.instEnv(f.env, d.Params, targs, f.e.layoutOf(data).erased)
	subs := make([]gexpr, len(ts))
	for i, t := range ts {
		if t == nil {
			continue
		}
		code := paren(subj.code) + "." + ctorField(d, tag, i)
		subs[i] = pure(f.e.conv(code, view{d.Ctors[tag].Fields[i], env}, view{t, f.env}))
	}
	return subs
}

// binds reports whether p binds a used variable.
func (e *emitter) binds(p core.Pattern) bool {
	found := false
	core.EachPattern(p, func(p core.Pattern) { found = found || e.boundVar(p) != nil })
	return found
}

// boundVar is the variable p itself binds, if anything uses it.
func (e *emitter) boundVar(p core.Pattern) *core.Var {
	if v := core.BoundVar(p); v != nil && e.used[v] {
		return v
	}
	return nil
}

// trivial reports whether p matches anything and binds nothing used.
func (e *emitter) trivial(p core.Pattern) bool {
	if e.boundVar(p) != nil {
		return false
	}
	switch p := p.(type) {
	case *core.PWild, *core.PVar:
		return true
	case *core.PLit:
		return p.Lit != nil && p.Lit.Kind == core.LitUnit
	case *core.PTuple, *core.PRecord, *core.PAs:
		for _, x := range core.SubPatterns(p) {
			if !e.trivial(x) {
				return false
			}
		}
		return true
	}
	return false
}
