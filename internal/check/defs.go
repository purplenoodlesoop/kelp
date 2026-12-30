package check

import (
	"sort"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// checkBodies checks every body of the module and assembles its core.
// Every top-level function and constant states its type, so bodies are
// checked one at a time against their declared schemes.
func (c *checker) checkBodies() *core.Module {
	mod := &core.Module{Name: c.name, File: c.file, Fields: c.fields}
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
	for _, le := range c.effDecls {
		mod.Effects = append(mod.Effects, le.info)
	}
	c.checkCopiedDecls()
	for _, td := range c.defs {
		if types.GoSpecials[td.q] {
			continue // the checker compiles their uses
		}
		var d *core.Def
		switch {
		case td.native:
			d = c.nativeDef(td)
		case td.fn != nil:
			d = c.checkFunc(td)
		default:
			d = c.checkConst(td)
		}
		mod.Defs = append(mod.Defs, d)
		if td.isBench {
			mod.Benches = append(mod.Benches, &core.Bench{Name: td.name, Def: td.q, Span: td.span})
		}
		if td.isTest {
			row := &types.EffectRow{}
			for _, l := range td.scheme.Type.(*types.Func).Effects.Labels {
				if !isEffect(l, types.TestEffect) {
					row.Labels = append(row.Labels, l)
				}
			}
			mod.Tests = append(mod.Tests, &core.Test{Name: td.name, Def: td.q, Span: td.span, Effects: row, Pure: len(row.Labels) == 0})
		}
	}
	for _, lc := range c.classes {
		mod.Classes = append(mod.Classes, c.checkClass(lc))
	}
	for _, li := range c.insts {
		mod.Instances = append(mod.Instances, c.checkInstance(li))
	}
	for _, in := range c.derivedInsts {
		c.finishDerived(in)
		in.Unnamed = true
		mod.Instances = append(mod.Instances, in)
	}
	if c.cfg.Library {
		c.addLibrary(mod)
	}
	c.checkConstantCycles(mod)
	c.collectForeign(mod)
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

// sigOrigin describes the ambient row of a top-level function.
func sigOrigin(td *topDef) *ambOrigin {
	o := &ambOrigin{kind: originSig, name: td.name, span: td.fn.Name.Span(), fn: td.fn}
	if td.fn.Reqs != nil {
		o.span = td.fn.Reqs.Span()
	}
	return o
}

func paramNames(ps []*syntax.Param) []*syntax.Name {
	out := make([]*syntax.Name, len(ps))
	for i, p := range ps {
		out[i] = p.Name
	}
	return out
}

func (c *checker) dictVars(cs []types.Constraint) []*core.DictVar {
	out := make([]*core.DictVar, len(cs))
	for i, k := range cs {
		out[i] = c.freshDictVar(k)
	}
	return out
}

// checkFuncBody checks a function body against its type: parameters are
// bound by name and the body runs with the function's row as its ambient
// row.
func (c *checker) checkFuncBody(b *body, tvs *tvScope, names []*syntax.Name, f *types.Func, blk *syntax.Block, origin *ambOrigin, dicts []*core.DictVar) ([]*core.Var, core.Expr) {
	row := f.Effects
	if row == nil {
		row = types.PureRow()
	}
	x := &ctx{b: b, tvs: tvs, amb: row, origin: origin}
	b.declared = row
	b.gs = givensOf(dicts)
	c.body = b
	params, en := c.bindNames(nil, names, f.Params)
	x.env = en
	var bodyCore core.Expr
	if blk == nil {
		bodyCore = errExpr(origin.span)
	} else {
		bodyCore = c.check(x, blk, f.Result)
	}
	c.settle(b, givensOf(dicts))
	bodyCore = c.finishExpr(bodyCore)
	return c.finishVars(params), bodyCore
}

// settle decides everything a body left open: the types that selections and
// "..." wait for and rows, which reveal each other; then what only asks what a
// type turned out to be; class constraints; and the checks that need final
// types. Nothing may take an unknown type for an answer before settleRows ends.
func (c *checker) settle(b *body, gs []given) {
	c.settleKnown(b)
	for n := 0; c.again(b, n) && c.force(b, true); n++ {
		c.settleKnown(b)
	}
	c.settleRows(b)
	c.checkEachUses(b)
	for _, f := range b.last {
		f()
	}
	c.solveWanted(b, gs)
	for _, f := range b.late {
		f()
	}
}

func (c *checker) checkFunc(td *topDef) *core.Def {
	f, ok := td.scheme.Type.(*types.Func)
	if !ok {
		return &core.Def{Name: td.q, Span: td.span, Scheme: td.scheme, Exported: td.exported, Body: errExpr(td.span)}
	}
	td.dicts = c.dictVars(td.scheme.Constraints)
	b := &body{owner: td}
	params, bodyCore := c.checkFuncBody(b, td.tvs, paramNames(td.fn.Params), f, td.fn.Body, sigOrigin(td), td.dicts)
	c.noteNeeds(td, b)
	d := &core.Def{Name: td.q, Span: td.span, Scheme: td.scheme, Exported: td.exported, Dicts: td.dicts, Params: params, Body: bodyCore}
	c.finishDef(d)
	return d
}

func (c *checker) checkConst(td *topDef) *core.Def {
	b := &body{owner: td}
	c.body = b
	x := &ctx{b: b, tvs: td.tvs, amb: types.PureRow(), origin: &ambOrigin{kind: originValue, name: td.name}}
	val := c.check(x, td.cn.Value, td.scheme.Type)
	c.settle(b, nil)
	val = c.finishExpr(val)
	d := &core.Def{Name: td.q, Span: td.span, Scheme: td.scheme, Exported: td.exported}
	d.Params, d.Body = c.shapeBody(td.scheme.Type, nil, val, td.cn.Value.Span())
	c.finishDef(d)
	return d
}

// shapeBody makes a definition of function type a function of known arity,
// eta-expanding a value-form body.
func (c *checker) shapeBody(t types.Type, params []*core.Var, body core.Expr, span diag.Span) ([]*core.Var, core.Expr) {
	f, isFunc := types.Resolve(t).(*types.Func)
	if !isFunc {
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

func (c *checker) finishVars(vs []*core.Var) []*core.Var {
	for _, v := range vs {
		c.finishVar(v)
	}
	return vs
}

func (c *checker) finishDef(d *core.Def) {
	for _, dv := range d.Dicts {
		dv.Constraint.Type = c.finalType(dv.Constraint.Type)
	}
	c.finishVars(d.Params)
}

func (c *checker) checkClass(lc *localClass) *core.Class {
	info := lc.info
	cls := &core.Class{Info: info, Span: lc.decl.Span()}
	for i, m := range info.Methods {
		md := lc.methods[i]
		if md.Body == nil {
			continue
		}
		self := types.Constraint{Class: info.Name, Type: info.Param}
		cs := append([]types.Constraint{self}, m.Scheme.Constraints...)
		sc := &types.Scheme{Vars: append([]*types.Var{info.Param}, m.Scheme.Vars...), Constraints: cs, Type: m.Scheme.Type}
		dicts := c.dictVars(cs)
		f, ok := m.Scheme.Type.(*types.Func)
		if !ok {
			continue
		}
		tvs := newTV(lc.scopes[i], false)
		origin := &ambOrigin{kind: originMethod, name: m.Name, span: md.Name.Span()}
		params, bodyCore := c.checkFuncBody(&body{}, tvs, paramNames(md.Params), f, md.Body, origin, dicts)
		cls.Defaults = append(cls.Defaults, &core.Def{
			Name:   c.q(core.DefaultMethodName(info.Name.Name, m.Name)),
			Span:   md.Span(),
			Scheme: sc, Dicts: dicts, Params: params, Body: bodyCore,
		})
	}
	return cls
}

func (c *checker) checkInstance(li *localInstance) *core.Instance {
	info, class := li.info, li.class
	out := &core.Instance{Info: info, Span: li.decl.Span()}
	out.Context = c.dictVars(info.Context)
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
		d := real.entail(k, k, 0)
		c.finishDict(d)
		out.Supers = append(out.Supers, d)
	}
	if li.decl.Derived {
		if li.shape != nil {
			c.deriveStated(li, out, gs)
		}
		return out
	}
	provided := map[string]*syntax.InstanceMethod{}
	unknown := false
	for _, im := range li.decl.Methods {
		if _, dup := provided[im.Name.Text]; dup {
			c.errorf(CodeDuplicateDefinition, im.Name.Span(), "the method %s is defined twice in this instance", im.Name.Text)
			continue
		}
		if findMethod(class, im.Name.Text).Index < 0 {
			d := diag.Errorf(CodeUnknownMethod, im.Name.Span(), "the class %s has no method %s", c.qualify(class.Name), im.Name.Text)
			var names []string
			for _, m := range class.Methods {
				names = append(names, m.Name)
			}
			d = c.suggest(d, im.Name.Span(), im.Name.Text, names)
			if d.Fix == nil {
				d = d.WithNote("its methods: %s", joinNames(names))
			}
			c.add(d)
			unknown = true
			continue
		}
		provided[im.Name.Text] = im
	}
	tvs := newTV(nil, false)
	for _, v := range info.Vars {
		tvs.add(v)
	}
	var missing []string
	for _, m := range class.Methods {
		im := provided[m.Name]
		if im == nil {
			if m.HasDefault {
				out.Methods = append(out.Methods, &core.MethodImpl{Name: m.Name, Index: m.Index, Span: li.decl.Span(), Default: true})
			} else {
				missing = append(missing, m.Name)
			}
			continue
		}
		want, ok := types.Subst(m.Scheme.Type, headSub).(*types.Func)
		if !ok {
			continue
		}
		own := types.SubstConstraints(m.Scheme.Constraints, headSub)
		dicts := c.dictVars(own)
		if len(im.Params) != len(want.Params) {
			c.errorf(CodeArityMismatch, im.Name.Span(), "the method %s takes %d parameter%s, but %d are written",
				m.Name, len(want.Params), plural(len(want.Params)), len(im.Params))
			continue
		}
		mtvs := newTV(tvs, false)
		for _, v := range m.Scheme.Vars {
			if tvs.lookup(v.Name) == nil {
				mtvs.add(v)
			}
		}
		origin := &ambOrigin{kind: originMethod, name: m.Name, span: im.Name.Span()}
		params, bodyCore := c.checkFuncBody(&body{}, mtvs, im.Params, want, im.Body, origin, append(append([]*core.DictVar(nil), out.Context...), dicts...))
		out.Methods = append(out.Methods, &core.MethodImpl{Name: m.Name, Index: m.Index, Span: im.Span(), Dicts: dicts, Params: params, Body: bodyCore})
	}
	if len(missing) > 0 && !unknown { // the unknown one was meant for one of them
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
