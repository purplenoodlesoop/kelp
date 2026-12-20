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
		var out []binder
		for _, a := range p.Args {
			out = append(out, patternBinders(a)...)
		}
		return out
	case *syntax.TuplePat:
		var out []binder
		for _, a := range p.Elems {
			out = append(out, patternBinders(a)...)
		}
		return out
	case *syntax.RecordPat:
		var out []binder
		for _, f := range p.Fields {
			out = append(out, patternBinders(f.Pattern)...)
		}
		return out
	case *syntax.ParenPat:
		return patternBinders(p.Inner)
	}
	return nil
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
		ts := make([]types.Type, len(p.Elems))
		for i := range ts {
			ts[i] = c.meta()
		}
		if !c.unify(p.Span(), t, &types.Tuple{Elems: ts}) {
			for i := range ts {
				ts[i] = types.ErrorType
			}
		}
		elems := make([]core.Pattern, len(p.Elems))
		for i, el := range p.Elems {
			elems[i] = c.pattern(x, el, ts[i], binds)
		}
		return &core.PTuple{Info: info, Elems: elems}
	case *syntax.RecordPat:
		var fs []types.Field
		seen := map[string]diag.Span{}
		var pfs []*syntax.FieldPat
		for _, f := range p.Fields {
			if prev, dup := seen[f.Name.Text]; dup {
				c.add(diag.Errorf(CodeDuplicateField, f.Name.Span(), "the field %s appears twice in a record pattern", f.Name.Text).
					WithRelated(prev, "first occurrence"))
				continue
			}
			seen[f.Name.Text] = f.Name.Span()
			fs = append(fs, types.Field{Label: f.Name.Text, Type: c.meta()})
			pfs = append(pfs, f)
		}
		shape := &types.Record{Fields: fs, Tail: c.supply.Meta(types.KFieldRow, level)}
		if err := c.supply.Unify(shape, t); err != nil {
			ue, _ := err.(*types.UnifyError)
			if ue != nil && ue.Kind == types.MissingField && !types.ContainsError(t) {
				span := p.Span()
				for _, f := range pfs {
					if f.Name.Text == ue.Label {
						span = f.Name.Span()
					}
				}
				c.errorf(CodeUnknownField, span, "the type %s has no field %s", c.show(t)[0], ue.Label)
			} else {
				c.mismatch(p.Span(), t, shape, err)
			}
			for i := range fs {
				fs[i].Type = types.ErrorType
			}
		}
		out := &core.PRecord{Info: info}
		for i, f := range pfs {
			out.Fields = append(out.Fields, core.PField{Label: f.Name.Text, Pat: c.pattern(x, f.Pattern, fs[i].Type, binds)})
		}
		return out
	case *syntax.VariantPat:
		ent, ok := c.lookupValue(p.Variant)
		if !ok {
			c.patternArgsAnyway(x, p.Args, binds)
			return &core.PWild{Info: core.Info{Span: p.Span(), Type: types.ErrorType}}
		}
		if ent.kind != valCtor {
			c.errorf(CodeUnknownName, p.Variant.Span(), "%s is not a variant", p.Variant.String())
			c.patternArgsAnyway(x, p.Args, binds)
			return &core.PWild{Info: core.Info{Span: p.Span(), Type: types.ErrorType}}
		}
		fields, res, targs := c.instCtor(ent.data, ent.ctor)
		if !c.unify(p.Span(), t, res) {
			for i := range fields {
				fields[i] = types.ErrorType
			}
		}
		if len(p.Args) != len(fields) {
			c.add(diag.Errorf(CodePatternArity, p.Span(), "the variant %s has %d field%s, but the pattern has %d",
				ent.ctor.Name, len(fields), plural(len(fields)), len(p.Args)))
			c.patternArgsAnyway(x, p.Args, binds)
			return &core.PWild{Info: core.Info{Span: p.Span(), Type: types.ErrorType}}
		}
		out := &core.PCtor{Info: info, Data: ent.data.Name, Ctor: ent.ctor.Name, Tag: ent.ctor.Tag, TypeArgs: targs}
		for i, a := range p.Args {
			out.Args = append(out.Args, c.pattern(x, a, fields[i], binds))
		}
		return out
	case *syntax.BadPattern:
		return &core.PWild{Info: core.Info{Span: p.Span(), Type: types.ErrorType}}
	}
	return &core.PWild{Info: core.Info{Span: p.Span(), Type: types.ErrorType}}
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
	case *syntax.IntLit:
		// The literal's kind follows the scrutinee's type once known
		// (finish); here it must be a Num type.
		if num := c.classByQ[types.NumClass]; num != nil {
			var dummy core.Dict
			x.b.wanted = append(x.b.wanted, &wanted{c: types.Constraint{Class: num.Name, Type: t}, slot: &dummy, span: p.Span(), literal: true})
		}
		lit.Kind = core.LitInt
		lit.Int = int64(l.Value)
		if p.Neg {
			lit.Int = -lit.Int
		}
		c.litPats[lit] = litInfo{value: l.Value, neg: p.Neg}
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
