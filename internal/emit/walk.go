package emit

// Walks over core.

import "kelp/internal/core"

func walkExpr(x core.Expr, fn func(core.Expr)) { core.Walk(x, fn) }

func forChildren(x core.Expr, fn func(core.Expr)) { core.Children(x, fn) }

// countUses records every variable that is referenced, so that bindings
// of unused variables can be dropped (Go rejects unused locals).
func (e *emitter) countUses() {
	count := func(x core.Expr) {
		walkExpr(x, func(x core.Expr) {
			if l, ok := x.(*core.Local); ok {
				e.used[l.Var] = true
			}
		})
	}
	for _, c := range e.m.Classes {
		for _, d := range c.Defaults {
			count(d.Body)
		}
	}
	for _, in := range e.m.Instances {
		if v := in.Derived; v != nil {
			count(v.To)
			count(v.From)
		}
		for _, mi := range in.Methods {
			count(mi.Body)
		}
	}
	for _, d := range e.m.Defs {
		count(d.Body)
	}
}

// eachBound calls fn on every variable that x binds, at any depth.
func eachBound(x core.Expr, fn func(*core.Var)) {
	pat := func(p core.Pattern) {
		core.EachPattern(p, func(p core.Pattern) {
			if v := core.BoundVar(p); v != nil {
				fn(v)
			}
		})
	}
	walkExpr(x, func(x core.Expr) {
		switch x := x.(type) {
		case *core.Lambda:
			for _, v := range x.Params {
				fn(v)
			}
		case *core.Block:
			for _, s := range x.Stmts {
				if l, ok := s.(*core.Let); ok {
					pat(l.Pat)
				}
			}
		case *core.Match:
			for _, a := range x.Arms {
				pat(a.Pat)
			}
		case *core.CaseSwitch:
			for _, a := range x.Arms {
				fn(a.Var)
			}
		case *core.Handle:
			for _, hd := range x.Effects {
				for _, c := range hd.Clauses {
					for _, v := range c.Params {
						fn(v)
					}
				}
			}
			if x.Return != nil {
				fn(x.Return.Param)
			}
		}
	})
}

// capturedFrom lists the variables that value uses and clause, which
// contains it, binds outside it, in order of first use.
func capturedFrom(clause *core.Clause, value core.Expr) []*core.Var {
	outer, inner := map[*core.Var]bool{}, map[*core.Var]bool{}
	for _, v := range clause.Params {
		outer[v] = true
	}
	eachBound(clause.Body, func(v *core.Var) { outer[v] = true })
	eachBound(value, func(v *core.Var) { inner[v] = true })
	var out []*core.Var
	walkExpr(value, func(x core.Expr) {
		if l, ok := x.(*core.Local); ok && outer[l.Var] && !inner[l.Var] {
			inner[l.Var] = true
			out = append(out, l.Var)
		}
	})
	return out
}
