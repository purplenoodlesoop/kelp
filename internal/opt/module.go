package opt

// One module at a time. A module is optimized with its own code and with what
// the modules below it publish (Publish): the insides of their small functions, of
// those with type variables, and of those that take functions or handlers. What
// it follows into them becomes copies of its own; everything else of theirs is
// called in their packages, in the form that a build by modules gives it. So a
// handler is followed through any number of modules, and no step has more than
// one module and what is published below it.

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"kelp/internal/core"
	"kelp/internal/types"
)

// smallSize is up to how many nodes a function is published for its size alone.
const smallSize = inlineSize

// published reports whether other modules get the body of a function.
func published(d *core.Def, change *changing) bool {
	sc, body := d.Scheme, d.Body
	if body == nil {
		return false
	}
	fn, ok := types.Resolve(sc.Type).(*types.Func)
	if !ok {
		return len(sc.Vars) > 0 // others are worked out once, in their module
	}
	if len(sc.Vars) > 0 || len(sc.Constraints) > 0 || slices.ContainsFunc(labelsOf(fn), func(l types.Type) bool { return typeKey(l) != asyncKey }) {
		return true
	}
	for _, p := range fn.Params {
		if len(functionsIn(p)) > 0 {
			return true
		}
	}
	if change.function(d) {
		return true
	}
	n := 0
	core.Walk(body, func(core.Expr) { n++ })
	return n <= smallSize || n <= inlineOnceSize && straight(d)
}

// straight reports whether a function only looks at values and works with numbers.
// It takes no longer than some calls, and where it runs for every packet or every
// character, the call of it counts. What makes texts and arrays, goes
// through them or loops takes so long that its call does not.
func straight(d *core.Def) bool {
	ok := true
	core.Walk(d.Body, func(x core.Expr) {
		switch x := x.(type) {
		case *core.Lambda, *core.Array, *core.Handle:
			ok = false
		case *core.Global:
			ok = ok && x.Name != d.Name
		case *core.Call:
			made, _ := dataOf(x.Type)
			ok = ok && made != types.String.Name && made != types.Array.Name
		case *core.Method:
			switch x.Class {
			case types.EqClass, types.OrdClass, types.NumClass, types.IntegralClass, types.FractionalClass:
			default:
				ok = false
			}
		}
	})
	return ok
}

// partsOfPublished adds to taken the private functions that one place alone calls, in
// a function that is taken: they are a part of it with a name.
func partsOfPublished(m *core.Module, taken map[*core.Def]bool) {
	uses, user := map[types.QName]int{}, map[types.QName]*core.Def{}
	see := func(d *core.Def, x core.Expr) {
		core.Walk(x, func(x core.Expr) {
			if g, ok := x.(*core.Global); ok && g.Name.Module == m.Name {
				uses[g.Name]++
				user[g.Name] = d
			}
		})
	}
	for _, d := range m.Defs {
		see(d, d.Body)
	}
	rest := *m
	rest.Defs = nil
	eachBody(&rest, func(x core.Expr) { see(nil, x) })
	for more := true; more; {
		more = false
		for _, d := range m.Defs {
			if taken[d] || d.Exported || d.Body == nil || !d.IsFunc() || uses[d.Name] != 1 || !taken[user[d.Name]] {
				continue
			}
			size := 0
			core.Walk(d.Body, func(core.Expr) { size++ })
			if size <= inlineOnceSize {
				taken[d], more = true, true
			}
		}
	}
}

