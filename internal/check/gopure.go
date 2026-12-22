package check

import (
	"strings"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// goPure checks a call of Go.pure, which declares that Go code beyond the
// purity analysis is pure. Its type says all but what the declaration rests
// on: who may make it, that it gives a reason, and that nothing of Go's
// leaves with the result.
func (c *checker) goPure(x *ctx, e *syntax.Call, ent *valueEnt) (core.Expr, types.Type) {
	span := e.Fn.Span()
	c.onlyInWrappers("Go.pure", span)
	if len(e.Args) > 0 && e.Args[0].Name == nil {
		reason := e.Args[0].Value
		if lit, ok := stripParens(reason).(*syntax.StringLit); !ok || strings.TrimSpace(lit.Value) == "" {
			c.add(diag.Errorf(codeBadPure, reason.Span(), "the reason given to Go.pure must be written here, as a string that is not empty").
				WithNote("say why the result depends only on what the code is given, for whoever audits it"))
		}
	}
	hint := c.takeHint()
	fn, ft := c.instantiateGlobal(x, span, ent.q, ent.scheme)
	c.hint = hint
	call, t := c.applyFn(x, e, fn, ft, "Go.pure")
	if f, ok := types.Resolve(ft).(*types.Func); ok {
		x.b.late = append(x.b.late, func() { c.checkPure(e, f) })
	}
	return call, t
}

// onlyInWrappers reports a use of name outside the modules that may have one.
func (c *checker) onlyInWrappers(name string, span diag.Span) {
	if !strings.HasPrefix(c.name, "Std.") && !strings.HasPrefix(c.name, "Lib.") {
		c.add(diag.Errorf(codeBadPure, span, "%s can be used only in the modules of Std and Lib", name).
			WithNote("put the Go code in a wrapper library, a module Lib.<Name>, and call that"))
	}
}

// checkPure checks the requirements and the result of a call of Go.pure once
// they are known.
func (c *checker) checkPure(e *syntax.Call, f *types.Func) {
	if row, ok := types.Zonk(f.Effects).(*types.EffectRow); ok && row != nil {
		for _, l := range row.Labels {
			if !isEffect(l, types.FailEffect) {
				c.add(diag.Errorf(codeBadPure, e.Span(), "the code given to Go.pure performs %s, so it is not pure", c.show(l)[0]).
					WithNote("besides Go, it may perform only Fail"))
				return
			}
			_, args := types.Spine(l)
			for _, a := range args {
				isError := func(t types.Type) bool { return types.Equal(t, types.GoError) }
				if !c.pureResult(e, "fails with", a, isError) {
					return
				}
			}
		}
		if v, ok := types.Resolve(row.Tail).(*types.Var); ok {
			c.add(diag.Errorf(codeBadPure, e.Span(), "the code given to Go.pure performs whatever %s stands for, so it may not be pure", v.Name).
				WithNote("besides Go, it may perform only Fail"))
			return
		}
	}
	c.pureResult(e, "gives", f.Result, func(types.Type) bool { return false })
}

// pureResult reports a type through which Go values would leave Go.pure.
func (c *checker) pureResult(e *syntax.Call, verb string, t types.Type, allowed func(types.Type) bool) bool {
	if types.ContainsError(t) {
		return true
	}
	p := c.changeable(t, func(t types.Type) bool { return isMetaType(t) || allowed(t) })
	if p == nil {
		return true
	}
	what := "a Go value of type " + c.show(p)[0]
	switch p.(type) {
	case *types.Func:
		what = "a function, which can hold Go values"
	case *types.Var:
		what = "a value of any type " + c.show(p)[0] + ", which can be a Go type"
	default:
		if !isGoOpaque(p) {
			what = "a value of type " + c.show(p)[0] + ", which can hold Go values"
		}
	}
	d := diag.Errorf(codeBadPure, e.Span(), "the code given to Go.pure %s %s", verb, what)
	if z := types.Zonk(t); !types.Equal(z, p) {
		d = d.WithNote("it is part of %s", c.show(z)[0])
	}
	c.add(d.WithNote("Go code could change it later: convert it to a Kelp value inside"))
	return false
}
