package opt

import (
	"kelp/internal/core"
	"kelp/internal/types"
)

// tidy drops what reduction left over: values nothing needs, catches nothing
// leaves, blocks in blocks. It works backwards, so that every use of a variable
// has been seen when its binding comes.
func tidy(m *core.Module) {
	for _, d := range m.Defs {
		if d.Body == nil || len(d.Scheme.Vars) > 0 {
			continue
		}
		t := &tidier{uses: map[*core.Var]int{}, exits: map[int]int{}, native: map[types.QName]bool{}}
		for _, d := range m.Defs {
			if d.Native {
				t.native[d.Name] = true
			}
		}
		want := d.Scheme.Type
		if fn, ok := types.Resolve(want).(*types.Func); ok {
			want = fn.Result
		}
		d.Body = t.expr(d.Body)
		t.settle(d.Body, want)
	}
}

type tidier struct {
	uses   map[*core.Var]int
	exits  map[int]int // of each catch
	native map[types.QName]bool
}

func (t *tidier) list(xs []core.Expr) {
	for i := len(xs) - 1; i >= 0; i-- {
		xs[i] = t.expr(xs[i])
	}
}

func (t *tidier) expr(x core.Expr) core.Expr {
	switch x := x.(type) {
	case *core.Local:
		t.uses[x.Var]++
	case *core.Call:
		t.list(x.Args)
		x.Fn = t.expr(x.Fn)
	case *core.Perform:
		t.list(x.Args)
	case *core.GoCall:
		t.list(x.Args)
		if x.Recv != nil {
			x.Recv = t.expr(x.Recv)
		}
	case *core.GoRead:
		if x.Recv != nil {
			x.Recv = t.expr(x.Recv)
		}
	case *core.GoBuild:
		for i := len(x.Fields) - 1; i >= 0; i-- {
			x.Fields[i].Value = t.expr(x.Fields[i].Value)
		}
		if x.Base != nil {
			x.Base = t.expr(x.Base)
		}
	case *core.Construct:
		t.list(x.Args)
	case *core.Tuple:
		t.list(x.Elems)
	case *core.Array:
		t.list(x.Elems)
	case *core.Record:
		for i := range x.Fields {
			x.Fields[i].Value = t.expr(x.Fields[i].Value)
		}
	case *core.Select:
		x.Record = t.expr(x.Record)
	case *core.Update:
		for i := range x.Fields {
			x.Fields[i].Value = t.expr(x.Fields[i].Value)
		}
		x.Record = t.expr(x.Record)
	case *core.Convert:
		x.X = t.expr(x.X)
	case *core.Prim:
		x.Y = t.expr(x.Y)
		x.X = t.expr(x.X)
	case *core.BoolOp:
		if x.Y != nil {
			x.Y = t.expr(x.Y)
		}
		x.X = t.expr(x.X)
	case *core.Lambda:
		x.Body = t.expr(x.Body)
		t.settle(x.Body, x.Type.(*types.Func).Result)
	case *core.If:
		x.Then, x.Else = t.expr(x.Then), t.expr(x.Else)
		x.Cond = t.expr(x.Cond)
		return ifBool(x)
	case *core.Match:
		for _, a := range x.Arms {
			a.Body = t.expr(a.Body)
			if a.Guard != nil {
				a.Guard = t.expr(a.Guard)
				t.settle(a.Guard, types.Bool)
			}
		}
		x.Scrutinee = t.expr(x.Scrutinee)
	case *core.Handle:
		if x.Return != nil {
			x.Return.Body = t.expr(x.Return.Body)
		}
		for _, h := range x.Effects {
			for _, c := range h.Clauses {
				want := core.TypeOf(c.Body)
				c.Body = t.expr(c.Body)
				t.settle(c.Body, want)
			}
		}
		want := core.TypeOf(x.Body)
		x.Body = t.expr(x.Body)
		t.settle(x.Body, want)
	case *core.Abort:
		x.Value = t.expr(x.Value)
		t.settle(x.Value, nil)
	case *core.Catch:
		x.Body = t.expr(x.Body)
		if t.exits[x.ID] == 0 {
			return x.Body
		}
	case *core.Exit:
		want := core.TypeOf(x.Value)
		x.Value = t.expr(x.Value)
		if !returns(x.Value) {
			// Every way through the value leaves for another place, so nothing
			// comes to this catch, which would otherwise stay with no value.
			t.settle(x.Value, core.TypeOf(x))
			return x.Value
		}
		t.exits[x.ID]++
		t.settle(x.Value, want)
	case *core.Block:
		return t.block(x)
	}
	return x
}

