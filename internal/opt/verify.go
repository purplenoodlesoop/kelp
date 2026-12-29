package opt

import (
	"fmt"
	"maps"

	"kelp/internal/core"
	"kelp/internal/types"
)

// Verify checks the types and scopes of a whole program: every variable and
// every handle is in scope and bound once, every reference has a definition,
// and what an expression is made of has the types its parts need. A pass
// that breaks a program is found where it breaks it and not in the Go that
// comes out.
//
// The requirements of functions are compared as sets. Those of the current
// function are not checked: the checker did, and the passes only ever perform
// what was there.
func Verify(m *core.Module) (err error) {
	defer func() {
		if r := recover(); r != nil {
			f, ok := r.(failure)
			if !ok {
				panic(r)
			}
			err = fmt.Errorf("%s", f.msg)
		}
	}()
	v := &verifier{
		defs: map[types.QName]*core.Def{}, data: map[types.QName]*types.DataInfo{}, effects: map[types.QName]*types.EffectInfo{},
		classes: map[types.QName]*types.ClassInfo{}, insts: map[types.InstanceID]*types.InstanceInfo{},
		scope: map[*core.Var]bool{}, ids: map[int]*core.Var{}, handles: map[int]bool{}, open: map[int]types.Type{}, exits: map[int]types.Type{}, dicts: map[*core.DictVar]bool{},
	}
	for _, ds := range [][]*types.DataInfo{m.ForeignData, m.Data} {
		for _, d := range ds {
			v.data[d.Name] = d
		}
	}
	for _, es := range [][]*types.EffectInfo{m.ForeignEffects, m.Effects} {
		for _, e := range es {
			v.effects[e.Name] = e
		}
	}
	for _, c := range m.ForeignClasses {
		v.classes[c.Name] = c
	}
	if !m.Whole {
		v.home = m.Name
	}
	for _, c := range m.Classes {
		v.classes[c.Info.Name] = c.Info
		for _, d := range c.Defaults {
			v.define(d)
		}
	}
	for _, in := range m.Instances {
		v.insts[in.Info.ID] = in.Info
	}
	for _, d := range m.Defs {
		v.define(d)
	}
	for _, c := range m.Classes {
		for _, d := range c.Defaults {
			v.def(d)
		}
	}
	for _, d := range m.Defs {
		v.def(d)
	}
	for _, in := range m.Instances {
		v.instance(in)
	}
	for _, t := range m.Tests {
		if v.defs[t.Def] == nil {
			fail("the test %s has no definition %s", t.Name, t.Def)
		}
	}
	return nil
}

type verifier struct {
	in      string // what is being checked, for messages
	home    string // the module, whose code may name what others declare; "" for a whole program
	defs    map[types.QName]*core.Def
	data    map[types.QName]*types.DataInfo
	effects map[types.QName]*types.EffectInfo
	classes map[types.QName]*types.ClassInfo
	insts   map[types.InstanceID]*types.InstanceInfo
	scope   map[*core.Var]bool
	ids     map[int]*core.Var
	handles map[int]bool
	exits   map[int]types.Type // the catches around, in this function
	open    map[int]types.Type // the handles whose clauses are being checked
	dicts   map[*core.DictVar]bool
}

func (v *verifier) fail(x interface{}, format string, args ...any) {
	at := ""
	switch x := x.(type) {
	case core.Expr:
		at = core.SpanOf(x).String() + ": "
	case core.Pattern:
		at = core.SpanOf(x).String() + ": "
	}
	fail("%s: %s%s", v.in, at, fmt.Sprintf(format, args...))
}

func (v *verifier) define(d *core.Def) {
	if v.defs[d.Name] != nil {
		fail("%s is defined twice", d.Name)
	}
	v.defs[d.Name] = d
}

// same requires two types to be equal.
func (v *verifier) same(x any, what string, got, want types.Type) {
	if got == nil || want == nil {
		v.fail(x, "%s has no type", what)
	}
	g, w := canonical(got), canonical(want)
	if typeKey(g) != typeKey(w) && !goAssigns(g, w) {
		v.fail(x, "%s has type %s, not %s", what, types.TypeString(g), types.TypeString(w))
	}
}

// goAssigns reports whether a Go value of type got may be where want is
// expected without a conversion, as a pointer where an interface is: the
// checker leaves that to Go, whose compiler checks it again.
func goAssigns(got, want types.Type) bool {
	isGo := func(t types.Type) bool {
		h, ok := types.HeadName(t)
		_, pkg := h.GoPackage()
		return ok && (pkg || h.IsGoExact() || h.Module == types.GoModule)
	}
	return isGo(got) && isGo(want)
}