// Publish returns what the modules above m need to make versions of its code for
// themselves: its declarations, and the bodies that published names. Others are nil.
func Publish(m *core.Module) *core.Module {
	out := *m
	out.Tests, out.Benches, out.Defs, out.Instances = nil, nil, nil, nil
	change := newChanging(m.ForeignData, m.Data)
	taken, run := map[*core.Def]bool{}, map[types.QName]bool{} // nothing calls a test
	for _, t := range m.Tests {
		run[t.Def] = true
	}
	for _, b := range m.Benches {
		run[b.Def] = true
	}
	for _, d := range m.Defs {
		taken[d] = d.Native || published(d, change) && !run[d.Name]
	}
	partsOfPublished(m, taken)
	for _, d := range m.Defs {
		if taken[d] {
			out.Defs = append(out.Defs, d)
		}
	}
	named := map[types.InstanceID]bool{}
	for _, in := range m.Instances {
		if in.Unnamed {
			continue // other modules have their own
		}
		n := *in
		n.Methods = nil
		for _, mi := range in.Methods {
			k := *mi
			if len(in.Info.Vars) == 0 && k.Body != nil && len(k.Dicts) == 0 {
				size, takes := 0, false
				core.Walk(k.Body, func(core.Expr) { size++ })
				for _, p := range k.Params {
					takes = takes || len(functionsIn(p.Type)) > 0
				}
				if size > smallSize && !takes {
					k.Body = nil
				}
			}
			n.Methods = append(n.Methods, &k)
		}
		out.Instances = append(out.Instances, &n)
	}
	// But for those that this code names: whoever takes it makes them too.
	eachBody(&out, func(x core.Expr) { namedInstances(x, named) })
	for _, in := range out.Instances {
		instancesIn(in, named)
	}
	for more := true; more; {
		more = false
		for _, in := range m.Instances {
			if in.Unnamed && named[in.Info.ID] && !slices.Contains(out.Instances, in) {
				more = true
				out.Instances = append(out.Instances, in)
				instancesIn(in, named)
			}
		}
	}
	return &out
}

// eachBody calls fn for the bodies of the module's functions, defaults and
// methods.
func eachBody(m *core.Module, fn func(core.Expr)) {
	for _, d := range m.Defs {
		fn(d.Body)
	}
	for _, c := range m.Classes {
		for _, d := range c.Defaults {
			fn(d.Body)
		}
	}
	for _, in := range m.Instances {
		for _, mi := range in.Methods {
			fn(mi.Body)
		}
	}
}

// namedInstances adds those that the dictionaries in x are of.
func namedInstances(x core.Expr, named map[types.InstanceID]bool) {
	core.Walk(x, func(x core.Expr) {
		switch x := x.(type) {
		case *core.Method:
			namedIn(x.Dict, named)
		case *core.DictApp:
			for _, d := range x.Dicts {
				namedIn(d, named)
			}
		}
	})
}

func namedIn(d core.Dict, named map[types.InstanceID]bool) {
	switch d := d.(type) {
	case *core.DictInst:
		named[d.ID] = true
		for _, a := range d.Args {
			namedIn(a, named)
		}
	case *core.DictSuper:
		namedIn(d.Of, named)
	}
}

func instancesIn(in *core.Instance, named map[types.InstanceID]bool) {
	for _, d := range in.Supers {
		namedIn(d, named)
	}
	if v := in.Derived; v != nil {
		namedIn(v.Dict, named)
		namedInstances(v.To, named)
		namedInstances(v.From, named)
	}
	for _, mi := range in.Methods {
		namedInstances(mi.Body, named)
	}
}

// Without returns m without the bodies of the functions and the methods named: its
// source did not have them.
func Without(m *core.Module, functions map[string]bool, methods map[types.InstanceID][]string) *core.Module {
	out := *m
	out.Defs = slices.Clone(m.Defs)
	for i, d := range m.Defs {
		if functions[d.Name.Name] {
			n := *d
			n.Body = nil
			out.Defs[i] = &n
		}
	}
	out.Instances = slices.Clone(m.Instances)
	for i, in := range m.Instances {
		if names := methods[in.Info.ID]; len(names) > 0 {
			n := *in
			n.Methods = slices.Clone(in.Methods)
			for j, mi := range in.Methods {
				if slices.Contains(names, mi.Name) {
					k := *mi
					k.Body = nil
					n.Methods[j] = &k
				}
			}
			out.Instances[i] = &n
		}
	}
	return &out
}

