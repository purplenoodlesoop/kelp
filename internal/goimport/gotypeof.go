package goimport

import "kelp/internal/types"

func goTypeOf(t types.Type) (types.GoType, bool) {
	switch t := types.Resolve(t).(type) {
	case *types.Con:
		switch t.Name {
		case types.Int.Name:
			return Basic("int32"), true
		case types.Int64.Name:
			return Basic("int64"), true
		case types.Float.Name:
			return Basic("float64"), true
		case types.String.Name:
			return Basic("string"), true
		case types.Bool.Name:
			return Basic("bool"), true
		case types.GoError.Name:
			return ErrorType(), true
		case types.GoAny.Name:
			return Any(), true
		case types.GoBytes.Name:
			return Slice(Basic("uint8")), true
		case types.GoInt.Name:
			return Basic("int"), true
		}
		if pkg, ok := t.Name.GoPackage(); ok && pkg != "" {
			return Named(pkg, t.Name.Name), true
		}
		return types.GoType{}, false
	case *types.App:
		head, args := types.Spine(t)
		c, ok := head.(*types.Con)
		if !ok {
			return types.GoType{}, false
		}
		gs := make([]types.GoType, len(args))
		for i, a := range args {
			g, ok := goTypeOf(a)
			if !ok {
				return types.GoType{}, false
			}
			gs[i] = g
		}
		switch {
		case c.Name == types.GoPtr.Name && len(gs) == 1:
			return Pointer(gs[0]), true
		case c.Name == types.GoSlice.Name && len(gs) == 1:
			return Slice(gs[0]), true
		case c.Name == types.GoMap.Name && len(gs) == 2:
			return Map(gs[0], gs[1]), true
		}
		return types.GoType{}, false
	case *types.Func:
		if !goOnlyRow(t.Effects) {
			return types.GoType{}, false
		}
		params := make([]types.GoType, len(t.Params))
		for i, p := range t.Params {
			g, ok := goTypeOf(p)
			if !ok {
				return types.GoType{}, false
			}
			params[i] = g
		}
		results := []types.GoType{}
		res := types.Resolve(t.Result)
		if c, ok := res.(*types.Con); ok && c.Name == types.Unit.Name {
			// no result
		} else if tup, ok := res.(*types.Tuple); ok {
			for _, e := range tup.Elems {
				g, ok := goTypeOf(e)
				if !ok {
					return types.GoType{}, false
				}
				results = append(results, g)
			}
		} else {
			g, ok := goTypeOf(res)
			if !ok {
				return types.GoType{}, false
			}
			results = append(results, g)
		}
		return Func(params, results, false), true
	}
	return types.GoType{}, false
}

// goOnlyRow accepts {}, {Go}, and rows whose remaining tail is an unsolved
// meta (the checker may still close it).
func goOnlyRow(r *types.EffectRow) bool {
	for r != nil {
		for _, l := range r.Labels {
			head, _ := types.Spine(l)
			c, ok := head.(*types.Con)
			if !ok || c.Name != types.GoEffect {
				return false
			}
		}
		switch tail := types.Resolve(r.Tail).(type) {
		case nil:
			return true
		case *types.EffectRow:
			r = tail
		case *types.Meta:
			return true
		default:
			return false
		}
	}
	return true
}
