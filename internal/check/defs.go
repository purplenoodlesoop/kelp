package check

import (
	"sort"

	"line/internal/core"
	"line/internal/diag"
	"line/internal/syntax"
	"line/internal/types"
)

// defGroup is a strongly connected group of definitions without
// signatures, inferred and generalized together.
type defGroup struct {
	members []*topDef
}

// dictParam is a dictionary parameter of a definition.
type dictParam = core.DictVar

// checkedDef is a definition body checked but not yet assembled.
type checkedDef struct {
	td     *topDef
	b      *body
	params []*core.Var
	body   core.Expr
}

// checkBodies checks every body of the module and assembles its core.
func (c *checker) checkBodies() *core.Module {
	c.litCalls = map[*core.Call]litInfo{}
	c.litPats = map[*core.Lit]litInfo{}
	defs := map[*topDef]*core.Def{}

	// Definitions without signature, by dependency groups.
	for _, g := range c.dependencyGroups() {
		for td, d := range c.inferGroup(g) {
			defs[td] = d
		}
	}
	// Definitions with signature.
	for _, td := range c.defs {
		if td.sig != nil && td.def != nil {
			defs[td] = c.checkAnnotated(td)
		}
		if td.native {
			defs[td] = c.nativeDef(td)
		}
	}
	mod := &core.Module{Name: c.name, File: c.file}
	for _, im := range c.imports {
		mod.Imports = append(mod.Imports, im.path)
	}
	if c.name != types.PreludeModule {
		mod.Imports = append(mod.Imports, types.PreludeModule)
	}
	sort.Strings(mod.Imports)
	mod.Imports = dedupe(mod.Imports)
	for _, g := range c.goImports {
		mod.GoImports = append(mod.GoImports, core.GoImport{Path: g.path, Alias: g.imp.Alias, Span: g.imp.Span()})
	}
	for _, ld := range c.datas {
		mod.Data = append(mod.Data, ld.info)
	}
	for _, le := range c.effects {
		mod.Effects = append(mod.Effects, le.info)
	}
	for _, lc := range c.classes {
		mod.Classes = append(mod.Classes, c.checkClass(lc))
	}
	for _, li := range c.insts {
		mod.Instances = append(mod.Instances, c.checkInstance(li))
	}
	for _, td := range c.defs {
		if d := defs[td]; d != nil {
			mod.Defs = append(mod.Defs, d)
		}
	}
	seen := map[string]diag.Span{}
	for _, t := range c.tests {
		if prev, dup := seen[t.Name]; dup {
			c.add(diag.Errorf(CodeDuplicateDefinition, t.NameSpan, "there are two tests named %q", t.Name).
				WithRelated(prev, "the other test"))
		}
		seen[t.Name] = t.NameSpan
		mod.Tests = append(mod.Tests, c.checkTest(t))
	}
	return mod
}

func dedupe(xs []string) []string {
	var out []string
	for i, x := range xs {
		if i == 0 || x != xs[i-1] {
			out = append(out, x)
		}
	}
	return out
}

// dependencyGroups returns the definitions without signature in strongly
// connected groups, dependencies first.
func (c *checker) dependencyGroups() []*defGroup {
	var nodes []*topDef
	index := map[*topDef]int{}
	for _, td := range c.defs {
		if td.sig == nil && td.def != nil {
			index[td] = len(nodes)
			nodes = append(nodes, td)
		}
	}
	edges := make([][]int, len(nodes))
	for i, td := range nodes {
		bound := map[string]int{}
		for _, p := range td.def.Params {
			for _, n := range patternNames(p) {
				bound[n]++
			}
		}
		seen := map[int]bool{}
		freeNames(td.def.Body, bound, func(name string) {
			if dep, ok := c.defByName[name]; ok {
				if j, ok := index[dep]; ok && !seen[j] && c.local.values[name] != nil && c.local.values[name].def == dep {
					seen[j] = true
					edges[i] = append(edges[i], j)
				}
			}
		})
	}
	// Tarjan's algorithm; SCCs come out dependencies first.
	idx := make([]int, len(nodes))
	low := make([]int, len(nodes))
	on := make([]bool, len(nodes))
	for i := range idx {
		idx[i] = -1
	}
	var stack []int
	var groups []*defGroup
	counter := 0
	var strong func(v int)
	strong = func(v int) {
		idx[v], low[v] = counter, counter
		counter++
		stack = append(stack, v)
		on[v] = true
		for _, w := range edges[v] {
			if idx[w] < 0 {
				strong(w)
				low[v] = min(low[v], low[w])
			} else if on[w] {
				low[v] = min(low[v], idx[w])
			}
		}
		if low[v] == idx[v] {
			var members []int
			for {
				w := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				on[w] = false
				members = append(members, w)
				if w == v {
					break
				}
			}
			sort.Ints(members)
			g := &defGroup{}
			for _, m := range members {
				g.members = append(g.members, nodes[m])
			}
			groups = append(groups, g)
		}
	}
	for i := range nodes {
		if idx[i] < 0 {
			strong(i)
		}
	}
	return groups
}

