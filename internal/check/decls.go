package check

import (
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

type localAlias struct {
	decl  *syntax.TypeAliasDecl
	info  *types.AliasInfo
	kind  types.Kind
	state aliasState
}

type localData struct {
	decl *syntax.DataDecl
	info *types.DataInfo
	con  *types.Con
}

type localEffect struct {
	decl *syntax.EffectDecl
	info *types.EffectInfo
	con  *types.Con
}

type localClass struct {
	decl     *syntax.ClassDecl
	info     *types.ClassInfo
	defaults map[string]*syntax.DefDecl
	sigs     []*syntax.SigDecl // per method, in method order
}

type localInstance struct {
	decl  *syntax.InstanceDecl
	info  *types.InstanceInfo
	class *types.ClassInfo
}

// topDef is a top-level value: a definition with or without signature, or
// a native.
type topDef struct {
	name     string
	q        types.QName
	sig      *syntax.SigDecl
	def      *syntax.DefDecl
	scheme   *types.Scheme // declared, or inferred once its group is done
	native   bool
	exported bool
	span     diag.Span

	// Inference state for definitions without signature.
	mono    types.Type
	group   *defGroup
	checked bool
	dicts   []*dictParam // dictionary parameters, in scheme order
}

func (d *topDef) declSpan() diag.Span {
	if d.def != nil {
		return d.def.Name.Span()
	}
	return d.sig.Name.Span()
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
		d := diag.Errorf(CodeDuplicateDefinition, span, "the type %s is defined twice", name)
		if prev.span.IsValid() {
			d = d.WithRelated(prev.span, "first definition")
		} else {
			d = d.WithNote("%s is a built-in type", name)
		}
		c.add(d)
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
		case *syntax.TypeAliasDecl:
			la := &localAlias{decl: d, info: &types.AliasInfo{Name: c.q(d.Name.Text), Params: c.typeParams(d.Params)}}
			if c.registerType(d.Name.Text, &typeEnt{q: la.info.Name, lalias: la}, d.Name.Span()) {
				c.aliases = append(c.aliases, la)
			}
		case *syntax.DataDecl:
			info := &types.DataInfo{Name: c.q(d.Name.Text), Params: c.typeParams(d.Params)}
			ld := &localData{decl: d, info: info, con: &types.Con{Name: info.Name, Kind: types.Arrow(types.KStar, paramKinds(info.Params)...)}}
			if c.registerType(d.Name.Text, &typeEnt{q: info.Name, con: ld.con, data: info}, d.Name.Span()) {
				c.datas = append(c.datas, ld)
				c.dataByQ[info.Name] = info
			}
		case *syntax.EffectDecl:
			info := &types.EffectInfo{Name: c.q(d.Name.Text), Params: c.typeParams(d.Params)}
			le := &localEffect{decl: d, info: info, con: &types.Con{Name: info.Name, Kind: types.Arrow(types.KEffect, paramKinds(info.Params)...)}}
			if c.registerType(d.Name.Text, &typeEnt{q: info.Name, con: le.con, effect: info}, d.Name.Span()) {
				c.effects = append(c.effects, le)
				c.effectByQ[info.Name] = info
			}
		case *syntax.ClassDecl:
			info := &types.ClassInfo{Name: c.q(d.Name.Text), Param: &types.Var{Name: d.Param.Name, Kind: c.kmeta()}}
			lc := &localClass{decl: d, info: info, defaults: map[string]*syntax.DefDecl{}}
			if prev, dup := c.local.classes[d.Name.Text]; dup {
				c.add(diag.Errorf(CodeDuplicateDefinition, d.Name.Span(), "the class %s is defined twice", d.Name.Text).
					WithRelated(prev.span, "first definition"))
				continue
			}
			c.local.classes[d.Name.Text] = &classEnt{info: info, span: d.Name.Span()}
			c.classes = append(c.classes, lc)
			c.classByQ[info.Name] = info
		}
	}

	// Bodies of type-level declarations.
	for _, la := range c.aliases {
		c.aliasInfo(&typeEnt{lalias: la})
	}
	for _, ld := range c.datas {
		c.declareData(ld)
	}
	for _, le := range c.effects {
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
	c.buildInterface()
}

