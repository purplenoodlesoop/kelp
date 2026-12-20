package check

import (
	"strings"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// effects records that the expression at span performs row: the row must
// be included in the ambient row.
func (c *checker) effects(x *ctx, span diag.Span, row *types.EffectRow) {
	if row == nil || types.IsPure(row) {
		return
	}
	x.b.sites = append(x.b.sites, effSite{span: span, row: row})
	pending, err := c.supply.SubRowDeferred(row, x.amb)
	if pending {
		x.b.pending = append(x.b.pending, pendingRow{x: *x, span: span, row: row})
		return
	}
	if err == nil {
		return
	}
	c.effectError(x, span, row, err)
}

// pendingRow is an inclusion of a rigid row variable in a context row
// whose tail was still open; it is decided when the body is complete.
type pendingRow struct {
	x    ctx
	span diag.Span
	row  *types.EffectRow
}

// settleRows decides the pending inclusions of a body.
func (c *checker) settleRows(b *body) {
	for i := 0; i < len(b.pending); i++ {
		p := b.pending[i]
		if err := c.supply.SubRow(p.row, p.x.amb); err != nil {
			c.effectError(&p.x, p.span, p.row, err)
		}
	}
	b.pending = nil
}

func (c *checker) effectError(x *ctx, span diag.Span, row *types.EffectRow, err error) {
	ue, ok := err.(*types.UnifyError)
	if !ok || ue.Kind != types.MissingEffect {
		c.mismatch(span, x.amb, row, err)
		return
	}
	c.reportUnhandled(x, span, ue)
}

func (c *checker) reportUnhandled(x *ctx, span diag.Span, ue *types.UnifyError) {
	lt := ue.LabelType
	if lt == nil || types.ContainsError(lt) || types.ContainsError(x.amb) {
		return
	}
	shown := c.show(lt, x.amb)
	label, amb := shown[0], shown[1]
	isRowVar := false
	if _, ok := types.Resolve(lt).(*types.Var); ok {
		isRowVar = true
	}
	what := "the effect " + label + " is not handled"
	if isRowVar {
		what = "the effects " + label + " of a function parameter are not handled"
	}
	o := x.origin
	if o == nil {
		o = &ambOrigin{}
	}
	var d diag.Diagnostic
	switch o.kind {
	case originValue:
		d = diag.Errorf(CodeEffectfulTopLevel, span, "the top-level value %s cannot perform effects, but this performs %s", o.name, label).
			WithNote("a constant must be pure: make it a function, `%s() -> T { ... }`, or handle the effect", o.name)
	case originSig:
		d = diag.Errorf(CodeUnhandledEffect, span, "%s: %s does not require it", what, o.name)
		d = d.WithRelated(o.span, "%s may perform only %s", o.name, amb)
		d = d.WithNote("handle it with a match that has an arm for each of its operations, or add it to the requirements of %s", o.name)
		if !isRowVar {
			if fix := c.addEffectFix(o.fn, label); fix != nil {
				d = d.WithFix("add "+label+" to the requirements of "+o.name, *fix)
			}
		}
	case originMethod:
		d = diag.Errorf(CodeUnhandledEffect, span, "%s: the method type allows only %s", what, amb).
			WithRelated(o.span, "the method's type")
	case originCallback:
		d = diag.Errorf(CodeUnhandledEffect, span, "%s: a function passed to Go may perform only Go", what).
			WithNote("handle %s inside the function", label)
	case originExpected:
		d = diag.Errorf(CodeUnhandledEffect, span, "%s: this function is expected to perform only %s", what, amb).
			WithRelated(o.span, "the function")
	default:
		d = diag.Errorf(CodeUnhandledEffect, span, "%s here: only %s is allowed", what, amb)
	}
	c.add(d)
}

// addEffectFix adds an effect to a function's requirement braces.
func (c *checker) addEffectFix(fn *syntax.FuncDecl, label string) *diag.TextEdit {
	if fn == nil {
		return nil
	}
	if fn.Reqs == nil {
		at := fn.Name.Span()
		at.End = at.Start
		return &diag.TextEdit{Span: at, NewText: "{ " + label + " } "}
	}
	r := fn.Reqs
	if len(r.Items) > 0 {
		last := r.Items[len(r.Items)-1].Span().End
		return &diag.TextEdit{Span: diag.Span{File: r.Span().File, Start: last, End: last}, NewText: ", " + label}
	}
	return &diag.TextEdit{Span: r.Span(), NewText: "{ " + label + " }"}
}

func labelQName(l types.Type) (types.QName, bool) {
	h, _ := types.Spine(l)
	if c, ok := h.(*types.Con); ok {
		return c.Name, true
	}
	return types.QName{}, false
}

// ---------------------------------------------------------------------------
// Handling matches

type handledEffect struct {
	info  *types.EffectInfo
	label types.Type
	targs []types.Type
	args  map[*types.Var]types.Type
	arms  map[string]*syntax.OpArm
	first *syntax.OpArm
}

// inferHandlingMatch checks a match with operation arms (SPEC.md section 7)
// and elaborates it to core.Handle (doc/architecture.md, "Handling
// match").
func (c *checker) inferHandlingMatch(x *ctx, e *syntax.Match, want types.Type) (core.Expr, types.Type) {
	var effs []*handledEffect
	byName := map[types.QName]*handledEffect{}
	var resultArms []syntax.Arm
	for _, a := range e.Arms {
		arm, ok := a.(*syntax.OpArm)
		if !ok {
			resultArms = append(resultArms, a)
			continue
		}
		if !c.valueExists(arm.Op) {
			c.add(diag.Errorf(CodeUnknownOperation, arm.Op.Span(), "%s is not an operation of any effect in scope", arm.Op.String()).
				WithNote("an arm headed by a lower-case name handles an effect operation; patterns start with a variant, a literal, ( or {"))
			continue
		}
		ent, ok := c.lookupValue(arm.Op)
		if !ok {
			continue
		}
		if ent.kind != valOp {
			c.add(diag.Errorf(CodeUnknownOperation, arm.Op.Span(), "%s is not an effect operation", arm.Op.String()).
				WithNote("an arm headed by a lower-case name handles an operation, as in `fail(e) -> ...`; patterns start with a variant, a literal, ( or {"))
			continue
		}
		he := byName[ent.effect.Name]
		if he == nil {
			he = &handledEffect{info: ent.effect, args: map[*types.Var]types.Type{}, arms: map[string]*syntax.OpArm{}, first: arm}
			var targs []types.Type
			for _, p := range ent.effect.Params {
				m := c.supply.Meta(p.Kind, level)
				he.args[p] = m
				targs = append(targs, m)
			}
			he.label = types.Apply(effectCon(ent.effect), targs...)
			he.targs = targs
			byName[ent.effect.Name] = he
			effs = append(effs, he)
		}
		if prev, dup := he.arms[ent.op.Name]; dup {
			c.add(diag.Errorf(CodeDuplicateClause, arm.Op.Span(), "the operation %s is handled twice", ent.op.Name).
				WithRelated(prev.Op.Span(), "first arm"))
			continue
		}
		he.arms[ent.op.Name] = arm
	}
	for _, he := range effs {
		var missing []string
		for _, op := range he.info.Ops {
			if he.arms[op.Name] == nil {
				missing = append(missing, op.Name)
			}
		}
		if len(missing) > 0 {
			d := diag.Errorf(CodeIncompleteHandler, he.first.Op.Span(), "this match handles %s but has no arm for %s",
				c.qualify(he.info.Name), strings.Join(missing, ", "))
			d = d.WithNote("a match that handles an effect needs an arm for every operation of it")
			for _, n := range missing {
				for _, op := range he.info.Ops {
					if op.Name == n {
						d = d.WithNote("add an arm `%s(%s) -> ...`", n, strings.Repeat("_, ", max(len(op.Params)-1, 0))+underscoreIf(len(op.Params) > 0))
					}
				}
			}
			c.add(d)
		}
	}

	// The handled computation runs with the handled effects added to the
	// ambient row.
	labels := make([]types.Type, len(effs))
	for i, he := range effs {
		labels[i] = he.label
	}
	inner := *x
	inner.amb = &types.EffectRow{Labels: labels, Tail: x.amb}
	action, at := c.infer(&inner, e.Scrutinee)

	c.nextHandle++
	id := c.nextHandle
	var result types.Type
	out := &core.Handle{Info: core.Info{Span: e.Span()}, ID: id, Body: action}
	if len(resultArms) > 0 {
		v := c.freshVar("result", at)
		rt, arms := c.resultArms(x, resultArms, at, want)
		m := &core.Match{Info: core.Info{Span: e.Span(), Type: rt},
			Scrutinee: &core.Local{Info: core.Info{Span: e.Scrutinee.Span(), Type: at}, Var: v}, Arms: arms}
		c.exhaustiveArms(e, resultArms, m, at)
		out.Return = &core.ReturnClause{Span: e.Span(), Param: v, Body: m}
		result = rt
	} else {
		result = at
		if want != nil {
			c.unify(e.Scrutinee.Span(), want, at)
			result = want
		}
	}
	out.Type = result

	for _, he := range effs {
		hd := &core.Handler{Effect: he.info.Name, TypeArgs: he.targs}
		for _, op := range he.info.Ops {
			arm := he.arms[op.Name]
			if arm == nil {
				continue
			}
			sub := map[*types.Var]types.Type{}
			for k, v := range he.args {
				sub[k] = v
			}
			for _, v := range op.Vars {
				sub[v] = c.supply.Var(v.Name, v.Kind)
			}
			ps := make([]types.Type, len(op.Params))
			for i, p := range op.Params {
				ps[i] = types.Subst(p, sub)
			}
			res := types.Subst(op.Result, sub)
			if len(arm.Params) != len(ps) {
				c.errorf(CodePatternArity, arm.Span(), "the operation %s takes %d argument%s, but the arm has %d",
					op.Name, len(ps), plural(len(ps)), len(arm.Params))
				continue
			}
			params, en, lets := c.bindParams(x, arm.Params, ps)
			cx := *x
			cx.env = en
			cx.clause = &clauseCtx{id: id, result: result}
			body := c.check(&cx, arm.Body, res)
			hd.Clauses = append(hd.Clauses, &core.Clause{Span: arm.Span(), Op: op.Name, Index: op.Index, Params: params,
				Body: withLets(arm.Body.Span(), lets, body)})
		}
		out.Effects = append(out.Effects, hd)
	}
	return out, result
}

func underscoreIf(b bool) string {
	if b {
		return "_"
	}
	return ""
}
