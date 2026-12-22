package check

import (
	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/types"
)

// finalType zonks a type for core and solves the metas nothing
// constrained: they cannot influence the program, so they take a default
// (() for types, the empty row for rows). No unification meta survives
// in core.
func (c *checker) finalType(t types.Type) types.Type {
	if t == nil {
		return nil
	}
	z := types.Zonk(t)
	ms := types.FreeMetas(z)
	if len(ms) == 0 {
		return z
	}
	for _, m := range ms {
		m.Ref = defaultFor(m.Kind)
	}
	return types.Zonk(z)
}

func defaultFor(k types.Kind) types.Type {
	switch k := types.ResolveKind(k).(type) {
	case types.BaseKind:
		switch k {
		case types.KEffectRow:
			return &types.EffectRow{}
		case types.KEffect:
			return types.ErrorType
		}
		return types.Unit
	case *types.KArrow:
		return &types.Con{Name: types.Unit.Name, Kind: types.DefaultKind(k)}
	}
	return types.Unit
}

// finishTargs zonks type arguments. The argument of an effect row variable is
// always an *EffectRow, even when it is only a row variable (doc/decisions-check.md, "Type arguments").
func (c *checker) finishTargs(ts []types.Type) {
	for i, t := range ts {
		z := c.finalType(t)
		if v, ok := z.(*types.Var); ok {
			if types.ResolveKind(v.Kind) == types.Kind(types.KEffectRow) {
				z = &types.EffectRow{Tail: v}
			}
		}
		ts[i] = z
	}
}

func (c *checker) finishVar(v *core.Var) {
	if v != nil {
		v.Type = c.finalType(v.Type)
	}
}

func (c *checker) finishInfo(i *core.Info) { i.Type = c.finalType(i.Type) }