// sigOrigin describes the ambient row of a definition with signature.
func sigOrigin(name string, sig *syntax.SigDecl) *ambOrigin {
	o := &ambOrigin{kind: originSig, name: name, span: sig.Type.Span()}
	if ft, ok := sig.Type.(*syntax.FuncType); ok {
		o.fn = ft
		if ft.Effects != nil {
			o.span = ft.Effects.Span()
		}
	}
	return o
}

// inferDefBody checks a definition's body against want. origin describes
// the ambient row of a function definition.
func (c *checker) inferDefBody(td *topDef, b *body, want types.Type, origin *ambOrigin) ([]*core.Var, core.Expr) {
	def := td.def
	x := &ctx{b: b}
	if def.IsFunc() {
		var f *types.Func
		if wf, ok := types.Resolve(want).(*types.Func); ok && len(wf.Params) == len(def.Params) {
			f = wf
		} else {
			ps := make([]types.Type, len(def.Params))
			for i := range ps {
				ps[i] = c.meta()
			}
			f = &types.Func{Params: ps, Result: c.meta(), Effects: c.rowMeta()}
			if err := c.supply.Unify(want, f); err != nil && !types.ContainsError(want) {
				if wf, ok := types.Resolve(want).(*types.Func); ok {
					c.add(diag.Errorf(CodeArityMismatch, def.Name.Span(), "%s is declared with %d parameter%s but defined with %d",
						td.name, len(wf.Params), plural(len(wf.Params)), len(def.Params)))
				} else {
					c.add(diag.Errorf(CodeTypeMismatch, def.Name.Span(), "%s is declared with the type %s, which is not a function, but defined with parameters",
						td.name, c.show(want)[0]))
				}
			}
		}
		row := f.Effects
		if row == nil {
			row = types.PureRow()
		}
		params, en, lets := c.bindParams(x, def.Params, f.Params)
		x.env, x.amb, x.origin = en, row, origin
		bodyCore := c.check(x, def.Body, f.Result)
		return params, withLets(def.Body.Span(), lets, bodyCore)
	}
	x.amb = types.PureRow()
	x.origin = &ambOrigin{kind: originValue, name: td.name}
	if lam, ok := stripParens(def.Body).(*syntax.Lambda); ok {
		if wf, ok := types.Resolve(want).(*types.Func); ok && len(wf.Params) == len(lam.Params) {
			if origin == nil || origin.kind == originInferred {
				origin = &ambOrigin{kind: originExpected, span: lam.Span()}
			}
			ce, _ := c.inferLambda(x, lam, wf, origin)
			return nil, ce
		}
	}
	return nil, c.check(x, def.Body, want)
}

// makeDef assembles a core Def once the scheme is known: eta-expands
// value-form definitions of function type so that arity is explicit.
func (c *checker) makeDef(name types.QName, span diag.Span, sc *types.Scheme, exported bool, dicts []*core.DictVar, params []*core.Var, body core.Expr) *core.Def {
	d := &core.Def{Name: name, Span: span, Scheme: sc, Exported: exported, Dicts: dicts}
	d.Params, d.Body = c.shapeBody(sc.Type, params, body, span)
	return d
}

func (c *checker) shapeBody(t types.Type, params []*core.Var, body core.Expr, span diag.Span) ([]*core.Var, core.Expr) {
	f, isFunc := types.Resolve(t).(*types.Func)
	if !isFunc {
		if params != nil {
			// Only after an error: keep the shape consistent.
			return nil, body
		}
		return nil, body
	}
	if params != nil && len(params) == len(f.Params) {
		return params, body
	}
	if lam, ok := body.(*core.Lambda); ok && len(lam.Params) == len(f.Params) {
		return lam.Params, lam.Body
	}
	ps := make([]*core.Var, len(f.Params))
	args := make([]core.Expr, len(f.Params))
	for i, p := range f.Params {
		ps[i] = c.freshVar("a", p)
		args[i] = &core.Local{Info: core.Info{Span: span, Type: p}, Var: ps[i]}
	}
	return ps, &core.Call{Info: core.Info{Span: span, Type: f.Result}, Fn: body, Args: args}
}

