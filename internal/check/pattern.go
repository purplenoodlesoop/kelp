package check

import (
	"kelp/internal/core"
	"kelp/internal/diag"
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
		c.add(notBuilt(p.Span(), "an array pattern"))
		for _, el := range p.Elems {
			c.pattern(x, el, types.ErrorType, binds)
		}
		if p.Rest != nil && p.Rest.Name != nil {
			c.bindName(binds, p.Rest.Name.Text, c.freshVar(p.Rest.Name.Text, types.ErrorType), p.Rest.Name.Span())
		}
		return badPattern(p.Span())
	case *syntax.AsPat:
		c.add(notBuilt(p.Span(), "a pattern with `as`"))
		c.pattern(x, p.Pattern, types.ErrorType, binds)
		c.bindName(binds, p.Name.Text, c.freshVar(p.Name.Text, types.ErrorType), p.Name.Span())
		return badPattern(p.Span())
	case *syntax.OrPat:
		c.add(notBuilt(p.Span(), "a pattern with alternatives"))
		for _, a := range p.Alts {
			alt := map[string]*core.Var{}
			c.pattern(x, a, types.ErrorType, alt)
			for _, b := range patternBinders(a) {
				if binds[b.name] == nil && alt[b.name] != nil {
					binds[b.name] = alt[b.name]
				}
			}
		}
		return badPattern(p.Span())
	case *syntax.TypePat:
		c.add(notBuilt(p.Span(), "a test of a Go value's type"))
		c.convType(p.Type, localTypes(x), types.KStar)
		if p.Name != nil { // nil for "Os.PathError _"
			c.bindName(binds, p.Name.Text, c.freshVar(p.Name.Text, types.ErrorType), p.Name.Span())
		}
		return badPattern(p.Span())
	}
	return badPattern(p.Span())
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
	if p.Rest != nil {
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
	failed := false
	for _, a := range p.Args {
		name, at := a.BareName(), a.Span()
		if a.Name != nil {
			name, at = a.Name.Text, a.Name.Span()
		}
		i := ct.FieldIndex(name)
		switch {
		case name == "":
			c.positionalField(at, ct, "matching")
		case i < 0:
			c.add(c.unknownCtorField(at, ct, name, a.Name == nil))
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
		if num := c.classByQ[types.NumClass]; num != nil {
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