// finishExpr rewrites an elaborated expression into its final core form:
// types zonked, literals at known types turned into core.Lit, empty
// dictionary applications dropped, arity of local globals filled in.
func (c *checker) finishExpr(e core.Expr) core.Expr {
	if r, ok := c.replaced[e]; ok && r != e {
		return c.finishExpr(r)
	}
	switch e := e.(type) {
	case nil:
		return nil
	case *spreadExpr:
		return c.finishSpread(e)
	case *coerceExpr:
		return c.convertFunc(c.finishExpr(e.x), c.finalType(e.from), c.finalType(e.Type))
	case *core.Lit:
		c.finishInfo(&e.Info)
		return e
	case *core.Local:
		c.finishInfo(&e.Info)
		c.finishVar(e.Var)
		return e
	case *core.Global:
		c.finishInfo(&e.Info)
		c.finishTargs(e.TypeArgs)
		if e.Name.Module == c.name {
			if td := c.defByName[e.Name.Name]; td != nil && td.scheme != nil {
				e.Arity = schemeArity(td.scheme)
				e.Dicts = len(td.scheme.Constraints)
			}
		}
		return e
	case *core.DictApp:
		c.finishInfo(&e.Info)
		e.Fn = c.finishExpr(e.Fn)
		for _, d := range e.Dicts {
			c.finishDict(d)
		}
		if len(e.Dicts) == 0 {
			return e.Fn
		}
		return e
	case *core.Method:
		c.finishInfo(&e.Info)
		c.finishTargs(e.TypeArgs)
		c.finishDict(e.Dict)
		return e
	case *core.Call:
		c.finishInfo(&e.Info)
		if li, ok := c.litCalls[e]; ok {
			return c.finishLit(e, li)
		}
		e.Fn = c.finishExpr(e.Fn)
		c.finishList(e.Args)
		return e
	case *core.Perform:
		c.finishInfo(&e.Info)
		c.finishTargs(e.TypeArgs)
		c.finishList(e.Args)
		return e
	case *core.GoCall:
		c.finishInfo(&e.Info)
		e.Recv = c.finishExpr(e.Recv)
		c.finishList(e.Args)
		return e
	case *core.GoRead:
		c.finishInfo(&e.Info)
		e.Recv = c.finishExpr(e.Recv)
		return e
	case *core.Construct:
		c.finishInfo(&e.Info)
		c.finishTargs(e.TypeArgs)
		c.finishList(e.Args)
		return e
	case *core.CaseView:
		c.finishInfo(&e.Info)
		e.Fields = c.finishExpr(e.Fields)
		return e
	case *core.CaseSwitch:
		c.finishInfo(&e.Info)
		e.View = c.finishExpr(e.View)
		for _, a := range e.Arms {
			c.finishVar(a.Var)
			a.Body = c.finishExpr(a.Body)
		}
		return e
	case *core.Lambda:
		c.finishInfo(&e.Info)
		c.finishVars(e.Params)
		e.Body = c.finishExpr(e.Body)
		return e
	case *core.Block:
		c.finishInfo(&e.Info)
		for _, st := range e.Stmts {
			switch st := st.(type) {
			case *core.Let:
				c.finishPattern(st.Pat)
				st.Value = c.finishExpr(st.Value)
			case *core.Do:
				st.X = c.finishExpr(st.X)
			}
		}
		e.Result = c.finishExpr(e.Result)
		return e
	case *core.If:
		c.finishInfo(&e.Info)
		e.Cond = c.finishExpr(e.Cond)
		e.Then = c.finishExpr(e.Then)
		e.Else = c.finishExpr(e.Else)
		return e
	case *core.Match:
		c.finishInfo(&e.Info)
		e.Scrutinee = c.finishExpr(e.Scrutinee)
		for _, a := range e.Arms {
			c.finishPattern(a.Pat)
			a.Guard = c.finishExpr(a.Guard)
			a.Body = c.finishExpr(a.Body)
		}
		return e
	case *core.BoolOp:
		c.finishInfo(&e.Info)
		e.X = c.finishExpr(e.X)
		e.Y = c.finishExpr(e.Y)
		return e
	case *core.Tuple:
		c.finishInfo(&e.Info)
		c.finishList(e.Elems)
		return e
	case *core.Array:
		c.finishInfo(&e.Info)
		c.finishList(e.Elems)
		return e
	case *core.Record:
		c.finishInfo(&e.Info)
		for i := range e.Fields {
			e.Fields[i].Value = c.finishExpr(e.Fields[i].Value)
		}
		return e
	case *core.Select:
		c.finishInfo(&e.Info)
		e.Record = c.finishExpr(e.Record)
		return e
	case *core.Update:
		c.finishInfo(&e.Info)
		e.Record = c.finishExpr(e.Record)
		for i := range e.Fields {
			e.Fields[i].Value = c.finishExpr(e.Fields[i].Value)
		}
		return e
	case *core.Handle:
		c.finishInfo(&e.Info)
		e.Body = c.finishExpr(e.Body)
		for _, h := range e.Effects {
			c.finishTargs(h.TypeArgs)
			for _, cl := range h.Clauses {
				c.finishVars(cl.Params)
				cl.Body = c.finishExpr(cl.Body)
			}
		}
		if e.Return != nil {
			c.finishVar(e.Return.Param)
			e.Return.Body = c.finishExpr(e.Return.Body)
		}
		return e
	case *core.Abort:
		c.finishInfo(&e.Info)
		e.Value = c.finishExpr(e.Value)
		return e
	}
	return e
}

func (c *checker) finishList(es []core.Expr) {
	for i := range es {
		es[i] = c.finishExpr(es[i])
	}
}

func (c *checker) finishDict(d core.Dict) {
	switch d := d.(type) {
	case *core.DictInst:
		c.finishTargs(d.TypeArgs)
		for _, a := range d.Args {
			c.finishDict(a)
		}
	case *core.DictKnown:
		d.Type = c.finalType(d.Type)
		d.Label = c.finishExpr(d.Label)
	case *core.DictSuper:
		c.finishDict(d.Of)
	case *core.DictRef:
		if d.Var != nil {
			d.Var.Constraint.Type = c.finalType(d.Var.Constraint.Type)
		}
	}
}

func (c *checker) finishDerived(in *core.Instance) {
	for _, dv := range in.Context {
		dv.Constraint.Type = c.finalType(dv.Constraint.Type)
	}
	for _, d := range in.Supers {
		c.finishDict(d)
	}
	v := in.Derived
	v.View = c.finalType(v.View)
	c.finishDict(v.Dict)
	// The functions are shared by the instances of a type.
	if done := c.finished[v.To]; done == nil {
		c.finished[v.To] = &core.Derived{To: c.finishExpr(v.To).(*core.Lambda), From: c.finishExpr(v.From).(*core.Lambda)}
	}
	fs := c.finished[v.To]
	v.To, v.From = fs.To, fs.From
}

