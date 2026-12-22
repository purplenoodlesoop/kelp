package opt

// What is used later: the first half of the analysis of a function in
// unique.go. It goes backwards through the code and notes for every call which
// variables, or which fields of them, are used after it.

import (
	"kelp/internal/core"
	"kelp/internal/types"
)

type liveness struct {
	u     *uniquer
	after map[*core.Call]places
	exits map[int]places // what is used after each catch
}

// anyField is the place that stands for "some field of the variable".
const anyField = "*"

func (l *liveness) use(out places, v *core.Var, fields ...string) places {
	if !l.u.arrays(v.Type) {
		return out
	}
	if len(fields) == 0 {
		return out.with(place{v, ""}, place{v, anyField})
	}
	for _, f := range fields {
		out = out.with(place{v, f}, place{v, anyField})
	}
	return out
}

// args handles the operands of a step: all variables among them are used
// when the step itself runs.
func (l *liveness) args(xs []core.Expr, out places) places {
	for _, x := range xs {
		if v, ok := x.(*core.Local); ok {
			out = l.use(out, v.Var)
		}
	}
	for i := len(xs) - 1; i >= 0; i-- {
		if _, ok := xs[i].(*core.Local); !ok {
			out = l.back(xs[i], out)
		}
	}
	return out
}

// back returns what is used from the beginning of x on, given what is used
// after it.
func (l *liveness) back(x core.Expr, out places) places {
	switch x := x.(type) {
	case nil, *core.Lit, *core.Checkpoint:
		return out
	case *core.Local:
		return l.use(out, x.Var)
	case *core.Global:
		return out
	case *core.Call:
		l.after[x] = out
		if body := rememberBody(x); body != nil {
			// The function may be put in the place of the call.
			return l.args(x.Args[:1], l.back(body, out)).and(l.free(body))
		}
		return l.args(append([]core.Expr{x.Fn}, x.Args...), out)
	case *core.Select:
		if v, ok := x.Record.(*core.Local); ok {
			return l.use(out, v.Var, l.u.fieldPart(x.Data, x.Label))
		}
		return l.back(x.Record, out)
	case *core.Update:
		var vs []core.Expr
		set := map[string]bool{}
		for _, f := range x.Fields {
			vs = append(vs, f.Value)
			set[l.u.fieldPart(x.Data, f.Label)] = true
		}
		if v, ok := x.Record.(*core.Local); ok {
			ps := l.u.partsOf(v.Var.Type)
			if ps == nil {
				return l.args(append(vs, x.Record), out)
			}
			out = l.args(vs, out)
			for _, p := range ps {
				if !set[p.name] {
					out = l.use(out, v.Var, p.name)
				}
			}
			return out
		}
		return l.args(append([]core.Expr{x.Record}, vs...), out)
	case *core.Block:
		out = l.back(x.Result, out)
		for i := len(x.Stmts) - 1; i >= 0; i-- {
			switch s := x.Stmts[i].(type) {
			case *core.Let:
				out = l.back(s.Value, out)
			case *core.Do:
				out = l.back(s.X, out)
			}
		}
		return out
	case *core.If:
		return l.back(x.Cond, l.back(x.Then, out).and(l.back(x.Else, out)))
	case *core.BoolOp:
		if x.Y == nil {
			return l.back(x.X, out)
		}
		return l.back(x.X, l.back(x.Y, out).and(out))
	case *core.Match:
		in := out
		for _, a := range x.Arms {
			in = in.and(l.back(a.Body, out))
		}
		for _, a := range x.Arms {
			if a.Guard != nil {
				in = l.back(a.Guard, in)
			}
		}
		// The arms look at the value again when they bind its parts.
		if v, ok := x.Scrutinee.(*core.Local); ok {
			return l.use(in, v.Var)
		}
		return l.back(x.Scrutinee, in)
	case *core.Catch:
		l.exits[x.ID] = out
		return l.back(x.Body, out)
	case *core.Exit:
		return l.back(x.Value, l.exits[x.ID])
	case *core.Lambda:
		l.back(x.Body, places{})
		return out.and(l.free(x))
	case *core.Handle:
		in := out
		for _, h := range x.Effects {
			for _, c := range h.Clauses {
				l.back(c.Body, places{})
				in = in.and(l.free(c.Body))
			}
		}
		if x.Return != nil {
			// An abort goes to the end of the match from anywhere in the body.
			in = in.and(l.back(x.Return.Body, in))
		}
		return l.back(x.Body, in)
	}
	var xs []core.Expr
	core.Children(x, func(x core.Expr) { xs = append(xs, x) })
	return l.args(xs, out)
}

// free lists the variables that x uses, those bound in it included, which does
// no harm: they are not used outside.
func (l *liveness) free(x core.Expr) places {
	out := places{}
	core.Walk(x, func(x core.Expr) {
		if v, ok := x.(*core.Local); ok {
			out = l.use(out, v.Var)
		}
	})
	return out
}

var rememberName = types.QName{Module: types.MapModule, Name: "_remember"}

// rememberBody returns what a call of _remember computes.
func rememberBody(x *core.Call) core.Expr {
	if g, ok := x.Fn.(*core.Global); ok && g.Name == rememberName {
		if l, ok := x.Args[1].(*core.Lambda); ok {
			return l.Body
		}
	}
	return nil
}
