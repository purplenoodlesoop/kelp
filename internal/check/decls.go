package check

import (
	"slices"
	"strings"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/iface"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

type aliasState uint8

const (
	aliasTodo aliasState = iota
	aliasBusy
	aliasDone
	aliasFailed
)

// localAlias is an alias of a type or of a set of requirements.
type localAlias struct {
	decl  *syntax.TypeDecl
	info  *types.AliasInfo
	kind  types.Kind
	state aliasState
}

type localData struct {
	decl *syntax.TypeDecl
	info *types.DataInfo
	con  *types.Con
	// state says how far declareData is.
	state aliasState
}

type localEffect struct {
	decl *syntax.EffectDecl
	info *types.EffectInfo
	con  *types.Con
}

type localClass struct {
	decl    *syntax.ClassDecl
	info    *types.ClassInfo
	methods []*syntax.FuncDecl // per method, in method order
	scopes  []*tvScope         // each method's type variable scope
}

type localInstance struct {
	decl  *syntax.InstanceDecl
	info  *types.InstanceInfo
	class *types.ClassInfo
	shape *viewShape // of the type of an instance without a body
}

// topDef is a top-level function or constant, possibly native.
type topDef struct {
	name     string
	q        types.QName
	fn       *syntax.FuncDecl
	cn       *syntax.ConstDecl
	scheme   *types.Scheme
	tvs      *tvScope // the declaration's type variables, for local annotations
	native   bool
	exported bool
	isTest   bool
	isBench  bool
	span     diag.Span
	dicts    []*core.DictVar
}

func (d *topDef) nameSpan() diag.Span {
	if d.fn != nil {
		return d.fn.Name.Span()
	}
	return d.cn.Name.Span()
}

// registerValue adds a value to the module's namespace, reporting
// duplicates.
func (c *checker) registerValue(name string, ent *valueEnt, span diag.Span) {
	if prev := c.local.value(name); prev != nil {
		c.add(diag.Errorf(CodeDuplicateDefinition, span, "%s is defined twice", name).
			WithRelated(prev.span, "first definition"))
		return
	}
	ent.span = span
	c.local.values[name] = ent
}

func (c *checker) registerType(name string, ent *typeEnt, span diag.Span) bool {
	if prev := c.local.typ(name); prev != nil {
		d := diag.Errorf(CodeDuplicateDefinition, span, "the name %s is already declared as a %s", name, prev.what())
		if prev.span.IsValid() {
			d = d.WithRelated(prev.span, "first declaration")
		} else {
			d = d.WithNote("%s is a built-in type", name)
		}
		c.add(d.WithNote("types, effects and classes share one namespace"))
		return false
	}
	ent.span = span
	c.local.types[name] = ent
	return true
}

func (c *checker) typeParams(ps []*syntax.TypeParam) []*types.Var {
	vs := make([]*types.Var, len(ps))
	seen := map[string]diag.Span{}
	for i, p := range ps {
		if prev, dup := seen[p.Name]; dup {
			c.add(diag.Errorf(CodeDuplicateDefinition, p.Span(), "the type parameter %s is declared twice", p.Name).
				WithRelated(prev, "first declaration"))
		}
		seen[p.Name] = p.Span()
		vs[i] = &types.Var{Name: p.Name, Kind: c.kmeta()}
	}
	return vs
}

func paramKinds(vs []*types.Var) []types.Kind {
	ks := make([]types.Kind, len(vs))
	for i, v := range vs {
		ks[i] = v.Kind
	}
	return ks
}

// declare processes every declaration of the module (but no bodies) and
// builds the module interface.
func (c *checker) declare() {
	c.resolveImports()
	if bs, ok := types.Builtins[c.name]; ok {
		for _, d := range bs {
			c.local.types[d.Name.Name] = &typeEnt{q: d.Name, con: d.Con(), data: d}
			c.dataByQ[d.Name] = d
		}
	}

	// Register type-level declarations so they may refer to each other.
	for _, d := range c.mod.Decls {
		switch d := d.(type) {
		case *syntax.TypeDecl:
			q := c.q(d.Name.Text)
			if d.Kind == syntax.TypeVariants || d.Kind == syntax.TypeProduct {
				info := &types.DataInfo{Name: q, Params: c.typeParams(d.Params), Opaque: d.Opaque}
				ld := &localData{decl: d, info: info, con: &types.Con{Name: q, Kind: types.Arrow(types.KStar, paramKinds(info.Params)...)}}
				if c.registerType(d.Name.Text, &typeEnt{q: q, con: ld.con, data: info}, d.Name.Span()) {
					c.datas = append(c.datas, ld)
					c.dataByQ[q] = info
				}
				continue
			}
			la := &localAlias{decl: d, info: &types.AliasInfo{Name: q, Params: c.typeParams(d.Params)}}
			if c.registerType(d.Name.Text, &typeEnt{q: q, lalias: la}, d.Name.Span()) {
				c.aliases = append(c.aliases, la)
			}
		case *syntax.EffectDecl:
			info := &types.EffectInfo{Name: c.q(d.Name.Text), Params: c.typeParams(d.Params)}
			le := &localEffect{decl: d, info: info, con: &types.Con{Name: info.Name, Kind: types.Arrow(types.KEffect, paramKinds(info.Params)...)}}
			if c.registerType(d.Name.Text, &typeEnt{q: info.Name, con: le.con, effect: info}, d.Name.Span()) {
				c.effDecls = append(c.effDecls, le)
				c.effectByQ[info.Name] = info
			}
		case *syntax.ClassDecl:
			info := &types.ClassInfo{Name: c.q(d.Name.Text), Param: &types.Var{Name: d.Param.Name, Kind: c.kmeta()}}
			lc := &localClass{decl: d, info: info}
			if c.registerType(d.Name.Text, &typeEnt{q: info.Name, class: info}, d.Name.Span()) {
				c.classes = append(c.classes, lc)
				c.classByQ[info.Name] = info
			}
		}
	}

	// Bodies of type-level declarations.
	for _, la := range c.aliases {
		c.aliasInfo(&typeEnt{lalias: la})
	}
	for _, ld := range c.datas {
		c.declareData(ld)
	}
	for _, le := range c.effDecls {
		c.declareEffect(le)
	}
	for _, lc := range c.classes {
		c.declareClass(lc)
	}
	c.defaultDeclKinds()
	c.datasDone = true
	c.checkEachPlaces()

	for _, d := range c.mod.Decls {
		if d, ok := d.(*syntax.InstanceDecl); ok {
			c.declareInstance(d)
		}
	}
	for _, li := range c.insts {
		if li.decl.Derived {
			c.declareDerived(li)
		}
	}
	c.checkFinite()
	c.declareValues()
	c.checkSharedNames()
	c.checkVisibleMentions()
	c.buildInterface()
}

func (c *checker) declareData(ld *localData) {
	if ld.state != aliasTodo {
		return // Each asked for its fields before
	}
	ld.state = aliasBusy
	defer func() { ld.state = aliasDone }()
	sc := newTV(nil, false)
	for _, p := range ld.info.Params {
		sc.add(p)
	}
	outside := map[string]*syntax.Variant{} // by the names derived instances see
	for i, v := range ld.decl.Variants {
		ci := &types.CtorInfo{Name: v.Name.Text, Tag: i}
		shown, at := v.Name.Text, v.Name.Span()
		if v.External != nil {
			ci.External = &v.External.Value
			shown, at = v.External.Value, v.External.Span()
		}
		// Two variants with one name of their own are reported below.
		if other := outside[shown]; other != nil && (v.External != nil || other.External != nil) {
			prev := other.Name.Span()
			if other.External != nil {
				prev = other.External.Span()
			}
			c.add(diag.Errorf(CodeDuplicateField, at, "two variants of %s have the external name %q", ld.info.Name.Name, shown).
				WithRelated(prev, "the other variant").
				WithNote("a variant without an external name uses its own name"))
		}
		outside[shown] = v
		c.declareFields(ci, v, sc)
		ld.info.Ctors = append(ld.info.Ctors, ci)
		c.registerValue(v.Name.Text, &valueEnt{kind: valCtor, q: ld.info.Name, data: ld.info, ctor: ci}, v.Name.Span())
	}
}

// declareFields converts the fields of a variant: all named, or a single
// unnamed one (the parser guarantees it).
func (c *checker) declareFields(ci *types.CtorInfo, v *syntax.Variant, sc *tvScope) {
	seen := map[string]diag.Span{}     // field names
	external := map[string]diag.Span{} // the names derived instances see
	hasExternal := false
	named := slices.ContainsFunc(v.Fields, func(f *syntax.FieldType) bool { return f.Name != nil })
	for _, f := range v.Fields {
		t := c.convType(f.Type, sc, types.KStar)
		if f.Name == nil && named {
			continue // both kinds are only there after a syntax error
		}
		if f.Name == nil {
			ci.Fields = append(ci.Fields, t)
			continue
		}
		name := f.Name.Text
		if prev, dup := seen[name]; dup {
			c.add(diag.Errorf(CodeDuplicateField, f.Name.Span(), "the field %s appears twice in %s", name, v.Name.Text).
				WithRelated(prev, "first occurrence"))
			continue
		}
		seen[name] = f.Name.Span()
		ext, shown, at := "", name, f.Name.Span()
		if f.External != nil {
			ext, shown, at = f.External.Value, f.External.Value, f.External.Span()
			hasExternal = true
		}
		if prev, dup := external[shown]; dup {
			c.add(diag.Errorf(CodeDuplicateField, at, "two fields of %s have the external name %q", v.Name.Text, shown).
				WithRelated(prev, "the other field").
				WithNote("a field without an external name uses its own name"))
		}
		external[shown] = at
		ci.Fields = append(ci.Fields, t)
		ci.FieldNames = append(ci.FieldNames, name)
		ci.Externals = append(ci.Externals, ext)
	}
	if !hasExternal {
		ci.Externals = nil
	}
}

// checkSharedNames reports an operation or method and a function that
// would be reached by the same name, because the effect or class has the
// module's name (SPEC.md section 3).
func (c *checker) checkSharedNames() {
	last := c.name[strings.LastIndexByte(c.name, '.')+1:]
	t := c.local.typ(last)
	if t == nil {
		return
	}
	for _, td := range c.defs {
		if t.member(td.name) == nil {
			continue
		}
		c.add(diag.Errorf(CodeDuplicateDefinition, td.nameSpan(), "%s.%s would mean both this and a member of the %s %s", last, td.name, t.what(), last).
			WithRelated(t.span, "the %s", t.what()).
			WithNote("a module may share its name with an effect or class, but not a name inside it"))
	}
}

func (c *checker) declareEffect(le *localEffect) {
	sc := newTV(nil, false)
	for _, p := range le.info.Params {
		sc.add(p)
	}
	seen := map[string]diag.Span{}
	for _, od := range le.decl.Ops {
		osc := newTV(sc, true)
		op := &types.OpInfo{Name: od.Name.Text}
		if od.Reqs != nil {
			c.errorf(CodeBadRequirement, od.Reqs.Span(), "an effect operation has no requirements: performing %s adds %s itself", od.Name.Text, le.decl.Name.Text)
		}
		for _, p := range od.Params {
			op.Params = append(op.Params, c.convType(p.Type, osc, types.KStar))
		}
		op.Result = c.convResult(od.Result, osc)
		if od.Body != nil {
			c.errorf(CodeTypeMismatch, od.Body.Span(), "an effect operation has no body; its handler gives the behaviour")
		}
		op.Vars = osc.order
		if prev, dup := seen[op.Name]; dup {
			c.add(diag.Errorf(CodeDuplicateDefinition, od.Name.Span(), "the operation %s is declared twice", op.Name).
				WithRelated(prev, "first declaration"))
			continue
		}
		seen[op.Name] = od.Name.Span()
		op.Index = len(le.info.Ops)
		le.info.Ops = append(le.info.Ops, op)
	}
}

// funcType converts the type of a function declaration: requirements,
// parameters and result. It returns the function type and the class
// constraints of the requirements.
func (c *checker) funcType(reqsNode *syntax.Requirements, params []*syntax.Param, result syntax.Type, sc *tvScope) (*types.Func, []types.Constraint, []diag.Span) {
	rq := c.convReqs(reqsNode, sc)
	f := &types.Func{Params: make([]types.Type, len(params))}
	for i, p := range params {
		f.Params[i] = c.convType(p.Type, sc, types.KStar)
	}
	f.Result = c.convResult(result, sc)
	f.Effects = &types.EffectRow{Labels: rq.labels, Tail: rq.row}
	if rq.hasErr {
		f.Effects.Tail = types.ErrorType
	}
	return f, rq.cons, rq.consAt
}

func (c *checker) declareClass(lc *localClass) {
	info := lc.info
	sc := newTV(nil, false)
	sc.add(info.Param)
	if lc.decl.Reqs != nil {
		rq := c.convReqs(lc.decl.Reqs, sc)
		if len(rq.labels) > 0 || rq.row != nil {
			c.errorf(CodeBadRequirement, lc.decl.Reqs.Span(), "the requirements of a class are its superclasses; effects and row variables are not allowed here")
		}
		for i, k := range rq.cons {
			if v, isVar := k.Type.(*types.Var); !isVar || v != info.Param {
				c.errorf(CodeBadRequirement, rq.consAt[i], "a superclass must be applied to the class parameter %s", info.Param.Name)
				continue
			}
			info.Supers = append(info.Supers, k)
		}
	}
	seen := map[string]diag.Span{}
	for _, md := range lc.decl.Methods {
		if prev, dup := seen[md.Name.Text]; dup {
			c.add(diag.Errorf(CodeDuplicateDefinition, md.Name.Span(), "the method %s is declared twice", md.Name.Text).
				WithRelated(prev, "first declaration"))
			continue
		}
		seen[md.Name.Text] = md.Name.Span()
		msc := newTV(sc, true)
		f, own, ownAt := c.funcType(md.Reqs, md.Params, md.Result, msc)
		var cs []types.Constraint
		for i, k := range own {
			if v, isVar := k.Type.(*types.Var); isVar && v == info.Param {
				c.errorf(CodeBadRequirement, ownAt[i], "a method's own requirements cannot constrain the class parameter %s; use a superclass", info.Param.Name)
				continue
			}
			cs = append(cs, k)
		}
		types.SortConstraints(cs)
		m := &types.MethodInfo{Name: md.Name.Text, Index: len(info.Methods),
			Scheme: &types.Scheme{Vars: msc.order, Constraints: cs, Type: f}, HasDefault: md.Body != nil}
		info.Methods = append(info.Methods, m)
		lc.methods = append(lc.methods, md)
		lc.scopes = append(lc.scopes, msc)
	}
}

// defaultDeclKinds solves the remaining kind metas of the module's
// type-level declarations to Type and cleans every kind they mention.
func (c *checker) defaultDeclKinds() {
	for _, la := range c.aliases {
		defaultVars(la.info.Params)
		if la.info.Type != nil {
			cleanKinds(la.info.Type)
		}
	}
	for _, ld := range c.datas {
		defaultVars(ld.info.Params)
		ld.con.Kind = ld.info.Kind()
	}
	for _, le := range c.effDecls {
		defaultVars(le.info.Params)
		le.con.Kind = types.Arrow(types.KEffect, paramKinds(le.info.Params)...)
	}
	for _, lc := range c.classes {
		lc.info.Param.Kind = types.DefaultKind(lc.info.Param.Kind)
	}
	for _, ld := range c.datas {
		for _, ct := range ld.info.Ctors {
			for _, f := range ct.Fields {
				cleanKinds(f)
			}
		}
	}
	for _, le := range c.effDecls {
		for _, op := range le.info.Ops {
			defaultVars(op.Vars)
			for _, p := range op.Params {
				cleanKinds(p)
			}
			cleanKinds(op.Result)
		}
	}
	for _, lc := range c.classes {
		for _, s := range lc.info.Supers {
			cleanKinds(s.Type)
		}
		for _, m := range lc.info.Methods {
			defaultVars(m.Scheme.Vars)
			cleanKinds(m.Scheme.Type)
			for _, k := range m.Scheme.Constraints {
				cleanKinds(k.Type)
			}
		}
	}
}

func defaultVars(vs []*types.Var) {
	for _, v := range vs {
		if v.Kind == nil || types.HasKindMeta(v.Kind) {
			v.Kind = types.DefaultKind(v.Kind)
		}
	}
}

// cleanKinds replaces kinds that still mention kind metas, in place, on
// the variables and constructors of t. Constructors and variables of other
// modules never have kind metas and are not written to.
func cleanKinds(t types.Type) {
	switch t := t.(type) {
	case *types.Con:
		if types.HasKindMeta(t.Kind) {
			t.Kind = types.DefaultKind(t.Kind)
		}
	case *types.Var:
		if t.Kind == nil || types.HasKindMeta(t.Kind) {
			t.Kind = types.DefaultKind(t.Kind)
		}
	case *types.Meta:
		if t.Ref != nil {
			cleanKinds(t.Ref)
		}
	case *types.App:
		cleanKinds(t.Fun)
		cleanKinds(t.Arg)
	case *types.Each:
		cleanKinds(t.Fun)
		cleanKinds(t.Of)
	case *types.Func:
		for _, p := range t.Params {
			cleanKinds(p)
		}
		cleanKinds(t.Result)
		if t.Effects != nil {
			cleanKinds(t.Effects)
		}
	case *types.Tuple:
		for _, e := range t.Elems {
			cleanKinds(e)
		}
	case *types.Record:
		for _, f := range t.Fields {
			cleanKinds(f.Type)
		}
	case *types.EffectRow:
		if t == nil {
			return
		}
		for _, l := range t.Labels {
			cleanKinds(l)
		}
		if t.Tail != nil {
			cleanKinds(t.Tail)
		}
	}
}

func (c *checker) declareInstance(d *syntax.InstanceDecl) {
	class, ok := c.lookupClass(d.Class)
	if !ok {
		return
	}
	sc := newTV(nil, true)
	head := c.convType(d.Type, sc, class.Param.Kind)
	defaultVars(sc.order)
	cleanKinds(head)
	if types.IsError(head) {
		return
	}
	if _, isRec := types.Resolve(head).(*types.Record); isRec {
		c.add(diag.Errorf(CodeInstanceOnRecord, d.Type.Span(), "instances cannot be declared for the record type %s", c.printer().Type(head)).
			WithNote("anonymous records are structural; declare a type for it, as in `type User(String id, String name)`"))
		return
	}
	hq, ok := types.HeadName(head)
	h, _ := types.Spine(head)
	args := types.HeadArgs(head)
	if !ok {
		c.errorf(CodeBadInstanceHead, d.Type.Span(), "an instance must be for a type constructor, not %s", c.printer().Type(head))
		return
	}
	seen := map[*types.Var]bool{}
	for _, a := range args {
		v, isVar := a.(*types.Var)
		if !isVar || seen[v] {
			if _, isFunc := h.(*types.Func); isFunc {
				c.errorf(CodeBadInstanceHead, d.Type.Span(), "the parameters and result of the instance head %s must be distinct type variables",
					c.printer().Type(head))
			} else {
				c.errorf(CodeBadInstanceHead, d.Type.Span(), "the instance head %s must apply %s to distinct type variables",
					c.printer().Type(head), c.qualify(hq))
			}
			return
		}
		seen[v] = true
	}
	sc.allowNew = false
	var ctx []types.Constraint
	if d.Reqs != nil {
		rq := c.convReqs(d.Reqs, sc)
		if len(rq.labels) > 0 || rq.row != nil {
			c.errorf(CodeBadRequirement, d.Reqs.Span(), "the requirements of an instance are its context: class constraints only")
		}
		for i, k := range rq.cons {
			if _, isVar := k.Type.(*types.Var); !isVar {
				if _, args := types.Spine(k.Type); len(args) == 0 {
					c.errorf(CodeBadInstanceHead, rq.consAt[i], "an instance context constrains the instance's type variables")
					continue
				}
			}
			ctx = append(ctx, k)
		}
	}
	types.SortConstraints(ctx)
	info := &types.InstanceInfo{
		ID:     types.InstanceID{Class: class.Name, Head: hq},
		Module: c.name, Vars: sc.order, Type: head, Context: ctx,
	}
	li := &localInstance{decl: d, info: info, class: class}
	if prev := c.instance(info.ID); prev != nil {
		dg := diag.Errorf(CodeDuplicateInstance, d.Type.Span(), "there is already an instance %s<%s>",
			c.qualify(class.Name), c.qualify(hq))
		if prev.local != nil {
			dg = dg.WithRelated(prev.local.decl.Type.Span(), "the other instance")
		} else {
			dg = dg.WithNote("the other instance is declared in module %s", prev.info.Module)
		}
		c.add(dg.WithNote("there can be at most one instance per class and type constructor"))
		return
	}
	if c.servedBy(class.Name, head) != nil {
		c.add(diag.Errorf(CodeDuplicateInstance, d.Type.Span(), "there is already an instance %s<%s>",
			c.qualify(class.Name), c.show(head)[0]).
			WithNote("a Go number type has arithmetic, comparison and literals of its own"))
		return
	}
	headModule := hq.Module
	switch h.(type) {
	case *types.Tuple, *types.Func:
		headModule = types.PreludeModule
	}
	if class.Name.Module != c.name && headModule != c.name && !isGoOpaque(head) {
		c.add(diag.Errorf(CodeOrphanInstance, d.Type.Span(), "orphan instance: %s<%s> must be declared in module %s or in module %s",
			c.qualify(class.Name), c.qualify(hq), class.Name.Module, headModule).
			WithNote("an instance lives with its class or with its type, so that it is always visible; a type of your own around this one can have it: type Cents(Int)"))
		return
	}
	c.instances[info.ID] = &instEnt{info: info, local: li}
	c.insts = append(c.insts, li)
}

// declareValues converts the types of top-level functions and constants.
func (c *checker) declareValues() {
	for _, d := range c.mod.Decls {
		var td *topDef
		switch d := d.(type) {
		case *syntax.FuncDecl:
			td = &topDef{name: d.Name.Text, fn: d, exported: !syntax.IsPrivateName(d.Name.Text), span: d.Span()}
			sc := newTV(nil, true)
			f, cs, _ := c.funcType(d.Reqs, d.Params, d.Result, sc)
			defaultVars(sc.order)
			cleanKinds(f)
			for _, k := range cs {
				cleanKinds(k.Type)
			}
			types.SortConstraints(cs)
			td.scheme = &types.Scheme{Vars: sc.order, Constraints: cs, Type: f}
			sc.allowNew = false
			td.tvs = sc
			if d.Body == nil {
				td.native = true
			}
		case *syntax.ConstDecl:
			td = &topDef{name: d.Name.Text, cn: d, exported: !syntax.IsPrivateName(d.Name.Text), span: d.Span()}
			sc := newTV(nil, true)
			t := c.convType(d.Type, sc, types.KStar)
			defaultVars(sc.order)
			cleanKinds(t)
			td.scheme = &types.Scheme{Vars: sc.order, Type: t}
			sc.allowNew = false
			td.tvs = sc
			if d.Value == nil {
				td.native = true
			}
		default:
			continue
		}
		td.q = c.q(td.name)
		if td.native {
			if !c.cfg.Std {
				c.add(diag.Errorf(CodeMissingDefinition, td.nameSpan(), "%s has no body", td.name).
					WithNote("a function has its body in braces, Int next(Int n) { n + 1 }, and a constant its value after =; only the standard library declares natives, which have none"))
			} else if len(td.scheme.Constraints) > 0 {
				c.errorf(CodeBadNative, td.nameSpan(), "the native %s cannot have class constraints", td.name)
			}
		}
		if td.fn != nil {
			c.classifyTest(td)
		}
		if td.name == "main" && c.cfg.Entry && !c.cfg.Std {
			c.checkMain(td)
		}
		c.defs = append(c.defs, td)
		c.defByName[td.name] = td
		c.registerValue(td.name, &valueEnt{kind: valGlobal, q: td.q, def: td}, td.nameSpan())
	}
}

func isEffect(l types.Type, q types.QName) bool {
	h, _ := types.Spine(l)
	con, ok := h.(*types.Con)
	return ok && con.Name == q
}

// classifyTest marks a function with no parameters that requires Test as a
// test, or Bench as a benchmark, and checks the restrictions on both.
func (c *checker) classifyTest(td *topDef) {
	f := td.scheme.Type.(*types.Func)
	var own types.QName
	kind := ""
	for _, l := range f.Effects.Labels {
		switch {
		case isEffect(l, types.TestEffect):
			own, kind = types.TestEffect, "test"
		case isEffect(l, types.BenchEffect) && kind == "":
			own, kind = types.BenchEffect, "benchmark"
		}
	}
	if kind == "" || len(f.Params) > 0 {
		return
	}
	td.isTest, td.isBench = own == types.TestEffect, own == types.BenchEffect
	span := td.fn.Name.Span()
	if td.fn.Reqs != nil {
		span = td.fn.Reqs.Span()
	}
	for _, l := range f.Effects.Labels {
		if !isEffect(l, own) && !runtimeEffect(l) && !types.ContainsError(l) {
			c.add(diag.Errorf(CodeEffectfulTest, span, "the %s %s requires %s; a %s may require only %s, Go and Async",
				kind, td.name, c.printer().Type(l), kind, own.Name).
				WithNote("handle the effect inside the %s, for example with try or runState", kind))
		}
	}
	if f.Effects.Tail != nil && !types.IsError(f.Effects.Tail) {
		c.errorf(CodeEffectfulTest, span, "the %s %s cannot have a row variable: the runner supplies only %s, Go and Async", kind, td.name, own.Name)
	}
	if len(td.scheme.Constraints) > 0 {
		c.errorf(CodeEffectfulTest, span, "the %s %s cannot have class constraints: the runner has no dictionaries to pass", kind, td.name)
	}
	if td.fn.Result != nil && !types.ContainsError(f.Result) {
		cut := diag.Span{File: span.File, Start: td.fn.Result.Span().Start, End: td.fn.Name.Span().Start}
		d := diag.Errorf(CodeBadTestBody, td.fn.Result.Span(), "the %s %s must return nothing, not %s", kind, td.name, c.printer().Type(f.Result))
		if body := td.fn.Body; body != nil && body.Result != nil && own == types.TestEffect && types.Equal(f.Result, types.Bool) {
			at := body.Result.Span()
			d = d.WithNote("a test says what it expects: Test.assert(condition), or Test.assertEqual(expected, actual), which also shows both").
				WithFix("assert the result", diag.TextEdit{Span: cut}, c.insert(at.Start, "Test.assert("), c.insert(at.End, ")"))
		} else {
			d = d.WithFix("remove the result type", diag.TextEdit{Span: cut, NewText: ""})
		}
		c.add(d)
	}
}

// runtimeEffect reports whether l is one of the effects the runtime
// supplies to main and to tests.
func runtimeEffect(l types.Type) bool {
	return isEffect(l, types.GoEffect) || isEffect(l, types.AsyncEffect)
}

// checkMain checks the entry point: no parameters, no result, and no
// requirements but Go and Async (SPEC.md section 3).
func (c *checker) checkMain(td *topDef) {
	if types.ContainsError(td.scheme.Type) {
		return
	}
	f, ok := td.scheme.Type.(*types.Func)
	ok = ok && td.fn != nil && len(td.scheme.Vars) == 0 && len(td.scheme.Constraints) == 0 &&
		len(f.Params) == 0 && types.Equal(f.Result, types.Unit) && f.Effects.Tail == nil
	if ok {
		for _, l := range f.Effects.Labels {
			ok = ok && runtimeEffect(l)
		}
	}
	if !ok {
		c.add(diag.Errorf(CodeBadMain, td.nameSpan(), "main must be declared as `main[Go, Async]()`, not with the type %s",
			c.printer().Scheme(td.scheme)).
			WithNote("main is the program's entry point: it takes no parameters, returns nothing and may require Go, Async, both or neither"))
	}
}

func (c *checker) buildInterface() {
	i := &iface.Interface{Module: c.name, Reexports: c.reexports}
	if bs, ok := types.Builtins[c.name]; ok {
		i.Data = append(i.Data, bs...)
	}
	for _, la := range c.aliases {
		if !syntax.IsPrivateName(la.info.Name.Name) && la.info.Type != nil {
			i.Aliases = append(i.Aliases, la.info)
		}
	}
	data, effects, classes := c.interfaceTypes()
	i.Data = append(i.Data, data...)
	i.Effects, i.Classes = effects, classes
	for _, li := range c.insts {
		i.Instances = append(i.Instances, li.info)
	}
	for _, td := range c.defs {
		if td.exported && td.scheme != nil {
			i.Values = append(i.Values, &iface.Value{Name: td.name, Scheme: td.scheme})
		}
	}
	for _, r := range i.Reexports {
		if ent := c.local.typ(r.Name); ent != nil {
			c.reexportClash(r, ent.span)
		} else if ent := c.local.value(r.Name); ent != nil {
			c.reexportClash(r, ent.span)
		}
	}
	i.Sort()
	c.iface = i
}

func (c *checker) reexportClash(r iface.Reexport, own diag.Span) {
	for _, info := range c.imports {
		for _, n := range info.imp.Names {
			if info.imp.Export && n.Text == r.Name {
				c.add(diag.Errorf(CodeDuplicateDefinition, n.Span(), "%s is re-exported and declared in this module", r.Name).
					WithRelated(own, "the declaration"))
				return
			}
		}
	}
}

// interfaceTypes returns the declared types, effects and classes an importer
// needs: the visible ones, the private ones that the fields of an opaque
// type lead to, which only serve to compute layouts, and the private classes
// that instances require, which are solved where the instance is used.
func (c *checker) interfaceTypes() (data []*types.DataInfo, effects []*types.EffectInfo, classes []*types.ClassInfo) {
	seen := map[types.QName]bool{}
	var typ func(types.Type)
	var addData func(*types.DataInfo)
	var addEffect func(*types.EffectInfo)
	addData = func(d *types.DataInfo) {
		if seen[d.Name] {
			return
		}
		seen[d.Name] = true
		data = append(data, d)
		for _, ct := range d.Ctors {
			for _, f := range ct.Fields {
				typ(f)
			}
		}
	}
	addEffect = func(e *types.EffectInfo) {
		if seen[e.Name] {
			return
		}
		seen[e.Name] = true
		effects = append(effects, e)
		for _, op := range e.Ops {
			for _, p := range op.Params {
				typ(p)
			}
			typ(op.Result)
		}
	}
	typ = func(t types.Type) {
		eachCon(t, func(con *types.Con) {
			if con.Name.Module != c.name {
				return
			}
			if d := c.dataOf(con.Name); d != nil && !d.Builtin {
				addData(d)
			}
			if e := c.effectOf(con.Name); e != nil {
				addEffect(e)
			}
		})
	}
	var addClass func(*types.ClassInfo)
	reqs := func(ks []types.Constraint) {
		for _, k := range ks {
			typ(k.Type)
			if cl := c.classByName(k.Class); cl != nil && k.Class.Module == c.name {
				addClass(cl)
			}
		}
	}
	addClass = func(cl *types.ClassInfo) {
		if seen[cl.Name] {
			return
		}
		seen[cl.Name] = true
		classes = append(classes, cl)
		reqs(cl.Supers)
		for _, m := range cl.Methods {
			reqs(m.Scheme.Constraints)
			typ(m.Scheme.Type)
		}
	}
	for _, lc := range c.classes {
		if !syntax.IsPrivateName(lc.info.Name.Name) {
			addClass(lc.info)
		}
	}
	for _, li := range c.insts {
		reqs(li.info.Context)
	}
	for _, ld := range c.datas {
		if !syntax.IsPrivateName(ld.info.Name.Name) {
			addData(ld.info)
		}
	}
	for _, le := range c.effDecls {
		if !syntax.IsPrivateName(le.info.Name.Name) {
			addEffect(le.info)
		}
	}
	return data, effects, classes
}

// eachCon calls f on every type constructor in t.
func eachCon(t types.Type, f func(*types.Con)) {
	switch t := types.Resolve(t).(type) {
	case *types.Con:
		f(t)
	case *types.App:
		eachCon(t.Fun, f)
		eachCon(t.Arg, f)
	case *types.Each:
		eachCon(t.Fun, f)
		eachCon(t.Of, f)
	case *types.Func:
		for _, p := range t.Params {
			eachCon(p, f)
		}
		eachCon(t.Result, f)
		if t.Effects != nil {
			eachCon(t.Effects, f)
		}
	case *types.Tuple:
		for _, e := range t.Elems {
			eachCon(e, f)
		}
	case *types.Record:
		if t.Hidden != nil {
			eachCon(t.Hidden.Of, f)
		}
		for _, fd := range t.Fields {
			eachCon(fd.Type, f)
		}
	case *types.EffectRow:
		if t == nil {
			return
		}
		for _, l := range t.Labels {
			eachCon(l, f)
		}
		if t.Tail != nil {
			eachCon(t.Tail, f)
		}
	}
}
