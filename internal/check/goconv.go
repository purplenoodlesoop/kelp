package check

import (
	"kelp/internal/core"
	"kelp/internal/goimport"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// Go functions, fixed-size arrays and unnamed structs have two forms: the
// Kelp one, which a program works with, and the exact Go one, which a slice,
// map or pointer of them holds (internal/types/goexact.go). A named func type
// is a third way to hold a function. The checker converts between the forms
// where a value of one meets the type of the other.

// goFormed reports whether t is a Go type whose values convert to a Kelp
// form, and which Go type.
func (c *checker) goFormed(t types.Type) (types.GoType, bool) {
	head, _ := types.Spine(types.Resolve(t))
	con, ok := head.(*types.Con)
	if !ok {
		return types.GoType{}, false
	}
	if con.Name.IsGoExact() {
		g := goimport.ExactGoType(t)
		switch g.Kind {
		case types.GoFuncType, types.GoArrayType, types.GoBasicType:
			return g, true
		case types.GoStructType:
			for _, f := range g.Fields {
				if f.Pkg != "" {
					return g, false
				}
			}
			return g, true
		}
		return g, false
	}
	if _, isGo := con.Name.GoPackage(); !isGo || c.cfg.Go == nil {
		return types.GoType{}, false
	}
	g := goimport.ExactGoType(t)
	u, _ := c.cfg.Go.Underlying(g)
	return g, g.Kind == types.GoNamedType && u.Kind == types.GoFuncType
}

// kelpFormed reports whether t is the type of a Kelp form: a function type,
// an anonymous record, Go.Array, or the number type of a uintptr or
// complex64.
func kelpFormed(t types.Type) bool {
	switch t := types.Resolve(t).(type) {
	case *types.Func, *types.Record:
		return true
	case *types.Con:
		return t.Name == types.UInt64.Name || t.Name == types.GoComplex.Name
	case *types.App:
		h, _ := types.Spine(t)
		con, ok := h.(*types.Con)
		return ok && con.Name == types.GoArray.Name
	}
	return false
}

// kelpForm is the type of the Kelp form of a Go type, and the plan of the
// conversion.
func (c *checker) kelpForm(g types.GoType, toKelp bool) (types.Type, types.GoValue, bool) {
	p, err := c.cfg.Go.Plan(g, toKelp)
	if err != nil {
		return nil, p, false
	}
	if g.Kind == types.GoNamedType {
		u, _ := c.cfg.Go.Underlying(g)
		if toKelp {
			if p, err = c.cfg.Go.Plan(u, true); err != nil {
				return nil, p, false
			}
			p.Go = g
			return p.Kelp, p, true
		}
		if p.Func == nil {
			return nil, p, false
		}
		return p.Func.KelpType(), p, true
	}
	return p.Kelp, p, true
}

// fromGo converts a value of a Go form to its Kelp form. A nil function is
// trusted not to be there, like any result (SPEC.md section 9, "Nil").
func (c *checker) fromGo(ce core.Expr, got types.Type) (core.Expr, types.Type, bool) {
	g, ok := c.goFormed(got)
	if !ok {
		return ce, got, false
	}
	t, p, ok := c.kelpForm(g, true)
	if !ok {
		return ce, got, false
	}
	return &core.GoBuild{Info: core.Info{Span: core.SpanOf(ce), Type: t}, Kind: core.GoConvert, Go: g, Base: ce, Plan: p}, t, true
}

// convertGo converts between the forms where want and got are two of one Go
// type. It returns the converted value and whether there was anything to
// convert. check checks a value of type got against want.
func (c *checker) convertGo(x *ctx, ce core.Expr, want, got types.Type, check func(ce core.Expr, got, want types.Type) core.Expr) (core.Expr, bool) {
	if c.cfg.Go == nil || isMetaType(want) || isMetaType(got) || types.Equal(want, got) {
		return ce, false
	}
	if kelpFormed(want) {
		conv, t, ok := c.fromGo(ce, got)
		if !ok {
			return ce, false
		}
		return check(conv, t, want), true
	}
	if g, ok := c.goFormed(want); ok && kelpFormed(got) {
		if f, have := c.goFunction(ce); f != nil && c.cfg.Go.AssignableTo(have, g) {
			return &core.GoBuild{Info: core.Info{Span: core.SpanOf(ce), Type: want}, Kind: core.GoAssign, Go: g, Base: f}, true
		}
		t, p, ok := c.kelpForm(g, false)
		if !ok {
			return ce, false
		}
		if fn, ok := t.(*types.Func); ok && p.Func != nil {
			if have, ok := types.Resolve(got).(*types.Func); ok {
				c.handedOver(x, core.SpanOf(ce), &p, rowOf(have), nil)
				short := &types.Func{Params: fn.Params, Result: fn.Result, Effects: have.Effects}
				if leavesContext(fn, len(have.Params)) {
					short.Params = fn.Params[1:]
				}
				base := c.withContext(check(ce, got, short), short, fn)
				return &core.GoBuild{Info: core.Info{Span: core.SpanOf(ce), Type: want}, Kind: core.GoConvert, Go: g, Base: base, Plan: p, ToGo: true}, true
			}
		}
		return &core.GoBuild{Info: core.Info{Span: core.SpanOf(ce), Type: want}, Kind: core.GoConvert, Go: g, Base: check(ce, got, t), Plan: p, ToGo: true}, true
	}
	return ce, false
}

// holdsGoForm reports whether t mentions a Go form inside.
func holdsGoForm(t types.Type) bool {
	switch t := types.Resolve(t).(type) {
	case *types.Con:
		return t.Name.IsGoExact()
	case *types.App:
		return holdsGoForm(t.Fun) || holdsGoForm(t.Arg)
	case *types.Tuple:
		for _, e := range t.Elems {
			if holdsGoForm(e) {
				return true
			}
		}
	}
	return false
}

// hinted infers e, a call whose result is expected to be of type want. A
// generic function then takes its type arguments from there: Go.ptr(5) is a
// pointer to a Go int where a *int is expected.
func (c *checker) hinted(x *ctx, e syntax.Expr, want types.Type) (core.Expr, types.Type) {
	switch stripParens(e).(type) {
	case *syntax.Call, *syntax.Pipe:
		if want == nil || !isGoOpaque(want) && !holdsGoForm(want) {
			break
		}
		saved := c.hint
		c.hint = want
		defer func() { c.hint = saved }()
	}
	return c.infer(x, e)
}

// takeHint returns the type expected of the call being checked, once: it
// says nothing about the calls inside.
func (c *checker) takeHint() types.Type {
	h := c.hint
	c.hint = nil
	return h
}

// useHint gives the type variables of a result type the values the hint
// asks for, when the two can be the same type.
func (c *checker) useHint(hint, result types.Type) {
	if hint == nil || len(types.FreeMetas(types.Zonk(result))) == 0 {
		return
	}
	h, _ := types.HeadName(hint)
	r, ok := types.HeadName(result)
	if ok && h == r && types.Compatible(result, hint) {
		_ = c.supply.Unify(hint, result)
	}
}

// interfaceOf returns the Go interface type that t is, Go.Error among them.
// Go.Any is none here: a value becomes one with Go.any.
func (c *checker) interfaceOf(t types.Type) (types.GoType, bool) {
	if c.cfg.Go == nil || !isGoOpaque(t) || len(types.FreeMetas(types.Zonk(t))) > 0 {
		return types.GoType{}, false
	}
	g := goimport.ExactGoType(types.Zonk(t))
	return g, g.Kind != types.GoAnyType && c.cfg.Go.IsInterface(g)
}

// asInterface makes a Go value of type got one of the interface type want,
// when it implements that, as Go does by itself where it assigns one.
func (c *checker) asInterface(ce core.Expr, want, got types.Type) (core.Expr, bool) {
	if isMetaType(want) || isMetaType(got) || types.Equal(want, got) {
		return ce, false
	}
	iface, ok := c.interfaceOf(want)
	if !ok || !isGoOpaque(got) || len(types.FreeMetas(types.Zonk(got))) > 0 {
		return ce, false
	}
	have := goimport.ExactGoType(types.Zonk(got))
	if have.Kind == types.GoKelpType || have.Kind == types.GoAnyType || !c.cfg.Go.AssignableTo(have, iface) {
		return ce, false
	}
	return &core.GoBuild{Info: core.Info{Span: core.SpanOf(ce), Type: want}, Kind: core.GoAssign, Go: iface, Base: ce}, true
}

// convertsInside reports whether values of a type that t mentions are made
// from values of another: then an expected type t is worth passing down into
// an expression that builds a value of it.
func (c *checker) convertsInside(t types.Type) bool {
	if holdsGoForm(t) {
		return true
	}
	if _, ok := c.interfaceOf(t); ok {
		return true
	}
	switch t := types.Resolve(t).(type) {
	case *types.App:
		_, args := types.Spine(t)
		for _, a := range args {
			if c.convertsInside(a) {
				return true
			}
		}
	case *types.Tuple:
		for _, e := range t.Elems {
			if c.convertsInside(e) {
				return true
			}
		}
	}
	return false
}
