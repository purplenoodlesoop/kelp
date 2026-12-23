package check

import (
	"kelp/internal/diag"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// A step "with x = f(y)" reaches the checker as the call f(y, (x) -> { rest }) (syntax,
// Lambda.With), and is checked as one. This file has what it says differently: a
// message speaks of the line as it is written, and not of a lambda.

// withArity reports a "with" whose function takes another number of arguments.
func (c *checker) withArity(e *syntax.Call, name string, want int) {
	if want == 0 {
		c.errorf(CodeArityMismatch, e.Span(), "%s takes no arguments, so \"with\" cannot give it the rest of the block", name)
		return
	}
	n := len(e.Args) - 1
	c.errorf(CodeArityMismatch, e.Span(), "%s takes %d argument%s besides the rest of the block, but %d %s given", name, want-1, plural(want-1), n, isAre(n))
}

// withFits checks that the rest of a block can be the argument that is wanted, and
// reports it otherwise. It returns the type to check it against, or nil to go on as
// with every lambda.
func (c *checker) withFits(e *syntax.Lambda, want types.Type) *types.Func {
	f, ok := types.Resolve(want).(*types.Func)
	if !ok {
		if isMetaType(want) || types.ContainsError(want) {
			return nil
		}
		c.errorf(CodeTypeMismatch, e.Span(), "\"with\" gives the rest of the block as the last argument, which is no action here but %s", c.show(want)[0])
		return &types.Func{Params: errorTypes(len(e.Params)), Result: c.meta(), Effects: c.rowMeta()}
	}
	if len(f.Params) == len(e.Params) {
		return nil
	}
	var d diag.Diagnostic
	switch n := len(f.Params); {
	case n == 0:
		d = diag.Errorf(CodeTypeMismatch, e.Params[0].Span(), "the rest of the block gets no value here: write \"with\" and the call alone")
	case n == 1:
		d = diag.Errorf(CodeTypeMismatch, e.Span(), "the rest of the block gets a value here, of type %s, which needs a name", c.show(f.Params[0])[0]).
			WithNote("with name = f(x); with _ = f(x) when it is not needed")
	default:
		d = diag.Errorf(CodeTypeMismatch, e.Span(), "the rest of the block gets %d values here, and \"with\" binds one", n).
			WithNote("write the action as a lambda with %d parameters", n)
	}
	c.add(d)
	ps := errorTypes(len(e.Params))
	if len(ps) == 1 {
		// One mistake, not one more for each name.
		if t, ok := e.Params[0].Pattern.(*syntax.TuplePat); ok && len(t.Elems) == len(f.Params) {
			ps[0] = &types.Tuple{Elems: f.Params}
		}
	}
	return &types.Func{Params: ps, Result: f.Result, Effects: f.Effects}
}

func errorTypes(n int) []types.Type {
	out := make([]types.Type, n)
	for i := range out {
		out[i] = types.ErrorType
	}
	return out
}

// withValue explains a value of the wrong type at a "with": that of the block, which
// ends further down.
func (c *checker) withValue(e syntax.Expr, want types.Type) {
	call, _ := syntax.WithStep(e)
	if call == nil {
		return
	}
	f := c.mod.Text(call.Fn.Span())
	if types.Equal(want, types.Unit) {
		c.addNote("the value of the block is what %s returns; one that ends with `_ = ...` gives nothing", f)
		return
	}
	c.addNote("the value of the block is what %s returns", f)
}
