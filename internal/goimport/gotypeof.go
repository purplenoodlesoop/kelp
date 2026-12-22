package goimport

import "kelp/internal/types"

func goTypeOf(t types.Type) (types.GoType, bool) {
	switch t := types.Resolve(t).(type) {
	case *types.Con:
		switch t.Name {
		case types.Int.Name:
			return Basic("int64"), true
		case types.Int32.Name:
			return Basic("int32"), true
		case types.Float.Name:
			return Basic("float64"), true
		case types.String.Name:
			return Basic("string"), true
		case types.Bool.Name:
			return Basic("bool"), true
		case types.Unit.Name:
			return types.GoType{Kind: types.GoStructType}, true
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
		case c.Name == types.Chan.Name && len(gs) == 1:
			return Chan(types.GoChanBoth, gs[0]), true
		case c.Name == types.ChanReceive.Name && len(gs) == 1:
			return Chan(types.GoChanReceive, gs[0]), true
		case c.Name == types.ChanSend.Name && len(gs) == 1:
			return Chan(types.GoChanSend, gs[0]), true
		}
		return types.GoType{}, false
	case *types.Func:
		fails, async, ok := goOnlyRow(t.Effects)
		if !ok {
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
		if fails {
			results = append(results, ErrorType())
		}
		if async {
			params = append([]types.GoType{Named("context", "Context")}, params...)
		}
		return Func(params, results, false), true
	}
	return types.GoType{}, false
}

// goOnlyRow accepts the rows a function that comes from Go can have: Go,
// Fail<Go.Error> for an error result, and Async for a context parameter, also
// with a tail that is an unsolved meta (the checker may still close it).
func goOnlyRow(r *types.EffectRow) (fails, async, ok bool) {
	for r != nil {
		for _, l := range r.Labels {
			head, args := types.Spine(l)
			c, isCon := head.(*types.Con)
			switch {
			case isCon && c.Name == types.GoEffect:
			case isCon && c.Name == types.AsyncEffect:
				async = true
			case isCon && c.Name == types.FailEffect && !fails && types.Equal(args[0], types.GoError):
				fails = true
			default:
				return false, false, false
			}
		}
		switch tail := types.Resolve(r.Tail).(type) {
		case nil:
			return fails, async, true
		case *types.EffectRow:
			r = tail
		case *types.Meta:
			return fails, async, true
		default:
			return false, false, false
		}
	}
	return fails, async, true
}
