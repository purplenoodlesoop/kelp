// Package derive writes derived instances out (SPEC.md section 8,
// "Derivation"). The checker derives an instance through the view of its type:
// core.Derived has the dictionary of the class for the view and the
// functions between the type and its view. Expand evaluates the methods as far
// as the view is known, which is all the way: what is left compares, shows or
// encodes the fields one after another, with a match on the variant, as one
// would write the instance by hand.
//
// It needs the bodies of the instances for the view types, and of the
// functions of the same module that they call. They are the only bodies of
// another module that the code of a module depends on (check.Views).
//
// A method that cannot be written out stays as it was, and goes through the
// view at run time (internal/emit/derived.go): one that gives a part of the
// view to code that is not known, or whose code would become too large.
package derive

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"sort"

	"kelp/internal/core"
	"kelp/internal/types"
)

type expander struct {
	m       *core.Module
	views   func(module string) *core.Module
	used    map[string]*core.Module
	insts   map[types.InstanceID]*core.Instance // for the view types
	defs    map[types.QName]*core.Def
	classes map[types.QName]*types.ClassInfo
	data    map[types.QName]*types.DataInfo
	effects map[types.QName]*types.EffectInfo
	loops   map[*core.Def]bool

	vars, handles int
}

// unknown ends the evaluation of a method that cannot be written out.
type unknown struct{ why string }

func giveUp(format string, args ...any) { panic(unknown{fmt.Sprintf(format, args...)}) }

// Trace, when set, is told of every method that stays as it was. For a class
// author, KELP_DERIVE_TRACE=1 prints them.
var Trace func(instance types.InstanceID, method, why string)

func init() {
	if os.Getenv("KELP_DERIVE_TRACE") != "" {
		Trace = func(id types.InstanceID, method, why string) {
			fmt.Fprintf(os.Stderr, "through the view: %s %s: %s\n", id, method, why)
		}
	}
}

// Expand returns m with its derived instances written out, and the names of
// the modules whose bodies went into that. views returns the core of a module
// with at least what check.Views gives, or nil. m is not changed.
func Expand(m *core.Module, views func(module string) *core.Module) (*core.Module, []string) {
	x := &expander{m: m, views: views, used: map[string]*core.Module{}, insts: map[types.InstanceID]*core.Instance{},
		defs: map[types.QName]*core.Def{}, classes: map[types.QName]*types.ClassInfo{}, data: map[types.QName]*types.DataInfo{},
		effects: map[types.QName]*types.EffectInfo{}, loops: map[*core.Def]bool{}, vars: 100000, handles: 100000} // apart from those of m
	if m.Fields != nil {
		// What comes from other modules mentions types that m itself does not.
		m.Fields.Set(func(q types.QName) (*types.DataInfo, bool) {
			x.module(m.Name)
			return x.data[q], false
		})
	}
	out := *m
	out.Instances = nil
	for _, in := range m.Instances {
		if in.Derived != nil {
			in = x.instanceOf(in)
		}
		out.Instances = append(out.Instances, in)
	}
	if len(x.used) == 0 {
		m.KnowFields(m)
		return m, nil
	}
	x.foreign(&out)
	out.KnowFields(&out)
	return &out, slices.Sorted(maps.Keys(x.used))
}

// foreign adds the descriptors of the modules whose code m now has.
func (x *expander) foreign(m *core.Module) {
	data, effects, classes := map[types.QName]*types.DataInfo{}, map[types.QName]*types.EffectInfo{}, map[types.QName]*types.ClassInfo{}
	for _, d := range x.data {
		data[d.Name] = d
	}
	for _, f := range x.effects {
		effects[f.Name] = f
	}
	for _, c := range x.classes {
		classes[c.Name] = c
	}
	for _, d := range m.ForeignData {
		data[d.Name] = d
	}
	for _, f := range m.ForeignEffects {
		effects[f.Name] = f
	}
	for _, c := range m.ForeignClasses {
		classes[c.Name] = c
	}
	m.ForeignData, m.ForeignEffects, m.ForeignClasses = nil, nil, nil
	for q, d := range data {
		if q.Module != m.Name {
			m.ForeignData = append(m.ForeignData, d)
		}
	}
	for q, f := range effects {
		if q.Module != m.Name {
			m.ForeignEffects = append(m.ForeignEffects, f)
		}
	}
	for q, c := range classes {
		if q.Module != m.Name {
			m.ForeignClasses = append(m.ForeignClasses, c)
		}
	}
	sort.Slice(m.ForeignData, func(i, j int) bool { return m.ForeignData[i].Name.Less(m.ForeignData[j].Name) })
	sort.Slice(m.ForeignEffects, func(i, j int) bool { return m.ForeignEffects[i].Name.Less(m.ForeignEffects[j].Name) })
	sort.Slice(m.ForeignClasses, func(i, j int) bool { return m.ForeignClasses[i].Name.Less(m.ForeignClasses[j].Name) })
}

