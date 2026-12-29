package opt

import (
	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/types"
)

// cloner copies core, renaming variables and handles so that a program can
// hold many copies of one definition, and replacing what its substitutions
// say. The hooks let a pass rewrite the nodes it is about.
type cloner struct {
	ids   *supply
	types map[*types.Var]types.Type
	done  map[types.Type]types.Type // by type, for types
	vars  map[*core.Var]*core.Var
	// handles maps the IDs of the handles copied so far.
	handles map[int]int
	// expr, when set, may return the copy of an expression itself; nil means
	// the ordinary copy.
	expr func(x core.Expr) core.Expr
	// span, when set, replaces locations.
	span func(diag.Span) diag.Span
}

// supply hands out the numbers that make names unique in a program.
type supply struct{ vars, handles int }

func newCloner(ids *supply) *cloner {
	return &cloner{ids: ids, types: map[*types.Var]types.Type{}, vars: map[*core.Var]*core.Var{}, handles: map[int]int{}}
}

func (c *cloner) typ(t types.Type) types.Type {
	if t == nil {
		return nil
	}
	if n, ok := c.done[t]; ok {
		return n
	}
	n := canonical(types.Subst(t, c.types))
	if c.done == nil {
		c.done = map[types.Type]types.Type{}
	}
	c.done[t] = n
	return n
}

func (c *cloner) typList(ts []types.Type) []types.Type {
	if ts == nil {
		return nil
	}
	out := make([]types.Type, len(ts))
	for i, t := range ts {
		out[i] = c.typ(t)
	}
	return out
}

func (c *cloner) info(i core.Info) core.Info {
	if c.span != nil {
		i.Span = c.span(i.Span)
	}
	return core.Info{Span: i.Span, Type: c.typ(i.Type)}
}

// bind copies a variable where it is bound.
func (c *cloner) bind(v *core.Var) *core.Var {
	if v == nil {
		return nil
	}
	if n, ok := c.vars[v]; ok {
		return n // bound by several alternatives of one pattern
	}
	c.ids.vars++
	n := &core.Var{Name: v.Name, ID: c.ids.vars, Type: c.typ(v.Type)}
	c.vars[v] = n
	return n
}

func (c *cloner) bindAll(vs []*core.Var) []*core.Var {
	if vs == nil {
		return nil
	}
	out := make([]*core.Var, len(vs))
	for i, v := range vs {
		out[i] = c.bind(v)
	}
	return out
}

// use returns the copy of a variable; one bound outside what is copied stays.
func (c *cloner) use(v *core.Var) *core.Var {
	if n, ok := c.vars[v]; ok {
		return n
	}
	return v
}

func (c *cloner) list(xs []core.Expr) []core.Expr {
	if xs == nil {
		return nil
	}
	out := make([]core.Expr, len(xs))
	for i, x := range xs {
		out[i] = c.clone(x)
	}
	return out
}

func (c *cloner) fields(fs []core.Field) []core.Field {
	out := make([]core.Field, len(fs))
	for i, f := range fs {
		out[i] = core.Field{Label: f.Label, Value: c.clone(f.Value)}
	}
	return out
}

func (c *cloner) clone(x core.Expr) core.Expr {
	if x == nil {
		return nil
	}
	if c.expr != nil {
		if y := c.expr(x); y != nil {
			return y
		}
	}
	return c.copy(x)
}