// mentioned lists the definitions of m that code in other modules may name: the
// visible ones, and those that published bodies call.
func mentioned(m *core.Module) map[types.QName]bool {
	out := map[types.QName]bool{}
	eachBody(Publish(m), func(x core.Expr) {
		core.Walk(x, func(x core.Expr) {
			if g, ok := x.(*core.Global); ok && g.Name.Module == m.Name {
				out[g.Name] = true
			}
		})
	})
	for _, d := range m.Defs {
		if d.Exported || d.Name.Name == core.LibraryStart {
			out[d.Name] = true
		}
	}
	for _, t := range m.Tests {
		out[t.Def] = true
	}
	for _, b := range m.Benches {
		out[b.Def] = true
	}
	return out
}

// Module optimizes one module. below has what every module publishes that it
// depends on, directly or not.
func Module(m *core.Module, below []*core.Module, cfg Config) (out *core.Module, err error) {
	defer func() {
		if r := recover(); r != nil {
			f, ok := r.(failure)
			if !ok {
				panic(r)
			}
			out, err = nil, fmt.Errorf("the optimizer, module %s: %s", m.Name, f.msg)
		}
	}()
	check := func(m *core.Module, after string) {
		if cfg.Verify {
			if err := Verify(m); err != nil {
				fail("after %s: %v", after, err)
			}
		}
	}
	cfg.home = m
	out = specialize(append(slices.Clone(below), m), cfg)
	check(out, "specialization")
	out, ids := reduce(out)
	// Copies of what others publish have done their work.
	out.Defs = slices.DeleteFunc(out.Defs, func(d *core.Def) bool { return d.Name.Module != m.Name && !d.Native })
	check(out, "reduction")
	updateInPlace(out, ids, cfg.Large)
	tidy(out)
	joinStrings(out)
	check(out, "in-place update")
	out.GoImports = m.GoImports
	return out, nil
}

func byName(a, b types.QName) int {
	return cmp.Or(strings.Compare(a.Module, b.Module), strings.Compare(a.Name, b.Name))
}

// foreign collects what the modules below declare, as they do or as those that
// mention it have it: a module that nothing is taken from is not among mods.
func (s *specializer) foreign(mods []*core.Module, home *core.Module) {
	data, effects, classes := map[types.QName]*types.DataInfo{}, map[types.QName]*types.EffectInfo{}, map[types.QName]*types.ClassInfo{}
	for _, m := range mods {
		for _, d := range m.ForeignData {
			data[d.Name] = d
		}
		for _, e := range m.ForeignEffects {
			effects[e.Name] = e
		}
		for _, c := range m.ForeignClasses {
			classes[c.Name] = c
		}
	}
	for _, m := range mods {
		for _, d := range m.Data {
			data[d.Name] = d
		}
		for _, e := range m.Effects {
			effects[e.Name] = e
		}
		for _, c := range m.Classes {
			classes[c.Info.Name] = c.Info
		}
	}
	for _, q := range slices.SortedFunc(maps.Keys(data), byName) {
		s.data[q] = data[q]
		if q.Module != home.Name {
			s.out.ForeignData = append(s.out.ForeignData, data[q])
		}
	}
	for _, q := range slices.SortedFunc(maps.Keys(effects), byName) {
		if q.Module != home.Name {
			s.out.ForeignEffects = append(s.out.ForeignEffects, effects[q])
		}
	}
	for _, q := range slices.SortedFunc(maps.Keys(classes), byName) {
		if q.Module != home.Name {
			s.out.ForeignClasses = append(s.out.ForeignClasses, classes[q])
		}
		if s.classes[q] == nil {
			s.classes[q] = &core.Class{Info: classes[q]} // without the defaults
		}
	}
}

// localName is the name for a version of q that module home makes for itself; without
// a home, in a whole program, q is unique as it is.
func localName(home string, q types.QName) types.QName {
	if home == "" || q.Module == home {
		return q
	}
	return types.QName{Module: home, Name: strings.TrimPrefix(q.Module+"."+q.Name, ".")}
}

// away reports whether q is declared in another module than the one being made.
func away(home string, q types.QName) bool { return home != "" && q.Module != home }

