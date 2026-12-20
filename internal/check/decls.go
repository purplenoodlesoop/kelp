package check

import (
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

// localAlias is a type alias or a record type declaration.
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
	if prev, dup := c.local.values[name]; dup {
		c.add(diag.Errorf(CodeDuplicateDefinition, span, "%s is defined twice", name).
			WithRelated(prev.span, "first definition"))
		return
	}
	ent.span = span
	c.local.values[name] = ent
}

func (c *checker) registerType(name string, ent *typeEnt, span diag.Span) bool {
	if prev, dup := c.local.types[name]; dup {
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
			if d.Kind == syntax.TypeVariants {
				info := &types.DataInfo{Name: q, Params: c.typeParams(d.Params)}
				ld := &localData{decl: d, info: info, con: &types.Con{Name: q, Kind: types.Arrow(types.KStar, paramKinds(info.Params)...)}}
				if c.registerType(d.Name.Text, &typeEnt{q: q, con: ld.con, data: info}, d.Name.Span()) {
					c.datas = append(c.datas, ld)
					c.dataByQ[q] = info
				}
				continue
			}
			la := &localAlias{decl: d, info: &types.AliasInfo{Name: q, Params: c.typeParams(d.Params), Record: d.Kind == syntax.TypeRecord}}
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

	for _, d := range c.mod.Decls {
		if d, ok := d.(*syntax.InstanceDecl); ok {
			c.declareInstance(d)
		}
	}
	c.declareValues()
	c.checkExportedMentions()
	c.buildInterface()
}

func (c *checker) declareData(ld *localData) {
	sc := newTV(nil, false)
	for _, p := range ld.info.Params {
		sc.add(p)
	}
	for i, v := range ld.decl.Variants {
		ci := &types.CtorInfo{Name: v.Name.Text, Tag: i}
		named := false
		for _, f := range v.Fields {
			ci.Fields = append(ci.Fields, c.convType(f.Type, sc, types.KStar))
			n := ""
			if f.Name != nil {
				n, named = f.Name.Text, true
			}
			ci.FieldNames = append(ci.FieldNames, n)
		}
		if !named {
			ci.FieldNames = nil
		}
		ld.info.Ctors = append(ld.info.Ctors, ci)
		c.registerValue(v.Name.Text, &valueEnt{kind: valCtor, q: ld.info.Name, data: ld.info, ctor: ci}, v.Name.Span())
	}
}

func (c *checker) declareEffect(le *localEffect) {
	sc := newTV(nil, false)
	for _, p := range le.info.Params {
		sc.add(p)
	}
	for i, od := range le.decl.Ops {
		osc := newTV(sc, true)
		op := &types.OpInfo{Name: od.Name.Text, Index: i}
		if od.Reqs != nil {
			c.errorf(CodeBadRequirement, od.Reqs.Span(), "an effect operation has no requirements: performing %s adds %s itself", od.Name.Text, le.decl.Name.Text)
		}
		for _, p := range od.Params {
			op.Params = append(op.Params, c.convType(p.Type, osc, types.KStar))
		}
		op.Result = c.convType(od.Result, osc, types.KStar)
		if od.Body != nil {
			c.errorf(CodeTypeMismatch, od.Body.Span(), "an effect operation has no body; its handler gives the behaviour")
		}
		op.Vars = osc.order
		le.info.Ops = append(le.info.Ops, op)
		c.registerValue(od.Name.Text, &valueEnt{kind: valOp, q: le.info.Name, effect: le.info, op: op}, od.Name.Span())
	}
}

// funcType converts the type of a function declaration: requirements,
// parameters and result, with implicit effect polymorphism for
// function-typed parameters written without braces
// (doc/architecture.md, "Implicit effect polymorphism"). It returns the
// function type and the class constraints of the requirements.
func (c *checker) funcType(reqsNode *syntax.Requirements, params []*syntax.Param, result syntax.Type, sc *tvScope) (*types.Func, []types.Constraint, []diag.Span) {
	rq := c.convReqs(reqsNode, sc)
	tail := rq.row
	var hidden *types.Var
	implicit := make([]*syntax.FuncType, len(params))
	for i, p := range params {
		t := p.Type
		for {
			pt, ok := t.(*syntax.ParenType)
			if !ok {
				break
			}
			t = pt.Inner
		}
		if ft, ok := t.(*syntax.FuncType); ok && ft.Reqs == nil {
			implicit[i] = ft
			if tail == nil {
				hidden = &types.Var{Name: "e", Kind: types.KEffectRow, Implicit: true}
				tail = hidden
			}
		}
	}
	f := &types.Func{Params: make([]types.Type, len(params))}
	for i, p := range params {
		if ft := implicit[i]; ft != nil {
			ps := make([]types.Type, len(ft.Params))
			for j, pp := range ft.Params {
				ps[j] = c.convType(pp, sc, types.KStar)
			}
			f.Params[i] = &types.Func{Params: ps, Result: c.convType(ft.Result, sc, types.KStar), Effects: &types.EffectRow{Tail: tail}}
			continue
		}
		f.Params[i] = c.convType(p.Type, sc, types.KStar)
	}
	f.Result = c.convType(result, sc, types.KStar)
	f.Effects = &types.EffectRow{Labels: rq.labels, Tail: tail}
	if rq.hasErr {
		f.Effects.Tail = types.ErrorType
	}
	if hidden != nil {
		used := sc.names()
		for i := 0; ; i++ {
			n := types.VarName(types.KEffectRow, i)
			if !used[n] {
				hidden.Name = n
				break
			}
		}
		sc.add(hidden)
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
		c.registerValue(md.Name.Text, &valueEnt{kind: valMethod, q: info.Name, class: info, method: m}, md.Name.Span())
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
		if t.Tail != nil {
			cleanKinds(t.Tail)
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
			WithNote("record types are structural; wrap the record in a variant, as in `type User { User(String id, String name) }`"))
		return
	}
	hq, ok := types.HeadName(head)
	h, args := types.Spine(head)
	if !ok {
		c.errorf(CodeBadInstanceHead, d.Type.Span(), "an instance must be for a type constructor, not %s", c.printer().Type(head))
		return
	}
	if tu, isTuple := h.(*types.Tuple); isTuple {
		args = tu.Elems
	}
	seen := map[*types.Var]bool{}
	for _, a := range args {
		v, isVar := a.(*types.Var)
		if !isVar || seen[v] {
			c.errorf(CodeBadInstanceHead, d.Type.Span(), "the instance head %s must apply %s to distinct type variables",
				c.printer().Type(head), c.qualify(hq))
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
	if prev, dup := c.instances[info.ID]; dup {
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
	headModule := hq.Module
	if _, isTuple := h.(*types.Tuple); isTuple {
		headModule = types.PreludeModule
	}
	if class.Name.Module != c.name && headModule != c.name {
		c.add(diag.Errorf(CodeOrphanInstance, d.Type.Span(), "orphan instance: %s<%s> must be declared in module %s or in module %s",
			c.qualify(class.Name), c.qualify(hq), class.Name.Module, headModule).
			WithNote("an instance lives with its class or with its type, so that it is always visible"))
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
			td = &topDef{name: d.Name.Text, fn: d, exported: d.Export, span: d.Span()}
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
			td = &topDef{name: d.Name.Text, cn: d, exported: d.Export, span: d.Span()}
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
					WithNote("only the standard library may declare natives (declarations without a body)"))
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

// classifyTest marks a function with no parameters that requires Test as
// a test and checks the restrictions on tests.
func (c *checker) classifyTest(td *topDef) {
	f := td.scheme.Type.(*types.Func)
	hasTest := false
	for _, l := range f.Effects.Labels {
		if isEffect(l, types.TestEffect) {
			hasTest = true
		}
	}
	if !hasTest || len(f.Params) > 0 {
		return
	}
	td.isTest = true
	span := td.fn.Name.Span()
	if td.fn.Reqs != nil {
		span = td.fn.Reqs.Span()
	}
	for _, l := range f.Effects.Labels {
		if !isEffect(l, types.TestEffect) && !isEffect(l, types.GoEffect) && !types.ContainsError(l) {
			c.add(diag.Errorf(CodeEffectfulTest, span, "the test %s requires %s; a test may require only Test and Go", td.name, c.printer().Type(l)).
				WithNote("handle the effect inside the test, for example with try or runState"))
		}
	}
	if f.Effects.Tail != nil && !types.IsError(f.Effects.Tail) {
		c.errorf(CodeEffectfulTest, span, "the test %s cannot have a row variable: the test runner supplies only Test and Go", td.name)
	}
	if len(td.scheme.Constraints) > 0 {
		c.errorf(CodeEffectfulTest, span, "the test %s cannot have class constraints: the test runner has no dictionaries to pass", td.name)
	}
	if !types.Equal(f.Result, types.Unit) && !types.ContainsError(f.Result) {
		c.add(diag.Errorf(CodeBadTestBody, td.fn.Result.Span(), "the test %s must return Unit, not %s", td.name, c.printer().Type(f.Result)).
			WithFix("return Unit", diag.TextEdit{Span: td.fn.Result.Span(), NewText: "Unit"}))
	}
}

func mainType() types.Type {
	return &types.Func{Result: types.Unit, Effects: &types.EffectRow{Labels: []types.Type{
		&types.Con{Name: types.GoEffect, Kind: types.KEffect}}}}
}

func (c *checker) checkMain(td *topDef) {
	if types.ContainsError(td.scheme.Type) {
		return
	}
	if td.fn == nil || !td.exported || len(td.scheme.Vars) > 0 || len(td.scheme.Constraints) > 0 || !types.Equal(td.scheme.Type, mainType()) {
		c.add(diag.Errorf(CodeBadMain, td.nameSpan(), "main must be declared as `export { Go } main() -> Unit`, not %s",
			c.printer().Scheme(td.scheme)).
			WithNote("main is the program's entry point; it may perform Go and nothing else"))
	}
}

func (c *checker) buildInterface() {
	i := &iface.Interface{Module: c.name}
	if bs, ok := types.Builtins[c.name]; ok {
		i.Data = append(i.Data, bs...)
	}
	for _, la := range c.aliases {
		if la.decl.Export && la.info.Type != nil {
			i.Aliases = append(i.Aliases, la.info)
		}
	}
	for _, ld := range c.datas {
		if ld.decl.Export {
			i.Data = append(i.Data, ld.info)
		}
	}
	for _, le := range c.effDecls {
		if le.decl.Export {
			i.Effects = append(i.Effects, le.info)
		}
	}
	for _, lc := range c.classes {
		if lc.decl.Export {
			i.Classes = append(i.Classes, lc.info)
		}
	}
	for _, li := range c.insts {
		i.Instances = append(i.Instances, li.info)
	}
	for _, td := range c.defs {
		if td.exported && td.scheme != nil {
			i.Values = append(i.Values, &iface.Value{Name: td.name, Scheme: td.scheme})
		}
	}
	i.Sort()
	c.iface = i
}
