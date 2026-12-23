package check

import (
	"slices"
	"strings"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// What a step gives and nobody takes. A call with effects has done something
// all the same, so its result may be discarded on purpose with "_ = ". A step
// without effects gives its result and does nothing else, so that dropping it is
// a mistake, most often of someone who expects Map.insert to change the map.

// dropped reports a step of a type other than "()" that is not the last of its
// block, once the effects of the body are known.
func (c *checker) dropped(b *body, st *syntax.ExprStmt, ce core.Expr, t types.Type) {
	b.late = append(b.late, func() {
		if types.ContainsError(t) || c.errorIn(st.X.Span()) {
			return
		}
		if !c.performs(ce) {
			c.add(c.didNothing(st.X.Span(), st.X, ce))
			return
		}
		d := diag.Errorf(CodeResultDiscarded, st.X.Span(), "result discarded: this step has type %s, not ()", c.show(t)[0])
		if name := c.calledName(ce); name == "try" {
			d = d.WithNote("a failure would go unnoticed here: match the result to handle it, or bind it to _ to ignore it on purpose")
		} else {
			d = d.WithNote("only the last expression of a block is its value; bind it to _ to discard a value on purpose")
		}
		c.add(d.WithFix("discard the value explicitly", c.insert(st.X.Span().Start, "_ = ")))
	})
}

// discarded checks "_ = e", which is for the result of something that acts.
func (c *checker) discarded(b *body, st *syntax.BindStmt, val core.Expr, t types.Type) {
	b.late = append(b.late, func() {
		if types.ContainsError(t) || c.errorIn(st.Span()) {
			return
		}
		span := diag.Span{File: st.Span().File, Start: st.Span().Start, End: st.Value.Span().Start}
		if calledIn(val, types.TaskModule, "spawn") && c.name != types.TaskModule {
			d := diag.Errorf(CodeResultDiscarded, st.Span(), "Task.spawn is for a task whose result is awaited").
				WithNote("Task.start(() -> ...) starts one that only acts, and the scope waits for it in the same way")
			if _, args := types.Spine(types.Zonk(t)); len(args) == 1 && types.Equal(args[0], types.Unit) {
				if call, ok := stripParens(st.Value).(*syntax.Call); ok && strings.HasSuffix(c.mod.Text(call.Fn.Span()), "spawn") {
					fn := c.mod.Text(call.Fn.Span())
					d = d.WithFix("start it", diag.TextEdit{Span: diag.Span{File: span.File, Start: span.Start, End: call.Fn.Span().End}, NewText: strings.TrimSuffix(fn, "spawn") + "start"})
				}
			} else {
				d = d.WithNote("its action returns nothing, so what this one returns is discarded inside: Task.start(() -> { _ = ... })")
			}
			c.add(d)
			return
		}
		if f := calledType(val); f != nil && types.Equal(types.Zonk(t), types.Unit) && types.Equal(f, types.Unit) {
			c.add(diag.Errorf(CodeResultDiscarded, st.Span(), "%s returns nothing, so there is nothing to discard", c.calledName(val)).
				WithFix("remove `_ =`", diag.TextEdit{Span: span}))
			return
		}
		if f := calledType(val); f != nil && !c.performs(val) && isVar(f) && c.neverReturns(val) {
			c.add(diag.Errorf(CodeResultDiscarded, st.Span(), "%s never returns, so there is nothing to discard", c.calledName(val)).
				WithFix("remove `_ =`", diag.TextEdit{Span: span}))
			return
		}
		if !c.performs(val) && !c.gaveNothing[st] {
			c.add(c.didNothing(st.Span(), st.Value, val))
		}
	})
}

func isVar(t types.Type) bool { _, ok := t.(*types.Var); return ok }

// neverReturns reports whether x calls a function whose result is any type its
// caller likes, as unreachable does.
func (c *checker) neverReturns(x core.Expr) bool {
	call, ok := x.(*core.Call)
	if !ok {
		return false
	}
	sc := c.schemeOf(call.Fn)
	if sc == nil {
		return false
	}
	f, ok := sc.Type.(*types.Func)
	return ok && !slices.ContainsFunc(f.Params, func(p types.Type) bool {
		return slices.ContainsFunc(types.FreeVars(p), func(v *types.Var) bool { return types.Type(v) == f.Result })
	})
}

// errorIn reports whether an error was found inside s: one mistake, one error.
func (c *checker) errorIn(s diag.Span) bool {
	return slices.ContainsFunc(c.diags, func(d diag.Diagnostic) bool {
		return d.Span.Start.Offset >= s.Start.Offset && d.Span.End.Offset <= s.End.Offset
	})
}

// didNothing says that a step without effects is of no use, and what was
// probably meant.
func (c *checker) didNothing(span diag.Span, e syntax.Expr, ce core.Expr) diag.Diagnostic {
	name := c.calledName(ce)
	switch stripParens(e).(type) {
	case *syntax.Call, *syntax.Pipe:
	default:
		name = "" // an operator
	}
	if name == "" {
		return diag.Errorf(CodeResultDiscarded, span, "this value is dropped, and nothing else happens here").
			WithNote("give it a name and use it, or remove the line")
	}
	t := types.Zonk(core.TypeOf(ce))
	// Nobody expects a function to change a number or a text.
	h, _ := types.HeadName(t)
	plain := types.Numbers[h] != nil || h == types.String.Name || h == types.Char.Name || h == types.Bool.Name
	for _, a := range c.followed(ce).(*core.Call).Args {
		v, ok := c.followed(a).(*core.Local)
		if !ok || plain || !types.Equal(types.Zonk(v.Type), t) {
			continue
		}
		return diag.Errorf(CodeResultDiscarded, span, "%s changes nothing: it returns a new %s, which is dropped here", name, c.show(t)[0]).
			WithNote("give the result a name and go on with that: `%s2 = %s(...)`", v.Var.Name, name)
	}
	return diag.Errorf(CodeResultDiscarded, span, "%s only returns a value, which is dropped here: nothing happens", name).
		WithNote("it has no effects; give the result a name, `result = %s(...)`, and use it, or remove the line", name)
}

// performs reports whether evaluating x does more than give a value.
func (c *checker) performs(x core.Expr) bool {
	switch x := c.followed(x).(type) {
	case *core.Lambda:
		return false
	case *core.Perform, *core.Handle, *core.Abort, *core.GoRead:
		return true
	case *core.GoCall:
		if x.Obj.Func == nil || !x.Obj.Func.Pure || x.Obj.Func.Error {
			return true
		}
		return c.anyPerforms(x)
	case *core.GoBuild:
		return x.Kind == core.GoUpdate || c.anyPerforms(x)
	case *core.Call:
		if calledIn(x, "Std.Debug", "log") {
			return true // the one function with an effect that its type does not show
		}
		f, ok := types.Resolve(core.TypeOf(x.Fn)).(*types.Func)
		if !ok {
			return true
		}
		if row := ownRow(c.schemeOf(x.Fn), f.Effects); !types.IsPure(row) {
			r := types.ZonkRow(row)
			if len(r.Labels) > 0 || r.Tail != nil && !isMetaType(r.Tail) {
				return true
			}
		}
		return c.anyPerforms(x)
	case *coerceExpr:
		return c.performs(x.x)
	case *spreadExpr:
		return true
	default:
		return c.anyPerforms(x)
	}
}

func (c *checker) anyPerforms(x core.Expr) bool {
	found := false
	core.Children(x, func(y core.Expr) { found = found || c.performs(y) })
	return found
}

// followed replaces the placeholder of a decision that waited for a type.
func (c *checker) followed(x core.Expr) core.Expr {
	for {
		y, ok := c.replaced[x]
		if !ok || y == x {
			return x
		}
		x = y
	}
}

// calledName is the name of the function that x calls, as the program writes
// it, or "".
func (c *checker) calledName(x core.Expr) string {
	call, ok := c.followed(x).(*core.Call)
	if !ok {
		return ""
	}
	fn := call.Fn
	if app, ok := fn.(*core.DictApp); ok {
		fn = app.Fn
	}
	switch fn := fn.(type) {
	case *core.Global:
		return c.qualify(fn.Name)
	case *core.Method:
		return c.qualify(fn.Class) + "." + fn.Name
	case *core.Local:
		return fn.Var.Name
	}
	return ""
}

// calledIn reports whether x calls the function name of a module.
func calledIn(x core.Expr, module, name string) bool {
	call, ok := x.(*core.Call)
	if !ok {
		return false
	}
	fn := call.Fn
	if app, ok := fn.(*core.DictApp); ok {
		fn = app.Fn
	}
	g, ok := fn.(*core.Global)
	return ok && g.Name == types.QName{Module: module, Name: name}
}

// calledType is the result type that the function x calls is declared with.
func calledType(x core.Expr) types.Type {
	call, ok := x.(*core.Call)
	if !ok {
		return nil
	}
	fn := call.Fn
	if app, ok := fn.(*core.DictApp); ok {
		fn = app.Fn
	}
	if g, ok := fn.(*core.Global); ok && g.Scheme != nil {
		if f, ok := g.Scheme.Type.(*types.Func); ok {
			return f.Result
		}
	}
	return nil
}
