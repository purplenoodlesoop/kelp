package iface

import (
	"encoding/json"
	"fmt"
	"io"

	"kelp/internal/types"
)

// Decode reads an interface written by Encode. Type variables become fresh
// *types.Var values, shared by pointer within their scope (a class's
// parameter is the same *Var in every method scheme). Data constructor
// tags, operation and method indices are restored from their positions.
func Decode(r io.Reader) (*Interface, error) {
	var in wInterface
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return nil, fmt.Errorf("iface: %w", err)
	}
	if in.Version != Version {
		return nil, fmt.Errorf("iface: %s: format version %d, want %d", in.Module, in.Version, Version)
	}
	d := &decoder{}
	out := &Interface{Module: in.Module}
	q := func(name string) types.QName { return types.QName{Module: in.Module, Name: name} }
	for _, a := range in.Aliases {
		params, sc := d.scope(nil, a.Params)
		out.Aliases = append(out.Aliases, &types.AliasInfo{Name: q(a.Name), Params: params, Type: d.typ(sc, a.Type)})
	}
	for _, wd := range in.Data {
		params, sc := d.scope(nil, wd.Params)
		di := &types.DataInfo{Name: q(wd.Name), Params: params, Builtin: wd.Builtin, Opaque: wd.Opaque}
		for tag, c := range wd.Ctors {
			di.Ctors = append(di.Ctors, &types.CtorInfo{Name: c.Name, Tag: tag, Fields: d.types(sc, c.Fields), FieldNames: c.FieldNames, Externals: c.Externals, External: c.External})
		}
		out.Data = append(out.Data, di)
	}
	for _, we := range in.Effects {
		params, sc := d.scope(nil, we.Params)
		ei := &types.EffectInfo{Name: q(we.Name), Params: params}
		for idx, op := range we.Ops {
			vars, osc := d.scope(sc, op.Vars)
			ei.Ops = append(ei.Ops, &types.OpInfo{Name: op.Name, Index: idx, Vars: vars, Params: d.types(osc, op.Params), Result: d.typ(osc, op.Result)})
		}
		out.Effects = append(out.Effects, ei)
	}
	for _, wc := range in.Classes {
		params, sc := d.scope(nil, []wVar{wc.Param})
		ci := &types.ClassInfo{Name: q(wc.Name), Param: params[0], Supers: d.constraints(sc, wc.Supers)}
		for idx, m := range wc.Methods {
			ci.Methods = append(ci.Methods, &types.MethodInfo{Name: m.Name, Index: idx, Scheme: d.scheme(sc, m.Scheme), HasDefault: m.HasDefault})
		}
		out.Classes = append(out.Classes, ci)
	}
	for _, wi := range in.Instances {
		vars, sc := d.scope(nil, wi.Vars)
		out.Instances = append(out.Instances, &types.InstanceInfo{
			ID: types.InstanceID{
				Class: types.QName{Module: wi.ClassMod, Name: wi.Class},
				Head:  types.QName{Module: wi.HeadModule, Name: wi.Head},
			},
			Module: wi.Module, Vars: vars,
			Type: d.typ(sc, wi.Type), Context: d.constraints(sc, wi.Context),
		})
	}
	for _, v := range in.Values {
		out.Values = append(out.Values, &Value{Name: v.Name, Scheme: d.scheme(nil, v.Scheme)})
	}
	for _, r := range in.Reexports {
		out.Reexports = append(out.Reexports, Reexport(r))
	}
	if d.err != nil {
		return nil, fmt.Errorf("iface: decoding %s: %w", in.Module, d.err)
	}
	return out, nil
}

type decoder struct {
	err error
}

func (d *decoder) fail(format string, args ...any) {
	if d.err == nil {
		d.err = fmt.Errorf(format, args...)
	}
}

func (d *decoder) kind(k wKind) types.Kind {
	if len(k.Arrow) == 2 {
		return &types.KArrow{From: d.kind(k.Arrow[0]), To: d.kind(k.Arrow[1])}
	}
	for _, b := range []types.BaseKind{types.KStar, types.KEffect, types.KEffectRow} {
		if types.KindString(b) == k.Base {
			return b
		}
	}
	d.fail("bad kind %+v", k)
	return types.KStar
}

func (d *decoder) scope(outer *scope, ws []wVar) ([]*types.Var, *scope) {
	s := &scope{outer: outer, vars: map[string]*types.Var{}}
	var vs []*types.Var
	for _, w := range ws {
		v := &types.Var{Name: w.Name, Kind: d.kind(w.Kind)}
		s.vars[w.Name] = v
		vs = append(vs, v)
	}
	return vs, s
}

func (d *decoder) varRef(sc *scope, name string) types.Type {
	if name == "" {
		return nil
	}
	v := sc.lookup(name)
	if v == nil {
		d.fail("type variable %q is not bound in scope", name)
		return nil
	}
	return v
}

func (d *decoder) types(sc *scope, ws []wType) []types.Type {
	var out []types.Type
	for _, w := range ws {
		out = append(out, d.typ(sc, w))
	}
	return out
}

func (d *decoder) row(sc *scope, w wRow) *types.EffectRow {
	return &types.EffectRow{Labels: d.types(sc, w.Labels), Tail: d.varRef(sc, w.Tail)}
}

func (d *decoder) typ(sc *scope, w wType) types.Type {
	switch {
	case w.Con != nil:
		return &types.Con{Name: types.QName{Module: w.Con.Module, Name: w.Con.Name}, Kind: d.kind(w.Con.Kind)}
	case len(w.App) == 2:
		return &types.App{Fun: d.typ(sc, w.App[0]), Arg: d.typ(sc, w.App[1])}
	case w.Var != "":
		return d.varRef(sc, w.Var)
	case w.Func != nil:
		return &types.Func{Params: d.types(sc, w.Func.Params), Result: d.typ(sc, w.Func.Result), Effects: d.row(sc, w.Func.Effects)}
	case w.Tuple != nil:
		return &types.Tuple{Elems: d.types(sc, w.Tuple)}
	case len(w.Each) == 2:
		return &types.Each{Fun: d.typ(sc, w.Each[0]), Of: d.typ(sc, w.Each[1])}
	case w.Record != nil:
		r := &types.Record{}
		for _, f := range w.Record.Fields {
			fd := types.Field{Label: f.Label, Type: d.typ(sc, f.Type)}
			if f.External != nil {
				fd.External, fd.HasExternal = *f.External, true
			}
			r.Fields = append(r.Fields, fd)
		}
		return r
	case w.Row != nil:
		return d.row(sc, *w.Row)
	}
	d.fail("malformed type %+v", w)
	return nil
}

func (d *decoder) constraints(sc *scope, ws []wConstraint) []types.Constraint {
	var out []types.Constraint
	for _, w := range ws {
		out = append(out, types.Constraint{Class: types.QName{Module: w.Module, Name: w.Class}, Type: d.typ(sc, w.Type)})
	}
	return out
}

func (d *decoder) scheme(outer *scope, w wScheme) *types.Scheme {
	vars, sc := d.scope(outer, w.Vars)
	return &types.Scheme{Vars: vars, Constraints: d.constraints(sc, w.Constraints), Type: d.typ(sc, w.Type)}
}
