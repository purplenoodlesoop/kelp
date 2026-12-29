package check

import (
	"strings"

	"slices"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/goimport"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// bindName records a pattern variable, reporting a name bound twice in
// one pattern.
func (c *checker) bindName(binds map[string]*core.Var, name string, v *core.Var, span diag.Span) {
	if name == "_" {
		return
	}
	if _, dup := binds[name]; dup {
		c.errorf(CodeDuplicateDefinition, span, "the variable %s is bound twice in this pattern", name)
		return
	}
	binds[name] = v
}

type binder struct {
	name string
	span diag.Span
}

// patternBinders lists the variables a pattern binds, in source order.
func patternBinders(p syntax.Pattern) []binder {
	switch p := p.(type) {
	case *syntax.VarPat:
		if p.Name == "_" {
			return nil
		}
		return []binder{{p.Name, p.Span()}}
	case *syntax.VariantPat:
		return fieldBinders(p.Args)
	case *syntax.TuplePat:
		var out []binder
		for _, a := range p.Elems {
			out = append(out, patternBinders(a)...)
		}
		return out
	case *syntax.RecordPat:
		return fieldBinders(p.Fields)
	case *syntax.ParenPat:
		return patternBinders(p.Inner)
	case *syntax.ArrayPat:
		var out []binder
		for _, a := range p.Elems {
			out = append(out, patternBinders(a)...)
		}
		if p.Rest != nil {
			out = append(out, nameBinder(p.Rest.Name)...)
		}
		return out
	case *syntax.AsPat:
		return append(patternBinders(p.Pattern), nameBinder(p.Name)...)
	case *syntax.OrPat:
		// The alternatives bind the same names; bindAll takes each once.
		var out []binder
		for _, a := range p.Alts {
			out = append(out, patternBinders(a)...)
		}
		return out
	case *syntax.TypePat:
		return nameBinder(p.Name)
	}
	return nil
}

// nameBinder is a name bound by a pattern; nil stands for "_" or none.
func nameBinder(n *syntax.Name) []binder {
	if n == nil {
		return nil
	}
	return []binder{{n.Text, n.Span()}}
}

func fieldBinders(fs []*syntax.FieldPat) []binder {
	var out []binder
	for _, f := range fs {
		out = append(out, patternBinders(f.Pattern)...)
	}
	return out
}

func badPattern(span diag.Span) core.Pattern {
	return &core.PWild{Info: core.Info{Span: span, Type: types.ErrorType}}
}

// pattern checks p against type t and elaborates it; variables are added
// to binds.
func (c *checker) pattern(x *ctx, p syntax.Pattern, t types.Type, binds map[string]*core.Var) core.Pattern {
	info := core.Info{Span: p.Span(), Type: t}
	switch p := p.(type) {
	case *syntax.WildcardPat:
		return &core.PWild{Info: info}
	case *syntax.VarPat:
		v := c.freshVar(p.Name, t)
		c.bindName(binds, p.Name, v, p.Span())
		return &core.PVar{Info: info, Var: v}
	case *syntax.ParenPat:
		return c.pattern(x, p.Inner, t, binds)
	case *syntax.LitPat:
		return c.litPattern(x, p, t)
	case *syntax.TuplePat:
		return c.tuplePattern(x, p, t, binds)
	case *syntax.RecordPat:
		return c.recordPattern(x, p, t, binds)
	case *syntax.VariantPat:
		return c.variantPattern(x, p, t, binds)
	case *syntax.ArrayPat:
		return c.arrayPattern(x, p, t, binds)
	case *syntax.AsPat:
		inner := c.pattern(x, p.Pattern, t, binds)
		v := c.freshVar(p.Name.Text, t)
		c.bindName(binds, p.Name.Text, v, p.Name.Span())
		return &core.PAs{Info: info, Var: v, Pat: inner}
	case *syntax.OrPat:
		return c.orPattern(x, p, t, binds)
	case *syntax.TypePat:
		return c.typePattern(x, p, t, binds)
	}
	return badPattern(p.Span())
}

// arrayPattern checks "[]", "[a, b]", "[first, ...rest]" and "[...rest, last]".
func (c *checker) arrayPattern(x *ctx, p *syntax.ArrayPat, t types.Type, binds map[string]*core.Var) core.Pattern {
	elem := types.Type(c.meta())
	out := &core.PArray{Info: core.Info{Span: p.Span(), Type: t}, HasRest: p.Rest != nil, After: p.After}
	if !c.unify(p.Span(), t, types.Apply(types.Array, elem)) {
		out.Type = types.ErrorType
		setErrors([]types.Type{elem})
	}
	for _, el := range p.Elems {
		out.Elems = append(out.Elems, c.pattern(x, el, elem, binds))
	}
	if p.Rest != nil && p.Rest.Name != nil {
		out.Rest = c.freshVar(p.Rest.Name.Text, out.Type)
		c.bindName(binds, p.Rest.Name.Text, out.Rest, p.Rest.Name.Span())
	}
	return out
}

// orPattern checks alternatives: each binds the same names at the same
// types. In core they bind the variables of the first.
func (c *checker) orPattern(x *ctx, p *syntax.OrPat, t types.Type, binds map[string]*core.Var) core.Pattern {
	out := &core.POr{Info: core.Info{Span: p.Span(), Type: t}}
	var first map[string]*core.Var
	for i, a := range p.Alts {
		own := map[string]*core.Var{}
		alt := c.pattern(x, a, t, own)
		out.Alts = append(out.Alts, alt)
		if i == 0 {
			first = own
			seen := map[string]bool{}
			for _, b := range patternBinders(a) {
				if v := own[b.name]; v != nil && !seen[b.name] {
					seen[b.name] = true
					c.bindName(binds, b.name, v, b.span)
				}
			}
			continue
		}
		var missing, extra []string
		for _, b := range patternBinders(p.Alts[0]) {
			if own[b.name] == nil && !slices.Contains(missing, b.name) {
				missing = append(missing, b.name)
			}
		}
		same := map[*core.Var]*core.Var{}
		for _, b := range patternBinders(a) {
			v := own[b.name]
			switch f := first[b.name]; {
			case f == nil:
				if !slices.Contains(extra, b.name) {
					extra = append(extra, b.name)
				}
			case v != nil && same[v] == nil:
				same[v] = f
				c.unify(b.span, f.Type, v.Type)
			}
		}
		if len(missing) > 0 && len(extra) > 0 {
			c.add(diag.Errorf(CodeAlternatives, a.Span(), "this alternative binds %s and not %s", joinNames(extra), joinNames(missing)).
				WithRelated(p.Alts[0].Span(), "the first alternative").
				WithNote("the alternatives of a pattern bind the same names, since the arm uses them whichever matched"))
		} else if len(missing) > 0 {
			c.add(diag.Errorf(CodeAlternatives, a.Span(), "this alternative does not bind %s", joinNames(missing)).
				WithRelated(p.Alts[0].Span(), "the first alternative does").
				WithNote("the alternatives of a pattern bind the same names, since the arm uses them whichever matched"))
		}
		if len(extra) > 0 && len(missing) == 0 {
			c.add(diag.Errorf(CodeAlternatives, a.Span(), "only this alternative binds %s", joinNames(extra)).
				WithRelated(p.Alts[0].Span(), "the first alternative does not").
				WithNote("the alternatives of a pattern bind the same names, since the arm uses them whichever matched"))
		}
		core.EachPattern(alt, func(q core.Pattern) { rebind(q, same) })
	}
	return out
}

// rebind replaces the variable a pattern binds.
func rebind(p core.Pattern, by map[*core.Var]*core.Var) {
	v := by[core.BoundVar(p)]
	if v == nil {
		return
	}
	switch p := p.(type) {
	case *core.PVar:
		p.Var = v
	case *core.PAs:
		p.Var = v
	case *core.PArray:
		p.Rest = v
	case *core.PGoType:
		p.Var = v
	}
}

// typePattern checks "Type name", a test of a Go value's dynamic type
// (SPEC.md section 9). The value has to be of a Go interface type, and the
// type one that such a value can have.
func (c *checker) typePattern(x *ctx, p *syntax.TypePat, t types.Type, binds map[string]*core.Var) core.Pattern {
	if tn, ok := p.Type.(*syntax.TypeName); ok && p.Name != nil && len(tn.Args) == 0 && tn.Name.Qualifier == "" && c.findType(tn.Name.Name) == nil {
		if v := c.valueNamed(tn.Name.Name); v != nil && v.kind == valCtor {
			// "Some x", as in Haskell.
			text := tn.Name.Name + "(" + p.Name.Text + ")"
			c.add(diag.Errorf(CodePatternArity, p.Span(), "a variant's fields are matched in parentheses: %s", text).
				WithFix("write "+text, diag.TextEdit{Span: p.Span(), NewText: text}))
			binds[p.Name.Text] = c.freshVar(p.Name.Text, types.ErrorType)
			return &core.PWild{Info: core.Info{Span: p.Span(), Type: types.ErrorType}}
		}
	}
	want := c.convType(p.Type, localTypes(x), types.KStar)
	out := &core.PGoType{Info: core.Info{Span: p.Span(), Type: t}}
	if p.Name != nil { // nil for "Os.PathError _"
		out.Var = c.freshVar(p.Name.Text, want)
		c.bindName(binds, p.Name.Text, out.Var, p.Name.Span())
	}
	fail := func(d diag.Diagnostic) {
		c.add(d)
		out.Type = types.ErrorType
	}
	x.b.whenKnown(t, func() {
		if types.ContainsError(want) || types.ContainsError(t) {
			out.Type = types.ErrorType
			return
		}
		from, ok := c.goTypeOfValue(t)
		if !ok || !c.goInfo().IsInterface(from) {
			d := diag.Errorf(CodeTypeTest, p.Span(), "a value of type %s has no other type to test for", c.show(t)[0])
			if isMetaType(t) {
				d = diag.Errorf(CodeAmbiguousType, p.Span(), "the type of the value matched here is not known, so its Go type cannot be tested")
			}
			fail(d.WithNote("only a value of a Go interface type, such as Go.Error or Go.Any, holds values of different types"))
			return
		}
		to, ok := goTypeOf(want)
		var plan *types.GoValue
		if ok {
			plan = goimport.ValuePlan(to, types.Zonk(want))
		}
		if plan == nil {
			fail(diag.Errorf(CodeTypeTest, p.Type.Span(), "no Go value has the type %s", c.show(want)[0]).
				WithNote("a type test names a Go type, such as Go.Ptr<Os.PathError> or String"))
			return
		}
		if !c.goInfo().IsInterface(to) && !c.goInfo().AssignableTo(to, from) {
			d := diag.Errorf(CodeTypeTest, p.Type.Span(), "a value of Go type %s never holds a %s, which lacks its methods", from.String(), to.String())
			if ptr := goimport.Pointer(to); to.Kind == types.GoNamedType && c.goInfo().AssignableTo(ptr, from) {
				d = d.WithNote("a pointer to it has them: test for Go.Ptr<%s>", c.show(want)[0])
			}
			fail(d)
			return
		}
		out.Value = plan
	})
	return out
}

// isMetaType reports whether t is still unknown.
func isMetaType(t types.Type) bool {
	_, ok := types.Resolve(t).(*types.Meta)
	return ok
}

// tuplePattern checks "(p, q)" and "(p, ...)". With "..." the tuple's size
// comes from its type, which may be known only later in the body.
func (c *checker) tuplePattern(x *ctx, p *syntax.TuplePat, t types.Type, binds map[string]*core.Var) core.Pattern {
	ts := make([]types.Type, len(p.Elems))
	for i := range ts {
		ts[i] = c.meta()
	}
	out := &core.PTuple{Info: core.Info{Span: p.Span(), Type: t}}
	if p.Rest == nil {
		if !c.unify(p.Span(), t, &types.Tuple{Elems: ts}) {
			out.Type = types.ErrorType
			setErrors(ts)
		}
	} else {
		x.b.whenKnown(t, func() {
			switch tt := types.Resolve(t).(type) {
			case *types.Tuple:
				if len(tt.Elems) < len(ts) {
					c.errorf(CodePatternArity, p.Span(), "the type %s has %d elements, but the pattern has %d", c.show(t)[0], len(tt.Elems), len(ts))
					break
				}
				for i := range ts {
					c.unify(p.Elems[i].Span(), tt.Elems[i], ts[i])
				}
				for _, rest := range tt.Elems[len(ts):] {
					out.Elems = append(out.Elems, &core.PWild{Info: core.Info{Span: p.Rest.Span(), Type: rest}})
				}
				return
			case *types.Meta:
				c.unknownType(p.Span(), "the type of the tuple matched here is not known, so `...` cannot be filled in")
			default:
				if !types.ContainsError(t) {
					c.errorf(CodeTypeMismatch, p.Span(), "type mismatch: expected %s, found a tuple pattern", c.show(t)[0])
				}
			}
			out.Type = types.ErrorType
			setErrors(ts)
		})
	}
	elems := make([]core.Pattern, len(p.Elems))
	for i, el := range p.Elems {
		elems[i] = c.pattern(x, el, ts[i], binds)
	}
	out.Elems = append(elems, out.Elems...)
	return out
}

// setErrors gives the still unknown types of a construct that failed to
// check the error type, so that nothing more is reported about them.
func setErrors(ts []types.Type) {
	for _, t := range ts {
		if m, ok := types.Resolve(t).(*types.Meta); ok {
			m.Ref = types.ErrorType
		}
	}
}

// recordPattern checks an anonymous record pattern, which matches
// anonymous records only. Without "..." it mentions every field.
func (c *checker) recordPattern(x *ctx, p *syntax.RecordPat, t types.Type, binds map[string]*core.Var) core.Pattern {
	out := &core.PRecord{Info: core.Info{Span: p.Span(), Type: t}}
	var fs []types.Field
	var ts []types.Type
	var pfs []*syntax.FieldPat
	seen := map[string]diag.Span{}
	for _, f := range p.Fields {
		if f.Name == nil {
			c.pattern(x, f.Pattern, types.ErrorType, binds)
			continue
		}
		if c.duplicateField(seen, f.Name) {
			c.pattern(x, f.Pattern, types.ErrorType, binds)
			continue
		}
		m := c.meta()
		fs = append(fs, types.Field{Label: f.Name.Text, Type: m})
		ts = append(ts, m)
		pfs = append(pfs, f)
	}
	fail := func() {
		out.Type = types.ErrorType
		setErrors(ts)
	}
	resolve := func() {
		rec, ok := types.Resolve(t).(*types.Record)
		if note := c.noFieldsNote(t); note != "" {
			c.add(diag.Errorf(CodeTypeMismatch, p.Span(), "a value of type %s cannot be taken apart here", c.show(t)[0]).WithNote("%s", note))
			fail()
			return
		}
		if !ok {
			switch {
			case types.ContainsError(t):
			case isMetaType(t):
				c.unknownType(p.Span(), "the type of the record matched here is not known, so `...` cannot be filled in")
			default:
				d := diag.Errorf(CodeTypeMismatch, p.Span(), "type mismatch: expected %s, found an anonymous record pattern", c.show(t)[0])
				if d2, _ := c.declaredType(t); d2 != nil && len(d2.Ctors) > 0 {
					d = d.WithNote("a declared type is matched with its name, as in %s(...)", d2.Ctors[0].Name)
				}
				c.add(d)
			}
			fail()
			return
		}
		for i, f := range pfs {
			ft, ok := recordField(rec, f.Name.Text)
			if !ok {
				c.add(c.unknownField(f.Name.Span(), c.show(t)[0], f.Name.Text, recordLabels(rec)))
				setErrors(ts[i : i+1])
				out.Type = types.ErrorType
				continue
			}
			c.unify(f.Pattern.Span(), ft, ts[i])
		}
		if p.Rest != nil {
			return
		}
		var missing []string
		for _, f := range types.Zonk(rec).(*types.Record).Fields {
			if _, ok := seen[f.Label]; !ok {
				missing = append(missing, f.Label)
			}
		}
		if len(missing) > 0 {
			c.missingFields(p.Span(), c.show(t)[0], missing, "matched", p.Fields[len(p.Fields)-1].Span())
			out.Type = types.ErrorType
		}
	}
	if _, isEach := types.Resolve(t).(*types.Each); p.Rest != nil || isEach {
		x.b.whenKnown(t, resolve)
	} else {
		if m, ok := types.Resolve(t).(*types.Meta); ok {
			m.Ref = &types.Record{Fields: fs}
		}
		resolve()
	}
	for i, f := range pfs {
		out.Fields = append(out.Fields, core.PField{Label: f.Name.Text, Pat: c.pattern(x, f.Pattern, ts[i], binds)})
	}
	return out
}

func recordField(r *types.Record, label string) (types.Type, bool) {
	for _, f := range r.Fields {
		if f.Label == label {
			return f.Type, true
		}
	}
	return nil, false
}

func recordLabels(r *types.Record) []string {
	var out []string
	for _, f := range r.Fields {
		out = append(out, f.Label)
	}
	return out
}

// variantPattern checks "C", "C(p, ...)" and "C(...)": named fields by
// name, an unnamed one by position, and "..." for the rest.
func (c *checker) variantPattern(x *ctx, p *syntax.VariantPat, t types.Type, binds map[string]*core.Var) core.Pattern {
	args := make([]syntax.Pattern, len(p.Args))
	for i, a := range p.Args {
		args[i] = a.Pattern
	}
	bad := func() core.Pattern {
		c.patternArgsAnyway(x, args, binds)
		return badPattern(p.Span())
	}
	if _, isGo := c.goQuals[p.Variant.Qualifier]; isGo {
		c.errorf(CodeUnknownName, p.Variant.Span(), "%s is a Go name, not a variant", p.Variant.String())
		return bad()
	}
	ent, ok := c.lookupValue(p.Variant)
	if !ok {
		return bad()
	}
	if ent.kind != valCtor {
		c.errorf(CodeUnknownName, p.Variant.Span(), "%s is not a variant", p.Variant.String())
		return bad()
	}
	if c.opaqueUse(ent.data, p.Variant.Span(), "matched") {
		return bad()
	}
	ct := ent.ctor
	fields, res, targs := c.instCtor(ent.data, ct)
	if !c.unify(p.Span(), t, res) {
		return bad()
	}
	if types.IsError(t) {
		setErrors(targs) // what the fields bind is as unknown as the value
	}
	out := &core.PCtor{Info: core.Info{Span: p.Span(), Type: t}, Data: ent.data.Name, Ctor: ct.Name, Tag: ct.Tag, TypeArgs: targs}
	for _, f := range fields {
		out.Args = append(out.Args, &core.PWild{Info: core.Info{Span: p.Span(), Type: f}})
	}
	if len(fields) == 0 && (len(args) > 0 || p.Rest != nil) {
		c.errorf(CodePatternArity, p.Span(), "the variant %s has no fields: write it without parentheses", ct.Name)
		return bad()
	}
	if !ct.Named() {
		return c.positionalPattern(x, p, out, fields, binds, bad)
	}
	given := map[string]diag.Span{}
	failed, byPosition := false, false
	for _, a := range p.Args {
		name, at := a.BareName(), a.Span()
		if a.Name != nil {
			name, at = a.Name.Text, a.Name.Span()
		}
		i := ct.FieldIndex(name)
		switch {
		case name == "":
			if !byPosition {
				c.matchedByPosition(at, p, ct) // one error for all of them
			}
			byPosition = true
		case i < 0:
			var names []string
			for _, o := range p.Args {
				if o.Name != nil {
					names = append(names, o.Name.Text)
				} else {
					names = append(names, o.BareName())
				}
			}
			c.add(c.unknownCtorField(at, ct, name, a.Name == nil, names))
		case c.duplicateField(given, &syntax.Name{Loc: syntax.Loc{Range: at}, Text: name}):
		default:
			out.Args[i] = c.pattern(x, a.Pattern, fields[i], binds)
			continue
		}
		failed = true
		c.pattern(x, a.Pattern, types.ErrorType, binds)
	}
	if p.Rest == nil && !failed {
		var missing []string
		for _, n := range ct.FieldNames {
			if _, ok := given[n]; !ok {
				missing = append(missing, n)
			}
		}
		if len(missing) > 0 {
			at := diag.Span{}
			if len(p.Args) > 0 {
				at = p.Args[len(p.Args)-1].Span()
			}
			c.missingFields(p.Span(), ct.Name, missing, "matched", at)
			failed = true
		}
	}
	if failed {
		out.Type = types.ErrorType
	}
	return out
}

// matchedByPosition reports a pattern without the names of the fields. The fix names
// them, or leaves them out where nothing is bound: Circle(_) is Circle(...).
func (c *checker) matchedByPosition(at diag.Span, p *syntax.VariantPat, ct *types.CtorInfo) {
	var texts []string
	var edits []diag.TextEdit
	wild := p.Rest == nil
	for i, a := range p.Args {
		if a.Name != nil || p.Rest != nil {
			texts = nil
			break
		}
		texts = append(texts, c.mod.Text(a.Span()))
		if _, ok := a.Pattern.(*syntax.WildcardPat); !ok {
			wild = false
		}
		if i < len(ct.FieldNames) && a.BareName() != ct.FieldNames[i] {
			edits = append(edits, c.insert(a.Span().Start, ct.FieldNames[i]+" = "))
		}
	}
	if wild && len(texts) > 0 {
		c.add(diag.Errorf(CodeFieldNaming, at, "the fields of %s are named, and a pattern that needs none of them says %s(...)", ct.Name, p.Variant.String()).
			WithNote("its fields: %s", strings.Join(ct.FieldNames, ", ")).
			WithFix("write "+p.Variant.String()+"(...)", c.replace(p.Args[0].Span().Start, p.Args[len(p.Args)-1].Span().End, "...")))
		return
	}
	c.positionalField(at, ct, p.Variant.String(), "matching", texts)
	if len(texts) == len(ct.FieldNames) {
		last := len(c.diags) - 1
		c.diags[last] = c.diags[last].WithFix("name the fields", edits...)
	}
}

// positionalPattern checks the pattern of a variant with one unnamed
// field.
func (c *checker) positionalPattern(x *ctx, p *syntax.VariantPat, out *core.PCtor, fields []types.Type, binds map[string]*core.Var, bad func() core.Pattern) core.Pattern {
	for _, a := range p.Args {
		if a.Name != nil {
			c.add(diag.Errorf(CodeFieldNaming, a.Name.Span(), "the field of %s has no name", out.Ctor).
				WithNote("match it by position, as in %s(x)", out.Ctor))
			return bad()
		}
	}
	if len(p.Args) > len(fields) || (len(p.Args) < len(fields) && p.Rest == nil) {
		c.add(diag.Errorf(CodePatternArity, p.Span(), "the variant %s has %d field%s, but the pattern has %d",
			out.Ctor, len(fields), plural(len(fields)), len(p.Args)))
		return bad()
	}
	for i, a := range p.Args {
		out.Args[i] = c.pattern(x, a.Pattern, fields[i], binds)
	}
	return out
}

func (c *checker) patternArgsAnyway(x *ctx, args []syntax.Pattern, binds map[string]*core.Var) {
	for _, a := range args {
		c.pattern(x, a, types.ErrorType, binds)
	}
}

func (c *checker) litPattern(x *ctx, p *syntax.LitPat, t types.Type) core.Pattern {
	info := core.Info{Span: p.Span(), Type: t}
	lit := &core.Lit{Info: info}
	switch l := p.Lit.(type) {
	case *syntax.CharLit:
		c.unify(p.Span(), t, types.Char)
		lit.Kind, lit.Int = core.LitChar, int64(l.Value)
	case *syntax.IntLit:
		// The literal's kind follows the scrutinee's type once known
		// (finish); here it must be a Num type.
		if num := c.classByName(types.NumClass); num != nil {
			var dummy core.Dict
			x.b.wanted = append(x.b.wanted, &wanted{c: types.Constraint{Class: num.Name, Type: t}, slot: &dummy, span: p.Span(), literal: true})
		}
		lit.Kind = core.LitInt
		lit.Int = int64(l.Value)
		if l.Neg {
			lit.Int = -lit.Int
		}
		c.litPats[lit] = litInfo{value: l.Value, neg: l.Neg}
	case *syntax.FloatLit:
		c.unify(p.Span(), t, types.Float)
		c.add(diag.Errorf(CodeFloatPattern, p.Span(), "float literals are not allowed in patterns").
			WithNote("floats compare by IEEE rules (NaN is not equal to itself); test the value with an if instead"))
		return &core.PWild{Info: core.Info{Span: p.Span(), Type: types.ErrorType}}
	case *syntax.StringLit:
		c.unify(p.Span(), t, types.String)
		lit.Kind, lit.Str = core.LitString, l.Value
	case *syntax.BoolLit:
		c.unify(p.Span(), t, types.Bool)
		lit.Kind, lit.Bool = core.LitBool, l.Value
	case *syntax.UnitLit:
		c.unify(p.Span(), t, types.Unit)
		lit.Kind = core.LitUnit
	default:
		return &core.PWild{Info: core.Info{Span: p.Span(), Type: types.ErrorType}}
	}
	return &core.PLit{Info: info, Lit: lit}
}
