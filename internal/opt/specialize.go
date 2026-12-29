package opt

// Specialization (doc/typed-representation.md, R1): one copy of each function
// per set of types it is used at. In a copy every type is closed, every
// dictionary is known, and a method call is a call of the instance's function
// for those types; dictionaries are gone.
//
// Some code cannot be specialized and keeps its type parameters, in the form
// a development build compiles:
//
//   - a function that calls itself at ever larger types has no finite set of
//     copies;
//   - in some copies two effects would become one (collide.go);
//   - the arms of a handler that is not known where the operation is performed
//     serve every type the operation is used at.
//
// What such code calls at a type of its own keeps its type parameters too, and
// receives dictionaries.

import (
	"math"
	"slices"
	"sort"
	"strings"

	"kelp/internal/core"
	"kelp/internal/scc"
	"kelp/internal/types"
)

type specializer struct {
	ids     supply
	defs    map[types.QName]*core.Def
	classes map[types.QName]*core.Class
	insts   map[types.InstanceID]*core.Instance
	data    map[types.QName]*types.DataInfo
	seen    map[types.InstanceID]*types.ClassInfo // an instance's class as its module has it
	growing map[string]bool                       // functions with an endless set of copies
	rows    map[string][]*types.EffectRow         // see collides

	out     *core.Module
	copies  map[string]*core.Def // by definition and types
	named   map[types.QName]int  // copies made of a definition so far
	generic map[types.QName]bool // definitions kept with their type parameters
	natives map[types.QName]bool
	keptIn  map[types.InstanceID]bool
	keptCl  map[types.QName]bool
	todo    []func()

	// home is the module being made, "" for a whole program, and owns has the
	// instances that it declares.
	home string
	owns map[types.InstanceID]bool
}

// specialize tries again when a function turns out to have too many copies: it
// then stays polymorphic like the ones that findGrowing sees.
func specialize(mods []*core.Module, cfg Config) *core.Module {
	growing := findGrowing(mods)
	for {
		m, endless := trySpecialize(mods, cfg, growing)
		if endless == "" {
			return m
		}
		if growing[endless] {
			fail("no end of copies of %s", endless)
		}
		growing[endless] = true
	}
}

// maxCopies is the number of copies of one function that no program needs.
const maxCopies = 3000

type endlessCopies struct{ of string }

func trySpecialize(mods []*core.Module, cfg Config, growing map[string]bool) (m *core.Module, endless string) {
	defer func() {
		if x := recover(); x != nil {
			e, ok := x.(endlessCopies)
			if !ok {
				panic(x)
			}
			m, endless = nil, e.of
		}
	}()
	s := &specializer{
		defs: map[types.QName]*core.Def{}, classes: map[types.QName]*core.Class{}, insts: map[types.InstanceID]*core.Instance{}, seen: map[types.InstanceID]*types.ClassInfo{}, data: map[types.QName]*types.DataInfo{},
		out: &core.Module{Name: ProgramModule, Whole: true}, owns: map[types.InstanceID]bool{},
		copies: map[string]*core.Def{}, named: map[types.QName]int{}, generic: map[types.QName]bool{}, rows: map[string][]*types.EffectRow{},
		natives: map[types.QName]bool{}, keptIn: map[types.InstanceID]bool{}, keptCl: map[types.QName]bool{},
	}
	if h := cfg.home; h != nil {
		s.home = h.Name
		s.out.Name, s.out.Whole, s.out.Optimized, s.out.File, s.out.Imports, s.out.Fields = h.Name, false, true, h.File, h.Imports, h.Fields
	}
	for _, m := range mods {
		for _, d := range m.Defs {
			s.defs[d.Name] = d
		}
		for _, c := range m.Classes {
			s.classes[c.Info.Name] = c
			for _, d := range c.Defaults {
				s.defs[d.Name] = d
			}
		}
		for _, in := range m.Instances {
			s.insts[in.Info.ID] = in
			s.seen[in.Info.ID] = classIn(m, in.Info.ID.Class)
			s.owns[in.Info.ID] = m == cfg.home
		}
		if cfg.home != nil && m != cfg.home {
			continue
		}
		s.out.Data = append(s.out.Data, m.Data...)
		for _, d := range m.Data {
			s.data[d.Name] = d
		}
		s.out.Effects = append(s.out.Effects, m.Effects...)
	}
	s.growing = growing
	if cfg.home != nil {
		s.foreign(mods, cfg.home)
		s.roots(cfg.home, cfg.Needed)
		s.run()
		return s.out, ""
	}
	if cfg.Entry != "" {
		if s.defs[MainName(cfg.Entry)] == nil {
			fail("no main in module %s", cfg.Entry)
		}
		s.ref(MainName(cfg.Entry), nil, nil)
		s.out.Roots = append(s.out.Roots, MainName(cfg.Entry))
	}
	for _, q := range cfg.Roots {
		s.ref(q, nil, nil)
		s.out.Roots = append(s.out.Roots, q)
	}
	for _, m := range mods {
		for _, name := range cfg.Benches {
			if m.Name != name {
				continue
			}
			for _, b := range m.Benches {
				n := *b
				n.Module = m.Name
				n.Def, _ = s.ref(b.Def, nil, nil)
				s.out.Benches = append(s.out.Benches, &n)
			}
		}
		for _, name := range cfg.Tests {
			if m.Name != name {
				continue
			}
			for _, t := range m.Tests {
				n := *t
				n.Module = m.Name
				n.Def, _ = s.ref(t.Def, nil, nil)
				s.out.Tests = append(s.out.Tests, &n)
			}
		}
	}
	s.run()
	return s.out, ""
}