func (c *checker) nativeDef(td *topDef) *core.Def {
	d := &core.Def{Name: td.q, Span: td.span, Scheme: td.scheme, Exported: td.exported, Native: true}
	if f, ok := td.scheme.Type.(*types.Func); ok {
		d.Params = make([]*core.Var, len(f.Params))
		for i, p := range f.Params {
			d.Params[i] = c.freshVar("a", p)
		}
	}
	return d
}

// inferGroup infers and generalizes one group of definitions without
// signatures.
func (c *checker) inferGroup(g *defGroup) map[*topDef]*core.Def {
	for _, td := range g.members {
		td.mono = c.meta()
		td.group = g
	}
	var checked []*checkedDef
	for _, td := range g.members {
		b := &body{owner: td}
		params, bodyCore := c.inferDefBody(td, b, td.mono, &ambOrigin{kind: originInferred})
		checked = append(checked, &checkedDef{td: td, b: b, params: params, body: bodyCore})
	}

	// Which metas may be generalized: those in the members' types.
	genMetas := map[*types.Meta]bool{}
	mrMetas := map[*types.Meta]bool{}
	for _, cd := range checked {
		z := types.Zonk(cd.td.mono)
		_, isFunc := z.(*types.Func)
		for _, m := range types.FreeMetas(z) {
			genMetas[m] = true
			if !isFunc {
				mrMetas[m] = true
			}
		}
	}
	gen := func(m *types.Meta) bool { return genMetas[m] }
	mr := func(m *types.Meta) bool { return mrMetas[m] }
	residuals := map[*topDef][]*residual{}
	for _, cd := range checked {
		residuals[cd.td] = c.solveWanted(cd.b.wanted, nil, gen, mr)
	}

	// The constraints of each member: its own residuals plus those of the
	// members it refers to (recursion is monomorphic within a group).
	cons := map[*topDef][]types.Constraint{}
	has := func(td *topDef, k types.Constraint) bool {
		for _, o := range cons[td] {
			if o.Class == k.Class && types.Equal(o.Type, k.Type) {
				return true
			}
		}
		return false
	}
	for _, cd := range checked {
		for _, r := range residuals[cd.td] {
			if !has(cd.td, r.c) {
				cons[cd.td] = append(cons[cd.td], r.c)
			}
		}
	}
	for changed := true; changed; {
		changed = false
		for _, cd := range checked {
			for _, rr := range cd.b.recRefs {
				for _, k := range cons[rr.target] {
					if !has(cd.td, k) {
						cons[cd.td] = append(cons[cd.td], k)
						changed = true
					}
				}
			}
		}
	}

	// Generalize, member by member, naming variables in order of first
	// occurrence in each member's type.
	for _, cd := range checked {
		td := cd.td
		z := types.Zonk(td.mono)
		used := map[string]bool{}
		for _, v := range types.FreeVars(z) {
			used[v.Name] = true
		}
		types.GeneralizeMetas(&c.supply, types.FreeMetas(z), used)
		t := types.Zonk(td.mono)
		vars := types.FreeVars(t)
		inType := map[*types.Var]bool{}
		for _, v := range vars {
			inType[v] = true
		}
		var cs []types.Constraint
		for _, k := range cons[td] {
			kt := types.Zonk(k.Type)
			ok := len(types.FreeMetas(kt)) == 0
			for _, v := range types.FreeVars(kt) {
				if !inType[v] {
					ok = false
				}
			}
			if !ok {
				if !types.ContainsError(kt) {
					c.add(diag.Errorf(CodeAmbiguousType, td.def.Name.Span(), "ambiguous type: %s needs %s<%s>, but that type does not appear in its type %s",
						td.name, c.qualify(k.Class), c.show(kt)[0], c.show(t)[0]).
						WithNote("add a signature to %s", td.name))
				}
				continue
			}
			cs = append(cs, types.Constraint{Class: k.Class, Type: kt})
		}
		types.SortConstraints(cs)
		td.scheme = &types.Scheme{Vars: vars, Constraints: cs, Type: t}
		td.dicts = make([]*core.DictVar, len(cs))
		for i, k := range cs {
			td.dicts[i] = c.freshDictVar(k)
		}
	}
	out := map[*topDef]*core.Def{}
	for _, cd := range checked {
		td := cd.td
		for _, r := range residuals[td] {
			for _, dv := range td.dicts {
				if dv.Constraint.Class == r.c.Class && types.Equal(dv.Constraint.Type, r.c.Type) {
					for _, ref := range r.refs {
						ref.Var = dv
					}
				}
			}
		}
		gs := c.closeGivens(givensOf(td.dicts))
		for _, rr := range cd.b.recRefs {
			target := rr.target
			if target.scheme == nil {
				continue
			}
			s := &solver{c: c, gs: gs, span: rr.span}
			rr.app.Dicts = make([]core.Dict, len(target.scheme.Constraints))
			for i, k := range target.scheme.Constraints {
				rr.app.Dicts[i] = s.entail(k, k, 0)
			}
		}
		td.checked = true
		body := c.finishExpr(cd.body)
		params := c.finishVars(cd.params)
		d := c.makeDef(td.q, td.def.Span(), td.scheme, td.exported, td.dicts, params, body)
		c.finishDef(d)
		out[td] = d
	}
	return out
}