// module loads what is known of another module, or of m itself.
func (x *expander) module(name string) *core.Module {
	if m, ok := x.used[name]; ok {
		return m
	}
	m := x.m
	if name != m.Name {
		if m = x.views(name); m == nil {
			giveUp("the module %s is not known", name)
		}
	}
	x.used[name] = m
	for _, in := range m.Instances {
		if viewTypes[in.Info.ID.Head] && in.Derived == nil {
			x.insts[in.Info.ID] = in
		}
	}
	for _, d := range m.Defs {
		x.defs[d.Name] = d
	}
	for _, c := range m.Classes {
		x.classes[c.Info.Name] = c.Info
		for _, d := range c.Defaults {
			x.defs[d.Name] = d
		}
	}
	for _, c := range m.ForeignClasses {
		if x.classes[c.Name] == nil {
			x.classes[c.Name] = c
		}
	}
	for _, d := range append(slices.Clone(m.Data), m.ForeignData...) {
		if !d.Builtin && x.data[d.Name] == nil {
			x.data[d.Name] = d
		}
	}
	for _, f := range append(slices.Clone(m.Effects), m.ForeignEffects...) {
		if x.effects[f.Name] == nil {
			x.effects[f.Name] = f
		}
	}
	return m
}

// classIn returns a class as a module has it: one read from an interface has
// variables of its own.
func (x *expander) classIn(module string, q types.QName) *types.ClassInfo {
	m := x.module(module)
	for _, c := range m.Classes {
		if c.Info.Name == q {
			return c.Info
		}
	}
	for _, c := range m.ForeignClasses {
		if c.Name == q {
			return c
		}
	}
	giveUp("the class %s is not known", q)
	return nil
}

func (x *expander) def(q types.QName) *core.Def { return x.defs[q] }

// recursive reports whether a function can call itself, through others of its
// module too.
func (x *expander) recursive(d *core.Def) bool {
	if r, ok := x.loops[d]; ok {
		return r
	}
	seen := map[*core.Def]bool{}
	var reaches func(from *core.Def) bool
	reaches = func(from *core.Def) bool {
		if from == nil || from.Body == nil || seen[from] {
			return false
		}
		seen[from] = true
		found := false
		core.Walk(from.Body, func(y core.Expr) {
			if g, ok := y.(*core.Global); ok && !found && g.Name.Module == d.Name.Module {
				found = g.Name == d.Name || reaches(x.defs[g.Name])
			}
		})
		return found
	}
	x.loops[d] = reaches(d)
	return x.loops[d]
}

func (x *expander) dflt(class types.QName, method string) *core.Def {
	x.module(class.Module)
	return x.defs[types.QName{Module: class.Module, Name: core.DefaultMethodName(class.Name, method)}]
}

// instance returns the written instance of a class for a view type.
func (x *expander) instance(d *core.DictInst) *core.Instance {
	if !viewTypes[d.ID.Head] || d.Derived != nil {
		return nil
	}
	x.module(d.Module)
	in := x.insts[d.ID]
	if in == nil {
		giveUp("the instance %s is not known", d.ID)
	}
	return in
}

// within is the context of the code of an instance at a dictionary.
func (x *expander) within(d *core.DictInst, in *core.Instance) *ctx {
	c := &ctx{types: map[*types.Var]types.Type{}, fields: x.m.Fields, dicts: map[*core.DictVar]core.Dict{}, module: d.Module}
	for i, v := range in.Info.Vars {
		c.types[v] = d.TypeArgs[i]
	}
	for i, v := range in.Context {
		c.dicts[v] = d.Args[i]
	}
	return c
}