func (s *specializer) run() {
	for len(s.todo) > 0 {
		next := s.todo[0]
		s.todo = s.todo[1:]
		next()
	}
	s.finish()
}

// roots asks for all that the package of a module has to have.
func (s *specializer) roots(m *core.Module, needed map[string]bool) {
	named := mentioned(m)
	for _, d := range m.Defs {
		if d.Native || named[d.Name] || needed[core.ValueIdent(d.Name.Name)] {
			s.out.Roots = append(s.out.Roots, d.Name)
			if d.Native {
				s.natives[d.Name] = true
			} else if len(d.Scheme.Vars) > 0 || len(d.Dicts) > 0 {
				s.keep(d)
			} else {
				s.ref(d.Name, nil, nil)
			}
		}
	}
	for _, c := range m.Classes {
		s.keepClass(c.Info.Name)
	}
	for _, in := range m.Instances {
		if !in.Unnamed || needed[core.InstanceIdent(in.Info.ID)] {
			s.keepInstance(in.Info.ID)
		}
	}
	s.out.Tests, s.out.Benches = m.Tests, m.Benches
}

// classIn returns the class as module m has it: a class read from an interface
// file has variables of its own.
func classIn(m *core.Module, q types.QName) *types.ClassInfo {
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
	fail("module %s has no class %s", m.Name, q)
	return nil
}

// finish adds what copies refer to by name only, in a fixed order.
func (s *specializer) finish() {
	var natives []*core.Def
	for q := range s.natives {
		natives = append(natives, s.defs[q])
	}
	sort.Slice(natives, func(i, j int) bool { return natives[i].Name.Less(natives[j].Name) })
	s.out.Defs = append(s.out.Defs, natives...)
	sort.Slice(s.out.Classes, func(i, j int) bool { return s.out.Classes[i].Info.Name.Less(s.out.Classes[j].Info.Name) })
	sort.Slice(s.out.Instances, func(i, j int) bool {
		return s.out.Instances[i].Info.ID.String() < s.out.Instances[j].Info.ID.String()
	})
}

func closed(ts []types.Type) bool {
	for _, t := range ts {
		if len(types.FreeVars(t)) > 0 {
			return false
		}
	}
	return true
}

func isRow(k types.Kind) bool { return types.ResolveKind(k) == types.Kind(types.KEffectRow) }

// ref returns the definition to use for q at the given types and
// dictionaries, and whether it is q itself, still with its type parameters.
func (s *specializer) ref(q types.QName, targs []types.Type, dicts []core.Dict) (types.QName, bool) {
	d := s.defs[q]
	if away(s.home, q) && (d == nil || !d.Native && (d.Body == nil || !d.IsFunc() && len(d.Scheme.Vars) == 0)) {
		return q, true // it is called where it is
	}
	if d == nil {
		fail("no definition of %s", q)
	}
	if d.Native {
		s.natives[q] = true
		return q, true
	}
	if !closed(targs) || s.growing[q.String()] || s.collides(q.String(), d.Scheme.Type, d.Body, d.Scheme.Vars, targs) {
		s.keep(d)
		return q, true
	}
	return s.copyOf(q, q.String(), d.Span, d.Scheme.Vars, targs, d.Dicts, dicts, func(c *spec) *core.Def {
		sc := types.Mono(c.typ(d.Scheme.Type))
		if s.home != "" && len(targs) == 0 {
			sc = border(d.Scheme)
		}
		return &core.Def{Scheme: sc, Params: c.bindAll(d.Params), Body: c.clone(d.Body)}
	}).Name, false
}