func (c *checker) finishVars(vs []*core.Var) []*core.Var {
	for _, v := range vs {
		c.finishVar(v)
	}
	return vs
}

// checkAnnotated checks a definition against its signature.
func (c *checker) checkAnnotated(td *topDef) *core.Def {
	b := &body{owner: td}
	dicts := make([]*core.DictVar, len(td.scheme.Constraints))
	for i, k := range td.scheme.Constraints {
		dicts[i] = c.freshDictVar(k)
	}
	td.dicts = dicts
	params, bodyCore := c.inferDefBody(td, b, td.scheme.Type, sigOrigin(td.name, td.sig))
	never := func(*types.Meta) bool { return false }
	c.solveWanted(b.wanted, givensOf(dicts), never, never)
	td.checked = true
	bodyCore = c.finishExpr(bodyCore)
	d := c.makeDef(td.q, td.def.Span(), td.scheme, td.exported, dicts, c.finishVars(params), bodyCore)
	c.finishDef(d)
	return d
}

func (c *checker) finishDef(d *core.Def) {
	for _, dv := range d.Dicts {
		dv.Constraint.Type = c.finalType(dv.Constraint.Type)
	}
	c.finishVars(d.Params)
}

// checkMethodBody checks a class default or instance method definition
// against its expected type with the given dictionaries in scope.
func (c *checker) checkMethodBody(df *syntax.DefDecl, want types.Type, dicts []*core.DictVar, typeSpan diag.Span) ([]*core.Var, core.Expr) {
	td := &topDef{name: df.Name.Text, def: df}
	b := &body{owner: td}
	origin := &ambOrigin{kind: originMethod, name: df.Name.Text, span: typeSpan}
	params, bodyCore := c.inferDefBody(td, b, want, origin)
	never := func(*types.Meta) bool { return false }
	c.solveWanted(b.wanted, givensOf(dicts), never, never)
	bodyCore = c.finishExpr(bodyCore)
	params, bodyCore = c.shapeBody(want, c.finishVars(params), bodyCore, df.Span())
	return c.finishVars(params), bodyCore
}

func (c *checker) checkClass(lc *localClass) *core.Class {
	info := lc.info
	cls := &core.Class{Info: info, Span: lc.decl.Span()}
	for i, m := range info.Methods {
		df := lc.defaults[m.Name]
		if df == nil {
			continue
		}
		self := types.Constraint{Class: info.Name, Type: info.Param}
		cs := append([]types.Constraint{self}, m.Scheme.Constraints...)
		sc := &types.Scheme{Vars: append([]*types.Var{info.Param}, m.Scheme.Vars...), Constraints: cs, Type: m.Scheme.Type}
		dicts := make([]*core.DictVar, len(cs))
		for j, k := range cs {
			dicts[j] = c.freshDictVar(k)
		}
		params, bodyCore := c.checkMethodBody(df, m.Scheme.Type, dicts, lc.sigs[i].Type.Span())
		cls.Defaults = append(cls.Defaults, &core.Def{
			Name:   c.q(core.DefaultMethodName(info.Name.Name, m.Name)),
			Span:   df.Span(),
			Scheme: sc, Dicts: dicts, Params: params, Body: bodyCore,
		})
	}
	return cls
}

