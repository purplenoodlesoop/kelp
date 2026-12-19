package check

import (
	"strings"

	"line/internal/core"
	"line/internal/diag"
	"line/internal/syntax"
	"line/internal/types"
)

// effects records that the expression at span performs row: the row must
// be included in the ambient row.
func (c *checker) effects(x *ctx, span diag.Span, row *types.EffectRow) {
	if row == nil || types.IsPure(row) {
		return
	}
	x.b.sites = append(x.b.sites, effSite{span: span, row: row})
	err := c.supply.SubRow(row, x.amb)
	if err == nil {
		return
	}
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
			WithNote("make it a function, `%s() = ...`, or handle the effect", o.name)
	case originTest:
		d = diag.Errorf(CodeEffectfulTest, span, "a test may only perform Go, but this performs %s", label).
			WithNote("handle the effect inside the test, for example with try or runState")
	case originSig:
		d = diag.Errorf(CodeUnhandledEffect, span, "%s: %s does not declare it", what, o.name)
		d = d.WithRelated(o.span, "%s may perform only %s", o.name, amb)
		d = d.WithNote("handle it with `handle ... { ... }` around this call, or add it to the signature of %s", o.name)
		if !isRowVar {
			if fix := c.addEffectFix(o.fn, label); fix != nil {
				d = d.WithFix("add "+label+" to the signature", *fix)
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

// addEffectFix inserts an effect label into a signature's row.
func (c *checker) addEffectFix(fn *syntax.FuncType, label string) *diag.TextEdit {
	if fn == nil {
		return nil
	}
	if fn.Effects == nil {
		end := fn.Span()
		at := diag.Span{File: end.File, Start: end.End, End: end.End}
		return &diag.TextEdit{Span: at, NewText: " ! {" + label + "}"}
	}
	r := fn.Effects
	if r.Bare {
		if r.Tail == nil {
			return nil
		}
		return &diag.TextEdit{Span: r.Span(), NewText: "{" + label + " | " + r.Tail.Text + "}"}
	}
	end := r.Span().End
	if end.Col < 2 {
		return nil
	}
	close := diag.Pos{Offset: end.Offset - 1, Line: end.Line, Col: end.Col - 1}
	text := label
	if len(r.Effects) > 0 {
		last := r.Effects[len(r.Effects)-1].Span().End
		return &diag.TextEdit{Span: diag.Span{File: r.Span().File, Start: last, End: last}, NewText: ", " + label}
	}
	if r.Tail != nil {
		start := r.Span().Start
		at := diag.Pos{Offset: start.Offset + 1, Line: start.Line, Col: start.Col + 1}
		return &diag.TextEdit{Span: diag.Span{File: r.Span().File, Start: at, End: at}, NewText: label + " "}
	}
	return &diag.TextEdit{Span: diag.Span{File: r.Span().File, Start: close, End: close}, NewText: text}
}

// checkTestEffects verifies that a test body performs at most Go and
// closes its row. It reports at the first site performing each other
// effect.
func (c *checker) checkTestEffects(b *body, amb *types.EffectRow, nameSpan diag.Span) *types.EffectRow {
	z := types.ZonkRow(amb)
	reported := map[string]bool{}
	for _, l := range z.Labels {
		q, _ := labelQName(l)
		if q == types.GoEffect || reported[q.String()] || types.ContainsError(l) {
			continue
		}
		reported[q.String()] = true
		span := nameSpan
		for _, s := range b.sites {
			found := false
			for _, sl := range types.ZonkRow(s.row).Labels {
				if sq, _ := labelQName(sl); sq == q {
					found = true
				}
			}
			if found {
				span = s.span
				break
			}
		}
		c.add(diag.Errorf(CodeEffectfulTest, span, "a test may only perform Go, but this performs %s", c.show(l)[0]).
			WithNote("handle the effect inside the test, for example with try or runState"))
	}
	if m, ok := types.Resolve(z.Tail).(*types.Meta); ok {
		m.Ref = &types.EffectRow{}
	}
	return types.ZonkRow(amb)
}

func labelQName(l types.Type) (types.QName, bool) {
	h, _ := types.Spine(l)
	if c, ok := h.(*types.Con); ok {
		return c.Name, true
	}
	return types.QName{}, false
}

// ---------------------------------------------------------------------------
// Handlers

type handledEffect struct {
	info    *types.EffectInfo
	label   types.Type
	args    map[*types.Var]types.Type
	clauses map[string]*syntax.OpClause
	first   *syntax.OpClause
}

func (c *checker) inferHandle(x *ctx, h *syntax.Handle, want types.Type) (core.Expr, types.Type) {
	var effs []*handledEffect
	byName := map[types.QName]*handledEffect{}
	for _, cl := range h.Clauses {
		ent, ok := c.lookupValue(cl.Op)
		if !ok {
			continue
		}
		if ent.kind != valOp {
			c.add(diag.Errorf(CodeUnknownOperation, cl.Op.Span(), "%s is not an effect operation", cl.Op.String()).
				WithNote("a handler clause names an operation of an effect, as in `fail(e) => ...`"))
			continue
		}
		he := byName[ent.effect.Name]
		if he == nil {
			he = &handledEffect{info: ent.effect, args: map[*types.Var]types.Type{}, clauses: map[string]*syntax.OpClause{}, first: cl}
			var targs []types.Type
			for _, p := range ent.effect.Params {
				m := c.supply.Meta(p.Kind, level)
				he.args[p] = m
				targs = append(targs, m)
			}
			he.label = types.Apply(effectCon(ent.effect), targs...)
			byName[ent.effect.Name] = he
			effs = append(effs, he)
		}
		if prev, dup := he.clauses[ent.op.Name]; dup {
			c.add(diag.Errorf(CodeDuplicateClause, cl.Op.Span(), "the operation %s is handled twice", ent.op.Name).
				WithRelated(prev.Op.Span(), "first clause"))
			continue
		}
		he.clauses[ent.op.Name] = cl
	}
	for _, he := range effs {
		var missing []string
		for _, op := range he.info.Ops {
			if he.clauses[op.Name] == nil {
				missing = append(missing, op.Name)
			}
		}
		if len(missing) > 0 {
			d := diag.Errorf(CodeIncompleteHandler, he.first.Op.Span(), "the handler for %s has no clause for %s",
				c.qualify(he.info.Name), strings.Join(missing, ", "))
			d = d.WithNote("a handle must give a clause for every operation of each effect it handles")
			c.add(d)
		}
	}

	// The action runs with the handled effects added to the ambient row.
	labels := make([]types.Type, len(effs))
	for i, he := range effs {
		labels[i] = he.label
	}
	innerRow := &types.EffectRow{Labels: labels, Tail: x.amb}
	inner := *x
	inner.amb = innerRow
	action, at := c.infer(&inner, h.Action)

	c.nextHandle++
	id := c.nextHandle
	result := want
	if result == nil {
		result = c.meta()
	}
	out := &core.Handle{Info: core.Info{Span: h.Span(), Type: result}, ID: id, Body: action}
	if h.Return != nil {
		binds := map[string]*core.Var{}
		pat := c.pattern(x, h.Return.Param, at, binds)
		c.irrefutable(pat, h.Return.Param.Span(), "return clause")
		rx := *x
		rx.env = bindAll(x.env, binds, []syntax.Pattern{h.Return.Param})
		body := c.check(&rx, h.Return.Body, result)
		v, lets := patternParam(c, pat, at, h.Return.Param.Span())
		out.Return = &core.ReturnClause{Span: h.Return.Span(), Param: v, Body: withLets(h.Return.Body.Span(), lets, body)}
	} else {
		c.unify(h.Action.Span(), result, at)
	}

	for _, he := range effs {
		hd := &core.Handler{Effect: he.info.Name}
		for _, op := range he.info.Ops {
			cl := he.clauses[op.Name]
			if cl == nil {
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
			if len(cl.Params) != len(ps) {
				c.errorf(CodePatternArity, cl.Span(), "the operation %s takes %d argument%s, but the clause has %d",
					op.Name, len(ps), plural(len(ps)), len(cl.Params))
				continue
			}
			params, en, lets := c.bindParams(x, cl.Params, ps)
			cx := *x
			cx.env = en
			cx.clause = &clauseCtx{id: id, result: result}
			body := c.check(&cx, cl.Body, res)
			hd.Clauses = append(hd.Clauses, &core.Clause{Span: cl.Span(), Op: op.Name, Index: op.Index, Params: params,
				Body: withLets(cl.Body.Span(), lets, body)})
		}
		out.Effects = append(out.Effects, hd)
	}
	return out, result
}

// patternParam turns an elaborated pattern into a parameter variable and
// destructuring lets.
func patternParam(c *checker, pat core.Pattern, t types.Type, span diag.Span) (*core.Var, []core.Stmt) {
	switch p := pat.(type) {
	case *core.PVar:
		return p.Var, nil
	case *core.PWild:
		return c.freshVar("_", t), nil
	}
	v := c.freshVar("p", t)
	return v, []core.Stmt{&core.Let{Span: span, Pat: pat, Value: &core.Local{Info: core.Info{Span: span, Type: t}, Var: v}}}
}
