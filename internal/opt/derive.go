package opt

// Derived instances (SPEC.md section 8). Where a type is not known when compiling, the
// dictionary of its view is converted. Here each method becomes a function for the type
// itself, which looks at its arguments, calls the view's method with their
// views, and turns the result back. Reduction then removes the views, which are
// known variants, and what remains is what one would write by hand.

import (
	"kelp/internal/core"
	"kelp/internal/types"
)

// maxCases is up to how many variants, multiplied over all parameters of a
// method, are looked at before its call; those of more are looked at in functions
// of their own.
const maxCases = 150

// convertible reports whether a method of a derived instance can be made in
// this way: the class parameter occurs in its type only where convert can change
// it.
func (s *specializer) convertible(m *core.Method, d core.Dict) bool {
	k, ok := d.(*core.DictInst)
	if !ok || s.insts[k.ID] == nil || s.insts[k.ID].Derived == nil || s.insts[k.ID].Method(m.Index) != nil {
		return true
	}
	class := s.classes[k.ID.Class].Info
	fn, ok := class.Methods[m.Index].Scheme.Type.(*types.Func)
	return ok && s.canConvert(fn, class.Param, 0)
}

func mentions(t types.Type, v *types.Var) bool {
	for _, f := range types.FreeVars(t) {
		if f == v {
			return true
		}
	}
	return false
}

func (s *specializer) canConvert(t types.Type, v *types.Var, depth int) bool {
	if !mentions(t, v) {
		return true
	}
	all := func(ts []types.Type) bool {
		for _, t := range ts {
			if !s.canConvert(t, v, depth+1) {
				return false
			}
		}
		return true
	}
	if depth > 6 {
		return false
	}
	switch t := types.Resolve(t).(type) {
	case *types.Var:
		return true
	case *types.Tuple:
		return all(t.Elems)
	case *types.Func:
		return all(t.Params) && s.canConvert(t.Result, v, depth+1) && !mentions(t.Effects, v)
	case *types.App:
		d, args := s.dataOf(t)
		if d == nil {
			return false
		}
		for i := range d.Ctors {
			if !all(fieldTypes(d, i, args)) {
				return false
			}
		}
		return true
	}
	return false
}

func (s *specializer) dataOf(t types.Type) (*types.DataInfo, []types.Type) {
	h, args := types.Spine(t)
	con, ok := h.(*types.Con)
	if !ok {
		return nil, nil
	}
	d := s.data[con.Name]
	if d == nil || d.Builtin {
		return nil, nil
	}
	return d, args
}

// converter changes values between a type and its view.
type converter struct {
	c        *spec
	param    *types.Var // of the class
	own, see types.Type
	fns      *core.Derived // in the variables of the instance
	inst     *spec
	at       diagSpan
}

func (v *converter) typ(t types.Type, seen bool) types.Type {
	to := v.own
	if seen {
		to = v.see
	}
	return canonical(types.Subst(t, map[*types.Var]types.Type{v.param: to}))
}

func (v *converter) fresh(name string, t types.Type) *core.Var {
	v.c.ids.vars++
	return &core.Var{Name: name, ID: v.c.ids.vars, Type: t}
}

func (v *converter) use(x *core.Var) core.Expr {
	return &core.Local{Info: core.Info{Span: v.at, Type: x.Type}, Var: x}
}

func (v *converter) pvar(x *core.Var) core.Pattern {
	return &core.PVar{Info: core.Info{Span: v.at, Type: x.Type}, Var: x}
}

// view copies one of the two functions of the instance.
func (v *converter) view(toView bool) *core.Lambda {
	c := v.c.s.spec()
	c.types, c.dicts = v.inst.types, v.inst.dicts
	if toView {
		return c.clone(v.fns.To).(*core.Lambda)
	}
	return c.clone(v.fns.From).(*core.Lambda)
}