func (c *checker) checkInstance(li *localInstance) *core.Instance {
	info, class := li.info, li.class
	out := &core.Instance{Info: info, Span: li.decl.Span()}
	for _, k := range info.Context {
		out.Context = append(out.Context, c.freshDictVar(k))
	}
	gs := c.closeGivens(givensOf(out.Context))
	headSub := map[*types.Var]types.Type{class.Param: info.Type}
	for _, s := range class.Supers {
		k := types.Constraint{Class: s.Class, Type: types.Subst(s.Type, headSub)}
		sv := &solver{c: c, gs: gs, dry: true}
		sv.entail(k, k, 0)
		if sv.failed || len(sv.stuck) > 0 {
			shown := c.show(info.Type)[0]
			c.add(diag.Errorf(CodeNoInstance, li.decl.Type.Span(), "the instance %s<%s> needs an instance %s<%s>",
				c.qualify(class.Name), shown, c.qualify(s.Class), shown).
				WithNote("%s is a superclass of %s", c.qualify(s.Class), c.qualify(class.Name)))
			out.Supers = append(out.Supers, nil)
			continue
		}
		real := &solver{c: c, gs: gs, span: li.decl.Type.Span()}
		out.Supers = append(out.Supers, real.entail(k, k, 0))
	}
	provided := map[string]*syntax.DefDecl{}
	for _, df := range li.decl.Methods {
		if _, dup := provided[df.Name.Text]; dup {
			c.errorf(CodeDuplicateDefinition, df.Name.Span(), "the method %s is defined twice in this instance", df.Name.Text)
			continue
		}
		if findMethod(class, df.Name.Text).Index < 0 {
			d := diag.Errorf(CodeUnknownMethod, df.Name.Span(), "the class %s has no method %s", c.qualify(class.Name), df.Name.Text)
			var names []string
			for _, m := range class.Methods {
				names = append(names, m.Name)
			}
			c.add(c.suggest(d, df.Name.Span(), df.Name.Text, names))
			continue
		}
		provided[df.Name.Text] = df
	}
	var missing []string
	for _, m := range class.Methods {
		df := provided[m.Name]
		if df == nil {
			if m.HasDefault {
				out.Methods = append(out.Methods, &core.MethodImpl{Name: m.Name, Index: m.Index, Span: li.decl.Span(), Default: true})
			} else {
				missing = append(missing, m.Name)
			}
			continue
		}
		want := types.Subst(m.Scheme.Type, headSub)
		own := types.SubstConstraints(m.Scheme.Constraints, headSub)
		dicts := make([]*core.DictVar, len(own))
		for i, k := range own {
			dicts[i] = c.freshDictVar(k)
		}
		params, bodyCore := c.checkMethodBody(df, want, append(append([]*core.DictVar(nil), out.Context...), dicts...), li.decl.Type.Span())
		out.Methods = append(out.Methods, &core.MethodImpl{Name: m.Name, Index: m.Index, Span: df.Span(), Dicts: dicts, Params: params, Body: bodyCore})
	}
	if len(missing) > 0 {
		d := diag.Errorf(CodeMissingMethod, li.decl.Type.Span(), "the instance %s<%s> lacks the method%s %s",
			c.qualify(class.Name), c.show(info.Type)[0], plural(len(missing)), joinNames(missing))
		for _, n := range missing {
			m := findMethod(class, n)
			d = d.WithNote("%s: %s", n, c.printer().Scheme(m.Scheme))
		}
		c.add(d)
	}
	for _, dv := range out.Context {
		dv.Constraint.Type = c.finalType(dv.Constraint.Type)
	}
	return out
}

func joinNames(ns []string) string {
	out := ""
	for i, n := range ns {
		if i > 0 {
			out += ", "
		}
		out += n
	}
	return out
}

func (c *checker) checkTest(t *syntax.TestDecl) *core.Test {
	b := &body{inTest: true}
	amb := c.rowMeta()
	x := &ctx{b: b, amb: amb, origin: &ambOrigin{kind: originTest, name: t.Name}}
	var bodyCore core.Expr
	if t.Body == nil {
		bodyCore = unitLit(t.Span())
	} else {
		bodyCore = c.check(x, t.Body, types.Unit)
	}
	never := func(*types.Meta) bool { return false }
	c.solveWanted(b.wanted, nil, never, never)
	row := c.checkTestEffects(b, amb, t.NameSpan)
	bodyCore = c.finishExpr(bodyCore)
	row = types.ZonkRow(row)
	return &core.Test{Name: t.Name, Span: t.Span(), Effects: row, Pure: types.IsPure(row), Body: bodyCore}
}
