package check

import (
	"strings"

	"kelp/internal/diag"
	"kelp/internal/iface"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// Each<f, a> is the record with the fields of a, each field's type in f
// (SPEC.md section 8, "Each"). Where a is a type variable, or not known yet, it
// stays a types.Each, which becomes the record by itself once a is known. This
// file converts it, gives the Each types of other modules the fields of the
// types known here, and reports the types that have no fields.

const eachNote = "a record type is an anonymous record, or a type with one variant whose fields are named"

// convEach converts a written Each<f, a>.
func (c *checker) convEach(t *syntax.TypeName, sc *tvScope) types.Type {
	if len(t.Args) != 2 {
		c.add(diag.Errorf(CodeArityMismatch, t.Span(), "Each takes 2 type arguments, but %d are given", len(t.Args)).
			WithNote("Each<Array, User> has the fields of User, each one an Array"))
		return types.ErrorType
	}
	f := c.convType(t.Args[0], sc, types.Arrow(types.KStar, types.KStar))
	of := c.convType(t.Args[1], sc, types.KStar)
	if types.IsError(f) || types.IsError(of) {
		return types.ErrorType
	}
	if why, reported := c.noFields(of, t.Args[1].Span()); reported {
		return types.ErrorType
	} else if why != "" {
		c.add(diag.Errorf(CodeTypeMismatch, t.Args[1].Span(), "Each needs a record type, and %s", why).WithNote(eachNote))
		return types.ErrorType
	}
	c.useEach()
	each := types.Zonk(&types.Each{Fun: f, Of: of, In: c.fields})
	if r, ok := each.(*types.Record); ok && r.Hidden != nil {
		// Who writes this wants the fields. A type of a library that has an Each
		// inside may be made for an opaque type: Table<String, Token>.
		c.add(diag.Errorf(CodeTypeMismatch, t.Args[1].Span(), "Each needs a record type, and %s", c.noFieldsNote(r)).WithNote(eachNote))
		return types.ErrorType
	}
	return each
}

// useEach notes that the module has types with Each, and lets them find the
// fields of the types known here.
func (c *checker) useEach() {
	if c.hasEach {
		return
	}
	c.hasEach = true
	c.fields.Set(func(q types.QName) (*types.DataInfo, bool) {
		if q.Module == c.name && !c.datasDone {
			for _, ld := range c.datas {
				if ld.info.Name != q {
					continue
				}
				if ld.state == aliasBusy {
					return nil, false
				}
				c.declareData(ld)
			}
		}
		d := c.dataOf(q)
		return d, d != nil && c.isOpaque(d)
	})
}

// noFields says why a type has no fields for Each to take: "" when it has, or
// when that is not known yet.
func (c *checker) noFields(t types.Type, at diag.Span) (why string, reported bool) {
	if c.busyData(t) {
		c.errorf(CodeTypeMismatch, at, "the fields of %s are not known while its own declaration uses them", c.show(t)[0])
		return "", true
	}
	_, _, no := types.RecordFields(t, func(q types.QName) *types.DataInfo {
		if !c.datasDone {
			for _, ld := range c.datas {
				if ld.info.Name == q {
					c.declareData(ld)
				}
			}
		}
		return c.dataOf(q)
	})
	shown := c.show(t)[0]
	switch no {
	case types.NoRecord:
		return shown + " is none", false
	case types.SeveralVariants:
		return shown + " has several variants", false
	case types.FieldsUnnamed:
		return "the fields of " + shown + " have no names", false
	}
	return "", false
}

// busyData reports whether t is a declared type whose declaration is being
// converted.
func (c *checker) busyData(t types.Type) bool {
	if c.datasDone {
		return false
	}
	h, _ := types.Spine(t)
	con, ok := h.(*types.Con)
	if !ok {
		return false
	}
	for _, ld := range c.datas {
		if ld.info.Name == con.Name {
			return ld.state == aliasBusy
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Other modules

// here returns a declaration of another module with its Each types told by the
// types known in this one. It is the same one for the same declaration.
func (c *checker) here(d *iface.Decl) *iface.Decl {
	if d == nil || !d.HasEach() {
		return d
	}
	c.useEach()
	key := any(d)
	if d.Data != nil {
		key = d.Data
	}
	out, ok := c.told[key]
	if !ok {
		out = iface.WithFields(d, c.fields)
		c.told[key] = out
	}
	if d.Ctor != nil {
		return &iface.Decl{Module: d.Module, Data: out.Data, Ctor: out.Data.Ctors[d.Ctor.Tag]}
	}
	return out
}

func (c *checker) instanceHere(in *types.InstanceInfo) *types.InstanceInfo {
	has := false
	for _, k := range in.Context {
		has = has || types.HasEach(k.Type)
	}
	if !has {
		return in
	}
	c.useEach()
	out := *in
	out.Context = make([]types.Constraint, len(in.Context))
	for i, k := range in.Context {
		out.Context[i] = types.Constraint{Class: k.Class, Type: types.WithFields(k.Type, c.fields)}
	}
	return &out
}

// ---------------------------------------------------------------------------
// Types without fields

// eachUse is a type that a use of something generic got, or a written one.
type eachUse struct {
	span diag.Span
	t    types.Type
	name string // what is used
	// written is set for a type that the program writes; name is then its name.
	written bool
}

// usesEach remembers the types that a use of the generic thing name has, so that
// an Each in them that comes to be of a type without fields is reported.
func (c *checker) usesEach(b *body, span diag.Span, name string, ts ...types.Type) {
	if !c.hasEach {
		return
	}
	for _, t := range ts {
		if types.HasEach(t) {
			b.eachUses = append(b.eachUses, eachUse{span: span, t: t, name: name})
		}
	}
}

// checkEachUses reports what is left of them at the end of a body.
func (c *checker) checkEachUses(b *body) {
	for _, u := range b.eachUses {
		c.checkEach(u)
	}
	b.eachUses = nil
}

// checkEach reports an Each in a type whose fields nothing tells, or that has
// none.
func (c *checker) checkEach(u eachUse) {
	reported := false
	types.EachIn(u.t, func(e *types.Each) {
		if reported || types.ContainsError(e) {
			return
		}
		for _, m := range types.FreeMetas(e.Of) {
			if d := c.literalDefault(m); d != nil {
				m.Ref = d
			}
		}
		if e.Unsolved() {
			reported = true
			if c.wronglyTyped() {
				setErrors([]types.Type{e.Of}) // its type would have said it
				return
			}
			c.add(diag.Errorf(CodeAmbiguousType, u.span, "the type %s cannot be worked out: nothing says which fields %s has", c.show(e)[0], c.showIn(e, e.Of)).
				WithNote("state the type in a binding, with the type before the name"))
			setErrors([]types.Type{e.Of})
			return
		}
		why, _ := c.noFields(e.Of, u.span)
		if why == "" {
			return
		}
		reported = true
		what := c.show(e)[0]
		if u.written {
			c.badEach[what] = true
			c.add(diag.Errorf(CodeTypeMismatch, u.span, "%s needs a record type, and %s", u.name, why).
				WithNote(eachNote).
				WithNote("it is made with %s", what))
			return
		}
		if c.badEach[what] {
			return // its value follows from the written type
		}
		c.add(diag.Errorf(CodeTypeMismatch, u.span, "Each needs a record type, and %s", why).
			WithNote(eachNote).
			WithNote("%s has the type %s here", u.name, c.show(u.t)[0]))
	})
}

// wronglyTyped reports whether the declared type of what is being checked has an
// error in it, from which it follows that types in the body stay unknown.
func (c *checker) wronglyTyped() bool {
	o := c.body.owner
	return o != nil && o.scheme != nil && types.ContainsError(o.scheme.Type)
}

// showIn renders a part of a type with the names that its unknowns have in the
// whole.
func (c *checker) showIn(whole, part types.Type) string { return c.show(whole, part)[1] }

// writtenEach checks a written type, an alias or a declared type applied to
// arguments, that may have an Each of one of them inside. Before all types are
// declared the check waits.
func (c *checker) writtenEach(t *syntax.TypeName, is types.Type) {
	c.eachPlaces = append(c.eachPlaces, eachUse{t.Span(), is, t.Name.String(), true})
	if c.datasDone {
		c.checkEachPlaces()
	}
}

func (c *checker) checkEachPlaces() {
	ps := c.eachPlaces
	c.eachPlaces = nil
	if !c.hasEach {
		return
	}
	for _, p := range ps {
		n := len(c.diags)
		c.checkEach(p)
		if len(c.diags) > n {
			continue
		}
		h, args := types.Spine(p.t)
		con, ok := h.(*types.Con)
		if !ok {
			continue
		}
		for i, takes := range c.takesFields(con.Name) {
			if !takes || i >= len(args) || types.ContainsError(args[i]) {
				continue
			}
			if why, _ := c.noFields(args[i], p.span); why != "" {
				c.add(diag.Errorf(CodeTypeMismatch, p.span, "%s needs a record type, and %s", c.qualify(con.Name), why).
					WithNote(eachNote).
					WithNote("its declaration has an Each of %s", c.dataOf(con.Name).Params[i].Name))
				break
			}
		}
	}
}

// takesFields tells which parameters of a declared type are the record of an
// Each in its fields, directly or through other types.
func (c *checker) takesFields(q types.QName) []bool {
	if ps, ok := c.recordArgs[q]; ok {
		return ps
	}
	d := c.dataOf(q)
	if d == nil || d.Builtin || !c.hasEach {
		return nil
	}
	ps := make([]bool, len(d.Params))
	// Types may lead back to each other, so the answer grows until it stays.
	for changed := true; changed; {
		changed = false
		c.recordArgs[q] = ps
		next := make([]bool, len(ps))
		for _, ct := range d.Ctors {
			for _, f := range ct.Fields {
				c.fieldsOfVars(f, func(v *types.Var) {
					for i, p := range d.Params {
						if p == v {
							next[i] = true
						}
					}
				})
			}
		}
		for i := range ps {
			changed = changed || next[i] && !ps[i]
			next[i] = next[i] || ps[i]
		}
		ps = next
	}
	return ps
}

// fieldsOfVars calls f on the variables of t of which an Each takes the fields.
func (c *checker) fieldsOfVars(t types.Type, f func(*types.Var)) {
	switch t := types.Resolve(t).(type) {
	case *types.Each:
		if v, ok := types.Resolve(t.Of).(*types.Var); ok {
			f(v)
		}
		c.fieldsOfVars(t.Fun, f)
		c.fieldsOfVars(t.Of, f)
	case *types.App:
		h, args := types.Spine(t)
		var takes []bool
		if con, ok := h.(*types.Con); ok {
			takes = c.takesFields(con.Name)
		}
		for i, a := range args {
			if v, ok := types.Resolve(a).(*types.Var); ok && i < len(takes) && takes[i] {
				f(v)
			}
			c.fieldsOfVars(a, f)
		}
	case *types.Func:
		for _, p := range t.Params {
			c.fieldsOfVars(p, f)
		}
		c.fieldsOfVars(t.Result, f)
		c.fieldsOfVars(types.ZonkRow(t.Effects), f)
	case *types.Tuple:
		for _, e := range t.Elems {
			c.fieldsOfVars(e, f)
		}
	case *types.Record:
		for _, fd := range t.Fields {
			c.fieldsOfVars(fd.Type, f)
		}
	case *types.EffectRow:
		for _, l := range t.Labels {
			c.fieldsOfVars(l, f)
		}
	}
}

// noFieldsNote explains why a value whose type is an Each has no field to use
// here, or is "".
func (c *checker) noFieldsNote(t types.Type) string {
	switch t := types.Resolve(t).(type) {
	case *types.Each:
		if name := c.show(t.Of)[0]; !strings.HasPrefix(name, "?") {
			return "it has the fields of " + name + ", which are known only where " + name + " is"
		}
	case *types.Record:
		if t.Hidden != nil {
			return c.show(t.Hidden.Of)[0] + " is opaque: only its module knows its fields"
		}
	}
	return ""
}

// unknownYet reports whether what t is may still be found out: a bare unknown,
// or Each of one.
func unknownYet(t types.Type) bool {
	if e, ok := types.Resolve(t).(*types.Each); ok {
		return e.Unsolved()
	}
	return isMetaType(t)
}
