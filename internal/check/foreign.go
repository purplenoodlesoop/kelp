package check

import (
	"sort"

	"kelp/internal/core"
	"kelp/internal/types"
)

// foreign collects the descriptors of variant types, effects and classes
// of other modules that a module's core mentions, closed under the types
// those descriptors mention, so that the emitter can compute layouts,
// handler structs and dictionary structs from one module's core alone
// (doc/typed-representation.md, section 11).
type foreign struct {
	c       *checker
	data    map[types.QName]*types.DataInfo
	effects map[types.QName]*types.EffectInfo
	classes map[types.QName]*types.ClassInfo
	seen    map[types.QName]bool
	own     map[types.InstanceID]bool // the instances of this module that its code names
}

// collectForeign returns the instances of m itself that its code names.
func (c *checker) collectForeign(m *core.Module) map[types.InstanceID]bool {
	f := &foreign{c: c, data: map[types.QName]*types.DataInfo{}, effects: map[types.QName]*types.EffectInfo{},
		classes: map[types.QName]*types.ClassInfo{}, seen: map[types.QName]bool{}, own: map[types.InstanceID]bool{}}
	for _, d := range m.Data {
		for _, ct := range d.Ctors {
			f.types(ct.Fields)
		}
	}
	for _, e := range m.Effects {
		f.effectTypes(e)
	}
	for _, cl := range m.Classes {
		f.classTypes(cl.Info)
		for _, d := range cl.Defaults {
			f.def(d)
		}
	}
	for _, in := range m.Instances {
		f.class(in.Info.ID.Class)
		f.typ(in.Info.Type)
		for _, k := range in.Info.Context {
			f.constraint(k)
		}
		for _, dv := range in.Context {
			f.constraint(dv.Constraint)
		}
		for _, d := range in.Supers {
			f.dict(d)
		}
		if v := in.Derived; v != nil {
			f.typ(v.View)
			f.dict(v.Dict)
			f.expr(v.To)
			f.expr(v.From)
		}
		for _, mi := range in.Methods {
			for _, dv := range mi.Dicts {
				f.constraint(dv.Constraint)
			}
			f.vars(mi.Params)
			f.expr(mi.Body)
		}
	}
	for _, d := range m.Defs {
		f.def(d)
	}
	for _, t := range m.Tests {
		f.typ(t.Effects)
	}
	for _, d := range f.data {
		m.ForeignData = append(m.ForeignData, d)
	}
	for _, e := range f.effects {
		m.ForeignEffects = append(m.ForeignEffects, e)
	}
	for _, cl := range f.classes {
		m.ForeignClasses = append(m.ForeignClasses, cl)
	}
	sort.Slice(m.ForeignData, func(i, j int) bool { return m.ForeignData[i].Name.Less(m.ForeignData[j].Name) })
	sort.Slice(m.ForeignEffects, func(i, j int) bool { return m.ForeignEffects[i].Name.Less(m.ForeignEffects[j].Name) })
	sort.Slice(m.ForeignClasses, func(i, j int) bool { return m.ForeignClasses[i].Name.Less(m.ForeignClasses[j].Name) })
	return f.own
}

func (f *foreign) local(q types.QName) bool { return q.Module == f.c.name }

// con records a type constructor's descriptor once and walks the types it
// mentions.
func (f *foreign) con(q types.QName) {
	if f.local(q) || f.seen[q] {
		return
	}
	f.seen[q] = true
	if d := f.c.dataOf(q); d != nil && !d.Builtin {
		f.data[q] = d
		for _, ct := range d.Ctors {
			f.types(ct.Fields)
		}
	}
	if e := f.c.effectOf(q); e != nil {
		f.effects[q] = e
		f.effectTypes(e)
	}
}

func (f *foreign) effectTypes(e *types.EffectInfo) {
	for _, op := range e.Ops {
		f.types(op.Params)
		f.typ(op.Result)
	}
}

func (f *foreign) class(q types.QName) {
	if f.local(q) {
		return
	}
	if _, done := f.classes[q]; done {
		return
	}
	cl := f.c.classByName(q)
	if cl == nil {
		return
	}
	f.classes[q] = cl
	f.classTypes(cl)
}

func (f *foreign) classTypes(cl *types.ClassInfo) {
	for _, s := range cl.Supers {
		f.constraint(s)
	}
	for _, m := range cl.Methods {
		f.scheme(m.Scheme)
	}
}

func (f *foreign) constraint(k types.Constraint) {
	f.class(k.Class)
	f.typ(k.Type)
}

func (f *foreign) scheme(s *types.Scheme) {
	if s == nil {
		return
	}
	for _, k := range s.Constraints {
		f.constraint(k)
	}
	f.typ(s.Type)
}

func (f *foreign) types(ts []types.Type) {
	for _, t := range ts {
		f.typ(t)
	}
}

func (f *foreign) typ(t types.Type) {
	switch t := types.Resolve(t).(type) {
	case *types.Con:
		f.con(t.Name)
	case *types.App:
		f.typ(t.Fun)
		f.typ(t.Arg)
	case *types.Each:
		f.typ(t.Fun)
		f.typ(t.Of)
	case *types.Func:
		f.types(t.Params)
		f.typ(t.Result)
		if t.Effects != nil {
			f.typ(t.Effects)
		}
	case *types.Tuple:
		f.types(t.Elems)
	case *types.Record:
		if t.Hidden != nil {
			f.typ(t.Hidden.Of)
		}
		for _, fd := range t.Fields {
			f.typ(fd.Type)
		}
	case *types.EffectRow:
		if t == nil {
			return
		}
		f.types(t.Labels)
		if t.Tail != nil {
			f.typ(t.Tail)
		}
	}
}

