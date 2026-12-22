package check

import (
	"kelp/internal/core"
	"kelp/internal/goimport"
	"kelp/internal/types"
)

// A Go function that a program only hands on to Go. As a Kelp function it is
// wrapped: its results are checked for nil and converted, and converted back
// for the Go code that calls it. Handed to Go unchanged it must be the function
// itself, since what looks wrong to Kelp may be right between the two:
// http.ProxyFromEnvironment returns a nil URL for "no proxy".

// goRef is the Go function that a wrapper was made of.
type goRef struct {
	obj  *types.GoObject // as the importer has it
	recv core.Expr       // of a method: a variable
}

// goFunction returns the Go function that ce, a Kelp function, only wraps, as
// a value of its exact Go type, or nil.
func (c *checker) goFunction(ce core.Expr) (core.Expr, types.GoType) {
	span := core.SpanOf(ce)
	exact := func(g types.GoType) (types.GoValue, bool) {
		t, err := goimport.ExactType(g)
		return types.GoValue{Go: g, Kelp: t}, err == nil
	}
	switch x := ce.(type) {
	case *core.Local:
		if ref := c.goVars[x.Var]; ref != nil {
			return c.goFunction(ref)
		}
	case *core.Block:
		// A method of a value: the value is bound first (goMethodValue).
		if f, g := c.goFunction(x.Result); f != nil {
			return &core.Block{Info: core.Info{Span: x.Span, Type: core.TypeOf(f)}, Stmts: x.Stmts, Result: f}, g
		}
	case *core.Lambda:
		ref, ok := c.goRefs[x]
		if !ok || len(ref.obj.TypeParams) > 0 {
			break // the type arguments are not known yet
		}
		g := signatureOf(ref.obj.Func)
		if v, ok := exact(g); ok {
			obj := &types.GoObject{Kind: types.GoObjVar, Pkg: ref.obj.Pkg, Name: ref.obj.Name, Recv: ref.obj.Recv, Value: &v, Constant: true}
			return &core.GoRead{Info: core.Info{Span: span, Type: v.Kelp}, Obj: obj, Recv: ref.recv}, g
		}
	case *core.GoRead:
		// A variable or field that holds a function.
		if x.Obj.Value == nil || x.Obj.Value.Conv != types.ConvWrapGoFunc || x.Optional || x.Obj.Value.Nullable {
			break
		}
		if v, ok := exact(x.Obj.Value.Go); ok {
			obj := *x.Obj
			obj.Value = &v
			return &core.GoRead{Info: core.Info{Span: span, Type: v.Kelp}, Obj: &obj, Recv: x.Recv}, v.Go
		}
	case *core.GoCall:
		// A call that returns a function.
		fn := x.Obj.Func
		if x.Optional || fn == nil || len(fn.Results) != 1 || fn.Results[0].Conv != types.ConvWrapGoFunc || fn.Results[0].Nullable || len(x.Obj.TypeArgs) > 0 {
			break
		}
		if v, ok := exact(fn.Results[0].Go); ok {
			obj, plan := *x.Obj, *fn
			plan.Results, plan.Result = []types.GoValue{v}, v.Kelp
			obj.Func = &plan
			return &core.GoCall{Info: core.Info{Span: span, Type: v.Kelp}, Obj: &obj, Recv: x.Recv, Args: x.Args}, v.Go
		}
	}
	return nil, types.GoType{}
}

// nameGoFunction remembers that a local name stands for a function of a Go
// package. A method or what a field holds is not followed: it is what it was when
// the name was bound.
func (c *checker) nameGoFunction(pat core.Pattern, value core.Expr) {
	v, isVar := pat.(*core.PVar)
	lam, isLam := value.(*core.Lambda)
	if !isVar || !isLam {
		return
	}
	if ref, ok := c.goRefs[lam]; !ok || ref.recv != nil {
		return
	}
	if c.goVars == nil {
		c.goVars = map[*core.Var]core.Expr{}
	}
	c.goVars[v.Var] = lam
}

// signatureOf is the Go type of a function, put together from its plan.
func signatureOf(fn *types.GoFunc) types.GoType {
	sig := &types.GoSignature{Params: []types.GoType{}, Results: []types.GoType{}, Variadic: fn.Rest != nil}
	if fn.Context {
		sig.Params = append(sig.Params, goimport.Named("context", "Context"))
	}
	for i := range fn.Params {
		sig.Params = append(sig.Params, fn.Params[i].Go)
	}
	if fn.Rest != nil {
		sig.Params = append(sig.Params, fn.Rest.Go)
	}
	for i := range fn.Results {
		sig.Results = append(sig.Results, fn.Results[i].Go)
	}
	if fn.Error {
		sig.Results = append(sig.Results, goimport.ErrorType())
	}
	return types.GoType{Kind: types.GoFuncType, Sig: sig}
}
