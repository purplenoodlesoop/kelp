package emit

// Local functions that run only where they are written.
//
//	countTo[Go, Async](Int n) {
//	  go = (k) -> if k < n { go(k + 1) }
//	  go(0)
//	}
//
// go requires nothing itself, but it is part of a function that requires
// Async, so its loop checks for cancellation as well (SPEC.md section 15). It
// may use the Async handler around it only when every use of it is a call from
// the same place: in a function value that is passed on, or in an operation
// arm, it could run under another cancellation, or in a cleanup under none.

import "kelp/internal/core"

// level is a piece of code that runs as a whole: a function's body, or that
// of a lambda or an operation arm. self is the name the lambda is bound to.
type level struct {
	parent *level
	self   *core.Var
}

// findConfined fills e.confined.
func (e *emitter) findConfined() {
	type use struct {
		v  *core.Var
		at *level
	}
	defined := map[*core.Var]*level{}
	var calls []use
	var walk func(x core.Expr, at *level)
	walk = func(x core.Expr, at *level) {
		switch x := x.(type) {
		case nil:
			return
		case *core.Local:
			// Not the function of a call.
			delete(e.confined, x.Var)
			return
		case *core.Call:
			if l, ok := x.Fn.(*core.Local); ok {
				calls = append(calls, use{l.Var, at})
				for _, a := range x.Args {
					walk(a, at)
				}
				return
			}
		case *core.Lambda:
			walk(x.Body, &level{parent: at})
			return
		case *core.Block:
			for _, s := range x.Stmts {
				l, ok := s.(*core.Let)
				if !ok {
					walk(s.(*core.Do).X, at)
					continue
				}
				p, isVar := l.Pat.(*core.PVar)
				lam, isLam := l.Value.(*core.Lambda)
				if !isVar || !isLam {
					walk(l.Value, at)
					continue
				}
				defined[p.Var] = at
				e.confined[p.Var] = !lam.Calm
				walk(lam.Body, &level{parent: at, self: p.Var})
			}
			walk(x.Result, at)
			return
		case *core.Handle:
			walk(x.Body, at)
			for _, h := range x.Effects {
				for _, c := range h.Clauses {
					walk(c.Body, &level{parent: at})
				}
			}
			if x.Return != nil {
				walk(x.Return.Body, at)
			}
			return
		}
		core.Children(x, func(c core.Expr) { walk(c, at) })
	}
	for _, fd := range e.funs {
		walk(fd.body, &level{})
	}
	for changed := true; changed; {
		changed = false
		for _, c := range calls {
			if !e.confined[c.v] {
				continue
			}
			// Everything between the call and the definition runs in place too.
			for at := c.at; at != defined[c.v]; at = at.parent {
				if at == nil || at.self == nil || !e.confined[at.self] {
					delete(e.confined, c.v)
					changed = true
					break
				}
			}
		}
	}
}
