package emit

// Walks over core.

import "kelp/internal/core"

// walkExpr calls fn on x and every expression nested in it, including
// function bodies and clauses.
func walkExpr(x core.Expr, fn func(core.Expr)) {
	if x == nil {
		return
	}
	fn(x)
	forChildren(x, func(c core.Expr) { walkExpr(c, fn) })
}

// forChildren calls fn on the direct subexpressions of x.
func forChildren(x core.Expr, fn func(core.Expr)) {
	switch x := x.(type) {
	case *core.DictApp:
		fn(x.Fn)
	case *core.Call:
		fn(x.Fn)
		for _, a := range x.Args {
			fn(a)
		}
	case *core.Perform:
		for _, a := range x.Args {
			fn(a)
		}
	case *core.GoCall:
		if x.Recv != nil {
			fn(x.Recv)
		}
		for _, a := range x.Args {
			fn(a)
		}
	case *core.GoRead:
		if x.Recv != nil {
			fn(x.Recv)
		}
	case *core.GoBuild:
		if x.Base != nil {
			fn(x.Base)
		}
		for _, fl := range x.Fields {
			fn(fl.Value)
		}
	case *core.Construct:
		for _, a := range x.Args {
			fn(a)
		}
	case *core.CaseView:
		fn(x.Fields)
	case *core.CaseSwitch:
		fn(x.View)
		for _, a := range x.Arms {
			fn(a.Body)
		}
	case *core.Lambda:
		fn(x.Body)
	case *core.Block:
		for _, s := range x.Stmts {
			switch s := s.(type) {
			case *core.Let:
				fn(s.Value)
			case *core.Do:
				fn(s.X)
			}
		}
		fn(x.Result)
	case *core.If:
		fn(x.Cond)
		fn(x.Then)
		fn(x.Else)
	case *core.Match:
		fn(x.Scrutinee)
		for _, a := range x.Arms {
			if a.Guard != nil {
				fn(a.Guard)
			}
			fn(a.Body)
		}
	case *core.BoolOp:
		fn(x.X)
		if x.Y != nil {
			fn(x.Y)
		}
	case *core.Tuple:
		for _, a := range x.Elems {
			fn(a)
		}
	case *core.Array:
		for _, a := range x.Elems {
			fn(a)
		}
	case *core.Record:
		for _, fl := range x.Fields {
			fn(fl.Value)
		}
	case *core.Select:
		fn(x.Record)
	case *core.Update:
		fn(x.Record)
		for _, fl := range x.Fields {
			fn(fl.Value)
		}
	case *core.Handle:
		fn(x.Body)
		for _, h := range x.Effects {
			for _, c := range h.Clauses {
				fn(c.Body)
			}
		}
		if x.Return != nil {
			fn(x.Return.Body)
		}
	case *core.Abort:
		fn(x.Value)
	}
}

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
