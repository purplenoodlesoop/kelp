package opt

// Effects that a copy of a function would mix up. A handler takes only the
// effects that the type of what it runs names; those behind a row variable go
// past it to the caller (SPEC.md section 7). In a polymorphic function the types
// say which is which. When a copy puts a row for the variable that holds a
// label the function names itself, or types that make two of its labels one,
// the difference is gone. So there is no such copy: the call stays one of the
// polymorphic function, as for a function with an endless set of copies.

import (
	"slices"

	"kelp/internal/core"
	"kelp/internal/types"
)

// rowsIn lists the rows of a definition that can be mixed up: those with
// labels that depend on its variables, or with a variable at the end. params is
// its type, and body its code, whose handling matches put labels in front of
// the row around them.
func rowsIn(t types.Type, body core.Expr) []*types.EffectRow {
	var out []*types.EffectRow
	keys, done := map[string]bool{}, map[types.Type]bool{}
	add := func(row *types.EffectRow) {
		row = canonicalRow(row)
		if n := len(handled(row.Labels)); n == 0 || n == 1 && row.Tail == nil || !hasVars(row) {
			return
		}
		if k := typeKey(row); !keys[k] {
			keys[k] = true
			out = append(out, row)
		}
	}
	var visit func(t types.Type)
	visit = func(t types.Type) {
		if t = types.Resolve(t); t == nil || done[t] {
			return
		}
		done[t] = true
		switch t := t.(type) {
		case *types.App:
			visit(t.Fun)
			visit(t.Arg)
		case *types.Each:
			visit(t.Fun)
			visit(t.Of)
		case *types.Tuple:
			for _, e := range t.Elems {
				visit(e)
			}
		case *types.Record:
			for _, f := range t.Fields {
				visit(f.Type)
			}
		case *types.Func:
			add(t.Effects)
			visit(t.Result)
			for _, p := range t.Params {
				visit(p)
			}
		}
	}
	visit(t)
	var walk func(x core.Expr, around *types.EffectRow)
	walk = func(x core.Expr, around *types.EffectRow) {
		visit(core.TypeOf(x))
		switch x := x.(type) {
		case *core.Lambda:
			walk(x.Body, x.Type.(*types.Func).Effects)
			return
		case *core.Handle:
			in := &types.EffectRow{}
			for _, h := range x.Effects {
				in.Labels = append(in.Labels, effectLabel(h.Effect, h.TypeArgs))
			}
			if around != nil {
				in.Tail = around
			}
			add(in)
			walk(x.Body, in)
			for _, h := range x.Effects {
				for _, c := range h.Clauses {
					walk(c.Body, around)
				}
			}
			if x.Return != nil {
				walk(x.Return.Body, around)
			}
			return
		}
		core.Children(x, func(x core.Expr) { walk(x, around) })
	}
	if body != nil {
		var around *types.EffectRow
		if fn, ok := types.Resolve(t).(*types.Func); ok {
			around = fn.Effects
		}
		walk(body, around)
	}
	return out
}

func hasVars(t types.Type) bool { return len(types.FreeVars(t)) > 0 }

// handled drops Go and Async, which count once in a row.
func handled(ls []types.Type) []types.Type {
	return slices.DeleteFunc(slices.Clone(ls), func(l types.Type) bool {
		h, _ := types.HeadName(l)
		return h == types.GoEffect || h == types.AsyncEffect
	})
}

// collide reports whether the substitution makes two labels of a row one that
// were different, or that came from different sides of its variable.
func collide(rows []*types.EffectRow, sub map[*types.Var]types.Type) bool {
	for _, row := range rows {
		from := map[string]string{} // the label before, by the one after
		for _, l := range handled(row.Labels) {
			before, after := typeKey(l), typeKey(canonical(types.Subst(l, sub)))
			if old, ok := from[after]; ok && old != before {
				return true
			}
			from[after] = before
		}
		if row.Tail == nil {
			continue
		}
		rest, ok := types.Resolve(types.Subst(row.Tail, sub)).(*types.EffectRow)
		if !ok {
			continue
		}
		for _, l := range handled(canonicalRow(rest).Labels) {
			if _, ok := from[typeKey(l)]; ok {
				return true
			}
		}
	}
	return false
}

// collides is collide for the definition or method that key names.
func (s *specializer) collides(key string, t types.Type, body core.Expr, vars []*types.Var, targs []types.Type) bool {
	if len(vars) == 0 {
		return false
	}
	rows, ok := s.rows[key]
	if !ok {
		rows = rowsIn(t, body)
		s.rows[key] = rows
	}
	return len(rows) > 0 && collide(rows, subst(vars, targs))
}

// methodCollides is collides for a method of a known dictionary.
func (s *specializer) methodCollides(m *core.Method, d core.Dict, targs []types.Type) bool {
	k, ok := d.(*core.DictInst)
	if !ok {
		return false
	}
	in, inst := s.inInstance(k)
	impl := in.Method(m.Index)
	if impl == nil {
		return false // written out from the view, which has no requirements
	}
	key := methodKey(m, d)
	if impl.Default {
		class := s.classes[k.ID.Class]
		for _, x := range class.Defaults {
			if x.Name.Name == core.DefaultMethodName(class.Info.Name.Name, m.Name) {
				return s.collides(x.Name.String(), x.Scheme.Type, x.Body, x.Scheme.Vars, append([]types.Type{inst.typ(in.Info.Type)}, targs...))
			}
		}
		return false
	}
	class := s.seen[k.ID]
	mi := class.Methods[m.Index]
	t := types.Subst(mi.Scheme.Type, map[*types.Var]types.Type{class.Param: in.Info.Type})
	return s.collides(key, t, impl.Body, append(slices.Clone(in.Info.Vars), mi.Scheme.Vars...), append(slices.Clone(k.TypeArgs), targs...))
}