// fits is same for a reference to a function, whose requirements the checker
// opened at the use: want may require more than got.
func (v *verifier) fits(x any, what string, got, want types.Type) {
	g, ok := types.Resolve(got).(*types.Func)
	w, ok2 := types.Resolve(want).(*types.Func)
	if ok && ok2 {
		have := map[string]int{}
		r := canonicalRow(w.Effects)
		for _, l := range r.Labels {
			have[typeKey(l)]++
		}
		own := canonicalRow(g.Effects)
		for _, l := range own.Labels {
			if have[typeKey(l)]--; have[typeKey(l)] < 0 {
				v.fail(x, "%s requires %s, which %s does not", what, types.TypeString(l), types.TypeString(want))
			}
		}
		if own.Tail != nil && (r.Tail == nil || typeKey(own.Tail) != typeKey(r.Tail)) {
			v.fail(x, "%s requires more than %s", what, types.TypeString(want))
		}
		got = &types.Func{Params: g.Params, Result: g.Result, Effects: w.Effects}
	}
	v.same(x, what, got, want)
}

func (v *verifier) bind(x any, b *core.Var) {
	if b == nil {
		return
	}
	if v.scope[b] || v.ids[b.ID] != nil {
		v.fail(x, "the variable %s/%d is bound twice", b.Name, b.ID)
	}
	v.scope[b], v.ids[b.ID] = true, b
}

func (v *verifier) def(d *core.Def) {
	v.in = d.Name.String()
	if len(d.Dicts) != len(d.Scheme.Constraints) {
		v.fail(nil, "%d dictionary parameters for %d constraints", len(d.Dicts), len(d.Scheme.Constraints))
	}
	if d.Native {
		return
	}
	v.withDicts(d.Dicts, func() { v.body(d.Params, d.Body, d.Scheme.Type) })
}

func (v *verifier) withDicts(ds []*core.DictVar, f func()) {
	for _, d := range ds {
		v.dicts[d] = true
	}
	f()
	for _, d := range ds {
		delete(v.dicts, d)
	}
}

// body checks a function or value of type t.
func (v *verifier) body(params []*core.Var, x core.Expr, t types.Type) {
	defer func(old map[int]types.Type) { v.exits = old }(v.exits)
	v.exits = map[int]types.Type{}
	if x == nil {
		v.fail(nil, "no body")
	}
	fn, ok := types.Resolve(t).(*types.Func)
	if !ok {
		if len(params) > 0 {
			v.fail(x, "a value with parameters")
		}
		v.expr(x)
		v.same(x, "the value", core.TypeOf(x), t)
		return
	}
	if len(params) != len(fn.Params) {
		v.fail(x, "%d parameters for the type %s", len(params), types.TypeString(t))
	}
	for i, p := range params {
		v.bind(x, p)
		v.same(x, "the parameter "+p.Name, p.Type, fn.Params[i])
	}
	v.expr(x)
	v.same(x, "the body", core.TypeOf(x), fn.Result)
	v.leave(params...)
}

func (v *verifier) leave(vs ...*core.Var) {
	for _, b := range vs {
		if b != nil {
			v.scope[b] = false
		}
	}
}

func (v *verifier) instance(in *core.Instance) {
	v.in = "instance " + in.Info.ID.String()
	class := v.classes[in.Info.ID.Class]
	if class == nil {
		v.fail(nil, "no class")
	}
	if in.Derived == nil && len(in.Methods) != len(class.Methods) || len(in.Supers) != len(class.Supers) {
		v.fail(nil, "its methods or superclasses are not those of the class")
	}
	v.withDicts(in.Context, func() {
		for _, d := range in.Supers {
			v.dict(nil, d)
		}
		for _, m := range in.Methods {
			if m.Default || m.Viewed {
				continue
			}
			t := types.Subst(class.Methods[m.Index].Scheme.Type, map[*types.Var]types.Type{class.Param: in.Info.Type})
			v.withDicts(m.Dicts, func() { v.body(m.Params, m.Body, t) })
		}
	})
}

