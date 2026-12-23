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
	none  places
	after map[core.Expr]places // of calls and updates
	exits map[int]places       // what is used after each catch
	cells []int                // the contents of all cells of the function
	whole map[*core.Var][]int  // the places that a use of a variable is
}

// newLiveness analyzes a function.
func (u *uniquer) newLiveness(d *core.Def) *liveness {
	l := &liveness{u: u, none: noPlaces(), after: map[core.Expr]places{}, exits: map[int]places{}, whole: map[*core.Var][]int{}}
	l.findCells(d)
	// The caller reads its cells again.
	l.back(d.Body, l.none.with(l.cells))
	return l
}

// content is the place that stands for what a cell holds, and with the name of a
// field behind it for that field; anyField stands for some field here too.
const content = "@"

// anyField is the place that stands for "some field of the variable".
const anyField = "*"

func (l *liveness) use(out places, v *core.Var, fields ...string) places {
	if len(fields) == 0 {
		return out.with(l.uses(v))
	}
	if !l.u.arrays(v.Type) {
		return out
	}
	for _, f := range fields {
		out = out.with(l.none.in.numbers(place{v, f}, place{v, anyField}))
	}
	return out
}

func (l *liveness) uses(v *core.Var) []int {
	out, known := l.whole[v]
	if !known {
		if l.u.arrays(v.Type) {
			out = l.none.in.numbers(place{v, ""}, place{v, anyField})
			if inCell(v.Type) != nil {
				out = append(out, l.none.in.numbers(place{v, content}, place{v, content + anyField})...)
			}
		}
		l.whole[v] = out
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
	case nil, *core.Lit:
		return out
	case *core.Checkpoint:
		return out.with(l.cells)
	case *core.Local:
		return l.use(out, x.Var)
	case *core.Global:
		return out
	case *core.Call:
		if cellNative(x) == "_cellSet" {
			if c, ok := x.Args[0].(*core.Local); ok && l.u.arrays(c.Var.Type) {
				// What the cell held is gone, whatever is read from it later.
				out = out.withoutContent(c.Var).with(l.none.in.numbers(place{c.Var, ""}, place{c.Var, anyField}))
				l.after[x] = out
				return l.args(x.Args[1:], out)
			}
		}
		if len(labelsOf(core.TypeOf(x.Fn))) > 0 {
			out = out.with(l.cells) // see leaves
		}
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
		l.after[x] = out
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
				if in, ok := l.read(s, out); ok {
					out = in
					continue
				}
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
		l.back(x.Body, l.none)
		return out.and(l.free(x))
	case *core.Handle:
		in := out
		for _, h := range x.Effects {
			for _, c := range h.Clauses {
				l.back(c.Body, l.none)
				in = in.and(l.free(c.Body))
			}
		}
		if x.Return != nil {
			// An abort goes to the end of the match from anywhere in the body.
			in = in.and(l.back(x.Return.Body, in))
		}
		return l.back(x.Body, in)
	}
	switch x.(type) {
	case *core.Perform, *core.GoCall, *core.GoBuild, *core.Abort:
		out = out.with(l.cells)
	}
	var xs []core.Expr
	core.Children(x, func(x core.Expr) { xs = append(xs, x) })
	return l.args(xs, out)
}

// read handles "s = _cellGet(cell)", which uses only those fields of what the
// cell holds that are used of s.
func (l *liveness) read(s *core.Let, out places) (in places, ok bool) {
	p, isVar := s.Pat.(*core.PVar)
	if !isVar || cellNative(s.Value) != "_cellGet" || out.has(place{p.Var, ""}) || !l.u.arrays(p.Var.Type) {
		return in, false
	}
	x := s.Value.(*core.Call)
	c, ok := x.Args[0].(*core.Local)
	if !ok {
		return in, false
	}
	l.after[x] = out
	in = out.with(l.none.in.numbers(place{c.Var, ""}, place{c.Var, anyField}))
	for _, q := range out.of(p.Var) {
		if q.field != anyField {
			in = in.with(l.none.in.numbers(place{c.Var, content + q.field}, place{c.Var, content + anyField}))
		}
	}
	return in, true
}

// findCells lists the cells of a function. An operation that may abort can end
// the function in the middle, or a match around it, and then a cell is read that
// the code itself is about to set. So what a cell holds counts as used after
// every step that may abort: operations, Go calls, and calls of functions that
// require effects.
func (l *liveness) findCells(d *core.Def) {
	add := func(v *core.Var) {
		if inCell(v.Type) != nil && l.u.arrays(v.Type) {
			l.cells = append(l.cells, l.none.in.numbers(place{v, content}, place{v, content + anyField})...)
		}
	}
	for _, p := range d.Params {
		add(p)
	}
	eachBound(d.Body, add)
}

// free lists the variables that x uses, those bound in it included, which does
// no harm: they are not used outside.
func (l *liveness) free(x core.Expr) places {
	var all []int
	core.Walk(x, func(x core.Expr) {
		if v, ok := x.(*core.Local); ok {
			all = append(all, l.uses(v.Var)...)
		}
	})
	return l.none.with(all)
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
