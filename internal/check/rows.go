package check

import (
	"fmt"

	"kelp/internal/syntax"
	"kelp/internal/types"
)

// Types with effects as an argument, such as Route<[Sites]>, which say exactly
// what their functions need. Somebody who has a list of them and more effects in
// scope is told to leave the list open, Route<[Sites, r]>.

// heldRow finds an argument of a type inside t that is a closed list of effects,
// and returns the type that has it.
func heldRow(t types.Type) (types.Type, *types.EffectRow) {
	switch t := types.Zonk(t).(type) {
	case *types.App:
		if row, ok := types.Resolve(t.Arg).(*types.EffectRow); ok {
			if labels, tail := rowParts(row); tail == nil {
				return t, &types.EffectRow{Labels: labels}
			}
			return nil, nil
		}
		if at, row := heldRow(t.Arg); row != nil {
			return at, row
		}
		return heldRow(t.Fun)
	case *types.Tuple:
		for _, e := range t.Elems {
			if at, row := heldRow(e); row != nil {
				return at, row
			}
		}
	case *types.Record:
		for _, f := range t.Fields {
			if at, row := heldRow(f.Type); row != nil {
				return at, row
			}
		}
	}
	return nil, nil
}

func rowParts(r *types.EffectRow) ([]types.Type, types.Type) {
	r = types.ZonkRow(r)
	return r.Labels, r.Tail
}

// heldRowIn reports whether t has effects as an argument of a type.
func heldRowIn(t types.Type) bool {
	_, row := heldRow(t)
	return row != nil
}

// heldRowNote says that the expression e, of type t, holds functions that need
// exactly the effects written, and how to say more. It is empty for another type.
func (c *checker) heldRowNote(e syntax.Expr, t types.Type) string {
	at, row := heldRow(t)
	if row == nil {
		return ""
	}
	open := *at.(*types.App)
	open.Arg = &types.EffectRow{Labels: row.Labels, Tail: &types.Var{Name: "r", Kind: types.KEffectRow}}
	s := c.show(at, &open)
	where := "its type"
	if call, ok := stripParens(e).(*syntax.Call); ok {
		e = call.Fn
	}
	if id, ok := stripParens(e).(*syntax.Ident); ok {
		where = "the type of " + id.Name.String()
	}
	return fmt.Sprintf("%s allows exactly the effects it names; write %s in %s, and it fits where there are more", s[0], s[1], where)
}

// rowTail is the unsolved variable at the end of the effects of a function type.
func rowTail(t types.Type) *types.Meta {
	f, ok := types.Resolve(t).(*types.Func)
	if !ok || f.Effects == nil {
		return nil
	}
	_, tail := rowParts(f.Effects)
	m, _ := tail.(*types.Meta)
	return m
}

// holdsTail reports whether an argument of a type inside t is a list of effects
// that ends in m.
func holdsTail(t types.Type, m *types.Meta) bool {
	switch t := types.Resolve(t).(type) {
	case *types.App:
		if row, ok := types.Resolve(t.Arg).(*types.EffectRow); ok {
			_, tail := rowParts(row)
			return tail == types.Type(m)
		}
		return types.Resolve(t.Arg) == types.Type(m) || holdsTail(t.Arg, m) || holdsTail(t.Fun, m)
	}
	return false
}