// spec is the making of one copy.
type spec struct {
	*cloner
	s     *specializer
	dicts map[*core.DictVar]core.Dict
}

// copyOf returns the copy of a definition for closed types, made by build
// when it is new.
// growing is the key of the definition in specializer.growing.
func (s *specializer) copyOf(q types.QName, growing string, span diagSpan, vars []*types.Var, targs []types.Type, dvars []*core.DictVar, dicts []core.Dict, build func(*spec) *core.Def) *core.Def {
	key := q.String() + "<" + typeKeys(targs) + ">"
	if d := s.copies[key]; d != nil {
		return d
	}
	if len(dvars) != len(dicts) || len(vars) != len(targs) {
		fail("%s takes %d types and %d dictionaries, not %d and %d", q, len(vars), len(dvars), len(targs), len(dicts))
	}
	name := q
	if n := s.named[q]; n > 0 || len(targs) > 0 {
		name = localName(s.home, name)
		name.Name += "#" + itoa(n+1)
	} else if strings.Contains(q.Name, ".") { // a method
		name = localName(s.home, name)
	}
	if s.named[q]++; s.named[q] > maxCopies {
		panic(endlessCopies{growing})
	}
	d := &core.Def{Name: name, Span: span}
	s.copies[key] = d
	s.out.Defs = append(s.out.Defs, d)
	s.todo = append(s.todo, func() {
		c := s.spec()
		for i, v := range vars {
			c.types[v] = targs[i]
		}
		for i, v := range dvars {
			c.dicts[v] = dicts[i]
		}
		made := build(c)
		d.Scheme, d.Params, d.Body = made.Scheme, made.Params, made.Body
	})
	return d
}

func (s *specializer) spec() *spec {
	c := &spec{cloner: newCloner(&s.ids), s: s, dicts: map[*core.DictVar]core.Dict{}}
	c.expr = c.rewrite
	return c
}

// keep adds a definition with its type parameters.
func (s *specializer) keep(d *core.Def) {
	if s.generic[d.Name] || away(s.home, d.Name) {
		return
	}
	s.generic[d.Name] = true
	s.keepConstraints(d.Scheme.Constraints)
	n := *d
	s.out.Defs = append(s.out.Defs, &n)
	s.todo = append(s.todo, func() {
		c := s.spec()
		n.Params, n.Body = c.bindAll(d.Params), c.clone(d.Body)
	})
}

func (s *specializer) keepConstraints(cs []types.Constraint) {
	for _, c := range cs {
		s.keepClass(c.Class)
	}
}

func (s *specializer) keepClass(q types.QName) {
	if s.keptCl[q] || away(s.home, q) {
		return
	}
	s.keptCl[q] = true
	c := s.classes[q]
	if c == nil {
		fail("no class %s", q)
	}
	s.keepConstraints(c.Info.Supers)
	n := &core.Class{Info: c.Info, Span: c.Span}
	s.out.Classes = append(s.out.Classes, n)
	for _, m := range c.Info.Methods {
		s.keepConstraints(m.Scheme.Constraints)
	}
	for _, d := range c.Defaults {
		s.keepConstraints(d.Scheme.Constraints)
		k := *d
		n.Defaults = append(n.Defaults, &k)
		s.todo = append(s.todo, func() {
			c := s.spec()
			k.Params, k.Body = c.bindAll(d.Params), c.clone(d.Body)
		})
	}
}

// keepDict makes sure that everything a dictionary expression in the result
// names is there.
func (s *specializer) keepDict(d core.Dict) {
	switch d := d.(type) {
	case *core.DictKnown:
		s.keepClass(types.KnownClass)
	case *core.DictInst:
		if s.home == "" || d.Module == s.home || d.Module == "" && d.ID.Class.Module == s.home {
			s.keepInstance(d.ID)
		}
		for _, a := range d.Args {
			s.keepDict(a)
		}
	case *core.DictSuper:
		s.keepClass(d.Class)
		s.keepDict(d.Of)
	case *core.DictRef:
		s.keepClass(d.Var.Constraint.Class)
	}
}