// copy copies x itself without asking the hook about it.
func (c *cloner) copy(x core.Expr) core.Expr {
	switch x := x.(type) {
	case *core.Lit:
		y := *x
		y.Info = c.info(x.Info)
		return &y
	case *core.Local:
		return &core.Local{Info: c.info(x.Info), Var: c.use(x.Var)}
	case *core.Global:
		y := *x
		y.Info, y.TypeArgs = c.info(x.Info), c.typList(x.TypeArgs)
		return &y
	case *core.DictApp:
		return &core.DictApp{Info: c.info(x.Info), Fn: c.clone(x.Fn), Dicts: x.Dicts}
	case *core.Method:
		y := *x
		y.Info, y.TypeArgs = c.info(x.Info), c.typList(x.TypeArgs)
		return &y
	case *core.Call:
		return &core.Call{Info: c.info(x.Info), Fn: c.clone(x.Fn), Args: c.list(x.Args), Unique: x.Unique, Literal: x.Literal}
	case *core.Perform:
		y := *x
		y.Info, y.Args, y.TypeArgs = c.info(x.Info), c.list(x.Args), c.typList(x.TypeArgs)
		return &y
	case *core.GoCall:
		y := *x
		y.Info, y.Obj, y.Recv, y.Args = c.info(x.Info), c.object(x.Obj), c.clone(x.Recv), c.list(x.Args)
		return &y
	case *core.GoRead:
		y := *x
		y.Info, y.Obj, y.Recv = c.info(x.Info), c.object(x.Obj), c.clone(x.Recv)
		return &y
	case *core.GoBuild:
		y := c.goBuild(x)
		y.Base = c.clone(x.Base)
		for i, f := range x.Fields {
			y.Fields[i].Value = c.clone(f.Value)
		}
		return y
	case *core.CaseView:
		return &core.CaseView{Info: c.info(x.Info), Index: x.Index, Fields: c.clone(x.Fields)}
	case *core.CaseSwitch:
		y := &core.CaseSwitch{Info: c.info(x.Info), View: c.clone(x.View)}
		for _, a := range x.Arms {
			y.Arms = append(y.Arms, &core.CaseArm{Var: c.bind(a.Var), Body: c.clone(a.Body)})
		}
		return y
	case *core.Checkpoint:
		return &core.Checkpoint{Info: c.info(x.Info)}
	case *core.Construct:
		y := *x
		y.Info, y.Args, y.TypeArgs = c.info(x.Info), c.list(x.Args), c.typList(x.TypeArgs)
		return &y
	case *core.Lambda:
		return &core.Lambda{Info: c.info(x.Info), Params: c.bindAll(x.Params), Body: c.clone(x.Body), Calm: x.Calm}
	case *core.Block:
		y := &core.Block{Info: c.info(x.Info)}
		for _, s := range x.Stmts {
			switch s := s.(type) {
			case *core.Let:
				var pat core.Pattern
				if s.Rec {
					pat = c.pattern(s.Pat)
				}
				value := c.clone(s.Value)
				if !s.Rec {
					pat = c.pattern(s.Pat)
				}
				y.Stmts = append(y.Stmts, &core.Let{Span: s.Span, Pat: pat, Value: value, Rec: s.Rec})
			case *core.Do:
				y.Stmts = append(y.Stmts, &core.Do{X: c.clone(s.X)})
			}
		}
		y.Result = c.clone(x.Result)
		return y
	case *core.If:
		return &core.If{Info: c.info(x.Info), Cond: c.clone(x.Cond), Then: c.clone(x.Then), Else: c.clone(x.Else)}
	case *core.Match:
		y := &core.Match{Info: c.info(x.Info), Scrutinee: c.clone(x.Scrutinee)}
		for _, a := range x.Arms {
			y.Arms = append(y.Arms, &core.Arm{Span: a.Span, Pat: c.pattern(a.Pat), Guard: c.clone(a.Guard), Body: c.clone(a.Body)})
		}
		return y
	case *core.BoolOp:
		return &core.BoolOp{Info: c.info(x.Info), Op: x.Op, X: c.clone(x.X), Y: c.clone(x.Y)}
	case *core.Tuple:
		return &core.Tuple{Info: c.info(x.Info), Elems: c.list(x.Elems)}
	case *core.Array:
		return &core.Array{Info: c.info(x.Info), Elems: c.list(x.Elems)}
	case *core.Record:
		return &core.Record{Info: c.info(x.Info), Fields: c.fields(x.Fields)}
	case *core.Select:
		return &core.Select{Info: c.info(x.Info), Record: c.clone(x.Record), Label: x.Label, Data: x.Data}
	case *core.Update:
		return &core.Update{Info: c.info(x.Info), Record: c.clone(x.Record), Fields: c.fields(x.Fields), Data: x.Data, InPlace: x.InPlace}
	case *core.Handle:
		return c.handle(x)
	case *core.Abort:
		id, ok := c.handles[x.Handle]
		if !ok {
			id = x.Handle
		}
		return &core.Abort{Info: c.info(x.Info), Handle: id, Value: c.clone(x.Value)}
	case *core.Convert:
		return &core.Convert{Info: c.info(x.Info), X: c.clone(x.X)}
	case *core.Prim:
		return &core.Prim{Info: c.info(x.Info), Op: x.Op, X: c.clone(x.X), Y: c.clone(x.Y)}
	case *core.Catch:
		c.ids.handles++
		id := c.ids.handles
		c.handles[x.ID] = id
		return &core.Catch{Info: c.info(x.Info), ID: id, Body: c.clone(x.Body)}
	case *core.Exit:
		return &core.Exit{Info: c.info(x.Info), ID: c.handles[x.ID], Value: c.clone(x.Value)}
	}
	fail("cannot copy %T", x)
	return nil
}

