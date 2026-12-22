package opt

import (
	"kelp/internal/core"
	"kelp/internal/types"
)

// joinStrings turns "a ++ b ++ c" into one operation of Go, which allocates
// the result once instead of every part of it: a string that is only used to
// be joined to another is joined there.
func joinStrings(m *core.Module) {
	for _, d := range m.Defs {
		if d.Body == nil || len(d.Scheme.Vars) > 0 {
			continue
		}
		j := &joiner{uses: map[*core.Var]int{}, made: map[*core.Var]*core.Let{}, joined: map[core.Stmt]bool{}}
		core.Walk(d.Body, func(x core.Expr) {
			if v, ok := x.(*core.Local); ok {
				j.uses[v.Var]++
			}
		})
		d.Body = j.expr(d.Body)
	}
}

type joiner struct {
	uses   map[*core.Var]int
	made   map[*core.Var]*core.Let // joined strings with one use, made in this function
	joined map[core.Stmt]bool      // no longer needed where they were
}

var stringAppend = preludeName("_stringAppend")

func (j *joiner) operand(x core.Expr) core.Expr {
	if v, ok := x.(*core.Local); ok {
		if l := j.made[v.Var]; l != nil {
			j.joined[l] = true
			return l.Value
		}
	}
	return x
}

func (j *joiner) expr(x core.Expr) core.Expr {
	switch x := x.(type) {
	case *core.Call:
		if g, ok := x.Fn.(*core.Global); ok && g.Name == stringAppend {
			return &core.Prim{Info: x.Info, Op: "+", X: j.operand(j.expr(x.Args[0])), Y: j.operand(j.expr(x.Args[1]))}
		}
	case *core.Block:
		for _, s := range x.Stmts {
			switch s := s.(type) {
			case *core.Do:
				s.X = j.expr(s.X)
			case *core.Let:
				s.Value = j.expr(s.Value)
				p, isVar := s.Pat.(*core.PVar)
				if isVar && j.uses[p.Var] == 1 && joins(s.Value) {
					j.made[p.Var] = s
				}
			}
		}
		x.Result = j.expr(x.Result)
		n := 0
		for _, s := range x.Stmts {
			if !j.joined[s] {
				x.Stmts[n] = s
				n++
			}
		}
		x.Stmts = x.Stmts[:n]
		if n == 0 {
			return x.Result
		}
		return x
	case *core.Lambda:
		// A function may run several times, or never.
		in := &joiner{uses: j.uses, made: map[*core.Var]*core.Let{}, joined: map[core.Stmt]bool{}}
		x.Body = in.expr(x.Body)
		return x
	case *core.Handle:
		in := &joiner{uses: j.uses, made: map[*core.Var]*core.Let{}, joined: map[core.Stmt]bool{}}
		x.Body = j.expr(x.Body)
		for _, h := range x.Effects {
			for _, c := range h.Clauses {
				c.Body = in.expr(c.Body)
			}
		}
		if x.Return != nil {
			x.Return.Body = j.expr(x.Return.Body)
		}
		return x
	}
	eachChild(x, j.expr)
	return x
}

// joins reports whether x is a string that Go can make as a part of a longer
// one: itself joined, or the text of an Int (emit, joined).
func joins(x core.Expr) bool {
	switch x := x.(type) {
	case *core.Prim:
		return x.Op == "+" && types.Equal(x.Type, types.String)
	case *core.Call:
		g, ok := x.Fn.(*core.Global)
		return ok && g.Name == preludeName("_intShow")
	}
	return false
}

// eachChild replaces the direct subexpressions of x.
func eachChild(x core.Expr, fn func(core.Expr) core.Expr) {
	list := func(xs []core.Expr) {
		for i, x := range xs {
			xs[i] = fn(x)
		}
	}
	fields := func(fs []core.Field) {
		for i := range fs {
			fs[i].Value = fn(fs[i].Value)
		}
	}
	switch x := x.(type) {
	case *core.Call:
		x.Fn = fn(x.Fn)
		list(x.Args)
	case *core.Perform:
		list(x.Args)
	case *core.GoCall:
		if x.Recv != nil {
			x.Recv = fn(x.Recv)
		}
		list(x.Args)
	case *core.GoRead:
		if x.Recv != nil {
			x.Recv = fn(x.Recv)
		}
	case *core.GoBuild:
		if x.Base != nil {
			x.Base = fn(x.Base)
		}
		for i := range x.Fields {
			x.Fields[i].Value = fn(x.Fields[i].Value)
		}
	case *core.Construct:
		list(x.Args)
	case *core.Tuple:
		list(x.Elems)
	case *core.Array:
		list(x.Elems)
	case *core.Record:
		fields(x.Fields)
	case *core.Select:
		x.Record = fn(x.Record)
	case *core.Update:
		x.Record = fn(x.Record)
		fields(x.Fields)
	case *core.Convert:
		x.X = fn(x.X)
	case *core.Prim:
		x.X, x.Y = fn(x.X), fn(x.Y)
	case *core.BoolOp:
		x.X = fn(x.X)
		if x.Y != nil {
			x.Y = fn(x.Y)
		}
	case *core.If:
		x.Cond, x.Then, x.Else = fn(x.Cond), fn(x.Then), fn(x.Else)
	case *core.Match:
		x.Scrutinee = fn(x.Scrutinee)
		for _, a := range x.Arms {
			if a.Guard != nil {
				a.Guard = fn(a.Guard)
			}
			a.Body = fn(a.Body)
		}
	case *core.Abort:
		x.Value = fn(x.Value)
	case *core.Catch:
		x.Body = fn(x.Body)
	case *core.Exit:
		x.Value = fn(x.Value)
	}
}