// convert changes x, whose type is t with one of the two for the class
// parameter, to t with the other.
func (v *converter) convert(t types.Type, x core.Expr, toView bool) core.Expr {
	if !mentions(t, v.param) {
		return x
	}
	info := core.Info{Span: v.at, Type: v.typ(t, toView)}
	switch t := types.Resolve(t).(type) {
	case *types.Var:
		return &core.Call{Info: info, Fn: v.view(toView), Args: []core.Expr{x}}
	case *types.Tuple:
		p, y := &core.PTuple{Info: core.Info{Span: v.at, Type: core.TypeOf(x)}}, &core.Tuple{Info: info}
		for _, e := range t.Elems {
			a := v.fresh("a", v.typ(e, !toView))
			p.Elems = append(p.Elems, v.pvar(a))
			y.Elems = append(y.Elems, v.convert(e, v.use(a), toView))
		}
		return &core.Match{Info: info, Scrutinee: x, Arms: []*core.Arm{{Span: v.at, Pat: p, Body: y}}}
	case *types.Func:
		f := v.fresh("f", core.TypeOf(x))
		lam := &core.Lambda{Info: info}
		var args []core.Expr
		for _, p := range t.Params {
			a := v.fresh("a", v.typ(p, toView))
			lam.Params = append(lam.Params, a)
			args = append(args, v.convert(p, v.use(a), !toView))
		}
		call := &core.Call{Info: core.Info{Span: v.at, Type: v.typ(t.Result, !toView)}, Fn: v.use(f), Args: args}
		lam.Body = v.convert(t.Result, call, toView)
		return &core.Block{Info: info, Stmts: []core.Stmt{&core.Let{Span: v.at, Pat: v.pvar(f), Value: x}}, Result: lam}
	case *types.App:
		d, args := v.c.s.dataOf(t)
		list := func(seen bool) []types.Type {
			out := make([]types.Type, len(args))
			for i, a := range args {
				out[i] = v.typ(a, seen)
			}
			return out
		}
		m := &core.Match{Info: info, Scrutinee: x}
		for i, ct := range d.Ctors {
			p := &core.PCtor{Info: core.Info{Span: v.at, Type: core.TypeOf(x)}, Data: d.Name, Ctor: ct.Name, Tag: i, TypeArgs: list(!toView)}
			y := &core.Construct{Info: info, Data: d.Name, Ctor: ct.Name, Tag: i, TypeArgs: list(toView)}
			for _, ft := range fieldTypes(d, i, args) {
				a := v.fresh("a", v.typ(ft, !toView))
				p.Args = append(p.Args, v.pvar(a))
				y.Args = append(y.Args, v.convert(ft, v.use(a), toView))
			}
			m.Arms = append(m.Arms, &core.Arm{Span: v.at, Pat: p, Body: y})
		}
		return m
	}
	fail("cannot convert %s", types.TypeString(t))
	return nil
}

// derivedMethod makes the function for a method of a derived instance at
// closed types.
func (s *specializer) derivedMethod(m *core.Method, k *core.DictInst, targs []types.Type, own []core.Dict, ft *types.Func) *core.Def {
	in, inst := s.inInstance(k)
	class := s.classes[k.ID.Class].Info
	mi := class.Methods[m.Index]
	name := types.QName{Module: k.Module, Name: k.ID.Class.Name + "." + k.ID.Head.String() + "." + m.Name}
	var dvars []*core.DictVar
	for range len(k.Args) + len(own) {
		dvars = append(dvars, &core.DictVar{})
	}
	vars := append(append([]*types.Var(nil), in.Info.Vars...), mi.Scheme.Vars...)
	all := append(append([]types.Type(nil), k.TypeArgs...), targs...)
	return s.copyOf(name, methodKey(m, k), in.Span, vars, all, dvars, append(append([]core.Dict(nil), k.Args...), own...), func(c *spec) *core.Def {
		v := &converter{c: c, param: class.Param, own: inst.typ(in.Info.Type), see: inst.typ(in.Derived.View), fns: in.Derived, inst: inst, at: in.Span}
		general := canonical(types.Subst(mi.Scheme.Type, subst(mi.Scheme.Vars, targs))).(*types.Func)
		d := &core.Def{Scheme: types.Mono(ft)}
		var args []core.Expr
		for i, t := range ft.Params {
			p := v.fresh("p"+itoa(i), t)
			d.Params = append(d.Params, p)
			args = append(args, v.use(p))
		}
		// The method of the view, as if it were written here.
		vt := v.typ(general, true).(*types.Func)
		method := &core.Method{Info: core.Info{Span: in.Span, Type: vt}, Dict: in.Derived.Dict, Class: m.Class, Name: m.Name, Index: m.Index, TypeArgs: targs}
		result := func(args []core.Expr) core.Expr {
			ic := s.spec()
			ic.types, ic.dicts = inst.types, inst.dicts
			call := &core.Call{Info: core.Info{Span: in.Span, Type: vt.Result}, Fn: method, Args: args}
			x := ic.method(method, method.Info, own, call)
			return v.convert(general.Result, x, false)
		}
		cases := 1
		for _, t := range general.Params {
			if m, ok := in.Derived.To.Body.(*core.Match); ok && types.Resolve(t) == types.Type(class.Param) {
				cases *= len(m.Arms)
			}
		}
		d.Body = v.look(general.Params, args, cases <= maxCases, nil, core.Info{Span: in.Span, Type: ft.Result}, result)
		return d
	})
}