// object replaces the types in the plan of a Go function, field or variable.
func (c *cloner) object(o *types.GoObject) *types.GoObject {
	if o == nil || len(c.types) == 0 {
		return o
	}
	return o.MapKelp(c.typ)
}

// goBuild copies x without its values.
func (c *cloner) goBuild(x *core.GoBuild) *core.GoBuild {
	y := *x
	y.Info, y.Base = c.info(x.Info), nil
	y.Go = types.GoValue{Go: x.Go}.MapKelp(c.typ).Go
	y.Plan = x.Plan.MapKelp(c.typ)
	y.Fields = make([]core.GoSet, len(x.Fields))
	for i, f := range x.Fields {
		y.Fields[i] = core.GoSet{Name: f.Name, Plan: f.Plan.MapKelp(c.typ)}
	}
	return &y
}

func (c *cloner) handle(x *core.Handle) core.Expr {
	c.ids.handles++
	y := &core.Handle{Info: c.info(x.Info), ID: c.ids.handles, Calm: x.Calm}
	y.Body = c.clone(x.Body)
	c.handles[x.ID] = y.ID
	for _, h := range x.Effects {
		n := &core.Handler{Effect: h.Effect, TypeArgs: c.typList(h.TypeArgs)}
		for _, cl := range h.Clauses {
			n.Clauses = append(n.Clauses, &core.Clause{Span: cl.Span, Op: cl.Op, Index: cl.Index, Params: c.bindAll(cl.Params), Body: c.clone(cl.Body)})
		}
		y.Effects = append(y.Effects, n)
	}
	if r := x.Return; r != nil {
		y.Return = &core.ReturnClause{Span: r.Span, Param: c.bind(r.Param), Body: c.clone(r.Body)}
	}
	return y
}

func (c *cloner) goValue(v *types.GoValue) *types.GoValue {
	if v == nil || len(c.types) == 0 {
		return v
	}
	n := v.MapKelp(c.typ)
	return &n
}

func (c *cloner) patterns(ps []core.Pattern) []core.Pattern {
	out := make([]core.Pattern, len(ps))
	for i, p := range ps {
		out[i] = c.pattern(p)
	}
	return out
}

func (c *cloner) pattern(p core.Pattern) core.Pattern {
	switch p := p.(type) {
	case nil:
		return nil
	case *core.PWild:
		return &core.PWild{Info: c.info(p.Info)}
	case *core.PVar:
		return &core.PVar{Info: c.info(p.Info), Var: c.bind(p.Var)}
	case *core.PLit:
		lit := *p.Lit
		lit.Info = c.info(p.Lit.Info)
		return &core.PLit{Info: c.info(p.Info), Lit: &lit}
	case *core.PCtor:
		y := *p
		y.Info, y.Args, y.TypeArgs = c.info(p.Info), c.patterns(p.Args), c.typList(p.TypeArgs)
		return &y
	case *core.PTuple:
		return &core.PTuple{Info: c.info(p.Info), Elems: c.patterns(p.Elems)}
	case *core.PRecord:
		y := &core.PRecord{Info: c.info(p.Info)}
		for _, f := range p.Fields {
			y.Fields = append(y.Fields, core.PField{Label: f.Label, Pat: c.pattern(f.Pat)})
		}
		return y
	case *core.PAs:
		return &core.PAs{Info: c.info(p.Info), Var: c.bind(p.Var), Pat: c.pattern(p.Pat)}
	case *core.POr:
		return &core.POr{Info: c.info(p.Info), Alts: c.patterns(p.Alts)}
	case *core.PArray:
		return &core.PArray{Info: c.info(p.Info), Elems: c.patterns(p.Elems), HasRest: p.HasRest, After: p.After, Rest: c.bind(p.Rest)}
	case *core.PGoType:
		return &core.PGoType{Info: c.info(p.Info), Value: c.goValue(p.Value), Var: c.bind(p.Var)}
	}
	fail("cannot copy the pattern %T", p)
	return nil
}