func (c *checker) declareData(ld *localData) {
	sc := newTV(nil, false)
	for _, p := range ld.info.Params {
		sc.add(p)
	}
	for i, ct := range ld.decl.Ctors {
		ci := &types.CtorInfo{Name: ct.Name.Text, Tag: i}
		for _, f := range ct.Fields {
			ci.Fields = append(ci.Fields, c.convType(f, sc, types.KStar))
		}
		ld.info.Ctors = append(ld.info.Ctors, ci)
		c.registerValue(ct.Name.Text, &valueEnt{kind: valCtor, q: ld.info.Name, data: ld.info, ctor: ci}, ct.Name.Span())
	}
}

func (c *checker) declareEffect(le *localEffect) {
	sc := newTV(nil, false)
	for _, p := range le.info.Params {
		sc.add(p)
	}
	for i, od := range le.decl.Ops {
		osc := newTV(sc, true)
		op := &types.OpInfo{Name: od.Name.Text, Index: i, Result: types.ErrorType}
		ft, ok := od.Type.(*syntax.FuncType)
		if !ok {
			c.errorf(CodeTypeMismatch, od.Type.Span(), "the operation %s must have a function type, as in `%s: (A) -> B`", od.Name.Text, od.Name.Text)
		} else {
			if ft.Effects != nil {
				c.errorf(CodeTypeMismatch, ft.Effects.Span(), "an operation type has no effect row: performing %s adds %s itself", od.Name.Text, le.decl.Name.Text)
			}
			for _, p := range ft.Params {
				op.Params = append(op.Params, c.convType(p, osc, types.KStar))
			}
			op.Result = c.convType(ft.Result, osc, types.KStar)
		}
		op.Vars = osc.order
		le.info.Ops = append(le.info.Ops, op)
		c.registerValue(od.Name.Text, &valueEnt{kind: valOp, q: le.info.Name, effect: le.info, op: op}, od.Name.Span())
	}
}

// convConstraint converts "Class<Type>" in scope sc.
func (c *checker) convConstraint(cn *syntax.Constraint, sc *tvScope) (types.Constraint, bool) {
	ce, ok := c.lookupClass(cn.Class)
	if !ok {
		return types.Constraint{}, false
	}
	t := c.convType(cn.Type, sc, ce.info.Param.Kind)
	if types.IsError(t) {
		return types.Constraint{}, false
	}
	return types.Constraint{Class: ce.info.Name, Type: t}, true
}