// look takes the arguments of the instance's type apart one after another, when
// apart is set, and calls result with the views of all.
func (v *converter) look(ts []types.Type, xs []core.Expr, apart bool, seen []core.Expr, info core.Info, result func([]core.Expr) core.Expr) core.Expr {
	if len(ts) == 0 {
		return result(seen)
	}
	t, x := ts[0], xs[0]
	if g, ok := types.Resolve(t).(*types.Var); !ok || g != v.param {
		return v.look(ts[1:], xs[1:], apart, append(seen[:len(seen):len(seen)], v.convert(t, x, true)), info, result)
	}
	to := v.view(true)
	bind := &core.Let{Span: v.at, Pat: v.pvar(to.Params[0]), Value: x}
	if m, ok := to.Body.(*core.Match); ok && apart {
		m.Type = info.Type
		for i, a := range m.Arms {
			if i > 0 {
				seen = v.again(seen)
			}
			a.Body = v.look(ts[1:], xs[1:], apart, append(seen[:len(seen):len(seen)], a.Body), info, result)
		}
		return &core.Block{Info: info, Stmts: []core.Stmt{bind}, Result: m}
	}
	return &core.Block{Info: info, Stmts: []core.Stmt{bind}, Result: v.look(ts[1:], xs[1:], apart, append(seen[:len(seen):len(seen)], to.Body), info, result)}
}

// again copies expressions that are used in several branches.
func (v *converter) again(xs []core.Expr) []core.Expr {
	out := make([]core.Expr, len(xs))
	for i, x := range xs {
		out[i] = newCloner(v.c.ids).clone(x)
	}
	return out
}

// caseTypes lists the types of a view of variants from the outside in: Case at
// the first variant, at the second, and so on.
func caseTypes(view types.Type, n int) []types.Type {
	_, args := types.Spine(view)
	out := []types.Type{args[1]}
	for range n {
		_, args = types.Spine(out[len(out)-1])
		out = append(out, args[2])
	}
	return out
}

func viewNode(info core.Info, q types.QName, ctor string, tag int, arg core.Expr) core.Expr {
	_, args := types.Spine(info.Type)
	return &core.Construct{Info: info, Data: q, Ctor: ctor, Tag: tag, Args: []core.Expr{arg}, TypeArgs: args}
}

// caseView writes the view of one variant with the constructors it stands
// for.
func (c *spec) caseView(x *core.CaseView) core.Expr {
	info := c.info(x.Info)
	ts := caseTypes(info.Type, x.Index)
	at := func(t types.Type) core.Info { return core.Info{Span: info.Span, Type: t} }
	y := viewNode(at(ts[x.Index]), types.ViewCase, "IsCase", 0, c.clone(x.Fields))
	for i := x.Index - 1; i >= 0; i-- {
		y = viewNode(at(ts[i]), types.ViewCase, "OtherCase", 1, y)
	}
	return viewNode(info, types.ViewVariants, "Variants", 0, y)
}

// caseSwitch writes the way back with matches.
func (c *spec) caseSwitch(x *core.CaseSwitch) core.Expr {
	info := c.info(x.Info)
	view := c.clone(x.View)
	vt := core.TypeOf(view)
	if len(x.Arms) == 0 {
		return &core.Match{Info: info, Scrutinee: view}
	}
	ts := caseTypes(vt, len(x.Arms)-1)
	at := func(t types.Type) core.Info { return core.Info{Span: info.Span, Type: t} }
	fresh := func(t types.Type) *core.Var {
		c.ids.vars++
		return &core.Var{Name: "case", ID: c.ids.vars, Type: t}
	}
	node := func(t types.Type, q types.QName, ctor string, tag int, v *core.Var) core.Pattern {
		_, args := types.Spine(t)
		return &core.PCtor{Info: at(t), Data: q, Ctor: ctor, Tag: tag, TypeArgs: args, Args: []core.Pattern{&core.PVar{Info: at(v.Type), Var: v}}}
	}
	first := fresh(ts[0])
	out := &core.Match{Info: info, Scrutinee: view}
	arm := &core.Arm{Span: info.Span, Pat: node(vt, types.ViewVariants, "Variants", 0, first)}
	out.Arms = append(out.Arms, arm)
	cur := first
	for i, a := range x.Arms {
		m := &core.Match{Info: info, Scrutinee: &core.Local{Info: at(cur.Type), Var: cur}}
		arm.Body = m
		v := c.bind(a.Var)
		m.Arms = append(m.Arms, &core.Arm{Span: info.Span, Pat: node(ts[i], types.ViewCase, "IsCase", 0, v), Body: c.clone(a.Body)})
		if i < len(x.Arms)-1 {
			cur = fresh(ts[i+1])
			arm = &core.Arm{Span: info.Span, Pat: node(ts[i], types.ViewCase, "OtherCase", 1, cur)}
			m.Arms = append(m.Arms, arm)
		}
	}
	return out
}