// dict replaces the dictionary parameters that are known.
func (x *expander) dict(d core.Dict, c *ctx) core.Dict {
	switch d := d.(type) {
	case *core.DictRef:
		if k, ok := c.dicts[d.Var]; ok {
			return k
		}
		return d
	case *core.DictKnown:
		if len(c.types) == 0 {
			return d
		}
		return &core.DictKnown{Type: c.typ(d.Type), Label: d.Label}
	case *core.DictInst:
		if len(c.types)+len(c.dicts) == 0 || len(d.TypeArgs)+len(d.Args) == 0 {
			return d
		}
		n := *d
		n.TypeArgs, n.Args = c.typList(d.TypeArgs), x.dictList(d.Args, c)
		n.As, n.Derived = c.typ(d.As), c.typ(d.Derived)
		return &n
	case *core.DictSuper:
		of := x.dict(d.Of, c)
		if k, ok := of.(*core.DictInst); ok {
			if in := x.instance(k); in != nil {
				return x.dict(in.Supers[d.Index], x.within(k, in))
			}
		}
		return &core.DictSuper{Of: of, Class: d.Class, Index: d.Index}
	}
	giveUp("a dictionary of an unknown form")
	return nil
}

func (x *expander) dictList(ds []core.Dict, c *ctx) []core.Dict {
	out := make([]core.Dict, len(ds))
	for i, d := range ds {
		out[i] = x.dict(d, c)
	}
	return out
}

// neverPerform is neverReturns for an operation.
func (x *expander) neverPerform(p *core.Perform) int {
	f := x.effects[p.Effect]
	if f == nil {
		giveUp("the effect %s is not known", p.Effect)
	}
	op := f.Ops[p.Index]
	if i := onlyResult(op.Result, op.Params, op.Vars); i >= 0 {
		return len(f.Params) + i
	}
	return -1
}

// caseVal is the view of variant index: IsCase of its fields, inside as many
// OtherCase as there are variants before it.
func (x *expander) caseVal(view types.Type, index int, fields *val) *val {
	at := func(t types.Type) core.Info { return core.Info{Type: t} }
	_, args := types.Spine(view)
	var levels []types.Type
	for t := args[1]; len(levels) <= index; {
		levels = append(levels, t)
		_, as := types.Spine(t)
		t = as[len(as)-1]
	}
	v := &val{typ: levels[index], con: &conVal{&core.Construct{Info: at(levels[index]), Data: types.ViewCase, Ctor: "IsCase"}, []*val{fields}}}
	for i := index - 1; i >= 0; i-- {
		v = &val{typ: levels[i], con: &conVal{&core.Construct{Info: at(levels[i]), Data: types.ViewCase, Ctor: "OtherCase", Tag: 1}, []*val{v}}}
	}
	return &val{typ: view, con: &conVal{&core.Construct{Info: at(view), Data: types.ViewVariants, Ctor: "Variants"}, []*val{v}}}
}

// ---------------------------------------------------------------------------
// Methods

// maxPairs is how many pairs of variants a method of two values may have.
const maxPairs = 10000

// instanceOf returns a derived instance with the methods that can be
// written out.
func (x *expander) instanceOf(in *core.Instance) *core.Instance {
	out := *in
	class, view := in.Info.ID.Class, in.Derived.Dict.(*core.DictInst)
	var info *types.ClassInfo
	for _, c := range x.m.Classes {
		if c.Info.Name == class {
			info = c.Info
		}
	}
	for _, c := range x.m.ForeignClasses {
		if c.Name == class {
			info = c
		}
	}
	stated := in.Methods
	out.Methods = nil
	written := 0
	for i, mi := range info.Methods {
		impl, why := x.method(in, info, mi, view)
		if impl == nil {
			if len(stated) > 0 {
				out.Methods = append(out.Methods, stated[i])
			}
			if Trace != nil {
				Trace(in.Info.ID, mi.Name, why)
			}
			continue
		}
		out.Methods = append(out.Methods, impl)
		written++
	}
	if written == len(info.Methods) {
		out.Derived = nil
	}
	return &out
}

