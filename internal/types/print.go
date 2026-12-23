package types

import (
	"slices"
	"strconv"
	"strings"
)

// Printer renders types, schemes and kinds in Kelp's type syntax (SPEC.md
// section 5). Its output depends only on its input and Qualify, never on
// map order or pointers.
//
// Format:
//
//	User fn(String, Int)                        pure function
//	User fn[Users, Fail<String>](String)        function with effects
//	b fn[Users, r](a)                           open row: the variable is listed last
//	fn(User)                                    function returning nothing
//	Int fn(Int) fn(Int)                         function returning a function
//	(String id, String name)                    anonymous record
//	(a, b)   Option<Int>   f<a>   ()
//	String fn[Show<a>](Array<a>)                scheme: constraints first in
//	                                            the function's brackets
//
// Unsolved metas print as "?N"; solved metas print as their solution.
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
// function, the constraints join the function's requirement brackets before
// its effects; otherwise they are written in brackets before the type.
// Quantifiers are implicit.
func (p *Printer) Scheme(s *Scheme) string {
	var b strings.Builder
	cs := make([]string, len(s.Constraints))
	for i, c := range s.Constraints {
		cs[i] = p.Constraint(c)
	}
	if f, ok := Resolve(s.Type).(*Func); ok {
		p.writeFunc(&b, f, cs)
		return b.String()
	}
	if len(cs) > 0 {
		b.WriteString("[" + strings.Join(cs, ", ") + "] ")
	}
	p.write(&b, s.Type)
	return b.String()
}

// Kind renders a kind: "Type", "Effect", "EffectRow", "Type -> Type", "(Type -> Type) -> Type".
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
		if l, ok := t.Name.Label(); ok {
			b.WriteString(strconv.Quote(l.Name))
			return
		}
		if t.Name.IsGoExact() {
			p.writeExact(b, t.Name, nil)
			return
		}
		q := t.Name
		if q.GoHidden() {
			q.Name = strings.TrimPrefix(q.Name, GoHiddenPrefix)
		}
		b.WriteString(p.qualify(q))
	case *App:
		head, args := Spine(t)
		if c, ok := head.(*Con); ok && c.Name.IsGoExact() {
			p.writeExact(b, c.Name, args)
			return
		}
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
		p.writeFunc(b, t, nil)
	case *Tuple:
		b.WriteByte('(')
		p.list(b, t.Elems)
		b.WriteByte(')')
	case *Each:
		p.writeEach(b, t)
	case *Record:
		if t.Hidden != nil {
			p.writeEach(b, t.Hidden)
			return
		}
		b.WriteByte('(')
		for i, f := range sortedFields(t.Fields) {
			if i > 0 {
				b.WriteString(", ")
			}
			p.write(b, f.Type)
			b.WriteString(" " + f.Label)
		}
		b.WriteByte(')')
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

func (p *Printer) writeEach(b *strings.Builder, e *Each) {
	b.WriteString("Each<")
	p.list(b, []Type{e.Fun, e.Of})
	b.WriteByte('>')
}

func (p *Printer) writeVar(b *strings.Builder, v *Var) {
	if v.Name == "" {
		b.WriteString("t" + strconv.Itoa(v.ID))
		return
	}
	b.WriteString(v.Name)
}

// writeFunc renders a function type. constraints are extra leading items
// for the brackets (a scheme's constraints).
func (p *Printer) writeFunc(b *strings.Builder, f *Func, constraints []string) {
	if c, ok := Resolve(f.Result).(*Con); !ok || c.Name != Unit.Name {
		p.write(b, f.Result)
		b.WriteByte(' ')
	}
	b.WriteString("fn")
	labels, tail := flattenEffects(f.Effects)
	if len(constraints) > 0 || len(labels) > 0 || tail != nil {
		p.writeReqs(b, constraints, labels, tail)
	}
	b.WriteByte('(')
	p.list(b, f.Params)
	b.WriteByte(')')
}

// writeReqs renders "[C<a>, E1, E2<T>, tail]", or "[]" when empty.
func (p *Printer) writeReqs(b *strings.Builder, constraints []string, labels []Type, tail Type) {
	b.WriteByte('[')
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
	b.WriteByte(']')
}

func (p *Printer) list(b *strings.Builder, ts []Type) {
	for i, t := range ts {
		if i > 0 {
			b.WriteString(", ")
		}
		p.write(b, t)
	}
}

// sortedFields returns the fields in order of label.
func sortedFields(fs []Field) []Field {
	byLabel := func(a, b Field) int { return strings.Compare(a.Label, b.Label) }
	if slices.IsSortedFunc(fs, byLabel) {
		return fs
	}
	fs = slices.Clone(fs)
	slices.SortStableFunc(fs, byLabel)
	return fs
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
			return dropRepeats(labels), tail
		}
		labels = append(append([]Type(nil), labels...), next.Labels...)
		tail = Resolve(next.Tail)
	}
}

// countsOnce reports whether a row holds the effect at most once: Go and
// Async, which no program handles, so that needing one twice is needing it
// once (SPEC.md section 5).
func countsOnce(l Type) bool {
	q, ok := labelHead(l)
	return ok && (q == GoEffect || q == AsyncEffect)
}

// dropRepeats leaves out the repeated occurrences of the effects that count
// once.
func dropRepeats(labels []Type) []Type {
	first := map[QName]bool{}
	out, repeated := labels, false
	for i, l := range labels {
		if countsOnce(l) {
			q, _ := labelHead(l)
			if first[q] {
				if !repeated {
					out, repeated = append([]Type(nil), labels[:i]...), true
				}
				continue
			}
			first[q] = true
		}
		if repeated {
			out = append(out, l)
		}
	}
	return out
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