func (s *specializer) keepInstance(id types.InstanceID) {
	if s.keptIn[id] {
		return
	}
	s.keptIn[id] = true
	in := s.insts[id]
	if in == nil {
		fail("no instance %s", id)
	}
	s.keepClass(id.Class)
	s.keepConstraints(in.Info.Context)
	n := &core.Instance{Info: in.Info, Span: in.Span, Context: in.Context, Supers: s.spec().dictList(in.Supers), Unnamed: in.Unnamed}
	if s.home != "" && in.Info.Module != s.home {
		own := *in.Info
		n.Info, own.Module = &own, s.home
	}
	s.out.Instances = append(s.out.Instances, n)
	for _, d := range n.Supers {
		s.keepDict(d)
	}
	if v := in.Derived; v != nil {
		n.Derived = &core.Derived{View: v.View, Dict: s.spec().dict(v.Dict), To: v.To, From: v.From}
		s.keepDict(n.Derived.Dict)
		s.todo = append(s.todo, func() {
			c := s.spec()
			n.Derived.To, n.Derived.From = c.clone(v.To).(*core.Lambda), c.clone(v.From).(*core.Lambda)
		})
	}
	for _, m := range in.Methods {
		k := *m
		k.Dicts = slices.Clone(m.Dicts)
		n.Methods = append(n.Methods, &k)
		if m.Default || m.Viewed || s.throughCopy(in, &k) {
			continue
		}
		s.todo = append(s.todo, func() {
			c := s.spec()
			for i, v := range s.seen[id].Methods[m.Index].Scheme.Vars {
				c.types[v] = s.classes[id.Class].Info.Methods[m.Index].Scheme.Vars[i]
			}
			// What the method's own dictionaries are for is told in these variables too.
			for i, v := range m.Dicts {
				if s.home != "" {
					own := *v
					own.Constraint.Type = c.typ(v.Constraint.Type)
					k.Dicts[i], c.dicts[v] = &own, &core.DictRef{Var: &own}
				}
			}
			k.Params, k.Body = c.bindAll(m.Params), c.clone(m.Body)
		})
	}
}

// dict replaces the dictionary parameters that are known here.
func (c *spec) dict(d core.Dict) core.Dict {
	switch d := d.(type) {
	case *core.DictRef:
		if k, ok := c.dicts[d.Var]; ok {
			return k
		}
		return d
	case *core.DictKnown:
		return &core.DictKnown{Type: c.typ(d.Type), Label: d.Label}
	case *core.DictInst:
		n := *d
		n.TypeArgs, n.Args = c.typList(d.TypeArgs), c.dictList(d.Args)
		if d.As != nil {
			n.As = c.typ(d.As)
		}
		if d.Derived != nil {
			n.Derived = c.typ(d.Derived)
		}
		if h := c.s.home; h != "" && d.Module != h {
			if in := c.s.insts[d.ID]; in != nil && in.Unnamed {
				n.Module = h // which has its own
			}
		}
		return &n
	case *core.DictSuper:
		of := c.dict(d.Of)
		if k, ok := of.(*core.DictInst); ok {
			return c.s.super(k, d.Index)
		}
		return &core.DictSuper{Of: of, Class: d.Class, Index: d.Index}
	}
	fail("unknown dictionary %T", d)
	return nil
}

func (c *spec) dictList(ds []core.Dict) []core.Dict {
	out := make([]core.Dict, len(ds))
	for i, d := range ds {
		out[i] = c.dict(d)
	}
	return out
}

// inInstance returns a copier whose substitutions are those of a known
// dictionary's instance.
func (s *specializer) inInstance(d *core.DictInst) (*core.Instance, *spec) {
	in := s.insts[d.ID]
	if in == nil {
		fail("no instance %s", d.ID)
	}
	c := s.spec()
	for i, v := range in.Info.Vars {
		c.types[v] = d.TypeArgs[i]
	}
	for i, v := range in.Context {
		c.dicts[v] = d.Args[i]
	}
	return in, c
}

