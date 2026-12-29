package opt

import (
	"kelp/internal/core"
	"kelp/internal/types"
)

// The cells of State. A State whose handler is known is kept in a cell, a plain
// variable (runState in library.go). That is right only while one goroutine at
// a time can reach it: a task or a function given to Go that comes to the same
// State must find the shared handler of the runtime, whose operations are
// atomic (SPEC.md section 15, "State").
//
// Which code may run on another goroutine is hard to foresee, since a State can
// be reached through the arms of any number of handlers. So the finished
// module is looked at instead: nobody knows how many goroutines the program around it
// has, so a cell may be used only by the function that made it and by those it is
// handed to in a call. Where a function value or the arm of a handler holds a
// cell, nothing is known of who runs it and when, and the program is reduced
// again with that State left to the runtime. Which one that is is known by the
// call of runState in the source that made the cell; other States stay in
// theirs.

// sharedCells lists the copies of runState whose State must not be in a cell.
func (r *reducer) sharedCells() map[string]bool {
	shared := map[string]bool{}
	params := map[types.QName][]*core.Var{}
	for _, d := range r.out.Defs {
		params[d.Name] = d.Params
	}
	cells := cellSet{}
	for more := true; more; {
		more = false
		add := func(v *core.Var, from map[string]bool) {
			if cells[v] == nil {
				cells[v], more = map[string]bool{}, true
			}
			for key := range from {
				if !cells[v][key] {
					cells[v][key], more = true, true
				}
			}
		}
		for _, d := range r.out.Defs {
			w := &cellWalk{cells: cells, made: r.cellFrom, params: params, add: add, home: map[*core.Var]int{}, shared: func(v *core.Var) {
				for key := range cells[v] {
					shared[key] = true
				}
			}}
			for _, p := range d.Params {
				w.home[p] = 0
			}
			if d.Body != nil {
				w.expr(d.Body, 0)
			}
		}
	}
	return shared
}

// cellSet has the variables that hold cells, with the copies of runState that
// may have made them.
type cellSet map[*core.Var]map[string]bool

// cellWalk goes through one definition. A place is the number of the function
// that code belongs to: the definition, a function value, or an arm.
type cellWalk struct {
	cells  cellSet
	made   map[*core.Var]string // see reducer.cellFrom
	params map[types.QName][]*core.Var
	add    func(v *core.Var, from map[string]bool)
	shared func(*core.Var)
	home   map[*core.Var]int // where variables are bound
	places int
}

func (w *cellWalk) inside(x core.Expr, params []*core.Var) {
	w.places++
	place := w.places
	for _, p := range params {
		w.home[p] = place
	}
	w.expr(x, place)
}

// use is a use of a variable that keeps the cell in sight.
func (w *cellWalk) use(v *core.Var, place int) {
	if at, ok := w.home[v]; !ok || at != place {
		w.shared(v)
	}
}

func cellNative(x core.Expr) string {
	if c, ok := x.(*core.Call); ok {
		if g, ok := c.Fn.(*core.Global); ok {
			for _, op := range []string{"_cellNew", "_cellGet", "_cellSet"} {
				if g.Name == preludeName(op) {
					return op
				}
			}
		}
	}
	return ""
}

func (w *cellWalk) expr(x core.Expr, place int) {
	switch x := x.(type) {
	case *core.Local:
		if w.cells[x.Var] != nil {
			w.shared(x.Var) // it goes where it cannot be followed
		}
		return
	case *core.Lambda:
		w.inside(x.Body, x.Params)
		return
	case *core.Handle:
		w.expr(x.Body, place)
		for _, h := range x.Effects {
			for _, cl := range h.Clauses {
				w.inside(cl.Body, cl.Params)
			}
		}
		if x.Return != nil {
			w.home[x.Return.Param] = place
			w.expr(x.Return.Body, place)
		}
		return
	case *core.Block:
		for _, s := range x.Stmts {
			switch s := s.(type) {
			case *core.Let:
				if p, ok := s.Pat.(*core.PVar); ok {
					w.home[p.Var] = place
					if cellNative(s.Value) == "_cellNew" {
						w.add(p.Var, map[string]bool{w.made[p.Var]: true})
					}
					if l, ok := s.Value.(*core.Local); ok && w.cells[l.Var] != nil {
						w.add(p.Var, w.cells[l.Var]) // another name for it
						w.use(l.Var, place)
						continue
					}
				}
				w.expr(s.Value, place)
			case *core.Do:
				w.expr(s.X, place)
			}
		}
		w.expr(x.Result, place)
		return
	case *core.Call:
		if op := cellNative(x); op == "_cellGet" || op == "_cellSet" {
			if l, ok := x.Args[0].(*core.Local); ok {
				w.add(l.Var, nil)
				w.use(l.Var, place)
				for _, a := range x.Args[1:] {
					w.expr(a, place)
				}
				return
			}
		}
		if g, ok := x.Fn.(*core.Global); ok {
			ps := w.params[g.Name]
			for i, a := range x.Args {
				if l, ok := a.(*core.Local); ok && i < len(ps) {
					if w.cells[ps[i]] != nil {
						w.add(l.Var, nil) // the callee uses it as a cell
					}
					if w.cells[l.Var] != nil {
						w.add(ps[i], w.cells[l.Var])
						w.use(l.Var, place)
						continue
					}
				}
				w.expr(a, place)
			}
			return
		}
	}
	core.Children(x, func(c core.Expr) { w.expr(c, place) })
}