func (v *verifier) dict(x any, d core.Dict) {
	switch d := d.(type) {
	case *core.DictKnown:
	case *core.DictRef:
		if !v.dicts[d.Var] {
			v.fail(x, "the dictionary %s is not in scope", d.Var.Name)
		}
	case *core.DictInst:
		in := v.insts[d.ID]
		if in == nil && v.home != "" && d.Module != v.home {
			in = d.Info
		}
		if in == nil && v.home != "" && d.Module != v.home {
			for _, a := range d.Args {
				v.dict(x, a)
			}
			return // a derived one, known by its name
		}
		if in == nil {
			v.fail(x, "no instance %s", d.ID)
		}
		if len(d.Args) != len(in.Context) || len(d.TypeArgs) != len(in.Vars) {
			v.fail(x, "the instance %s is given the wrong number of arguments", d.ID)
		}
		for _, a := range d.Args {
			v.dict(x, a)
		}
	case *core.DictSuper:
		if v.classes[d.Class] == nil {
			v.fail(x, "no class %s", d.Class)
		}
		v.dict(x, d.Of)
	default:
		v.fail(x, "unknown dictionary %T", d)
	}
}

func subst(vars []*types.Var, args []types.Type) map[*types.Var]types.Type {
	m := make(map[*types.Var]types.Type, len(vars))
	for i, x := range vars {
		if i < len(args) {
			m[x] = args[i]
		}
	}
	return m
}

func (v *verifier) global(x core.Expr, g *core.Global, dicts []core.Dict, use types.Type) {
	d := v.defs[g.Name]
	if d == nil && away(v.home, g.Name) {
		d = &core.Def{Name: g.Name, Scheme: g.Scheme, Native: true}
	}
	if d == nil {
		v.fail(x, "no definition of %s", g.Name)
	}
	if len(g.TypeArgs) != len(d.Scheme.Vars) || len(dicts) != len(d.Scheme.Constraints) {
		v.fail(x, "%s is given %d types and %d dictionaries", g.Name, len(g.TypeArgs), len(dicts))
	}
	if want := len(d.Params); !d.Native && (d.IsFunc() && g.Arity != want || !d.IsFunc() && g.Arity != -1) {
		v.fail(x, "the arity of %s is given as %d", g.Name, g.Arity)
	}
	for _, k := range dicts {
		v.dict(x, k)
	}
	v.fits(x, g.Name.String(), types.Subst(d.Scheme.Type, subst(d.Scheme.Vars, g.TypeArgs)), use)
}

func (v *verifier) all(xs []core.Expr, what string, ts []types.Type, at core.Expr) {
	if len(xs) != len(ts) {
		v.fail(at, "%d values for %d %ss", len(xs), len(ts), what)
	}
	for i, x := range xs {
		v.expr(x)
		v.same(x, what+" "+itoa(i+1), core.TypeOf(x), ts[i])
	}
}

func (v *verifier) sub(x core.Expr, what string, t types.Type) {
	v.expr(x)
	v.same(x, what, core.TypeOf(x), t)
}

