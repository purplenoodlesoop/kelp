package check

import (
	"fmt"
	"slices"
	"strings"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// effects records that the expression at span performs row: the row must
// be included in the ambient row.
func (c *checker) effects(x *ctx, span diag.Span, row *types.EffectRow) {
	c.effectsOf(x, span, row, nil)
}

// effectsOf is effects for a call of fn, which messages may explain.
func (c *checker) effectsOf(x *ctx, span diag.Span, row *types.EffectRow, fn core.Expr) {
	if row = ownRow(c.schemeOf(fn), row); row == nil || types.IsPure(row) {
		return
	}
	if o := x.origin; o != nil && o.kind == originCallback {
		o.performed = append(o.performed, performed{span, row})
	}
	c.defaultLiteralLabels(row, x.amb)
	at := *x
	c.include(x.b, span, row, x.amb, func(err error) { c.effectError(&at, span, row, fn, err) })
}

// include makes sub included in sup, now or at the end of the body.
func (c *checker) include(b *body, at diag.Span, sub, sup *types.EffectRow, fail func(error)) {
	p := &pendingRow{row: sub, sup: sup, at: at, fail: fail}
	if !b.held(p) {
		pending, err := c.supply.SubRowDeferred(sub, sup)
		if err != nil {
			fail(err)
			return
		}
		if !pending {
			return
		}
	}
	b.pending = append(b.pending, p)
}

// schemeOf returns the declared scheme of a function or method reference;
// nil for any other expression.
func (c *checker) schemeOf(fn core.Expr) *types.Scheme {
	switch fn := fn.(type) {
	case *core.DictApp:
		return c.schemeOf(fn.Fn)
	case *core.Global:
		return fn.Scheme
	case *core.Method:
		if cl := c.classByName(fn.Class); cl != nil && fn.Index < len(cl.Methods) {
			return cl.Methods[fn.Index].Scheme
		}
	}
	return nil
}

// ownRow is the row a call performs. The row of a function declared without
// a row variable was opened when it was referenced; that tail is for passing
// the function on, and calling it performs only what it declares.
func ownRow(sc *types.Scheme, row *types.EffectRow) *types.EffectRow {
	if row == nil || !closedRow(sc) {
		return row
	}
	return &types.EffectRow{Labels: row.Labels}
}

// closedRow reports whether a scheme is that of a function without a row
// variable.
func closedRow(sc *types.Scheme) bool {
	if sc == nil {
		return false
	}
	f, ok := sc.Type.(*types.Func)
	return ok && (f.Effects == nil || f.Effects.Tail == nil)
}

// defaultLiteralLabels gives a number literal its default type when it is
// the type argument of an effect and no effect in scope could take a number
// there: "fail(42)" under Fail<String> is then a missing Fail<Int>, not a
// String without an instance of Num.
func (c *checker) defaultLiteralLabels(row, amb *types.EffectRow) {
	for _, l := range types.ZonkRow(row).Labels {
		_, args := types.Spine(l)
		for i, a := range args {
			m, ok := types.Resolve(a).(*types.Meta)
			if !ok {
				continue
			}
			def := c.literalDefault(m)
			if def == nil {
				continue
			}
			class := literalClassOf(def)
			found, numeric := false, false
			q, _ := labelQName(l)
			for _, o := range types.ZonkRow(amb).Labels {
				if oq, _ := labelQName(o); oq != q {
					continue
				}
				found = true
				if _, oargs := types.Spine(o); i < len(oargs) && c.numericType(oargs[i], class) {
					numeric = true
				}
			}
			if found && !numeric {
				m.Ref = def
			}
		}
	}
}

// pendingRow is the inclusion of row in sup that later solutions may still
// affect: row has an open tail, which may get more effects; or a rigid row
// variable is to be included in a row whose tail is still open; or the type
// arguments of an effect do not tell yet which of several labels it reaches.
// It is tried again until nothing changes. fail reports an error.
type pendingRow struct {
	row, sup *types.EffectRow
	at       diag.Span // the call, or the value that is passed
	fail     func(error)
	done     bool
}

// held reports whether an inclusion has to wait because it could reach a
// handler of which it is not decided yet which effect it handles.
func (b *body) held(p *pendingRow) bool {
	for _, he := range b.handlers {
		if !he.fitted && !known(he.targs) && len(p.reaching(he)) > 0 {
			return true
		}
	}
	return false
}

// reaching returns the labels of the row that could reach the handler; nil
// when the handler is not in the row's context.
func (p *pendingRow) reaching(he *handledEffect) []types.Type {
	inContext := false
	for _, l := range types.ZonkRow(p.sup).Labels {
		if types.Equal(l, he.label) {
			inContext = true
		}
	}
	if !inContext {
		return nil
	}
	var out []types.Type
	for _, l := range types.ZonkRow(p.row).Labels {
		if q, _ := labelQName(l); q == he.info.Name && types.Compatible(l, he.label) {
			out = append(out, l)
		}
	}
	return out
}

// fitHandler decides which effect a handler with unknown type arguments
// handles, from the effects the computation has. Before the arms are
// checked (final unset) it decides only when there is a single one. At the
// end of the body an effect is left out when another arm of the match
// handles it, or when handling it would leave another effect that the
// context does not allow; it is an error when more than one remains
// (SPEC.md section 7, "Several effects of one name").
func (c *checker) fitHandler(b *body, he *handledEffect, final bool) {
	if he.fitted || known(he.targs) || len(he.arms) == 0 || (he.dup != nil && !final) {
		he.fitted = he.fitted || final
		return
	}
	var rows []*pendingRow
	var cands []types.Type
	unknown := false
	for _, p := range b.pending {
		if p.done {
			continue
		}
		ls := p.reaching(he)
		if len(ls) > 0 {
			rows = append(rows, p)
		}
		for _, l := range ls {
			for _, m := range types.FreeMetas(l) {
				if d := c.literalDefault(m); final && d != nil {
					m.Ref = d
				}
			}
			if len(types.FreeMetas(l)) > 0 {
				unknown = true
			} else if !containsType(cands, l) {
				cands = append(cands, l)
			}
		}
	}
	he.fitted = final
	if !final {
		if len(cands) == 1 && !unknown {
			_ = c.supply.Unify(he.label, cands[0])
		}
		return
	}
	var fit []types.Type
	for _, l := range cands {
		ok := true
		if he.dup != nil {
			for _, o := range he.dup.effs {
				ok = ok && (o == he || !types.Equal(o.label, l))
			}
		}
		for _, p := range rows {
			ok = ok && p.allowsWithout(he, l)
		}
		if ok {
			fit = append(fit, l)
		}
	}
	switch {
	case len(fit) == 1 || (len(fit) == 0 && len(cands) > 0 && he.dup == nil):
		if len(fit) == 0 {
			fit = cands // no choice works: the effect left over is reported
		}
		_ = c.supply.Unify(he.label, fit[0])
	case len(fit) > 1:
		var shown []string
		for _, l := range fit {
			shown = append(shown, c.show(l)[0])
		}
		for _, op := range he.info.Ops {
			if a := he.arms[op.Name]; a != nil {
				c.ambiguousArm(a)
				c.addNote("it could be %s", strings.Join(shown, " or "))
				break
			}
		}
		setErrors(he.targs)
	}
}

func containsType(ts []types.Type, t types.Type) bool {
	for _, u := range ts {
		if types.Equal(u, t) {
			return true
		}
	}
	return false
}

// allowsWithout reports whether the row fits its context when the handler
// takes the label taken: every other label of the effect needs another
// place there.
func (p *pendingRow) allowsWithout(he *handledEffect, taken types.Type) bool {
	sup := types.ZonkRow(p.sup)
	if sup.Tail != nil {
		if _, open := types.Resolve(sup.Tail).(*types.Meta); open {
			return true
		}
	}
	for _, l := range p.reaching(he) {
		if types.Equal(l, taken) {
			continue
		}
		place := false
		for _, o := range sup.Labels {
			if q, _ := labelQName(o); q == he.info.Name && !types.Equal(o, he.label) && types.Compatible(l, o) {
				place = true
			}
		}
		if !place {
			return false
		}
	}
	return true
}

// eachPending tries the undecided inclusions with try until that solves
// nothing more. try reports whether the inclusion is settled for good.
func (c *checker) eachPending(b *body, try func(*pendingRow) (bool, error)) {
	progress := true
	for n := 0; progress && c.again(b, n); n++ {
		binds, n := c.supply.Binds(), len(b.pending)
		for i := 0; i < len(b.pending); i++ {
			p := b.pending[i]
			if p.done || b.held(p) {
				continue
			}
			settled, err := try(p)
			if err != nil {
				p.done = true
				p.fail(err)
			} else if settled {
				p.done = true
			}
		}
		progress = c.supply.Binds() != binds || len(b.pending) != n
	}
}

// retryRows passes effects on through the undecided inclusions.
func (c *checker) retryRows(b *body) {
	c.eachPending(b, func(p *pendingRow) (bool, error) {
		pending, err := c.supply.SubRowDeferred(p.row, p.sup)
		return !pending, err
	})
}

// settleRows solves the inclusions of a body. Rows only grow while they are
// solved, and each gets no more than an inclusion asks for, so the result is
// the smallest solution and does not depend on the order (doc/decisions-
// check.md, "Effect rows"). First come the labels that inference makes
// clear, then handlers and places, what waits for a type that nothing told
// (an error, mostly), labels known only as the types of integer
// literals, then labels that stayed ambiguous (E0409), and row variables
// last, because one closes the row it is put into.
func (c *checker) settleRows(b *body) {
	retry := func() { c.settleKnown(b) }
	for _, d := range b.dups {
		c.placeArms(d)
	}
	for i := len(b.handlers) - 1; i >= 0; i-- { // inner matches first
		c.fitHandler(b, b.handlers[i], true)
		retry()
	}
	for i := len(b.places) - 1; i >= 0; i-- {
		c.fitPlace(b, b.places[i])
		retry()
	}
	for n := 0; c.again(b, n); n++ {
		at := c.otherPlace(b)
		if at == nil {
			break
		}
		unknown, reach := types.FreeMetas(at.label), len(c.reachPlace(b, at))
		c.fitPlace(b, at)
		if slices.Equal(unknown, types.FreeMetas(at.label)) && reach == len(c.reachPlace(b, at)) {
			break // nothing decides it; the steps below report what is left
		}
		retry()
	}
	for _, p := range b.pending {
		if !p.done {
			c.fitLabels(b, p)
		}
	}
	retry()
	for n := 0; c.again(b, n) && c.force(b, false); n++ {
		retry()
	}
	defaulted := false
	for _, p := range b.pending {
		if p.done {
			continue
		}
		for _, l := range types.ZonkRow(p.row).Labels {
			for _, m := range types.FreeMetas(l) {
				if d := c.literalDefault(m); d != nil {
					m.Ref = d
					defaulted = true
				}
			}
		}
	}
	if defaulted {
		retry()
	}
	for _, d := range b.dups {
		c.checkDistinct(d)
	}
	c.eachPending(b, func(p *pendingRow) (bool, error) { return false, c.supply.SubRowLabels(p.row, p.sup) })
	c.eachPending(b, func(p *pendingRow) (bool, error) { return false, c.supply.SubRow(p.row, p.sup) })
	for _, at := range b.places {
		neverPerformed(at.label)
	}
	b.pending = nil
}

func (c *checker) effectError(x *ctx, span diag.Span, row *types.EffectRow, fn core.Expr, err error) {
	ue, ok := err.(*types.UnifyError)
	if ok && ue.Kind == types.AmbiguousEffect {
		c.ambiguousEffect(x, span, ue)
		return
	}
	if !ok || ue.Kind != types.MissingEffect {
		c.mismatch(span, x.amb, row, err)
		return
	}
	if !c.reportSecond(x, span, row, fn, ue.LabelType) {
		c.reportUnhandled(x, span, ue)
	}
}

// reportSecond reports an effect that the context allows but the call needs
// more often: a function that requires Fail<e> itself and is given an action
// with its own Fail<e>. It returns false when that is not the problem.
func (c *checker) reportSecond(x *ctx, span diag.Span, row *types.EffectRow, fn core.Expr, label types.Type) bool {
	if label == nil || types.ContainsError(label) || types.ContainsError(x.amb) {
		return false
	}
	count := func(r *types.EffectRow) int {
		n := 0
		for _, l := range types.ZonkRow(r).Labels {
			if types.Equal(l, label) {
				n++
			}
		}
		return n
	}
	allowed, needed := count(x.amb), count(row)
	if allowed == 0 || needed <= allowed {
		return false
	}
	shown := c.show(label)[0]
	d := diag.Errorf(CodeUnhandledEffect, span, "this call needs %s %d times, but only %d is allowed here", shown, needed, allowed)
	name, decl := c.calleeDecl(fn)
	own, params := effectBesideRow(c.schemeOf(fn), label)
	if own == nil {
		c.add(d.WithNote("each is an effect of its own, with its own handler"))
		return true
	}
	d.Message = fmt.Sprintf("the %s of the function given to %s is a second one, beside the %s that %s requires itself", shown, name, shown, name)
	f := c.schemeOf(fn).Type.(*types.Func)
	named := *f.Params[params[0]].(*types.Func)
	named.Effects = &types.EffectRow{Labels: append([]types.Type{own}, named.Effects.Labels...), Tail: named.Effects.Tail}
	p := c.printer()
	d = d.WithNote("the row variable %s stands for the effects of that function, so %s would perform %s twice, with two handlers", p.Type(named.Effects.Tail), name, shown).
		WithNote("to make them the same effect, name it in the type of the parameter too: %s", p.Type(&named))
	if decl != nil {
		var edits []diag.TextEdit
		for _, i := range params {
			t := decl.Params[i].Type
			for {
				q, ok := t.(*syntax.ParenType)
				if !ok {
					break
				}
				t = q.Inner
			}
			if ft, ok := t.(*syntax.FuncType); ok && ft.Reqs != nil && len(ft.Reqs.Items) > 0 {
				at := ft.Reqs.Items[0].Span()
				edits = append(edits, diag.TextEdit{Span: diag.Span{File: at.File, Start: at.Start, End: at.Start}, NewText: p.Type(own) + ", "})
			}
		}
		if len(edits) == len(params) {
			d = d.WithRelated(decl.Name.Span(), "%s is declared here", name).
				WithFix("name "+p.Type(own)+" in the parameter of "+name, edits...)
		}
	}
	c.add(d)
	return true
}

// effectBesideRow looks for the cause of a repeated effect in a function's
// declaration: it lists the effect of label next to a row variable, and has
// function parameters with that variable which do not list the effect. It
// returns the effect as declared and the positions of those parameters.
func effectBesideRow(sc *types.Scheme, label types.Type) (own types.Type, params []int) {
	if sc == nil {
		return nil, nil
	}
	f, ok := sc.Type.(*types.Func)
	if !ok || f.Effects == nil || f.Effects.Tail == nil {
		return nil, nil
	}
	q, _ := labelQName(label)
	find := func(r *types.EffectRow) types.Type {
		for _, l := range r.Labels {
			if lq, _ := labelQName(l); lq == q && types.Compatible(generic(l), label) {
				return l
			}
		}
		return nil
	}
	if own = find(f.Effects); own == nil {
		return nil, nil
	}
	for i, p := range f.Params {
		if pf, ok := p.(*types.Func); ok && pf.Effects != nil && pf.Effects.Tail == f.Effects.Tail && find(pf.Effects) == nil {
			params = append(params, i)
		}
	}
	if len(params) == 0 {
		return nil, nil
	}
	return own, params
}

// generic replaces the variables of a declared type by unknowns.
func generic(t types.Type) types.Type {
	sub := map[*types.Var]types.Type{}
	for _, v := range types.FreeVars(t) {
		sub[v] = &types.Meta{Kind: v.Kind}
	}
	return types.Subst(t, sub)
}

// calleeDecl returns the name of a called function or method, and its
// declaration when it is in this module.
func (c *checker) calleeDecl(fn core.Expr) (string, *syntax.FuncDecl) {
	switch fn := fn.(type) {
	case *core.DictApp:
		return c.calleeDecl(fn.Fn)
	case *core.Global:
		name := c.qualify(fn.Name)
		if td := c.defByName[fn.Name.Name]; td != nil && fn.Name.Module == c.name {
			return name, td.fn
		}
		return name, nil
	case *core.Method:
		name := c.qualify(fn.Class) + "." + fn.Name
		for _, lc := range c.classes {
			if lc.info.Name == fn.Class && fn.Index < len(lc.methods) {
				return name, lc.methods[fn.Index]
			}
		}
		return name, nil
	}
	return "the function", nil
}

func (c *checker) reportUnhandled(x *ctx, span diag.Span, ue *types.UnifyError) {
	lt := ue.LabelType
	if lt == nil || types.ContainsError(lt) || types.ContainsError(x.amb) {
		return
	}
	if o := x.origin; o != nil && o.callback != nil {
		span = o.callback.where(lt, span)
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
	if len(types.ZonkRow(x.amb).Labels) == 0 && types.ZonkRow(x.amb).Tail == nil {
		amb = "nothing: it is pure"
	}
	// The same effect with other type arguments is not the same effect.
	var others []string
	q, _ := labelQName(lt)
	for _, l := range types.ZonkRow(x.amb).Labels {
		if lq, _ := labelQName(l); !isRowVar && lq == q && !slices.Contains(others, c.show(l)[0]) {
			others = append(others, c.show(l)[0])
		}
	}
	var d diag.Diagnostic
	switch o.kind {
	case originValue:
		d = diag.Errorf(CodeEffectfulTopLevel, span, "the top-level value %s cannot perform effects, but this performs %s", o.name, label).
			WithNote("a constant must be pure: make it a function, `T %s() { ... }`, or handle the effect", o.name)
	case originSig:
		d = diag.Errorf(CodeUnhandledEffect, span, "%s: %s does not require it", what, o.name)
		d = d.WithRelated(o.span, "%s may perform %s", o.name, onlyUnlessNothing(amb))
		if runtimeEffect(lt) && o.name == "main" {
			d = d.WithNote("main lists what the program does outside itself: main[Go, Async]()")
		} else if q == (types.QName{Module: types.PreludeModule, Name: "Fail"}) {
			d = d.WithNote("try(() -> action()) turns the failure into a value, Ok(value) or Err(error); or let the callers of %s decide and add it to its requirements", o.name)
		} else if runtimeEffect(lt) {
			d = d.WithNote("nothing handles %s but the program's start: add it to the requirements of %s and of its callers up to main, or make the call where %s is there already", label, o.name, label)
		} else {
			d = d.WithNote("handle it with a match that has an arm for each of its operations, or add it to the requirements of %s", o.name)
		}
		if !isRowVar {
			if fix := c.addEffectFix(o.fn, label); fix != nil {
				d = d.WithFix("add "+label+" to the requirements of "+o.name, *fix)
			}
		}
	case originMethod:
		d = diag.Errorf(CodeUnhandledEffect, span, "%s: the method type allows %s", what, onlyUnlessNothing(amb)).
			WithRelated(o.span, "the method's type")
	case originGuard:
		d = diag.Errorf(CodeUnhandledEffect, span, "a guard must be pure, but this performs %s", label).
			WithNote("bind the value before the match, or test it in the body of the arm")
	case originExpected:
		d = diag.Errorf(CodeUnhandledEffect, span, "%s: this function is expected to perform %s", what, onlyUnlessNothing(amb)).
			WithRelated(o.span, "the function")
	default:
		d = diag.Errorf(CodeUnhandledEffect, span, "%s here: this may perform %s", what, onlyUnlessNothing(amb))
	}
	if len(others) > 0 {
		d.Message += "; " + strings.Join(others, " and ") + " is a different effect"
		d = d.WithNote("effects of one name are told apart by their type arguments")
	}
	c.add(d)
}

// performed is an expression inside a function passed to Go and the effects
// it performs.
type performed struct {
	span diag.Span
	row  *types.EffectRow
}

// where returns the expression in the function that performs label, or span
// when a nested function does.
func (o *ambOrigin) where(label types.Type, span diag.Span) diag.Span {
	for _, p := range o.performed {
		r := types.ZonkRow(p.row)
		if containsType(r.Labels, label) || r.Tail != nil && types.Equal(r.Tail, label) {
			return p.span
		}
	}
	return span
}

// addEffectFix adds an effect to a function's requirement brackets.
func (c *checker) addEffectFix(fn *syntax.FuncDecl, label string) *diag.TextEdit {
	if fn == nil || (fn.Reqs != nil && len(fn.Reqs.Items) == 0) {
		return nil
	}
	if fn.Reqs == nil {
		at := fn.Name.Span()
		at.Start = at.End
		return &diag.TextEdit{Span: at, NewText: "[" + label + "]"}
	}
	last := fn.Reqs.Items[len(fn.Reqs.Items)-1].Span().End
	return &diag.TextEdit{Span: diag.Span{File: fn.Reqs.Span().File, Start: last, End: last}, NewText: ", " + label}
}

func onlyUnlessNothing(amb string) string {
	if strings.HasPrefix(amb, "nothing") {
		return amb
	}
	return "only " + amb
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

// handledEffect is one effect a match handles: a label with its own type
// arguments, and its arm for each operation.
type handledEffect struct {
	info  *types.EffectInfo
	label types.Type
	targs []types.Type
	hd    *core.Handler
	arms  map[string]*handlerArm
	first *syntax.OpArm
	// fitted is set once it is decided which of several effects of the name
	// it handles; dup is the group it belongs to, if any.
	fitted bool
	dup    *dupHandlers
}

// handlerArm is an operation arm and the effect type arguments its body was
// checked at.
type handlerArm struct {
	src    *syntax.OpArm
	op     *types.OpInfo
	targs  []types.Type
	clause *core.Clause
}

// dupHandlers are the handlers of one match for several effects of one
// name, Fail<String> and Fail<Go.Error>. The types in the arms tell which
// arm belongs to which (SPEC.md section 7, "Several effects of one name").
// When the effect has several operations the arms are sorted into effects
// once the types are known (placed is false until then).
type dupHandlers struct {
	effs   []*handledEffect
	arms   []*handlerArm
	placed bool
}

func (c *checker) newHandled(e *types.EffectInfo, first *syntax.OpArm) *handledEffect {
	targs := c.effectArgs(e)
	return &handledEffect{info: e, targs: targs, label: types.Apply(effectCon(e), targs...),
		hd: &core.Handler{Effect: e.Name, TypeArgs: targs}, arms: map[string]*handlerArm{}, first: first}
}

func (c *checker) effectArgs(e *types.EffectInfo) []types.Type {
	var targs []types.Type
	for _, p := range e.Params {
		targs = append(targs, c.supply.Meta(p.Kind, level))
	}
	return targs
}

// handlerOp resolves the effect and operation an arm names.
//
// An operation the effect does not have is reported, and then taken for the
// only one that no arm of the match names, so that the match is not said to
// leave that out, too.
func (c *checker) handlerOp(arm *syntax.OpArm, e *syntax.Match) (*types.EffectInfo, *types.OpInfo) {
	ent, ok := c.lookupType(arm.Effect)
	if !ok {
		return nil, nil
	}
	if ent.effect == nil {
		c.add(diag.Errorf(CodeUnknownOperation, arm.Effect.Span(), "%s is a %s, not an effect", arm.Effect.String(), ent.what()).
			WithNote("an arm `Name.operation(...) -> ...` handles an operation of an effect"))
		return nil, nil
	}
	if m := ent.member(arm.Op.Text); m != nil {
		return ent.effect, m.op
	}
	d := diag.Errorf(CodeUnknownOperation, arm.Op.Span(), "the effect %s has no operation %s", arm.Effect.String(), arm.Op.Text)
	d = c.suggest(d, arm.Op.Span(), arm.Op.Text, ent.memberNames())
	if d.Fix == nil {
		d = d.WithNote("its operations: %s", joinNames(ent.memberNames()))
	}
	c.add(d)
	named := map[string]bool{}
	for _, a := range e.Arms {
		if o, ok := a.(*syntax.OpArm); ok && o.Effect.String() == arm.Effect.String() {
			named[o.Op.Text] = true
		}
	}
	var left []*valueEnt
	for _, op := range ent.effect.Ops {
		if !named[op.Name] {
			left = append(left, ent.member(op.Name))
		}
	}
	if len(left) == 1 && len(left[0].op.Params) == len(arm.Params) {
		return ent.effect, left[0].op
	}
	return nil, nil
}

// handledEffects groups the operation arms of a match by effect. An effect
// with type parameters may be handled more than once, at different types.
func (c *checker) handledEffects(e *syntax.Match) (effs []*handledEffect, dups []*dupHandlers, resultArms []syntax.Arm) {
	type group struct {
		info *types.EffectInfo
		arms []*handlerArm
	}
	var groups []*group
	byName := map[types.QName]*group{}
	for _, a := range e.Arms {
		arm, ok := a.(*syntax.OpArm)
		if !ok {
			resultArms = append(resultArms, a)
			continue
		}
		info, op := c.handlerOp(arm, e)
		if op == nil {
			continue
		}
		g := byName[info.Name]
		if g == nil {
			g = &group{info: info}
			byName[info.Name] = g
			groups = append(groups, g)
		}
		if len(info.Params) == 0 {
			dup := false
			for _, prev := range g.arms {
				if prev.op == op {
					c.duplicateArm(arm, prev.src, op)
					dup = true
				}
			}
			if dup {
				continue
			}
		}
		g.arms = append(g.arms, &handlerArm{src: arm, op: op})
	}
	for _, g := range groups {
		count := map[string]int{}
		n := 1
		for _, a := range g.arms {
			count[a.op.Name]++
			n = max(n, count[a.op.Name])
		}
		if n == 1 {
			he := c.newHandled(g.info, g.arms[0].src)
			for _, a := range g.arms {
				a.targs = he.targs
				he.arms[a.op.Name] = a
			}
			c.completeHandler(he)
			effs = append(effs, he)
			continue
		}
		d := &dupHandlers{arms: g.arms}
		for i := 0; i < n; i++ {
			he := c.newHandled(g.info, g.arms[0].src)
			he.dup = d
			d.effs = append(d.effs, he)
		}
		if len(g.info.Ops) == 1 {
			d.placed = true
			for i, a := range g.arms {
				d.effs[i].first, a.targs = a.src, d.effs[i].targs
				d.effs[i].arms[a.op.Name] = a
			}
		} else {
			for _, a := range g.arms {
				a.targs = c.effectArgs(g.info)
			}
		}
		effs = append(effs, d.effs...)
		dups = append(dups, d)
	}
	return effs, dups, resultArms
}

func (c *checker) duplicateArm(arm, prev *syntax.OpArm, op *types.OpInfo) {
	c.add(diag.Errorf(CodeDuplicateClause, arm.Effect.Span().Join(arm.Op.Span()), "the operation %s.%s is handled twice", arm.Effect.String(), op.Name).
		WithRelated(prev.Effect.Span().Join(prev.Op.Span()), "first arm"))
}

// completeHandler reports the operations a handled effect has no arm for.
func (c *checker) completeHandler(he *handledEffect) {
	var missing []string
	for _, op := range he.info.Ops {
		if he.arms[op.Name] == nil {
			missing = append(missing, op.Name)
		}
	}
	if len(missing) == 0 {
		return
	}
	name := he.first.Effect.String()
	d := diag.Errorf(CodeIncompleteHandler, he.first.Effect.Span().Join(he.first.Op.Span()), "this match handles %s but has no arm for %s",
		c.show(he.label)[0], strings.Join(missing, ", "))
	if len(he.info.Params) > 0 {
		d.Message = "this match handles " + name + " but has no arm for " + strings.Join(missing, ", ")
	}
	d = d.WithNote("a match that handles an effect needs an arm for every operation of it")
	for _, op := range he.info.Ops {
		if he.arms[op.Name] == nil {
			d = d.WithNote("add an arm `%s.%s(%s) -> ...`", name, op.Name, strings.Repeat("_, ", max(len(op.Params)-1, 0))+underscoreIf(len(op.Params) > 0))
		}
	}
	c.add(d)
}

// inferHandlingMatch checks a match with operation arms (SPEC.md section 7)
// and elaborates it to core.Handle (doc/architecture.md, "Handling
// match").
func (c *checker) inferHandlingMatch(x *ctx, e *syntax.Match, want types.Type) (core.Expr, types.Type) {
	effs, dups, resultArms := c.handledEffects(e)
	x.b.dups = append(x.b.dups, dups...)

	// The handled computation runs with the handled effects added to the
	// ambient row.
	labels := make([]types.Type, len(effs))
	for i, he := range effs {
		labels[i] = he.label
	}
	inner := *x
	inner.amb = &types.EffectRow{Labels: labels, Tail: x.amb}
	x.b.handlers = append(x.b.handlers, effs...)
	// Once the computation is checked, its row usually tells which effect an
	// arm handles, which helps to check the arm.
	open := c.openInside(x.b)
	scrutinized := func() {
		c.retryRows(x.b)
		for _, he := range effs {
			if !open(he.label) {
				c.fitHandler(x.b, he, false)
			}
		}
		c.retryRows(x.b)
	}

	c.nextHandle++
	id := c.nextHandle
	var action core.Expr
	var at, result types.Type
	out := &core.Handle{Info: core.Info{Span: e.Span()}, ID: id}
	switch {
	case len(resultArms) > 0:
		action, at = c.infer(&inner, e.Scrutinee)
		scrutinized()
		v := c.freshVar("result", at)
		rt, arms := c.resultArms(x, resultArms, at, want)
		m := &core.Match{Info: core.Info{Span: e.Span(), Type: rt},
			Scrutinee: &core.Local{Info: core.Info{Span: e.Scrutinee.Span(), Type: at}, Var: v}, Arms: arms}
		x.b.late = append(x.b.late, func() { c.exhaustiveArms(e, resultArms, m, at) })
		out.Return = &core.ReturnClause{Span: e.Span(), Param: v, Body: m}
		result = rt
	case want != nil:
		action = c.check(&inner, e.Scrutinee, want)
		scrutinized()
		result = want
	default:
		action, at = c.infer(&inner, e.Scrutinee)
		scrutinized()
		result = at
	}
	out.Body, out.Type = action, result

	for _, he := range effs {
		out.Effects = append(out.Effects, he.hd)
		for _, op := range he.info.Ops {
			if a := he.arms[op.Name]; a != nil {
				c.handlerClause(x, he.info, a, id, result)
				if a.clause != nil {
					he.hd.Clauses = append(he.hd.Clauses, a.clause)
				}
			}
		}
	}
	for _, d := range dups {
		if d.placed {
			continue
		}
		for _, a := range d.arms {
			c.handlerClause(x, d.effs[0].info, a, id, result)
		}
	}
	return out, result
}

// handlerClause checks the body of an operation arm.
func (c *checker) handlerClause(x *ctx, e *types.EffectInfo, a *handlerArm, id int, result types.Type) {
	arm, op := a.src, a.op
	sub := map[*types.Var]types.Type{}
	for i, p := range e.Params {
		sub[p] = a.targs[i]
	}
	for _, v := range op.Vars {
		sub[v] = c.supply.Var(v.Name, v.Kind)
	}
	ps := make([]types.Type, len(op.Params))
	for i, p := range op.Params {
		ps[i] = types.Subst(p, sub)
	}
	res := types.Subst(op.Result, sub)
	name := arm.Effect.String() + "." + op.Name
	if len(arm.Params) != len(ps) {
		c.errorf(CodePatternArity, arm.Span(), "the operation %s takes %d argument%s, but the arm has %d",
			name, len(ps), plural(len(ps)), len(arm.Params))
		return
	}
	params, en, lets := c.bindParams(x, arm.Params, ps)
	cx := *x
	cx.env = en
	cx.clause = &clauseCtx{id: id, result: result}
	cx.lambdaInClause = false
	var body core.Expr
	if returnsAnything(op) && !alwaysAborts(arm.Body) {
		// The caller expects a value of any type it likes: there is none.
		at := arm.Body.Span()
		before := len(c.diags)
		c.infer(&cx, arm.Body)
		if len(c.diags) > before {
			// What is wrong inside may be the abort itself.
			a.clause = &core.Clause{Span: arm.Span(), Op: op.Name, Index: op.Index, Params: params, Body: errExpr(at)}
			return
		}
		c.add(diag.Errorf(CodeMustAbort, at, "the arm for %s must abort", name).
			WithNote("%s never returns to its caller, so there is no value the arm could give it", name).
			WithFix("abort with this value", diag.TextEdit{Span: diag.Span{File: at.File, Start: at.Start, End: at.Start}, NewText: "abort "}))
		body = errExpr(at)
	} else {
		body = c.check(&cx, arm.Body, res)
	}
	a.clause = &core.Clause{Span: arm.Span(), Op: op.Name, Index: op.Index, Params: params,
		Body: withLets(arm.Body.Span(), res, lets, body)}
}

// returnsAnything reports whether an operation returns a value of any type its
// caller likes, as Fail.raise does. In `a pick(a left, a right)` the type is
// that of the arguments, so an arm may have such a value.
func returnsAnything(op *types.OpInfo) bool {
	v, ok := op.Result.(*types.Var)
	if !ok || !slices.Contains(op.Vars, v) {
		return false
	}
	for _, p := range op.Params {
		if slices.Contains(types.FreeVars(p), v) {
			return false
		}
	}
	return true
}

// alwaysAborts reports whether every way through an arm's body ends in
// abort.
func alwaysAborts(e syntax.Expr) bool {
	switch e := e.(type) {
	case *syntax.Abort, *syntax.BadExpr:
		return true
	case *syntax.Paren:
		return alwaysAborts(e.Inner)
	case *syntax.Block:
		return e.Result != nil && alwaysAborts(e.Result)
	case *syntax.If:
		return e.Else != nil && alwaysAborts(e.Then) && alwaysAborts(e.Else)
	case *syntax.Match:
		for _, a := range e.Arms {
			switch a := a.(type) {
			case *syntax.PatternArm:
				if !alwaysAborts(a.Body) {
					return false
				}
			case *syntax.ElseArm:
				if !alwaysAborts(a.Body) {
					return false
				}
			case *syntax.OpArm:
				// An arm of a match inside: its value goes elsewhere. The
				// result of that match is what its other arms give.
			}
		}
		return hasResultArm(e)
	}
	return false
}

func hasResultArm(e *syntax.Match) bool {
	for _, a := range e.Arms {
		if _, isOp := a.(*syntax.OpArm); !isOp {
			return true
		}
	}
	return false
}

func known(ts []types.Type) bool {
	for _, t := range ts {
		if len(types.FreeMetas(t)) > 0 {
			return false
		}
	}
	return true
}

func sameTypes(a, b []types.Type) bool {
	for i := range a {
		if !types.Equal(a[i], b[i]) {
			return false
		}
	}
	return true
}

// placeArms sorts the arms of an effect with several operations into the
// effects of that name the match handles: arms of equal, known types belong
// together, and an arm whose types say nothing goes to the only effect that
// still lacks its operation.
func (c *checker) placeArms(d *dupHandlers) {
	if d.placed {
		return
	}
	d.placed = true
	put := func(he *handledEffect, a *handlerArm) {
		if len(he.arms) == 0 {
			he.first = a.src
		}
		he.arms[a.op.Name] = a
		for i := range he.targs {
			_ = c.supply.Unify(he.targs[i], a.targs[i])
		}
	}
	var open []*handlerArm
	used := 0
	for _, a := range d.arms {
		if !known(a.targs) {
			open = append(open, a)
			continue
		}
		var home *handledEffect
		for _, he := range d.effs[:used] {
			if sameTypes(he.targs, a.targs) {
				home = he
			}
		}
		if home == nil && used < len(d.effs) {
			home = d.effs[used]
			used++
		}
		switch {
		case home == nil:
			c.errorf(CodeDuplicateClause, a.src.Op.Span(), "the arms for %s handle more effects than there are arms for each operation", a.src.Effect.String())
		case home.arms[a.op.Name] != nil:
			c.duplicateArm(a.src, home.arms[a.op.Name].src, a.op)
		default:
			put(home, a)
		}
	}
	for _, a := range open {
		var homes []*handledEffect
		for _, he := range d.effs {
			if he.arms[a.op.Name] == nil {
				homes = append(homes, he)
			}
		}
		if len(homes) != 1 {
			c.ambiguousArm(a)
			continue
		}
		put(homes[0], a)
	}
	for _, he := range d.effs {
		if len(he.arms) == 0 {
			setErrors(he.targs)
			continue
		}
		c.completeHandler(he)
		for _, op := range he.info.Ops {
			if a := he.arms[op.Name]; a != nil && a.clause != nil {
				he.hd.Clauses = append(he.hd.Clauses, a.clause)
			}
		}
	}
}

// checkDistinct reports effects of one name in a match that turned out
// equal, or whose types were never determined.
func (c *checker) checkDistinct(d *dupHandlers) {
	for i, he := range d.effs {
		if len(he.arms) == 0 {
			continue
		}
		if !known(he.targs) {
			for _, op := range he.info.Ops {
				if a := he.arms[op.Name]; a != nil {
					c.ambiguousArm(a)
					break
				}
			}
			setErrors(he.targs)
			continue
		}
		for _, prev := range d.effs[:i] {
			if len(prev.arms) > 0 && known(prev.targs) && sameTypes(prev.targs, he.targs) && !types.ContainsError(he.label) {
				for _, op := range he.info.Ops {
					if a, b := he.arms[op.Name], prev.arms[op.Name]; a != nil && b != nil {
						c.duplicateArm(a.src, b.src, op)
						c.addNote("both arms handle %s", c.show(he.label)[0])
						break
					}
				}
			}
		}
	}
}

func (c *checker) ambiguousArm(a *handlerArm) {
	name := a.src.Effect.String()
	c.add(diag.Errorf(CodeAmbiguousEffect, a.src.Effect.Span().Join(a.src.Op.Span()), "it is not known which %s this arm handles", name).
		WithNote("an arm handles the effect its types fit, and nothing in this arm tells them apart").
		WithNote("state the type with a binding in the arm, for example `String text = message`; if both arms are for the same effect, one of them is too many"))
	setErrors(a.targs)
}

func underscoreIf(b bool) string {
	if b {
		return "_"
	}
	return ""
}

// ambiguousEffect reports an effect label whose type arguments were never
// determined while the context row holds several labels of that effect it
// could reach (SPEC.md section 7, "Several effects of one name").
func (c *checker) ambiguousEffect(x *ctx, span diag.Span, ue *types.UnifyError) {
	if types.ContainsError(ue.LabelType) {
		return
	}
	q, _ := labelQName(ue.LabelType)
	var cands []types.Type
	for _, l := range types.ZonkRow(x.amb).Labels {
		if lq, _ := labelQName(l); lq == q {
			cands = append(cands, l)
		}
	}
	c.unknownEffect(span, q, cands)
}

// unknownEffect reports an operation of the effect q that could reach several.
func (c *checker) unknownEffect(span diag.Span, q types.QName, labels []types.Type) {
	var cands []string
	for _, l := range labels {
		cands = append(cands, c.show(l)[0])
	}
	d := diag.Errorf(CodeAmbiguousEffect, span, "it is not known which %s this reaches: %s", c.qualify(q), strings.Join(cands, " or "))
	d = d.WithNote("an operation reaches the effect whose type arguments match the call; here they are never determined")
	d = d.WithNote("state the type with a binding before the call, for example `%s value = ...`, and pass that value", firstArgName(cands))
	c.add(d)
}

// firstArgName suggests the type of a typed binding from the first
// candidate label: the type argument of Fail<String> is String.
func firstArgName(cands []string) string {
	if len(cands) == 0 {
		return "T"
	}
	s := cands[0]
	if i := strings.IndexByte(s, '<'); i >= 0 && strings.HasSuffix(s, ">") {
		return s[i+1 : len(s)-1]
	}
	return s
}