func (c *checker) declareClass(lc *localClass) {
	info := lc.info
	sc := newTV(nil, false)
	sc.add(info.Param)
	for _, s := range lc.decl.Supers {
		cn, ok := c.convConstraint(s, sc)
		if !ok {
			continue
		}
		if v, isVar := cn.Type.(*types.Var); !isVar || v != info.Param {
			c.errorf(CodeTypeMismatch, s.Type.Span(), "a superclass constraint must be on the class parameter %s", info.Param.Name)
			continue
		}
		info.Supers = append(info.Supers, cn)
	}
	for _, df := range lc.decl.Defaults {
		if _, dup := lc.defaults[df.Name.Text]; dup {
			c.errorf(CodeDuplicateDefinition, df.Name.Span(), "the default method %s is defined twice", df.Name.Text)
			continue
		}
		lc.defaults[df.Name.Text] = df
	}
	seen := map[string]diag.Span{}
	for _, sig := range lc.decl.Methods {
		if prev, dup := seen[sig.Name.Text]; dup {
			c.add(diag.Errorf(CodeDuplicateDefinition, sig.Name.Span(), "the method %s is declared twice", sig.Name.Text).
				WithRelated(prev, "first declaration"))
			continue
		}
		seen[sig.Name.Text] = sig.Name.Span()
		msc := newTV(sc, true)
		t := c.convType(sig.Type, msc, types.KStar)
		var own []types.Constraint
		for _, cn := range sig.Constraints {
			if k, ok := c.convConstraint(cn, msc); ok {
				if v, isVar := k.Type.(*types.Var); isVar && v == info.Param {
					c.errorf(CodeTypeMismatch, cn.Span(), "a method constraint may not be on the class parameter %s; use a superclass", info.Param.Name)
					continue
				}
				own = append(own, k)
			}
		}
		types.SortConstraints(own)
		_, hasDefault := lc.defaults[sig.Name.Text]
		m := &types.MethodInfo{Name: sig.Name.Text, Index: len(info.Methods),
			Scheme: &types.Scheme{Vars: msc.order, Constraints: own, Type: t}, HasDefault: hasDefault}
		info.Methods = append(info.Methods, m)
		lc.sigs = append(lc.sigs, sig)
		c.registerValue(sig.Name.Text, &valueEnt{kind: valMethod, q: info.Name, class: info, method: m}, sig.Name.Span())
	}
	for _, df := range lc.decl.Defaults {
		if _, ok := seen[df.Name.Text]; !ok {
			c.errorf(CodeUnknownMethod, df.Name.Span(), "the class %s has no method %s to give a default for", info.Name.Name, df.Name.Text)
		}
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
	for _, le := range c.effects {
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
	for _, le := range c.effects {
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
	ce, ok := c.lookupClass(d.Class)
	if !ok {
		return
	}
	class := ce.info
	sc := newTV(nil, true)
	head := c.convType(d.Type, sc, class.Param.Kind)
	defaultVars(sc.order)
	cleanKinds(head)
	if types.IsError(head) {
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
	for _, cn := range d.Context {
		k, ok := c.convConstraint(cn, sc)
		if !ok {
			continue
		}
		if _, isVar := k.Type.(*types.Var); !isVar {
			if _, args := types.Spine(k.Type); len(args) == 0 {
				c.errorf(CodeBadInstanceHead, cn.Span(), "an instance context constrains the instance's type variables")
				continue
			}
		}
		ctx = append(ctx, k)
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

// declareValues pairs signatures with definitions and converts signatures
// to schemes.
func (c *checker) declareValues() {
	type sigAt struct {
		sig *syntax.SigDecl
		idx int
	}
	sigs := map[string]sigAt{}
	defs := map[string]*syntax.DefDecl{}
	var order []string
	for i, d := range c.mod.Decls {
		switch d := d.(type) {
		case *syntax.SigDecl:
			if prev, dup := sigs[d.Name.Text]; dup {
				c.add(diag.Errorf(CodeDuplicateDefinition, d.Name.Span(), "%s has two signatures", d.Name.Text).
					WithRelated(prev.sig.Name.Span(), "first signature"))
				continue
			}
			sigs[d.Name.Text] = sigAt{d, i}
			if defs[d.Name.Text] == nil {
				order = append(order, d.Name.Text)
			}
		case *syntax.DefDecl:
			if prev, dup := defs[d.Name.Text]; dup {
				c.add(diag.Errorf(CodeDuplicateDefinition, d.Name.Span(), "%s is defined twice", d.Name.Text).
					WithRelated(prev.Name.Span(), "first definition"))
				continue
			}
			defs[d.Name.Text] = d
			if _, ok := sigs[d.Name.Text]; !ok {
				order = append(order, d.Name.Text)
			}
		}
	}
	for _, name := range order {
		sa, hasSig := sigs[name]
		def := defs[name]
		td := &topDef{name: name, q: c.q(name), sig: sa.sig, def: def}
		if hasSig {
			td.span = sa.sig.Span()
			td.exported = sa.sig.Export
			td.scheme = c.sigScheme(sa.sig)
		} else {
			td.span = def.Span()
		}
		if def != nil && def.Export {
			d := diag.Errorf(CodeExportWithoutSignature, def.Name.Span(), "`export` belongs on the signature of %s, not on its definition", name)
			del := diag.TextEdit{Span: diag.Span{File: def.Span().File, Start: def.Span().Start, End: def.Name.Span().Start}}
			if hasSig {
				edits := []diag.TextEdit{del}
				if !sa.sig.Export {
					edits = append(edits, diag.TextEdit{Span: diag.Span{File: sa.sig.Span().File, Start: sa.sig.Span().Start, End: sa.sig.Span().Start}, NewText: "export "})
				}
				d = d.WithFix("move `export` to the signature", edits...)
			} else {
				d = d.WithNote("exported values need a type signature: write `export %s: <type>` before the definition", name)
			}
			c.add(d)
			td.exported = true
		}
		if def == nil {
			if c.cfg.Std {
				td.native = true
				if len(td.scheme.Constraints) > 0 {
					c.errorf(CodeBadNative, sa.sig.Span(), "the native %s cannot have class constraints", name)
				}
			} else {
				c.add(diag.Errorf(CodeMissingDefinition, sa.sig.Name.Span(), "the signature of %s has no definition", name).
					WithNote("write the definition right after the signature: `%s(...) = ...`", name))
			}
		} else if hasSig {
			if sa.idx+1 >= len(c.mod.Decls) || c.mod.Decls[sa.idx+1] != syntax.Decl(def) {
				c.add(diag.Errorf(CodeMisplacedSignature, sa.sig.Name.Span(), "the signature of %s is not followed by its definition", name).
					WithRelated(def.Name.Span(), "the definition"))
			}
		}
		if name == "main" && !c.cfg.Std {
			c.checkMainSig(td)
		}
		c.defs = append(c.defs, td)
		c.defByName[name] = td
		c.registerValue(name, &valueEnt{kind: valGlobal, q: td.q, def: td}, td.declSpan())
	}
	for _, d := range c.mod.Decls {
		if t, ok := d.(*syntax.TestDecl); ok {
			c.tests = append(c.tests, t)
		}
	}
}

// sigScheme converts a value signature to a scheme. Its variables are
// rigid and in order of first occurrence.
func (c *checker) sigScheme(sig *syntax.SigDecl) *types.Scheme {
	sc := newTV(nil, true)
	t := c.convType(sig.Type, sc, types.KStar)
	var cs []types.Constraint
	for _, cn := range sig.Constraints {
		if k, ok := c.convConstraint(cn, sc); ok {
			cs = append(cs, k)
		}
	}
	defaultVars(sc.order)
	cleanKinds(t)
	for _, k := range cs {
		cleanKinds(k.Type)
	}
	types.SortConstraints(cs)
	return &types.Scheme{Vars: sc.order, Constraints: cs, Type: t}
}

func mainType() types.Type {
	return &types.Func{Result: types.Unit, Effects: &types.EffectRow{Labels: []types.Type{
		&types.Con{Name: types.GoEffect, Kind: types.KEffect}}}}
}

func (c *checker) checkMainSig(td *topDef) {
	want := mainType()
	if td.sig == nil {
		c.add(diag.Errorf(CodeBadMain, td.def.Name.Span(), "main needs the signature `export main: () -> Unit ! {Go}`").
			WithFix("add the signature", diag.TextEdit{Span: diag.Span{File: td.def.Span().File, Start: td.def.Span().Start, End: td.def.Span().Start},
				NewText: "export main: () -> Unit ! {Go}\n"}))
		return
	}
	if types.ContainsError(td.scheme.Type) {
		return
	}
	if !td.sig.Export || len(td.scheme.Vars) > 0 || len(td.scheme.Constraints) > 0 || !types.Equal(td.scheme.Type, want) {
		c.add(diag.Errorf(CodeBadMain, td.sig.Span(), "main must have the signature `export main: () -> Unit ! {Go}`, not %s",
			c.printer().Scheme(td.scheme)).
			WithFix("use the required signature", diag.TextEdit{Span: td.sig.Span(), NewText: "export main: () -> Unit ! {Go}"}))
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
	for _, le := range c.effects {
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