func (v *verifier) expr(x core.Expr) {
	if x == nil {
		v.fail(nil, "an expression is missing")
	}
	t := types.Resolve(core.TypeOf(x))
	if t == nil {
		v.fail(x, "%T has no type", x)
	}
	switch x := x.(type) {
	case *core.Lit:
		if want := litType(x); want != nil {
			v.same(x, "the literal", want, t)
		}
	case *core.Local:
		if !v.scope[x.Var] {
			v.fail(x, "the variable %s/%d is not in scope", x.Var.Name, x.Var.ID)
		}
		v.same(x, x.Var.Name, x.Var.Type, t)
	case *core.Global:
		v.global(x, x, nil, t)
	case *core.DictApp:
		switch fn := x.Fn.(type) {
		case *core.Global:
			v.global(x, fn, x.Dicts, t)
		case *core.Method:
			v.dict(x, fn.Dict)
			for _, d := range x.Dicts {
				v.dict(x, d)
			}
		default:
			v.fail(x, "dictionaries for %T", x.Fn)
		}
	case *core.Method:
		v.dict(x, x.Dict)
	case *core.Call:
		v.expr(x.Fn)
		fn, ok := types.Resolve(core.TypeOf(x.Fn)).(*types.Func)
		if !ok {
			v.fail(x, "a call of a value of type %s", types.TypeString(core.TypeOf(x.Fn)))
		}
		v.all(x.Args, "parameter", fn.Params, x)
		v.same(x, "the call", t, fn.Result)
		if x.Unique != nil && len(x.Unique) != len(x.Args) {
			v.fail(x, "Unique does not match the arguments")
		}
	case *core.Perform:
		info := v.effects[x.Effect]
		if info == nil {
			v.fail(x, "no effect %s", x.Effect)
		}
		op := info.Ops[x.Index]
		s := subst(append(append([]*types.Var(nil), info.Params...), op.Vars...), x.TypeArgs)
		ps := make([]types.Type, len(op.Params))
		for i, p := range op.Params {
			ps[i] = types.Subst(p, s)
		}
		v.all(x.Args, "parameter", ps, x)
		v.same(x, "the operation", t, types.Subst(op.Result, s))
	case *core.GoCall:
		if x.Recv != nil {
			v.expr(x.Recv)
		}
		for _, a := range x.Args {
			v.expr(a)
		}
	case *core.GoRead:
		if x.Recv != nil {
			v.expr(x.Recv)
		}
	case *core.GoBuild:
		if x.Base != nil {
			v.expr(x.Base)
		}
		for _, f := range x.Fields {
			v.expr(f.Value)
		}
	case *core.Checkpoint:
		v.same(x, "the checkpoint", types.Unit, t)
	case *core.CaseView:
		v.expr(x.Fields)
	case *core.CaseSwitch:
		v.expr(x.View)
		for _, a := range x.Arms {
			v.bind(x, a.Var)
			v.sub(a.Body, "the arm", t)
			v.leave(a.Var)
		}
	case *core.Construct:
		d := v.data[x.Data]
		if d == nil {
			v.fail(x, "no type %s", x.Data)
		}
		v.all(x.Args, "field", fieldTypes(d, x.Tag, x.TypeArgs), x)
		v.same(x, "the constructor", types.Apply(d.Con(), x.TypeArgs...), t)
	case *core.Lambda:
		v.body(x.Params, x.Body, t)
	case *core.Block:
		var bound []*core.Var
		for _, s := range x.Stmts {
			switch s := s.(type) {
			case *core.Let:
				if s.Rec {
					bound = append(bound, v.pattern(s.Pat, core.TypeOf(s.Value))...)
				}
				v.expr(s.Value)
				if !s.Rec {
					bound = append(bound, v.pattern(s.Pat, core.TypeOf(s.Value))...)
				}
			case *core.Do:
				v.expr(s.X)
			}
		}
		v.sub(x.Result, "the result of the block", t)
		v.leave(bound...)
	case *core.If:
		v.sub(x.Cond, "the condition", types.Bool)
		v.sub(x.Then, "the first branch", t)
		v.sub(x.Else, "the second branch", t)
	case *core.Match:
		v.expr(x.Scrutinee)
		for _, a := range x.Arms {
			bound := v.pattern(a.Pat, core.TypeOf(x.Scrutinee))
			if a.Guard != nil {
				v.sub(a.Guard, "the guard", types.Bool)
			}
			v.sub(a.Body, "the arm", t)
			v.leave(bound...)
		}
	case *core.BoolOp:
		v.sub(x.X, "the operand", types.Bool)
		if x.Op != core.Not {
			v.sub(x.Y, "the operand", types.Bool)
		}
		v.same(x, "the operator", types.Bool, t)
	case *core.Tuple:
		for _, e := range x.Elems {
			v.expr(e)
		}
		v.same(x, "the tuple", &types.Tuple{Elems: typesOf(x.Elems)}, t)
	case *core.Array:
		for _, e := range x.Elems {
			v.expr(e)
			v.same(e, "the array", types.Apply(types.Array, core.TypeOf(e)), t)
		}
	case *core.Record:
		r := &types.Record{}
		for _, f := range x.Fields {
			v.expr(f.Value)
			r.Fields = append(r.Fields, types.Field{Label: f.Label, Type: core.TypeOf(f.Value)})
		}
		v.same(x, "the record", r, t)
	case *core.Select:
		v.expr(x.Record)
		v.same(x, "the field "+x.Label, v.field(x, core.TypeOf(x.Record), x.Label), t)
	case *core.Update:
		v.sub(x.Record, "the record", t)
		for _, f := range x.Fields {
			v.expr(f.Value)
			v.same(f.Value, "the field "+f.Label, core.TypeOf(f.Value), v.field(x, t, f.Label))
		}
	case *core.Handle:
		v.handle(x)
	case *core.Abort:
		want, ok := v.open[x.Handle]
		if !ok {
			v.fail(x, "an abort of the handle %d outside its clauses", x.Handle)
		}
		v.sub(x.Value, "the value of the abort", want)
	case *core.Convert:
		v.expr(x.X)
	case *core.Prim:
		v.expr(x.X)
		v.sub(x.Y, "the operand", core.TypeOf(x.X))
	case *core.Catch:
		if v.handles[x.ID] {
			v.fail(x, "two catches have the number %d", x.ID)
		}
		v.handles[x.ID] = true
		v.exits[x.ID] = t
		v.sub(x.Body, "the body of the catch", t)
		delete(v.exits, x.ID)
	case *core.Exit:
		want, ok := v.exits[x.ID]
		if !ok {
			v.fail(x, "an exit of the catch %d outside of it", x.ID)
		}
		v.sub(x.Value, "the value of the exit", want)
	default:
		v.fail(x, "unknown expression %T", x)
	}
}