func (s *specializer) super(d *core.DictInst, index int) core.Dict {
	if s.insts[d.ID] == nil && s.home != "" {
		return &core.DictSuper{Of: d, Class: d.ID.Class, Index: index}
	}
	in, c := s.inInstance(d)
	sup := c.dict(in.Supers[index])
	if d.As != nil {
		n := *sup.(*core.DictInst)
		n.As = d.As
		return &n
	}
	return sup
}

// known reports whether a dictionary is an instance at closed types all the
// way down.
func known(d core.Dict) bool {
	if k, ok := d.(*core.DictKnown); ok {
		return closed([]types.Type{k.Type})
	}
	k, ok := d.(*core.DictInst)
	if !ok || !closed(k.TypeArgs) || k.As != nil && !closed([]types.Type{k.As}) {
		return false
	}
	for _, a := range k.Args {
		if !known(a) {
			return false
		}
	}
	return true
}

// rewrite resolves references while a definition is copied.
func (c *spec) rewrite(x core.Expr) core.Expr {
	switch x := x.(type) {
	case *core.CaseView:
		if closed([]types.Type{c.typ(x.Type)}) {
			return c.caseView(x)
		}
	case *core.CaseSwitch:
		if closed([]types.Type{c.typ(core.TypeOf(x.View))}) {
			return c.caseSwitch(x)
		}
	case *core.Global:
		return c.global(x, x.Info, nil)
	case *core.DictApp:
		switch fn := x.Fn.(type) {
		case *core.Global:
			return c.global(fn, x.Info, c.dictList(x.Dicts))
		case *core.Method:
			return c.method(fn, x.Info, c.dictList(x.Dicts), nil)
		}
	case *core.Method:
		return c.method(x, x.Info, nil, nil)
	case *core.Call:
		fn, info, dicts := x.Fn, core.Info{}, []core.Dict(nil)
		if app, ok := fn.(*core.DictApp); ok {
			fn, info, dicts = app.Fn, app.Info, c.dictList(app.Dicts)
		}
		if m, ok := fn.(*core.Method); ok {
			if len(dicts) == 0 {
				info = m.Info
			}
			return c.method(m, info, dicts, x)
		}
	}
	return nil
}

func (c *spec) global(g *core.Global, info core.Info, dicts []core.Dict) core.Expr {
	targs := c.typList(g.TypeArgs)
	name, same := c.s.ref(g.Name, targs, dicts)
	if !same {
		d := c.s.defs[g.Name]
		n := &core.Global{Info: c.info(info), Name: name, Arity: g.Arity}
		// The type at the copy's own, not at the opened row of the use.
		sub := map[*types.Var]types.Type{}
		for i, v := range d.Scheme.Vars {
			sub[v] = targs[i]
		}
		n.Scheme = types.Mono(canonical(types.Subst(d.Scheme.Type, sub)))
		if c.s.home != "" && len(targs) == 0 {
			n.Scheme = border(d.Scheme)
		}
		return n
	}
	n := *g
	n.Info, n.TypeArgs = c.info(g.Info), targs
	if len(dicts) == 0 {
		return &n
	}
	for _, d := range dicts {
		c.s.keepDict(d)
	}
	return &core.DictApp{Info: c.info(info), Fn: &n, Dicts: dicts}
}

