package goimport

import (
	"strings"

	"kelp/internal/types"
)

// ExactGoType is the inverse of ExactType: the Go type whose values the Kelp
// type holds. A Kelp type without a Go counterpart, a type variable among
// them, is a GoKelpType, also inside a container or as a type argument.
func ExactGoType(t types.Type) types.GoType {
	t = types.Resolve(t)
	head, args := types.Spine(t)
	c, ok := head.(*types.Con)
	if !ok {
		return types.GoType{Kind: types.GoKelpType, Kelp: t}
	}
	arg := func(i int) *types.GoType {
		g := ExactGoType(args[i])
		return &g
	}
	switch c.Name {
	case types.Int.Name:
		return Basic("int64")
	case types.Int32.Name:
		return Basic("int32")
	case types.Float.Name:
		return Basic("float64")
	case types.String.Name:
		return Basic("string")
	case types.Bool.Name:
		return Basic("bool")
	case types.Unit.Name:
		return types.GoType{Kind: types.GoStructType}
	case types.GoError.Name:
		return ErrorType()
	case types.GoAny.Name:
		return Any()
	case types.GoBytes.Name:
		return Slice(Basic("uint8"))
	case types.GoInt.Name:
		return Basic("int")
	}
	if pkg, ok := c.Name.GoPackage(); ok && pkg != "" {
		g := Named(pkg, strings.TrimPrefix(c.Name.Name, types.GoHiddenPrefix))
		g.Hidden = c.Name.GoHidden()
		for i := range args {
			g.Args = append(g.Args, *arg(i))
		}
		return g
	}
	switch {
	case c.Name == types.GoPtr.Name && len(args) == 1:
		return Pointer(*arg(0))
	case c.Name == types.GoSlice.Name && len(args) == 1:
		return Slice(*arg(0))
	case c.Name == types.GoMap.Name && len(args) == 2:
		return Map(*arg(0), *arg(1))
	case c.Name.IsGoExact():
		if g, ok := types.ExactGo(c.Name, args); ok {
			return Exact(g)
		}
	}
	return types.GoType{Kind: types.GoKelpType, Kelp: t}
}
