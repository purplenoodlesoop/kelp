package opt

import (
	"kelp/internal/core"
	"kelp/internal/types"
)

// ownLoop returns the version of the loop d of _arrayMap (findMapLoop) for an
// array that is read and filled at once, which it takes once. Where the function
// gives an item back with some fields changed, only those are written.
func (u *uniquer) ownLoop(d *core.Def, items, out int) *core.Def {
	if n := u.own[d]; n != nil {
		return n
	}
	c := newCloner(u.ids)
	params := c.bindAll(d.Params)
	c.vars[d.Params[out]] = params[items]
	without := func(xs []core.Expr) []core.Expr { return append(xs[:out:out], xs[out+1:]...) }
	n := &core.Def{Name: d.Name, Span: d.Span}
	n.Name.Name += "!own"
	ft := *d.Scheme.Type.(*types.Func)
	ft.Params = append(ft.Params[:out:out], ft.Params[out+1:]...)
	n.Scheme = types.Mono(&ft)
	n.Params = append(params[:out:out], params[out+1:]...)
	c.expr = func(x core.Expr) core.Expr {
		call, ok := x.(*core.Call)
		if !ok {
			return nil
		}
		if g, ok := call.Fn.(*core.Global); !ok || g.Name != d.Name {
			return nil
		}
		y := c.copy(call).(*core.Call)
		y.Args = without(y.Args)
		y.Fn = refTo(n, core.SpanOf(call.Fn))
		return y
	}
	n.Body = c.clone(d.Body)
	changeFields(n.Body)
	u.own[d] = n
	u.out = append(u.out, n)
	return n
}

// callOwn makes x a call of the version of the loop for one array.
func (u *uniquer) callOwn(x *core.Call, d *core.Def, items, out int) {
	x.Fn = refTo(u.ownLoop(d, items, out), core.SpanOf(x.Fn))
	x.Args = append(x.Args[:out:out], x.Args[out+1:]...)
}

func refTo(d *core.Def, at diagSpan) core.Expr {
	return &core.Global{Info: core.Info{Span: at, Type: d.Scheme.Type}, Name: d.Name, Arity: len(d.Params), Scheme: d.Scheme}
}

// changeFields replaces "item = items[i]; new = Item(...item, f = x);
// items[i] = new" by a change of the field f of items[i].
func changeFields(body core.Expr) {
	uses, from := map[*core.Var]int{}, map[*core.Var]core.Expr{}
	core.Walk(body, func(x core.Expr) {
		switch x := x.(type) {
		case *core.Local:
			uses[x.Var]++
		case *core.Block:
			for _, s := range x.Stmts {
				if l, ok := s.(*core.Let); ok {
					if p, ok := l.Pat.(*core.PVar); ok {
						from[p.Var] = l.Value
					}
				}
			}
		}
	})
	native := func(x core.Expr, name string) *core.Call {
		if c, ok := x.(*core.Call); ok {
			if g, ok := c.Fn.(*core.Global); ok && g.Name == preludeName(name) {
				return c
			}
		}
		return nil
	}
	same := func(a, b core.Expr) bool {
		v, ok := a.(*core.Local)
		w, ok2 := b.(*core.Local)
		return ok && ok2 && v.Var == w.Var
	}
	core.Walk(body, func(x core.Expr) {
		b, ok := x.(*core.Block)
		if !ok {
			return
		}
		for _, s := range b.Stmts {
			l, ok := s.(*core.Let)
			if !ok {
				continue
			}
			set := native(l.Value, "_arraySet")
			p, isVar := l.Pat.(*core.PVar)
			if set == nil || !isVar || uses[p.Var] > 0 {
				continue
			}
			v, ok := set.Args[2].(*core.Local)
			if !ok || uses[v.Var] != 1 {
				continue
			}
			up, ok := from[v.Var].(*core.Update)
			if !ok {
				continue
			}
			item, ok := up.Record.(*core.Local)
			if !ok {
				continue
			}
			if at := native(from[item.Var], "_arrayAt"); at != nil && same(at.Args[0], set.Args[0]) && same(at.Args[1], set.Args[1]) {
				n := *up
				n.InPlace, n.Record = true, &core.Call{Info: at.Info, Fn: at.Fn, Args: []core.Expr{set.Args[0], set.Args[1]}}
				n.Fields = nil
				for _, f := range up.Fields {
					value := f.Value
					if y, ok := value.(*core.Local); ok {
						z := *y
						value = &z
					} else if y, ok := value.(*core.Lit); ok {
						z := *y
						value = &z
					} else {
						value = nil
					}
					if value == nil {
						return
					}
					n.Fields = append(n.Fields, core.Field{Label: f.Label, Value: value})
				}
				l.Pat = &core.PWild{Info: up.Info}
				l.Value = &n // tidy drops the copy, which is not used any more
			}
		}
	})
}