// method resolves a method of a known dictionary to the function that
// implements it. call is the call around it, or nil when the method is used
// as a value.
func (c *spec) method(m *core.Method, info core.Info, own []core.Dict, call *core.Call) core.Expr {
	s := c.s
	dict := c.dict(m.Dict)
	targs := c.typList(m.TypeArgs)
	ownKnown := closed(targs)
	for _, d := range own {
		ownKnown = ownKnown && known(d)
	}
	stay := func() core.Expr {
		// Stays a method of a dictionary, or a function with type parameters.
		n := *m
		n.Info, n.TypeArgs, n.Dict = c.info(m.Info), targs, dict
		s.keepDict(dict)
		var fn core.Expr = &n
		if len(own) > 0 {
			for _, d := range own {
				s.keepDict(d)
			}
			fn = &core.DictApp{Info: c.info(info), Fn: &n, Dicts: own}
		}
		if call == nil {
			return fn
		}
		return &core.Call{Info: c.info(call.Info), Fn: fn, Args: c.list(call.Args), Unique: call.Unique}
	}
	if !known(dict) || !ownKnown || s.growing[methodKey(m, dict)] || s.growing[instKey(dict)] || s.openDict(m, dict) && s.methodCollides(m, dict, targs) || !s.convertible(m, dict) {
		return stay()
	}
	if l, ok := dict.(*core.DictKnown); ok {
		// The only method of Known returns the label.
		label := s.spec().clone(l.Label)
		if call != nil {
			return label
		}
		return &core.Lambda{Info: c.info(info), Body: label}
	}
	k := dict.(*core.DictInst)
	var literal *core.Lit
	if call != nil {
		if l := foldLiteral(m, k, call); l != nil {
			l.Info = c.info(call.Info)
			return l
		}
		literal = core.RunTimeLiteral(call)
		if op := operator(m, k); op != "" {
			as := c.list(call.Args)
			return &core.Prim{Info: c.info(call.Info), Op: op, X: as[0], Y: as[1]}
		}
	}
	if !s.open(m, k) {
		return stay()
	}
	d, ft := s.methodCopy(m, k, targs, own)
	g := &core.Global{Info: core.Info{Span: m.Span, Type: ft}, Name: d.Name, Arity: len(ft.Params), Scheme: types.Mono(ft)}
	if k.As == nil {
		if call == nil {
			g.Info = c.info(info)
			return g
		}
		return &core.Call{Info: c.info(call.Info), Fn: g, Args: c.list(call.Args), Unique: call.Unique, Literal: literal}
	}
	// The instance is for another number type: convert around it.
	convert := func(x core.Expr, to types.Type) core.Expr {
		if types.Equal(core.TypeOf(x), to) {
			return x
		}
		return &core.Convert{Info: core.Info{Span: core.SpanOf(x), Type: to}, X: x}
	}
	apply := func(at core.Info, args []core.Expr) core.Expr {
		for i := range args {
			args[i] = convert(args[i], ft.Params[i])
		}
		r := &core.Call{Info: core.Info{Span: at.Span, Type: ft.Result}, Fn: g, Args: args, Literal: literal}
		return convert(r, at.Type)
	}
	if call != nil {
		return apply(c.info(call.Info), c.list(call.Args))
	}
	vt := c.typ(info.Type).(*types.Func)
	lam := &core.Lambda{Info: core.Info{Span: info.Span, Type: vt}}
	var args []core.Expr
	for _, p := range vt.Params {
		s.ids.vars++
		v := &core.Var{Name: "a", ID: s.ids.vars, Type: p}
		lam.Params = append(lam.Params, v)
		args = append(args, &core.Local{Info: core.Info{Span: info.Span, Type: p}, Var: v})
	}
	lam.Body = apply(core.Info{Span: info.Span, Type: vt.Result}, args)
	return lam
}

// defaultOf is the default of a method of a class, nil when there is none here.
func defaultOf(class *core.Class, method string) *core.Def {
	if class != nil {
		for _, d := range class.Defaults {
			if d.Name.Name == core.DefaultMethodName(class.Info.Name.Name, method) {
				return d
			}
		}
	}
	return nil
}

// operator returns the operator of Go that a method of a built-in instance is
// equal to, for the comparisons, whose defaults go through Ordering.
func operator(m *core.Method, k *core.DictInst) string {
	if types.Numbers[k.ID.Head] == nil && k.ID.Head != types.Char.Name && k.ID.Head != types.String.Name || k.Module != types.PreludeModule {
		return ""
	}
	switch m.Class {
	case types.EqClass:
		return map[string]string{"eq": "==", "neq": "!="}[m.Name]
	case types.OrdClass:
		return map[string]string{"lt": "<", "le": "<=", "gt": ">", "ge": ">="}[m.Name]
	}
	return ""
}