func (c *checker) finishPattern(p core.Pattern) {
	core.EachPattern(p, func(p core.Pattern) {
		c.finishVar(core.BoundVar(p))
		switch p := p.(type) {
		case *core.PWild:
			c.finishInfo(&p.Info)
		case *core.PVar:
			c.finishInfo(&p.Info)
		case *core.PLit:
			c.finishInfo(&p.Info)
			c.finishInfo(&p.Lit.Info)
			if li, ok := c.litPats[p.Lit]; ok {
				c.finishLitPattern(p, li)
			}
		case *core.PCtor:
			c.finishInfo(&p.Info)
			c.finishTargs(p.TypeArgs)
		case *core.PTuple:
			c.finishInfo(&p.Info)
		case *core.PRecord:
			c.finishInfo(&p.Info)
		case *core.PAs:
			c.finishInfo(&p.Info)
		case *core.POr:
			c.finishInfo(&p.Info)
		case *core.PArray:
			c.finishInfo(&p.Info)
		case *core.PGoType:
			c.finishInfo(&p.Info)
		}
	})
}

func litKindOf(t types.Type) (core.LitKind, bool) {
	con, ok := types.Resolve(t).(*types.Con)
	if !ok {
		return 0, false
	}
	switch con.Name {
	case types.Int.Name:
		return core.LitInt, true
	case types.Int32.Name:
		return core.LitInt32, true
	case types.Float.Name:
		return core.LitFloat, true
	}
	return 0, false
}

func litValue(li litInfo) int64 {
	v := int64(li.value)
	if li.neg {
		v = -v
	}
	return v
}

func (c *checker) rangeError(span diag.Span, li litInfo, t string) {
	sign := ""
	if li.neg {
		sign = "-"
	}
	d := diag.Errorf(CodeLiteralRange, span, "the literal %s%d does not fit in %s", sign, li.value, t)
	if t == "Int32" {
		d = d.WithNote("Int32 is 32-bit; use Int for larger numbers")
	}
	c.add(d)
}

// finishLit turns an integer literal into a core.Lit when its type is a
// built-in number type, and otherwise keeps it as fromInt applied to an
// Int literal.
func (c *checker) finishLit(call *core.Call, li litInfo) core.Expr {
	t := call.Type
	if types.IsError(t) {
		return call
	}
	k, ok := litKindOf(t)
	if !ok {
		if !litFits(li.value, li.neg, core.LitInt) {
			c.rangeError(call.Span, li, "Int")
		}
		if m, ok := call.Fn.(*core.Method); ok {
			c.finishInfo(&m.Info)
			c.finishDict(m.Dict)
		}
		c.finishList(call.Args)
		return call
	}
	lit := &core.Lit{Info: core.Info{Span: call.Span, Type: t}, Kind: k}
	switch k {
	case core.LitFloat:
		lit.Float = float64(li.value)
		if li.neg {
			lit.Float = -lit.Float
		}
	default:
		if !litFits(li.value, li.neg, k) {
			c.rangeError(call.Span, li, types.TypeString(t))
		}
		lit.Int = litValue(li)
	}
	return lit
}

func (c *checker) finishLitPattern(p *core.PLit, li litInfo) {
	t := p.Type
	if types.IsError(t) {
		return
	}
	k, ok := litKindOf(t)
	if !ok {
		c.errorf(CodeTypeMismatch, p.Span, "an integer pattern needs the type Int or Int32, not %s", c.show(t)[0])
		return
	}
	p.Lit.Kind = k
	p.Lit.Type = t
	switch k {
	case core.LitFloat:
		c.add(diag.Errorf(CodeFloatPattern, p.Span, "a pattern cannot match a Float: float literals are not allowed in patterns").
			WithNote("floats compare by IEEE rules (NaN is not equal to itself); test the value with an if instead"))
		p.Lit.Float = float64(li.value)
		if li.neg {
			p.Lit.Float = -p.Lit.Float
		}
		p.Lit.Int = 0
	default:
		if !litFits(li.value, li.neg, k) {
			c.rangeError(p.Span, li, types.TypeString(t))
		}
		p.Lit.Int = litValue(li)
	}
}