// method writes out one method. A value of the type is taken apart first,
// except where the method only hands it to others of the instance: those stay
// calls, so that their code is not there twice.
func (x *expander) method(in *core.Instance, class *types.ClassInfo, mi *types.MethodInfo, view *core.DictInst) (*core.MethodImpl, string) {
	if impl, _ := x.methodFrom(in, class, mi, view, true); impl != nil {
		return impl, ""
	}
	return x.methodFrom(in, class, mi, view, false)
}

func (x *expander) methodFrom(in *core.Instance, class *types.ClassInfo, mi *types.MethodInfo, view *core.DictInst, whole bool) (impl *core.MethodImpl, why string) {
	defer func() {
		if r := recover(); r != nil {
			u, ok := r.(unknown)
			if !ok {
				panic(r)
			}
			impl, why = nil, u.why
		}
	}()
	of := x.instance(view)
	if of == nil {
		giveUp("the class has no instance for the view")
	}
	impl = &core.MethodImpl{Name: mi.Name, Index: mi.Index, Span: in.Span}
	if of.Methods[mi.Index].Default {
		impl.Default = true
		return impl, ""
	}
	ft := types.SubstIn(mi.Scheme.Type, map[*types.Var]types.Type{class.Param: in.Info.Type}, x.m.Fields).(*types.Func)
	declared := mi.Scheme.Type.(*types.Func)
	isParam := func(t types.Type) bool { return types.Resolve(t) == types.Type(class.Param) }
	mentions := func(t types.Type) bool { return slices.Contains(types.FreeVars(t), class.Param) }
	own := make([]types.Type, len(mi.Scheme.Vars))
	for i, v := range mi.Scheme.Vars {
		own[i] = v
	}
	var dicts []core.Dict
	for i, k := range mi.Scheme.Constraints {
		if mentions(k.Type) {
			giveUp("a requirement on the type itself")
		}
		x.vars++
		d := &core.DictVar{Name: "d" + fmt.Sprint(i), ID: x.vars, Constraint: k}
		impl.Dicts, dicts = append(impl.Dicts, d), append(dicts, &core.DictRef{Var: d})
	}
	e := &evaluator{x: x}
	if whole {
		e.self = &self{in: in, class: class, view: view}
	}
	toView := in.Derived.To.Body
	left, right, two := twoOfType(declared.Params, isParam)
	if two = two && !whole && !mentions(declared.Result); two {
		m, ok := toView.(*core.Match)
		two = ok && len(m.Arms) > fewVariants
	}
	pairs := 1
	for i, t := range ft.Params {
		if mentions(declared.Params[i]) {
			if !isParam(declared.Params[i]) {
				giveUp("a parameter that holds values of the type")
			}
			if !whole {
				pairs *= max(1, len(in.Derived.To.Body.(*core.Match).Arms))
			}
		}
		impl.Params = append(impl.Params, e.fresh("p", t))
	}
	base := &ctx{}
	viewed := types.Resolve(in.Derived.To.Type).(*types.Func).Result
	info := core.Info{Span: in.Span, Type: ft.Result}
	if two {
		arms := toView.(*core.Match).Arms
		call := func(l, r *val, b *builder, k kont) {
			args := make([]*val, len(impl.Params))
			for i, p := range impl.Params {
				args[i] = localVal(p)
			}
			args[left], args[right] = l, r
			e.inInstance(view, of, mi.Index, own, dicts, args, b, k)
		}
		if res := e.variantsApart(info, viewed, arms, call); res != nil {
			impl.Body = clean(e.region(info, func(b *builder, k kont) {
				l, r := impl.Params[left], impl.Params[right]
				other := res[0]
				if constant(res[0]) != constant(res[1]) {
					other, b = nil, e.compareVariants(info, l, r, arms, res, b)
				}
				e.sameVariant(info, l, r, arms, other, b, func(l, r *val, b *builder) { call(l, r, b, k) })
			}))
			return impl, ""
		}
	}
	if pairs > maxPairs {
		giveUp("too many variants")
	}
	// The parameters of the type itself are taken apart one inside the other.
	var open func(i int, args []*val, b *builder, k kont)
	open = func(i int, args []*val, b *builder, k kont) {
		if i == len(ft.Params) {
			e.inInstance(view, of, mi.Index, own, dicts, args, b, k)
			return
		}
		p := localVal(impl.Params[i])
		if !isParam(declared.Params[i]) {
			open(i+1, append(slices.Clone(args), p), b, k)
			return
		}
		if whole {
			open(i+1, append(slices.Clone(args), &val{typ: viewed, whole: p.atom}), b, k)
			return
		}
		m := &core.Match{Info: core.Info{Span: in.Span, Type: b.node.Type}, Scrutinee: e.atom(b, p)}
		b.finish(m)
		for _, a := range in.Derived.To.Body.(*core.Match).Arms {
			c, pat := e.pattern(a.Pat, base)
			ab := newBuilder(m.Info)
			m.Arms = append(m.Arms, &core.Arm{Span: a.Span, Pat: pat, Body: ab.node})
			open(i+1, append(slices.Clone(args), e.eval(a.Body, c, ab)), ab, k)
		}
	}
	impl.Body = clean(e.region(info, func(b *builder, k kont) {
		if mentions(declared.Result) {
			k = &backK{e: e, from: in.Derived.From, declared: declared.Result, param: class.Param, k: k}
		}
		open(0, nil, b, k)
	}))
	return impl, ""
}