// foldLiteral returns the literal that a conversion of a number literal to a
// number type makes, nil when call is something else or the literal is not in
// the type's range.
func foldLiteral(m *core.Method, k *core.DictInst, call *core.Call) *core.Lit {
	n := types.Numbers[k.ID.Head]
	if n == nil || len(call.Args) != 1 {
		return nil
	}
	l, ok := call.Args[0].(*core.Lit)
	if !ok {
		return nil
	}
	f := l.Float
	switch (types.MethodRef{Class: m.Class, Method: m.Name}) {
	case types.FromInt:
		if l.Kind != core.LitInt || !n.Fits(uint64(max(l.Int, -l.Int)), l.Int < 0) {
			return nil
		}
		f = float64(l.Int)
		if n.Bits == 32 {
			f = float64(float32(l.Int))
		}
	case types.FromFloat:
		if l.Kind != core.LitFloat || !n.Float {
			return nil
		}
		if n.Bits == 32 {
			f = float64(float32(f))
		}
		if math.IsInf(f, 0) || f == 0 && math.Signbit(f) {
			return nil
		}
	default:
		return nil
	}
	switch out := (&core.Lit{Kind: core.LitNumber, Number: n}); {
	case n.Float:
		out.Float = f
		if k.As == nil && n.Con == types.Float {
			out.Kind, out.Number = core.LitFloat, nil
		}
		return out
	default:
		out.Int = l.Int
		if k.As == nil && n.Con == types.Int {
			out.Kind, out.Number = core.LitInt, nil
		} else if k.As == nil && n.Con == types.Int32 {
			out.Kind, out.Number = core.LitInt32, nil
		}
		return out
	}
}

func instKey(d core.Dict) string {
	if k, ok := d.(*core.DictInst); ok {
		return k.ID.String()
	}
	return ""
}

func methodKey(m *core.Method, d core.Dict) string {
	if k, ok := d.(*core.DictInst); ok {
		return k.ID.String() + "#" + m.Name
	}
	return ""
}

// methodCopy returns the copy of an instance's method for closed types, and
// its type.
func (s *specializer) methodCopy(m *core.Method, k *core.DictInst, targs []types.Type, own []core.Dict) (*core.Def, *types.Func) {
	in, inst := s.inInstance(k)
	class := s.classes[k.ID.Class]
	mi := class.Info.Methods[m.Index]
	at := inst.typ(in.Info.Type)
	sub := map[*types.Var]types.Type{class.Info.Param: at}
	for i, v := range mi.Scheme.Vars {
		sub[v] = targs[i]
	}
	ft := canonical(types.Subst(mi.Scheme.Type, sub)).(*types.Func)
	if in.Derived != nil && in.Method(m.Index) == nil {
		return s.derivedMethod(m, k, targs, own, ft), ft
	}
	var impl *core.MethodImpl
	for _, i := range in.Methods {
		if i.Index == m.Index {
			impl = i
		}
	}
	if impl == nil {
		fail("instance %s lacks the method %s", k.ID, m.Name)
	}
	if impl.Default {
		plain := *k
		plain.As = nil
		d := defaultOf(class, m.Name)
		if d == nil {
			fail("class %s has no default for %s", class.Info.Name, m.Name)
		}
		name := types.QName{Module: class.Info.Name.Module, Name: class.Info.Name.Name + "." + m.Name}
		return s.copyOf(name, methodKey(m, k), d.Span, d.Scheme.Vars, append([]types.Type{at}, targs...), d.Dicts, append([]core.Dict{&plain}, own...),
			func(c *spec) *core.Def {
				return &core.Def{Scheme: types.Mono(ft), Params: c.bindAll(d.Params), Body: c.clone(d.Body)}
			}), ft
	}
	name := types.QName{Module: k.Module, Name: k.ID.Class.Name + "." + k.ID.Head.String() + "." + m.Name}
	vars := append(append([]*types.Var(nil), in.Info.Vars...), s.seen[k.ID].Methods[m.Index].Scheme.Vars...)
	dvars := append(append([]*core.DictVar(nil), in.Context...), impl.Dicts...)
	return s.copyOf(name, methodKey(m, k), impl.Span, vars, append(append([]types.Type(nil), k.TypeArgs...), targs...), dvars, append(append([]core.Dict(nil), k.Args...), own...),
		func(c *spec) *core.Def {
			return &core.Def{Scheme: types.Mono(ft), Params: c.bindAll(impl.Params), Body: c.clone(impl.Body)}
		}), ft
}

// ---------------------------------------------------------------------------