func litType(l *core.Lit) types.Type {
	switch l.Kind {
	case core.LitInt:
		return types.Int
	case core.LitInt32:
		return types.Int32
	case core.LitFloat:
		return types.Float
	case core.LitString:
		return types.String
	case core.LitBool:
		return types.Bool
	case core.LitUnit:
		return types.Unit
	case core.LitChar:
		return types.Char
	}
	return nil
}

func typesOf(xs []core.Expr) []types.Type {
	out := make([]types.Type, len(xs))
	for i, x := range xs {
		out[i] = core.TypeOf(x)
	}
	return out
}

func fieldTypes(d *types.DataInfo, tag int, targs []types.Type) []types.Type {
	s := subst(d.Params, targs)
	fs := d.Ctors[tag].Fields
	out := make([]types.Type, len(fs))
	for i, f := range fs {
		out[i] = types.Subst(f, s)
	}
	return out
}

// field is the type of a named field of a value of type t.
func (v *verifier) field(x any, t types.Type, label string) types.Type {
	if r, ok := types.Resolve(t).(*types.Record); ok {
		for _, f := range r.Fields {
			if f.Label == label {
				return f.Type
			}
		}
	}
	h, args := types.Spine(t)
	if c, ok := h.(*types.Con); ok {
		if d := v.data[c.Name]; d != nil && len(d.Ctors) == 1 {
			if i := d.Ctors[0].FieldIndex(label); i >= 0 {
				return fieldTypes(d, 0, args)[i]
			}
		}
	}
	v.fail(x, "%s has no field %s", types.TypeString(t), label)
	return nil
}

func (v *verifier) handle(x *core.Handle) {
	if v.handles[x.ID] {
		v.fail(x, "two handles have the number %d", x.ID)
	}
	v.handles[x.ID] = true
	// The body and the clauses are functions of their own.
	around := v.exits
	v.exits = map[int]types.Type{}
	v.expr(x.Body)
	v.open[x.ID] = x.Type
	for _, h := range x.Effects {
		info := v.effects[h.Effect]
		if info == nil {
			v.fail(x, "no effect %s", h.Effect)
		}
		if len(h.Clauses) != len(info.Ops) || len(h.TypeArgs) != len(info.Params) {
			v.fail(x, "the handler of %s has %d clauses", h.Effect, len(h.Clauses))
		}
		s := subst(info.Params, h.TypeArgs)
		for i, c := range h.Clauses {
			op := info.Ops[i]
			if len(c.Params) != len(op.Params) || c.Index != i {
				v.fail(x, "the clause of %s does not match the operation", op.Name)
			}
			// The operation's own variables have names of the clause's own.
			own := map[*types.Var]types.Type{}
			for _, o := range op.Vars {
				own[o] = nil
			}
			match(types.Subst(op.Result, s), core.TypeOf(c.Body), own)
			for j, p := range c.Params {
				match(types.Subst(op.Params[j], s), p.Type, own)
			}
			s := maps.Clone(s)
			for o, t := range own {
				if _, isVar := t.(*types.Var); t != nil && !isVar {
					v.fail(x, "the clause of %s is for one type only, %s", op.Name, types.TypeString(t))
				}
				if t != nil {
					s[o] = t
				}
			}
			for j, p := range c.Params {
				v.bind(x, p)
				v.same(x, "the parameter "+p.Name, p.Type, types.Subst(op.Params[j], s))
			}
			v.sub(c.Body, "the clause of "+op.Name, types.Subst(op.Result, s))
			v.leave(c.Params...)
		}
	}
	delete(v.open, x.ID)
	v.exits = around
	if r := x.Return; r != nil {
		v.bind(x, r.Param)
		v.same(x, "the parameter of the result arms", r.Param.Type, core.TypeOf(x.Body))
		v.sub(r.Body, "the result arm", x.Type)
		v.leave(r.Param)
	} else {
		v.same(x, "the handled computation", core.TypeOf(x.Body), x.Type)
	}
}