// backK turns the views in the result of a method into values of the type.
type backK struct {
	e        *evaluator
	from     *core.Lambda
	declared types.Type
	param    *types.Var
	k        kont
}

func (k *backK) out() types.Type { return k.k.out() }
func (k *backK) leaf(e *evaluator, v *val, b *builder) {
	k.k.leaf(e, k.back(k.declared, v, b), b)
}

// own replaces the class parameter by the type.
func (k *backK) own(t types.Type) types.Type {
	return types.SubstIn(t, map[*types.Var]types.Type{k.param: types.Resolve(k.from.Type).(*types.Func).Result}, k.e.x.m.Fields)
}

// back converts v, whose type is t with the view for the class parameter.
func (k *backK) back(t types.Type, v *val, b *builder) *val {
	e := k.e
	if !slices.Contains(types.FreeVars(t), k.param) {
		return v
	}
	info := core.Info{Type: k.own(t)}
	if types.Resolve(t) == types.Type(k.param) {
		if v.whole != nil {
			return &val{typ: info.Type, atom: v.whole}
		}
		return e.inline(core.Info{Span: core.SpanOf(k.from), Type: info.Type}, b, func(b *builder, out kont) {
			e.evalK(k.from.Body, (&ctx{}).with(k.from.Params[0], v), b, out)
		})
	}
	if ft, ok := types.Resolve(t).(*types.Func); ok && v.lam != nil && v.lam.back == nil {
		for _, p := range ft.Params {
			if slices.Contains(types.FreeVars(p), k.param) {
				giveUp("a function of values of the type in the result")
			}
		}
		return e.later(b, info, &val{lam: &closure{lam: v.lam.lam, c: v.lam.c, back: k, result: ft.Result}})
	}
	if v.con == nil {
		giveUp("a result that holds values of the type")
	}
	switch n := v.con.node.(type) {
	case *core.Construct:
		_, args := types.Spine(t)
		d := e.x.data[n.Data]
		if d == nil || len(d.Params) != len(args) {
			giveUp("a result of an unknown type")
		}
		sub := map[*types.Var]types.Type{}
		for i, p := range d.Params {
			sub[p] = args[i]
		}
		y := *n
		y.Info = core.Info{Span: n.Span, Type: info.Type}
		_, y.TypeArgs = types.Spine(info.Type)
		out := &conVal{node: &y}
		for i, f := range v.con.fields {
			out.fields = append(out.fields, k.back(types.SubstIn(d.Ctors[n.Tag].Fields[i], sub, e.x.m.Fields), f, b))
		}
		return e.later(b, y.Info, &val{con: out})
	case *core.Array:
		_, args := types.Spine(t)
		out := &conVal{node: &core.Array{Info: core.Info{Span: n.Span, Type: info.Type}}}
		for _, f := range v.con.fields {
			out.fields = append(out.fields, k.back(args[0], f, b))
		}
		return e.later(b, core.Info{Span: n.Span, Type: info.Type}, &val{con: out})
	}
	giveUp("a result that holds values of the type")
	return nil
}
