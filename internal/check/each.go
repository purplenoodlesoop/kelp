package check

import (
	"kelp/internal/diag"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// convEach converts Each<f, record>: the anonymous record with the fields of
// a record type, each field's type wrapped in f (SPEC.md section 8, "Each").
func (c *checker) convEach(t *syntax.TypeName, sc *tvScope) types.Type {
	if len(t.Args) != 2 {
		c.add(diag.Errorf(CodeArityMismatch, t.Span(), "Each takes 2 type arguments, but %d are given", len(t.Args)).
			WithNote("Each<Array, User> has the fields of User, each one an Array"))
		return types.ErrorType
	}
	f := c.convType(t.Args[0], sc, types.Arrow(types.KStar, types.KStar))
	rec := c.convType(t.Args[1], sc, types.KStar)
	if types.IsError(f) || types.IsError(rec) {
		return types.ErrorType
	}
	at := t.Args[1].Span()
	fields, why := c.recordFields(rec, at)
	if fields == nil {
		if why != "" {
			c.add(diag.Errorf(CodeTypeMismatch, at, "Each needs a record type, and %s", why).
				WithNote("a record type is an anonymous record, or a type with one variant whose fields are named"))
		}
		return types.ErrorType
	}
	out := &types.Record{}
	for _, fd := range fields {
		out.Fields = append(out.Fields, fd.WithType(&types.App{Fun: f, Arg: fd.Type}))
	}
	return types.Zonk(out)
}

// recordFields returns the fields of a record type with their external
// names, or why the type is none; an empty reason means that it was
// reported.
func (c *checker) recordFields(t types.Type, at diag.Span) ([]types.Field, string) {
	shown := c.printer().Type(t)
	if r, ok := types.Resolve(t).(*types.Record); ok {
		return r.Fields, ""
	}
	h, args := types.Spine(t)
	con, ok := h.(*types.Con)
	if !ok {
		if _, isVar := h.(*types.Var); isVar {
			return nil, "the fields of " + shown + " are not known here"
		}
		return nil, shown + " is none"
	}
	for _, ld := range c.datas {
		if ld.info.Name != con.Name {
			continue
		}
		if ld.state == aliasBusy {
			c.errorf(CodeTypeMismatch, at, "the fields of %s are not known while its own declaration uses them", shown)
			return nil, ""
		}
		c.declareData(ld)
	}
	d := c.dataByQ[con.Name]
	switch {
	case d == nil || d.Builtin:
		return nil, shown + " is none"
	case d.Opaque && d.Name.Module != c.name:
		return nil, shown + " is opaque: only its module knows its fields"
	case len(d.Ctors) != 1:
		return nil, shown + " has several variants"
	case !d.Ctors[0].Named():
		return nil, "the fields of " + shown + " have no names"
	}
	sub := map[*types.Var]types.Type{}
	for i, p := range d.Params {
		if i < len(args) {
			sub[p] = args[i]
		}
	}
	var out []types.Field
	ct := d.Ctors[0]
	for i, ft := range ct.Fields {
		fd := types.Field{Label: ct.FieldNames[i], Type: types.Subst(ft, sub)}
		if ct.Externals != nil && ct.Externals[i] != "" {
			fd.External, fd.HasExternal = ct.Externals[i], true
		}
		out = append(out, fd)
	}
	return out, ""
}