// findGrowing finds the functions that call themselves, directly or through
// others, at types that grow with every call.
func findGrowing(mods []*core.Module) map[string]bool {
	type decl struct {
		key  string
		vars []*types.Var
	}
	var decls []decl
	first := map[string]int{}
	n := 0
	add := func(key string, vars []*types.Var) {
		first[key] = n
		decls = append(decls, decl{key, vars})
		n += len(vars)
	}
	for _, m := range mods {
		for _, c := range m.Classes {
			for _, d := range c.Defaults {
				add(d.Name.String(), d.Scheme.Vars)
			}
		}
		for _, d := range m.Defs {
			add(d.Name.String(), d.Scheme.Vars)
		}
	}
	for _, m := range mods {
		for _, in := range m.Instances {
			add(in.Info.ID.String(), in.Info.Vars)
			for _, mi := range in.Methods {
				own := classIn(m, in.Info.ID.Class).Methods[mi.Index].Scheme.Vars
				add(in.Info.ID.String()+"#"+mi.Name, append(append([]*types.Var(nil), in.Info.Vars...), own...))
			}
		}
	}
	g := scc.New(n)
	vars := map[string][]*types.Var{}
	for _, d := range decls {
		vars[d.key] = d.vars
	}
	use := func(from, to string, args []types.Type) {
		target, ok := first[to]
		if !ok {
			return
		}
		for j, v := range vars[to] {
			if j >= len(args) {
				continue
			}
			arg := types.Resolve(args[j])
			if isRow(v.Kind) {
				// A row grows by its labels, but Go and Async count once in it.
				row, _ := arg.(*types.EffectRow)
				row = canonicalRow(row)
				more := 0
				for _, l := range row.Labels {
					if h, _ := types.HeadName(l); h != types.GoEffect && h != types.AsyncEffect {
						more = 1
					}
				}
				if tail, ok := arg.(*types.Var); ok {
					row.Tail = tail
				}
				for i, own := range vars[from] {
					if row.Tail == types.Type(own) {
						g.Add(first[from]+i, target+j, more)
					}
					for _, l := range row.Labels {
						if slices.Contains(types.FreeVars(l), own) {
							g.Add(first[from]+i, target+j, 1)
						}
					}
				}
				continue
			}
			free := types.FreeVars(arg)
			for i, own := range vars[from] {
				if arg == types.Type(own) {
					g.Add(first[from]+i, target+j, 0)
					continue
				}
				for _, f := range free {
					if f == own {
						g.Add(first[from]+i, target+j, 1)
					}
				}
			}
		}
	}
	var useDict func(from string, d core.Dict)
	useDict = func(from string, d core.Dict) {
		switch d := d.(type) {
		case *core.DictInst:
			use(from, d.ID.String(), d.TypeArgs)
			for _, a := range d.Args {
				useDict(from, a)
			}
		case *core.DictSuper:
			useDict(from, d.Of)
		}
	}
	body := func(key string, x core.Expr) {
		core.Walk(x, func(x core.Expr) {
			switch x := x.(type) {
			case *core.Global:
				use(key, x.Name.String(), x.TypeArgs)
			case *core.DictApp:
				for _, d := range x.Dicts {
					useDict(key, d)
				}
			case *core.Method:
				useDict(key, x.Dict)
				if d, ok := x.Dict.(*core.DictInst); ok {
					use(key, d.ID.String()+"#"+x.Name, append(append([]types.Type(nil), d.TypeArgs...), x.TypeArgs...))
				}
			}
		})
	}
	asTypes := func(vs []*types.Var) []types.Type {
		out := make([]types.Type, len(vs))
		for i, v := range vs {
			out[i] = v
		}
		return out
	}
	for _, m := range mods {
		for _, c := range m.Classes {
			for _, d := range c.Defaults {
				body(d.Name.String(), d.Body)
			}
		}
		for _, d := range m.Defs {
			body(d.Name.String(), d.Body)
		}
		for _, in := range m.Instances {
			id := in.Info.ID.String()
			for _, d := range in.Supers {
				useDict(id, d)
			}
			if in.Derived != nil {
				useDict(id, in.Derived.Dict)
			}
			for _, mi := range in.Methods {
				key := id + "#" + mi.Name
				use(id, key, asTypes(in.Info.Vars))
				if mi.Default {
					class := classIn(m, in.Info.ID.Class)
					use(key, id, asTypes(in.Info.Vars))
					use(key, types.QName{Module: class.Name.Module, Name: core.DefaultMethodName(class.Name.Name, mi.Name)}.String(),
						append([]types.Type{in.Info.Type}, asTypes(class.Methods[mi.Index].Scheme.Vars)...))
					continue
				}
				body(key, mi.Body)
			}
		}
	}
	bad := g.Growing()
	out := map[string]bool{}
	for _, d := range decls {
		for i := range d.vars {
			if bad[first[d.key]+i] {
				out[d.key] = true
			}
		}
	}
	return out
}