func (t *tidier) block(x *core.Block) core.Expr {
	if x.Result == nil {
		fail("%s: a block without a value", x.Span)
	}
	x.Result = t.expr(x.Result)
	var back []core.Stmt // in reverse
	if in, ok := x.Result.(*core.Block); ok {
		for i := len(in.Stmts) - 1; i >= 0; i-- {
			back = append(back, in.Stmts[i])
		}
		x.Result = in.Result
	}
	for i := len(x.Stmts) - 1; i >= 0; i-- {
		var value core.Expr
		s := x.Stmts[i]
		switch s := s.(type) {
		case *core.Do:
			if t.pure(s.X) {
				continue
			}
			s.X = t.expr(s.X)
			t.settle(s.X, nil)
			value = s.X
		case *core.Let:
			if s.Value == nil || t.unused(s.Pat) && t.pure(s.Value) {
				continue
			}
			s.Value = t.expr(s.Value)
			t.settle(s.Value, core.TypeOf(s.Pat))
			value = s.Value
		}
		// The value of the variable bound last is that of the block.
		if l, ok := s.(*core.Let); ok && len(back) == 0 && !l.Rec {
			if p, ok := l.Pat.(*core.PVar); ok {
				last := &x.Result
				for e, ok := (*last).(*core.Exit); ok; e, ok = (*last).(*core.Exit) {
					last = &e.Value
				}
				if r, ok := (*last).(*core.Local); ok && r.Var == p.Var && t.uses[p.Var] == 1 {
					t.uses[p.Var] = 0
					*last = l.Value
					if in, ok := l.Value.(*core.Block); ok {
						for i := len(in.Stmts) - 1; i >= 0; i-- {
							back = append(back, in.Stmts[i])
						}
						*last = in.Result
					}
					continue
				}
			}
		}
		if in, ok := value.(*core.Block); ok {
			switch s := s.(type) {
			case *core.Do:
				s.X = in.Result
			case *core.Let:
				if s.Rec {
					fail("a recursive binding of a block")
				}
				s.Value = in.Result
			}
			back = append(back, s)
			for i := len(in.Stmts) - 1; i >= 0; i-- {
				back = append(back, in.Stmts[i])
			}
			continue
		}
		back = append(back, s)
	}
	if len(back) == 0 {
		return x.Result
	}
	x.Stmts = make([]core.Stmt, len(back))
	for i, s := range back {
		x.Stmts[len(back)-1-i] = s
	}
	return x
}

func (t *tidier) unused(p core.Pattern) bool {
	used := false
	core.EachPattern(p, func(p core.Pattern) {
		if v := core.BoundVar(p); v != nil && t.uses[v] > 0 {
			used = true
		}
	})
	return !used
}

// settle gives code that never comes to a value the type of the place it is
// in, and cuts what follows such code. It reports whether x comes to a value.
func (t *tidier) settle(x core.Expr, want types.Type) bool {
	ends := true
	switch x := x.(type) {
	case *core.Exit:
		ends = false
	case *core.Abort:
		ends = false
	case *core.Block:
		for i, s := range x.Stmts {
			var v core.Expr
			switch s := s.(type) {
			case *core.Let:
				v = s.Value
			case *core.Do:
				v = s.X
			}
			if !returns(v) {
				x.Stmts, x.Result = x.Stmts[:i], v
				break
			}
		}
		ends = t.settle(x.Result, want)
	case *core.If:
		a, b := t.settle(x.Then, want), t.settle(x.Else, want)
		ends = a || b
	case *core.Match:
		ends = false
		for _, a := range x.Arms {
			if t.settle(a.Body, want) {
				ends = true
			}
		}
	case *core.Catch:
		t.settle(x.Body, core.TypeOf(x))
	}
	if !ends && want != nil {
		setType(x, want)
	}
	return ends
}