// match finds what the variables of own stand for where t is an instance of
// general.
func match(general, t types.Type, own map[*types.Var]types.Type) {
	general, t = canonical(general), canonical(t)
	all := func(gs, ts []types.Type) {
		for i := range gs {
			if i < len(ts) {
				match(gs[i], ts[i], own)
			}
		}
	}
	switch g := general.(type) {
	case *types.Var:
		if old, ok := own[g]; ok && old == nil {
			own[g] = t
		}
	case *types.App:
		if t, ok := t.(*types.App); ok {
			all([]types.Type{g.Fun, g.Arg}, []types.Type{t.Fun, t.Arg})
		}
	case *types.Each:
		if t, ok := t.(*types.Each); ok {
			all([]types.Type{g.Fun, g.Of}, []types.Type{t.Fun, t.Of})
		}
	case *types.Tuple:
		if t, ok := t.(*types.Tuple); ok {
			all(g.Elems, t.Elems)
		}
	case *types.Record:
		if t, ok := t.(*types.Record); ok && len(t.Fields) == len(g.Fields) {
			for i := range g.Fields {
				match(g.Fields[i].Type, t.Fields[i].Type, own)
			}
		}
	case *types.Func:
		if t, ok := t.(*types.Func); ok {
			all(append([]types.Type{g.Result, g.Effects}, g.Params...), append([]types.Type{t.Result, t.Effects}, t.Params...))
		}
	case *types.EffectRow:
		if t, ok := t.(*types.EffectRow); ok {
			all(g.Labels, t.Labels)
			if g.Tail != nil && t.Tail != nil {
				match(g.Tail, t.Tail, own)
			}
		}
	}
}

// pattern checks a pattern against a value of type t and returns what it
// binds.
func (v *verifier) pattern(p core.Pattern, t types.Type) []*core.Var {
	var bound []*core.Var
	seen := map[*core.Var]bool{}
	bind := func(b *core.Var, t types.Type) {
		if b == nil {
			return
		}
		v.same(p, b.Name, b.Type, t)
		if !seen[b] { // the alternatives of a pattern bind the same variables
			seen[b] = true
			v.bind(p, b)
			bound = append(bound, b)
		}
	}
	var walk func(p core.Pattern, t types.Type)
	each := func(ps []core.Pattern, ts []types.Type, p core.Pattern) {
		if len(ps) != len(ts) {
			v.fail(p, "%d patterns for %d parts", len(ps), len(ts))
		}
		for i := range ps {
			walk(ps[i], ts[i])
		}
	}
	walk = func(p core.Pattern, t types.Type) {
		if p == nil {
			v.fail(nil, "a pattern is missing")
		}
		v.same(p, "the pattern", core.TypeOf(p), t)
		switch p := p.(type) {
		case *core.PWild, *core.PLit:
		case *core.PVar:
			bind(p.Var, t)
		case *core.PCtor:
			d := v.data[p.Data]
			if d == nil {
				v.fail(p, "no type %s", p.Data)
			}
			each(p.Args, fieldTypes(d, p.Tag, p.TypeArgs), p)
		case *core.PTuple:
			tt, ok := types.Resolve(t).(*types.Tuple)
			if !ok {
				v.fail(p, "a tuple pattern for %s", types.TypeString(t))
			}
			each(p.Elems, tt.Elems, p)
		case *core.PRecord:
			for _, f := range p.Fields {
				walk(f.Pat, v.field(p, t, f.Label))
			}
		case *core.PAs:
			bind(p.Var, t)
			walk(p.Pat, t)
		case *core.POr:
			for _, a := range p.Alts {
				walk(a, t)
			}
		case *core.PArray:
			_, args := types.Spine(t)
			for _, e := range p.Elems {
				walk(e, args[0])
			}
			bind(p.Rest, t)
		case *core.PGoType:
			if p.Var != nil {
				bind(p.Var, p.Var.Type)
			}
		default:
			v.fail(p, "unknown pattern %T", p)
		}
	}
	walk(p, t)
	return bound
}
