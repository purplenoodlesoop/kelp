package types

import (
	"strconv"
	"strings"
)

// Printer renders types, schemes and kinds in Line syntax. Its output
// depends only on its input and Qualify, never on map order or pointers.
//
// Format: "(String, Int) -> User ! {Users, Fail<String>}",
// "{ id: String, name: String | r }", "(a, b)", "Option<Int>", "f<a>",
// "(Array<a>) -> String where Show<a>". A pure function prints without
// "!". Unsolved metas print as "?N"; solved metas print as their solution.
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

// Scheme renders a scheme as its type followed by "where" and its
// constraints. Quantifiers are implicit, as in source.
func (p *Printer) Scheme(s *Scheme) string {
	if len(s.Constraints) == 0 {
		return p.Type(s.Type)
	}
	cs := make([]string, len(s.Constraints))
	for i, c := range s.Constraints {
		cs[i] = p.Constraint(c)
	}
	return p.Type(s.Type) + " where " + strings.Join(cs, ", ")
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
		b.WriteByte('(')
		p.list(b, t.Params)
		b.WriteString(") -> ")
		labels, tail := flattenEffects(t.Effects)
		effectful := len(labels) > 0 || tail != nil
		if _, resultIsFunc := Resolve(t.Result).(*Func); resultIsFunc && effectful {
			b.WriteByte('(')
			p.write(b, t.Result)
			b.WriteByte(')')
		} else {
			p.write(b, t.Result)
		}
		if effectful {
			b.WriteString(" ! ")
			if len(labels) == 0 {
				p.write(b, tail)
			} else {
				p.writeRow(b, labels, tail)
			}
		}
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
			b.WriteString(f.Label + ": ")
			p.write(b, f.Type)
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
		p.writeRow(b, labels, tail)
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

func (p *Printer) writeRow(b *strings.Builder, labels []Type, tail Type) {
	b.WriteByte('{')
	p.list(b, labels)
	if tail != nil {
		b.WriteString(" | ")
		p.write(b, tail)
	}
	b.WriteByte('}')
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