func (f *foreign) vars(vs []*core.Var) {
	for _, v := range vs {
		if v != nil {
			f.typ(v.Type)
		}
	}
}

func (f *foreign) def(d *core.Def) {
	f.scheme(d.Scheme)
	for _, dv := range d.Dicts {
		f.constraint(dv.Constraint)
	}
	f.vars(d.Params)
	f.expr(d.Body)
}

func (f *foreign) dict(d core.Dict) {
	switch d := d.(type) {
	case *core.DictInst:
		if d.Module == f.c.name {
			f.own[d.ID] = true
		}
		f.class(d.ID.Class)
		f.con(d.ID.Head)
		f.types(d.TypeArgs)
		if d.As != nil {
			f.typ(d.As)
		}
		if d.Derived != nil {
			f.typ(d.Derived)
		}
		for _, a := range d.Args {
			f.dict(a)
		}
	case *core.DictKnown:
		f.class(types.KnownClass)
		f.expr(d.Label)
	case *core.DictSuper:
		f.class(d.Class)
		f.dict(d.Of)
	case *core.DictRef:
		if d.Var != nil {
			f.constraint(d.Var.Constraint)
		}
	}
}

func (f *foreign) pattern(p core.Pattern) {
	core.EachPattern(p, func(p core.Pattern) {
		f.typ(core.TypeOf(p))
		if v := core.BoundVar(p); v != nil {
			f.typ(v.Type)
		}
		if p, ok := p.(*core.PCtor); ok {
			f.con(p.Data)
			f.types(p.TypeArgs)
		}
	})
}

// goObj walks the Kelp types that the plan of a Go object mentions: type
// arguments, and what conversions make.
func (f *foreign) goObj(o *types.GoObject) {
	if o != nil {
		o.MapKelp(func(t types.Type) types.Type { f.typ(t); return t })
	}
}

func (f *foreign) goType(t types.GoType) {
	t.Map(func(x types.GoType) (types.GoType, bool) {
		if x.Kind == types.GoKelpType {
			f.typ(x.Kelp)
		}
		return x, false
	})
}

func (f *foreign) exprs(es []core.Expr) {
	for _, e := range es {
		f.expr(e)
	}
}

func (f *foreign) expr(e core.Expr) {
	if e == nil {
		return
	}
	f.typ(core.TypeOf(e))
	switch e := e.(type) {
	case *core.Local:
		f.typ(e.Var.Type)
	case *core.Global:
		f.types(e.TypeArgs)
	case *core.DictApp:
		f.expr(e.Fn)
		for _, d := range e.Dicts {
			f.dict(d)
		}
	case *core.Method:
		f.class(e.Class)
		f.types(e.TypeArgs)
		f.dict(e.Dict)
	case *core.Call:
		f.expr(e.Fn)
		f.exprs(e.Args)
	case *core.Perform:
		f.con(e.Effect)
		f.types(e.TypeArgs)
		f.exprs(e.Args)
	case *core.GoCall:
		f.expr(e.Recv)
		f.exprs(e.Args)
		f.goObj(e.Obj)
	case *core.GoRead:
		f.expr(e.Recv)
		f.goObj(e.Obj)
	case *core.GoBuild:
		f.expr(e.Base)
		f.goType(e.Go)
		for _, fd := range e.Fields {
			f.goType(fd.Plan.Go)
			f.expr(fd.Value)
		}
	case *core.Construct:
		f.con(e.Data)
		f.types(e.TypeArgs)
		f.exprs(e.Args)
	case *core.CaseView:
		f.expr(e.Fields)
	case *core.CaseSwitch:
		f.expr(e.View)
		for _, a := range e.Arms {
			f.typ(a.Var.Type)
			f.expr(a.Body)
		}
	case *core.Lambda:
		f.vars(e.Params)
		f.expr(e.Body)
	case *core.Block:
		for _, st := range e.Stmts {
			switch st := st.(type) {
			case *core.Let:
				f.pattern(st.Pat)
				f.expr(st.Value)
			case *core.Do:
				f.expr(st.X)
			}
		}
		f.expr(e.Result)
	case *core.If:
		f.expr(e.Cond)
		f.expr(e.Then)
		f.expr(e.Else)
	case *core.Match:
		f.expr(e.Scrutinee)
		for _, a := range e.Arms {
			f.pattern(a.Pat)
			f.expr(a.Guard)
			f.expr(a.Body)
		}
	case *core.BoolOp:
		f.expr(e.X)
		f.expr(e.Y)
	case *core.Tuple:
		f.exprs(e.Elems)
	case *core.Array:
		f.exprs(e.Elems)
	case *core.Record:
		for _, fd := range e.Fields {
			f.expr(fd.Value)
		}
	case *core.Select:
		f.con(e.Data)
		f.expr(e.Record)
	case *core.Update:
		f.con(e.Data)
		f.expr(e.Record)
		for _, fd := range e.Fields {
			f.expr(fd.Value)
		}
	case *core.Handle:
		f.expr(e.Body)
		for _, h := range e.Effects {
			f.con(h.Effect)
			f.types(h.TypeArgs)
			for _, cl := range h.Clauses {
				f.vars(cl.Params)
				f.expr(cl.Body)
			}
		}
		if e.Return != nil {
			f.vars([]*core.Var{e.Return.Param})
			f.expr(e.Return.Body)
		}
	case *core.Abort:
		f.expr(e.Value)
	}
}