// border is the type of a definition that other modules call, or that is
// called in another module: what comes before the parameters is in the order of its
// declared requirements.
func border(sc *types.Scheme) *types.Scheme {
	fn, ok := types.Resolve(sc.Type).(*types.Func)
	if !ok {
		return types.Mono(canonical(sc.Type))
	}
	t := *canonical(fn).(*types.Func)
	t.Effects = fn.Effects
	return types.Mono(&t)
}

// open reports whether the function for a method of a known instance can be
// made here: its body is here.
func (s *specializer) open(m *core.Method, k *core.DictInst) bool {
	if s.home == "" {
		return true
	}
	in := s.insts[k.ID]
	if in == nil {
		return false
	}
	mi := in.Method(m.Index)
	if mi == nil {
		return in.Derived != nil && (in.Unnamed || s.owns[k.ID])
	}
	if !mi.Default {
		return mi.Body != nil
	}
	return defaultOf(s.classes[k.ID.Class], m.Name) != nil
}

func (s *specializer) openDict(m *core.Method, d core.Dict) bool {
	k, ok := d.(*core.DictInst)
	return ok && s.open(m, k)
}

// throughCopy gives a method of an instance without variables the optimized
// function that calls inside the module use.
func (s *specializer) throughCopy(in *core.Instance, m *core.MethodImpl) bool {
	class := s.classes[in.Info.ID.Class]
	if s.home == "" || class == nil || len(in.Info.Vars) > 0 || len(in.Context) > 0 || m.Default || m.Viewed || m.Body == nil || len(m.Dicts) > 0 || len(class.Info.Methods[m.Index].Scheme.Vars) > 0 {
		return false
	}
	method := &core.Method{Info: core.Info{Span: m.Span}, Class: in.Info.ID.Class, Name: m.Name, Index: m.Index}
	if s.growing[in.Info.ID.String()] || s.growing[in.Info.ID.String()+"#"+m.Name] {
		return false
	}
	d, ft := s.methodCopy(method, &core.DictInst{ID: in.Info.ID, Module: s.home, Info: in.Info}, nil, nil)
	m.Params = nil
	call := &core.Call{Info: core.Info{Span: m.Span, Type: ft.Result}, Fn: &core.Global{Info: core.Info{Span: m.Span, Type: ft}, Name: d.Name, Arity: len(ft.Params), Scheme: types.Mono(ft)}}
	for i, p := range ft.Params {
		s.ids.vars++
		v := &core.Var{Name: "p" + itoa(i), ID: s.ids.vars, Type: p}
		m.Params = append(m.Params, v)
		call.Args = append(call.Args, &core.Local{Info: core.Info{Span: m.Span, Type: p}, Var: v})
	}
	m.Body = call
	return true
}

// foreign makes the definition of a function of another module whose body is not
// here: a call of it is like that of a native.
func (r *reducer) foreign(g *core.Global) *core.Def {
	if r.in.Whole || g.Name.Module == r.in.Name || g.Scheme == nil {
		return nil
	}
	d := &core.Def{Name: g.Name, Scheme: g.Scheme, Native: true, Elsewhere: true}
	r.defs[g.Name] = d
	r.nativeSet = nil
	return d
}

// def is the definition that g names.
func (r *reducer) def(g *core.Global) *core.Def {
	d := r.defs[g.Name]
	if d == nil {
		d = r.foreign(g)
	}
	if d == nil {
		fail("no definition of %s", g.Name)
	}
	return d
}

func (r *reducer) home() string {
	if r.in.Whole {
		return ""
	}
	return r.in.Name
}

// moduleSteps is how much work the optimizer may do on one module: so much for
// every node of its code and of what it takes from others. What it makes grows with
// it, so that a module that holds a whole program under known handlers many times
// over, as tests of a server do, does not become as many copies of that program.
func moduleSteps(m *core.Module) int {
	n := 0
	for _, d := range m.Defs {
		if d.Body != nil {
			core.Walk(d.Body, func(core.Expr) { n++ })
		}
	}
	return 1000 + stepsPerNode*n
}

const stepsPerNode = 2