// returns reports whether x may come to a value.
func returns(x core.Expr) bool {
	switch x := x.(type) {
	case *core.Exit, *core.Abort:
		return false
	case *core.Block:
		return returns(x.Result)
	case *core.If:
		return returns(x.Then) || returns(x.Else)
	case *core.Match:
		for _, a := range x.Arms {
			if returns(a.Body) {
				return true
			}
		}
		return false
	}
	return true
}

func setType(x core.Expr, t types.Type) {
	switch x := x.(type) {
	case *core.Exit:
		x.Type = t
	case *core.Abort:
		x.Type = t
	case *core.Block:
		x.Type = t
	case *core.If:
		x.Type = t
	case *core.Match:
		x.Type = t
	}
}

func litBool(x core.Expr) (value, ok bool) {
	l, ok := x.(*core.Lit)
	return ok && l.Bool, ok && l.Kind == core.LitBool
}

// ifBool makes an operator of a condition that only makes a Bool.
func ifBool(x *core.If) core.Expr {
	a, isA := litBool(x.Then)
	b, isB := litBool(x.Else)
	op := func(k core.BoolOpKind, y core.Expr) core.Expr {
		return &core.BoolOp{Info: x.Info, Op: k, X: x.Cond, Y: y}
	}
	simple := func(x core.Expr) bool {
		switch x.(type) {
		case *core.Local, *core.Prim, *core.BoolOp, *core.Call, *core.Select:
			return true
		}
		return false
	}
	switch {
	case isA && isB && a && !b:
		return x.Cond
	case isA && isB && !a && b:
		return op(core.Not, nil)
	case isB && !b && simple(x.Then):
		return op(core.And, x.Then)
	case isA && a && simple(x.Else):
		return op(core.Or, x.Else)
	}
	return x
}

// pure reports whether evaluating x has no effect, cannot crash and ends, so
// that it can be dropped.
func (t *tidier) pure(x core.Expr) bool {
	ok := true
	each := func(x core.Expr) { ok = ok && t.pure(x) }
	switch x := x.(type) {
	case *core.Lit, *core.Local, *core.Lambda:
		return true
	case *core.Global:
		return x.Arity >= 0
	case *core.Update:
		core.Children(x, each)
		return ok && !x.InPlace
	case *core.Construct, *core.Tuple, *core.Record, *core.Array, *core.Select, *core.Prim, *core.Convert, *core.If, *core.BoolOp, *core.Block, *core.Match:
		core.Children(x, each)
		return ok
	case *core.Call:
		g, isGlobal := x.Fn.(*core.Global)
		if !isGlobal || !t.native[g.Name] {
			return false
		}
		name := g.Name.String()
		if dividing[name] {
			if l, isLit := x.Args[1].(*core.Lit); !isLit || !isNonzero(l) {
				return false
			}
		} else if !totalNatives[name] && !inRangeNatives[name] {
			return false
		}
		core.Children(x, each)
		return ok
	}
	return false
}

// totalNatives are natives that always return and do nothing else.
var totalNatives = func() map[string]bool {
	m := map[string]bool{"Std.Prelude._arrayLength": true, "Std.Array.length": true, "Std.Prelude._stringAppend": true, "Std.Prelude._arrayMake": true, "Std.Prelude._arrayNone": true, "Std.Prelude._stringEq": true, "Std.Prelude._stringCmp": true}
	for _, t := range []string{"int", "int8", "int16", "int32", "uint8", "uint16", "uint32", "uint64", "float", "float32", "char"} {
		for _, op := range []string{"Eq", "Cmp", "Show", "Add", "Sub", "Mul", "Negate"} {
			m["Std.Prelude._"+t+op] = true
		}
	}
	return m
}()
