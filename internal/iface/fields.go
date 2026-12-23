package iface

import (
	"slices"
	"sync"

	"kelp/internal/types"
)

// onceBool is an answer that is worked out when it is first asked for; a
// declaration is read by many checks at once.
type onceBool struct {
	once sync.Once
	is   bool
}

// HasEach reports whether a declaration mentions an Each whose fields the
// importer has to tell (WithFields).
func (d *Decl) HasEach() bool {
	d.each.once.Do(func() { d.each.is = hasEach(d) })
	return d.each.is
}

func hasEach(d *Decl) bool {
	scheme := func(s *types.Scheme) bool {
		return types.HasEach(s.Type) || slices.ContainsFunc(s.Constraints, func(k types.Constraint) bool { return types.HasEach(k.Type) })
	}
	switch {
	case d.Alias != nil:
		return types.HasEach(d.Alias.Type)
	case d.Data != nil:
		return slices.ContainsFunc(d.Data.Ctors, func(ct *types.CtorInfo) bool { return slices.ContainsFunc(ct.Fields, types.HasEach) })
	case d.Effect != nil:
		return slices.ContainsFunc(d.Effect.Ops, func(op *types.OpInfo) bool {
			return types.HasEach(op.Result) || slices.ContainsFunc(op.Params, types.HasEach)
		})
	case d.Class != nil:
		return slices.ContainsFunc(d.Class.Methods, func(m *types.MethodInfo) bool { return scheme(m.Scheme) })
	case d.Value != nil:
		return scheme(d.Value.Scheme)
	}
	return false
}

// WithFields returns a copy of a declaration whose Each types are told by in.
func WithFields(d *Decl, in *types.Fields) *Decl {
	return eachType(d, func(t types.Type) types.Type { return types.WithFields(t, in) })
}

// eachType returns a copy of a declaration with every type in it changed. Type
// variables stay the same.
func eachType(d *Decl, f func(types.Type) types.Type) *Decl {
	list := func(ts []types.Type) []types.Type {
		out := make([]types.Type, len(ts))
		for i, t := range ts {
			out[i] = f(t)
		}
		return out
	}
	cons := func(ks []types.Constraint) []types.Constraint {
		var out []types.Constraint
		for _, k := range ks {
			out = append(out, types.Constraint{Class: k.Class, Type: f(k.Type)})
		}
		return out
	}
	scheme := func(s *types.Scheme) *types.Scheme {
		return &types.Scheme{Vars: s.Vars, Constraints: cons(s.Constraints), Type: f(s.Type)}
	}
	out := &Decl{Module: d.Module}
	switch {
	case d.Alias != nil:
		a := *d.Alias
		a.Type = f(a.Type)
		out.Alias = &a
	case d.Data != nil:
		data := *d.Data
		data.Ctors = make([]*types.CtorInfo, len(d.Data.Ctors))
		for i, ct := range d.Data.Ctors {
			n := *ct
			if ct.Fields != nil {
				n.Fields = list(ct.Fields)
			}
			data.Ctors[i] = &n
		}
		out.Data = &data
	case d.Effect != nil:
		e := *d.Effect
		e.Ops = make([]*types.OpInfo, len(d.Effect.Ops))
		for i, op := range d.Effect.Ops {
			n := *op
			n.Params, n.Result = list(op.Params), f(op.Result)
			e.Ops[i] = &n
		}
		out.Effect = &e
	case d.Class != nil:
		c := *d.Class
		c.Methods = make([]*types.MethodInfo, len(d.Class.Methods))
		for i, m := range d.Class.Methods {
			n := *m
			n.Scheme = scheme(m.Scheme)
			c.Methods[i] = &n
		}
		out.Class = &c
	case d.Value != nil:
		out.Value = &Value{Name: d.Value.Name, Scheme: scheme(d.Value.Scheme)}
	}
	return out
}
