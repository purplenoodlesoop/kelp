package types

import (
	"strconv"
	"strings"
)

// Printer renders types, schemes and kinds in Kelp's type syntax (SPEC.md
// section 5). Its output depends only on its input and Qualify, never on
// map order or pointers.
//
// Format:
//
//	(String, Int) -> User                       pure function
//	{ Users, Fail<String> } (String) -> User    function with effects
//	{ Users, e } (a) -> b                       open row: the tail is listed last
//	({} (a) -> b, f<a>) -> f<b>                 a pure function in a parameter
//	                                            position always shows "{}"
//	{ String id, String name | r }              open record
//	(a, b)   Option<Int>   f<a>   Unit
//	{ Show<a> } (Array<a>) -> String            scheme: constraints first in
//	                                            the function's braces
//
// Unsolved metas print as "?N"; solved metas print as their solution. Row
// variables print by name; the hidden row variable of implicit effect
// polymorphism is an ordinary variable here (doc/architecture.md).
type Printer struct {
	// Qualify renders a QName. Nil means DefaultQualify. The checker passes
	// one that uses the aliases in scope of the module being checked.
	Qualify func(QName) string
}

// DefaultQualify renders Std.Prelude names bare (they are in scope
// everywhere), Std.Go names as "Go.Name", Go types as "import/path.Name",
// and everything else as "Module.Name".
func DefaultQualify(q QName) string {
	switch {
	case q.Module == "" || q.Module == PreludeModule:
		return q.Name
	case q.Module == GoModule:
		return "Go." + q.Name
	}
	if pkg, ok := q.GoPackage(); ok {
		return pkg + "." + q.Name
	}
	return q.Module + "." + q.Name
}

// TypeString renders t with the default printer.
func TypeString(t Type) string { return (&Printer{}).Type(t) }

// SchemeString renders s with the default printer.
func SchemeString(s *Scheme) string { return (&Printer{}).Scheme(s) }

// KindString renders k.
func KindString(k Kind) string {
	var b strings.Builder
	writeKind(&b, k, false)
	return b.String()
}

// Type renders a type.
func (p *Printer) Type(t Type) string {
	var b strings.Builder
	p.write(&b, t)
	return b.String()
}

// Constraint renders "Class<Type>".
func (p *Printer) Constraint(c Constraint) string {
	return p.qualify(c.Class) + "<" + p.Type(c.Type) + ">"
}

// Scheme renders a scheme as source would write it: when its type is a
// function, the constraints join the function's requirement braces before
// its effects; otherwise they are written in braces before the type.
// Quantifiers are implicit.
func (p *Printer) Scheme(s *Scheme) string {
	var b strings.Builder
	cs := make([]string, len(s.Constraints))
	for i, c := range s.Constraints {
		cs[i] = p.Constraint(c)
	}
	if f, ok := Resolve(s.Type).(*Func); ok {
		p.writeFunc(&b, f, cs, false)
		return b.String()
	}
	if len(cs) > 0 {
		b.WriteString("{ " + strings.Join(cs, ", ") + " } ")
	}
	p.write(&b, s.Type)
	return b.String()
}

// Kind renders a kind: "Type", "Effect", "EffectRow", "KFieldRow",
// "Type -> Type", "(Type -> Type) -> Type".
func (p *Printer) Kind(k Kind) string { return KindString(k) }

func (p *Printer) qualify(q QName) string {
	if p.Qualify != nil {
		return p.Qualify(q)
	}
	return DefaultQualify(q)
}

func (p *Printer) write(b *strings.Builder, t Type) {
	t = Resolve(t)
	switch t := t.(type) {
	case nil:
		b.WriteString("<nil>")
	case *Meta:
		b.WriteString("?" + strconv.Itoa(t.ID))
	case *Var:
		p.writeVar(b, t)
	case *Con:
		b.WriteString(p.qualify(t.Name))
	case *App:
		head, args := Spine(t)
		switch head.(type) {
		case *Con, *Var, *Meta:
			p.write(b, head)
		default:
			b.WriteByte('(')
			p.write(b, head)
			b.WriteByte(')')
		}
		b.WriteByte('<')
		p.list(b, args)
		b.WriteByte('>')
	case *Func:
		p.writeFunc(b, t, nil, false)
	case *Tuple:
		b.WriteByte('(')
		p.list(b, t.Elems)
		b.WriteByte(')')
	case *Record:
		fields, tail := flattenRecord(t)
		if len(fields) == 0 && tail == nil {
			b.WriteString("{}")
			return
		}
		b.WriteString("{ ")
		for i, f := range fields {
			if i > 0 {
				b.WriteString(", ")
			}
			p.write(b, f.Type)
			b.WriteString(" " + f.Label)
		}
		if tail != nil {
			if len(fields) > 0 {
				b.WriteByte(' ')
			}
			b.WriteString("| ")
			p.write(b, tail)
		}
		b.WriteString(" }")
	case *EffectRow:
		labels, tail := flattenEffects(t)
		if len(labels) == 0 && tail != nil {
			p.write(b, tail)
			return
		}
		p.writeReqs(b, nil, labels, tail)
	default:
		b.WriteString("<unknown type>")
	}
}

