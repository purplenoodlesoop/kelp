package derive

import (
	"kelp/internal/core"
)

// clean puts the result into the shape that code written by hand has: no
// steps for values that nothing needed, no blocks without steps, a call at the
// end instead of a name for its value, and one arm for the variants that are
// treated alike.
func clean(x core.Expr) core.Expr {
	c := &cleaner{uses: map[*core.Var]int{}}
	core.Walk(x, func(x core.Expr) {
		if l, ok := x.(*core.Local); ok {
			c.uses[l.Var]++
		}
	})
	return c.clean(x)
}

type cleaner struct{ uses map[*core.Var]int }

func (c *cleaner) clean(x core.Expr) core.Expr {
	if x == nil {
		return nil
	}
	clean := c.clean
	list := func(xs []core.Expr) {
		for i := range xs {
			xs[i] = clean(xs[i])
		}
	}
	switch x := x.(type) {
	case *core.Block:
		x.Result = clean(x.Result)
		var steps []core.Stmt
		for _, s := range x.Stmts {
			switch s := s.(type) {
			case *core.Let:
				if s.Value == nil {
					continue
				}
				s.Value = clean(s.Value)
			case *core.Do:
				s.X = clean(s.X)
			}
			steps = append(steps, s)
		}
		if n := len(steps); n > 0 {
			if l, ok := steps[n-1].(*core.Let); ok && !l.Rec {
				if p, ok := l.Pat.(*core.PVar); ok && c.uses[p.Var] == 1 && replaceFirst(&x.Result, p.Var, l.Value) {
					steps = steps[:n-1]
				}
			}
		}
		x.Stmts = steps
		if inner, ok := x.Result.(*core.Block); ok {
			x.Stmts, x.Result = append(x.Stmts, inner.Stmts...), inner.Result
		}
		if len(x.Stmts) == 0 {
			return x.Result
		}
	case *core.DictApp:
		x.Fn = clean(x.Fn)
	case *core.Call:
		x.Fn = clean(x.Fn)
		list(x.Args)
	case *core.Perform:
		list(x.Args)
	case *core.Construct:
		list(x.Args)
	case *core.Tuple:
		list(x.Elems)
	case *core.Array:
		list(x.Elems)
	case *core.Record:
		for i := range x.Fields {
			x.Fields[i].Value = clean(x.Fields[i].Value)
		}
	case *core.Update:
		x.Record = clean(x.Record)
		for i := range x.Fields {
			x.Fields[i].Value = clean(x.Fields[i].Value)
		}
	case *core.Select:
		x.Record = clean(x.Record)
	case *core.Lambda:
		x.Body = clean(x.Body)
	case *core.If:
		x.Cond, x.Then, x.Else = clean(x.Cond), clean(x.Then), clean(x.Else)
		if l, ok := x.Else.(*core.Lit); ok && l.Kind == core.LitBool && !l.Bool && isTest(x.Then) {
			if t, ok := x.Then.(*core.Lit); ok && t.Bool {
				return x.Cond
			}
			return &core.BoolOp{Info: x.Info, Op: core.And, X: x.Cond, Y: x.Then}
		}
	case *core.BoolOp:
		x.X, x.Y = clean(x.X), clean(x.Y)
	case *core.Abort:
		x.Value = clean(x.Value)
	case *core.Handle:
		x.Body = clean(x.Body)
		for _, h := range x.Effects {
			for _, c := range h.Clauses {
				c.Body = clean(c.Body)
			}
		}
		if x.Return != nil {
			x.Return.Body = clean(x.Return.Body)
		}
	case *core.Match:
		x.Scrutinee = clean(x.Scrutinee)
		for _, a := range x.Arms {
			a.Guard, a.Body = clean(a.Guard), clean(a.Body)
		}
		merge(x)
		if l, ok := x.Scrutinee.(*core.Local); ok && same(x, l.Var) {
			core.Walk(x, func(y core.Expr) {
				if m, ok := y.(*core.Local); ok && m.Var == l.Var {
					c.uses[l.Var]--
				}
			})
			c.uses[l.Var]++
			return l
		}
	}
	return x
}

// replaceFirst puts value in the place of v where that is what x evaluates
// first.
func replaceFirst(x *core.Expr, v *core.Var, value core.Expr) bool {
	switch y := (*x).(type) {
	case *core.Local:
		if y.Var == v {
			*x = value
			return true
		}
	case *core.If:
		return replaceFirst(&y.Cond, v, value)
	case *core.Match:
		return replaceFirst(&y.Scrutinee, v, value)
	case *core.BoolOp:
		return replaceFirst(&y.X, v, value)
	case *core.Block:
		if len(y.Stmts) == 0 {
			return replaceFirst(&y.Result, v, value)
		}
	}
	return false
}

// isTest reports whether a Bool is given by an expression without steps.
func isTest(x core.Expr) bool {
	switch x.(type) {
	case *core.Block, *core.If, *core.Match, *core.Handle:
		return false
	}
	return true
}

// same reports whether every arm gives back v, the value matched.
func same(x *core.Match, v *core.Var) bool {
	if len(x.Arms) == 0 {
		return false // a value of Never, which has the type of the match only here
	}
	for _, a := range x.Arms {
		if l, ok := a.Body.(*core.Local); ok && l.Var == v {
			continue
		}
		p, ok1 := a.Pat.(*core.PCtor)
		y, ok2 := a.Body.(*core.Construct)
		if !ok1 || !ok2 || a.Guard != nil || len(p.Args)+len(y.Args) > 0 || p.Data != y.Data || p.Tag != y.Tag {
			return false
		}
	}
	return true
}

// merge replaces the arms with the most common constant result by one.
func merge(x *core.Match) {
	if len(x.Arms) < 3 {
		return
	}
	count := map[string]int{}
	best := ""
	for _, a := range x.Arms {
		if _, ok := a.Pat.(*core.PCtor); !ok || a.Guard != nil {
			return
		}
		if k := constant(a.Body); k != "" {
			if count[k]++; count[k] > count[best] {
				best = k
			}
		}
	}
	if count[best] < 2 {
		return
	}
	var arms []*core.Arm
	var rest *core.Arm
	for _, a := range x.Arms {
		if constant(a.Body) != best {
			arms = append(arms, a)
		} else if rest == nil {
			rest = &core.Arm{Span: a.Span, Pat: &core.PWild{Info: core.Info{Span: core.SpanOf(a.Pat), Type: core.TypeOf(a.Pat)}}, Body: a.Body}
		}
	}
	x.Arms = append(arms, rest)
}

// constant identifies a literal or a variant without fields; "" is anything
// else.
func constant(x core.Expr) string {
	switch x := x.(type) {
	case *core.Lit:
		switch x.Kind {
		case core.LitBool:
			if x.Bool {
				return "True"
			}
			return "False"
		case core.LitString:
			return "\"" + x.Str
		}
	case *core.Construct:
		if len(x.Args) == 0 {
			return "C" + x.Data.String() + "." + x.Ctor
		}
	}
	return ""
}