func (p *Printer) writeVar(b *strings.Builder, v *Var) {
	if v.Name == "" {
		b.WriteString("t" + strconv.Itoa(v.ID))
		return
	}
	b.WriteString(v.Name)
}

// writeFunc renders a function type. constraints are extra leading items
// for the braces (a scheme's constraints). paramPos is set when the
// function is itself a parameter of a function type; a pure function there
// prints "{}" so that it never reads as implicitly effect-polymorphic.
func (p *Printer) writeFunc(b *strings.Builder, f *Func, constraints []string, paramPos bool) {
	labels, tail := flattenEffects(f.Effects)
	switch {
	case len(constraints) > 0 || len(labels) > 0 || tail != nil:
		p.writeReqs(b, constraints, labels, tail)
		b.WriteByte(' ')
	case paramPos:
		b.WriteString("{} ")
	}
	b.WriteByte('(')
	for i, t := range f.Params {
		if i > 0 {
			b.WriteString(", ")
		}
		if pf, ok := Resolve(t).(*Func); ok {
			p.writeFunc(b, pf, nil, true)
		} else {
			p.write(b, t)
		}
	}
	b.WriteString(") -> ")
	p.write(b, f.Result)
}

// writeReqs renders "{ C<a>, E1, E2<T>, tail }", or "{}" when empty.
func (p *Printer) writeReqs(b *strings.Builder, constraints []string, labels []Type, tail Type) {
	if len(constraints) == 0 && len(labels) == 0 && tail == nil {
		b.WriteString("{}")
		return
	}
	b.WriteString("{ ")
	n := 0
	sep := func() {
		if n > 0 {
			b.WriteString(", ")
		}
		n++
	}
	for _, c := range constraints {
		sep()
		b.WriteString(c)
	}
	for _, l := range labels {
		sep()
		p.write(b, l)
	}
	if tail != nil {
		sep()
		p.write(b, tail)
	}
	b.WriteString(" }")
}

func (p *Printer) list(b *strings.Builder, ts []Type) {
	for i, t := range ts {
		if i > 0 {
			b.WriteString(", ")
		}
		p.write(b, t)
	}
}

// flattenRecord follows solved tails so that a partially solved record
// prints as one row.
func flattenRecord(r *Record) ([]Field, Type) {
	fields := r.Fields
	tail := Resolve(r.Tail)
	for {
		next, ok := tail.(*Record)
		if !ok {
			return fields, tail
		}
		fields = append(append([]Field(nil), fields...), next.Fields...)
		tail = Resolve(next.Tail)
	}
}

func flattenEffects(r *EffectRow) ([]Type, Type) {
	if r == nil {
		return nil, nil
	}
	labels := r.Labels
	tail := Resolve(r.Tail)
	for {
		next, ok := tail.(*EffectRow)
		if !ok {
			return labels, tail
		}
		labels = append(append([]Type(nil), labels...), next.Labels...)
		tail = Resolve(next.Tail)
	}
}

func writeKind(b *strings.Builder, k Kind, nested bool) {
	k = ResolveKind(k)
	switch k := k.(type) {
	case BaseKind:
		switch k {
		case KStar:
			b.WriteString("Type")
		case KEffect:
			b.WriteString("Effect")
		case KEffectRow:
			b.WriteString("EffectRow")
		case KFieldRow:
			b.WriteString("KFieldRow")
		}
	case *KArrow:
		if nested {
			b.WriteByte('(')
		}
		writeKind(b, k.From, true)
		b.WriteString(" -> ")
		writeKind(b, k.To, false)
		if nested {
			b.WriteByte(')')
		}
	case *KMeta:
		b.WriteString("?k" + strconv.Itoa(k.ID))
	default:
		b.WriteString("<nil kind>")
	}
}
