package check

import (
	"cmp"
	"slices"
	"strings"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// Messages about an effect that is there twice. A function that requires Log and
// takes an action with a row variable, run[Log, r](a fn[r]() action), needs two
// handlers of Log when the action logs, too (SPEC.md section 7, "Handlers and
// row variables"). Mostly one is meant, and the type of the parameter should name
// it. The effect is found missing at the outermost call that it reaches, which can
// be far from the call that made two of one: this file looks for that one.

// effectCall is an expression with effects, or the matched expression of a match
// that handles some.
type effectCall struct {
	// span is what messages speak of, for a step "with" its own line; what is
	// inside the call lies in whole.
	span, whole diag.Span
	row         *types.EffectRow
	amb         *types.EffectRow // what may be performed where it stands
	// fn is the called function and args what it is given, nil for an
	// operation; given are the arguments as written.
	fn    core.Expr
	args  []core.Expr
	given []*syntax.Arg
	// gives is the type of its result, where that is known.
	gives types.Type
	// handles are the effects that the match around span handles.
	handles []*handledEffect
}

// leak is a call that asks for an effect twice, and how many of the two reach
// the place that was looked at. server is the innermost call or match that
// handles one of them on the way.
type leak struct {
	call   *effectCall
	n      int
	server *effectCall
}

func within(a, b diag.Span) bool {
	return a.File == b.File && a.Start.Offset >= b.Start.Offset && a.End.Offset <= b.End.Offset
}

func size(s diag.Span) int { return s.End.Offset - s.Start.Offset }

// around lists the calls and matches around at, the innermost first.
func (b *body) around(at diag.Span) []*effectCall {
	var out []*effectCall
	for _, k := range b.calls {
		if within(at, k.whole) && (k.handles != nil || size(k.whole) > size(at)) {
			out = append(out, k)
		}
	}
	slices.SortStableFunc(out, func(a, b *effectCall) int {
		if n := cmp.Compare(size(a.whole), size(b.whole)); n != 0 {
			return n
		}
		return len(a.handles) - len(b.handles) // a match is around what it looks at
	})
	return out
}

// named counts the effects of a declared row that label can be.
func named(r *types.EffectRow, label types.Type) int {
	n := 0
	if r != nil {
		for _, l := range r.Labels {
			if sameName(l, label) && types.Compatible(generic(l), label) {
				n++
			}
		}
	}
	return n
}

func sameName(a, b types.Type) bool {
	p, pok := labelQName(a)
	q, qok := labelQName(b)
	return pok && qok && p == q
}

// takes tells how many effects label a call or match k takes from the function
// at the span at inside it, and how many of these it needs itself.
func (c *checker) takes(k *effectCall, at diag.Span, label types.Type) (taken, needs int) {
	for _, he := range k.handles {
		if types.Equal(he.label, label) {
			taken++
		}
	}
	f, _ := c.declaredFunc(k.fn)
	if f == nil {
		return taken, 0
	}
	for i, a := range k.given {
		if i < len(f.Params) && within(at, syntax.Whole(a.Value)) {
			if p, ok := types.Resolve(f.Params[i]).(*types.Func); ok {
				taken += named(p.Effects, label)
			}
		}
	}
	return taken, min(taken, named(f.Effects, label))
}

// outOf follows the effects label of l from the span at out of the region around it.
func (c *checker) outOf(b *body, at, region diag.Span, l leak, label types.Type) leak {
	for _, k := range b.around(at) {
		if !within(k.whole, region) || k.handles != nil && k.whole == region {
			break
		}
		taken, needs := c.takes(k, at, label)
		taken = min(taken, l.n)
		if taken > needs && l.server == nil {
			l.server = k
		}
		l.n += min(needs, taken) - taken
	}
	return l
}

// valueOf notes the value that a binding gives a name.
func (b *body) valueOf(v *core.Var, value diag.Span) {
	if b.values == nil {
		b.values = map[*core.Var]diag.Span{}
	}
	b.values[v] = value
}

// leaksOf is leaks for the value of a name that performs label when it is called.
func (c *checker) leaksOf(b *body, x core.Expr, label types.Type, seen []*core.Var) []leak {
	if sel, ok := x.(*core.Select); ok {
		x = sel.Record
	}
	v, ok := x.(*core.Local)
	if !ok || slices.Contains(seen, v.Var) || !performs(types.Zonk(v.Var.Type), label) {
		return nil
	}
	value, ok := b.values[v.Var]
	if !ok {
		return nil
	}
	return c.leaks(b, value, label, append(slices.Clone(seen), v.Var))
}

// leaks lists the calls in a region that ask for label twice, also those in the
// values with a name that the region uses.
func (c *checker) leaks(b *body, region diag.Span, label types.Type, seen []*core.Var) []leak {
	var out []leak
	use := func(at diag.Span, x core.Expr) {
		if y, ok := x.(*coerceExpr); ok {
			x = y.x
		}
		for _, l := range c.leaksOf(b, x, label, seen) {
			out = append(out, c.outOf(b, at, region, l, label))
		}
	}
	for _, k := range b.calls {
		if k.row == nil || !within(k.whole, region) {
			continue
		}
		if n := countType(types.ZonkRow(k.row).Labels, label); n > 1 {
			if s := c.beside(k.fn, label); s != nil {
				out = append(out, c.outOf(b, k.whole, region, leak{call: k, n: n}, label))
			}
		}
		use(k.whole, k.fn)
		for i, a := range k.given {
			if i < len(k.args) {
				use(syntax.Whole(a.Value), k.args[i])
			}
		}
	}
	return out
}

// declaredFunc returns the type that a called function was declared with, where
// its row variable is still one, and the parameters or the type as written when
// they are in this module.
func (c *checker) declaredFunc(fn core.Expr) (*types.Func, []syntax.Type) {
	if fn == nil {
		return nil, nil
	}
	if sc := c.schemeOf(fn); sc != nil {
		f, _ := sc.Type.(*types.Func)
		_, decl := c.calleeDecl(fn)
		if f == nil || decl == nil || len(decl.Params) != len(f.Params) {
			return f, nil
		}
		var ps []syntax.Type
		for _, p := range decl.Params {
			ps = append(ps, p.Type)
		}
		return f, ps
	}
	if sel, ok := fn.(*core.Select); ok {
		if d := c.dataOf(sel.Data); d != nil && len(d.Ctors) == 1 {
			if i := slices.Index(d.Ctors[0].FieldNames, sel.Label); i >= 0 {
				f, _ := d.Ctors[0].Fields[i].(*types.Func)
				if t, ok := c.fieldSyntax(sel.Data, sel.Label).(*syntax.FuncType); ok && f != nil && len(t.Params) == len(f.Params) {
					return f, t.Params
				}
				return f, nil
			}
		}
	}
	f, _ := types.Resolve(core.TypeOf(fn)).(*types.Func)
	if v, ok := fn.(*core.Local); ok && f != nil && c.body != nil && c.body.owner != nil && c.body.owner.fn != nil {
		for _, p := range c.body.owner.fn.Params {
			if t, ok := unparen(p.Type).(*syntax.FuncType); ok && p.Name != nil && p.Name.Text == v.Var.Name && len(t.Params) == len(f.Params) {
				return f, t.Params
			}
		}
	}
	return f, nil
}

func unparen(t syntax.Type) syntax.Type {
	for {
		p, ok := t.(*syntax.ParenType)
		if !ok {
			return t
		}
		t = p.Inner
	}
}

// fieldSyntax is the type of a field as written, when its type is declared in
// this module.
func (c *checker) fieldSyntax(q types.QName, field string) syntax.Type {
	if q.Module != c.name {
		return nil
	}
	for _, d := range c.mod.Decls {
		if td, ok := d.(*syntax.TypeDecl); ok && td.Name.Text == q.Name && len(td.Variants) == 1 {
			for _, f := range td.Variants[0].Fields {
				if f.Name != nil && f.Name.Text == field {
					return unparen(f.Type)
				}
			}
		}
	}
	return nil
}

// besideRow is an effect that a function requires beside its row variable, and
// the parameters that have the variable without the effect.
type besideRow struct {
	own    types.Type // as declared
	row    *types.Var
	params []int
	fn     *types.Func
	src    []syntax.Type // the parameters as written, if in this module
}

func (c *checker) beside(fn core.Expr, label types.Type) *besideRow {
	f, src := c.declaredFunc(fn)
	if f == nil || f.Effects == nil || f.Effects.Tail == nil {
		return nil
	}
	r, ok := types.Resolve(f.Effects.Tail).(*types.Var)
	if !ok {
		return nil
	}
	s := &besideRow{row: r, fn: f, src: src}
	for _, l := range f.Effects.Labels {
		if sameName(l, label) && types.Compatible(generic(l), label) {
			s.own = l
			break
		}
	}
	if s.own == nil {
		return nil
	}
	for i, p := range f.Params {
		if withEffect(p, r, s.own, label) != nil {
			s.params = append(s.params, i)
		}
	}
	if len(s.params) == 0 {
		return nil
	}
	return s
}

// withEffect returns t with the effect own beside the row variable r wherever
// label is not named there; nil when that changes nothing.
func withEffect(t types.Type, r *types.Var, own, label types.Type) types.Type {
	changed := false
	var in func(types.Type) types.Type
	row := func(e *types.EffectRow) *types.EffectRow {
		if e == nil || e.Tail == nil || types.Resolve(e.Tail) != types.Type(r) || named(e, label) > 0 {
			return e
		}
		changed = true
		return &types.EffectRow{Labels: append([]types.Type{own}, e.Labels...), Tail: e.Tail}
	}
	in = func(t types.Type) types.Type {
		switch t := types.Resolve(t).(type) {
		case *types.Func:
			f := &types.Func{Result: in(t.Result), Effects: row(t.Effects)}
			for _, p := range t.Params {
				f.Params = append(f.Params, in(p))
			}
			return f
		case *types.App:
			if types.Resolve(t.Arg) == types.Type(r) {
				changed = true
				return &types.App{Fun: in(t.Fun), Arg: &types.EffectRow{Labels: []types.Type{own}, Tail: r}}
			}
			return &types.App{Fun: in(t.Fun), Arg: in(t.Arg)}
		case *types.EffectRow:
			return row(t)
		case *types.Each:
			return &types.Each{Fun: in(t.Fun), Of: in(t.Of), In: t.In}
		case *types.Tuple:
			u := &types.Tuple{}
			for _, e := range t.Elems {
				u.Elems = append(u.Elems, in(e))
			}
			return u
		case *types.Record:
			u := &types.Record{}
			for _, f := range t.Fields {
				u.Fields = append(u.Fields, f.WithType(in(f.Type)))
			}
			return u
		default:
			return t
		}
	}
	if out := in(t); changed {
		return out
	}
	return nil
}

// nameInType lists the edits that write text beside the row variable r in a type.
func (c *checker) nameInType(t syntax.Type, r, text string) []diag.TextEdit {
	var edits []diag.TextEdit
	items := func(ts []syntax.Type) {
		for _, i := range ts {
			if v, ok := i.(*syntax.TypeVar); ok && v.Name == r {
				edits = append(edits, c.insert(ts[0].Span().Start, text+", "))
			}
		}
	}
	var in func(syntax.Type)
	args := func(ts []syntax.Type) {
		for _, a := range ts {
			if v, ok := a.(*syntax.TypeVar); ok && v.Name == r {
				edits = append(edits, c.insert(a.Span().Start, "["+text+", "), c.insert(a.Span().End, "]"))
			} else {
				in(a)
			}
		}
	}
	in = func(t syntax.Type) {
		switch t := t.(type) {
		case *syntax.ParenType:
			in(t.Inner)
		case *syntax.FuncType:
			if t.Reqs != nil {
				items(t.Reqs.Items)
			}
			in(t.Result)
			for _, p := range t.Params {
				in(p)
			}
		case *syntax.RowType:
			items(t.Items)
		case *syntax.TypeName:
			args(t.Args)
		case *syntax.TypeVar:
			args(t.Args)
		case *syntax.TupleType:
			for _, e := range t.Elems {
				in(e)
			}
		case *syntax.RecordType:
			for _, f := range t.Fields {
				in(f.Type)
			}
		}
	}
	in(t)
	return edits
}

// reportSecond reports an effect that the context allows, or that is handled
// further in, but that is needed more often. It returns false when that is not
// the problem.
func (c *checker) reportSecond(x *ctx, call *effectCall, label types.Type) bool {
	if label == nil || types.ContainsError(label) || types.ContainsError(x.amb) {
		return false
	}
	allowed, needed := countType(types.ZonkRow(x.amb).Labels, label), countType(types.ZonkRow(call.row).Labels, label)
	if needed <= allowed {
		return false
	}
	if c.blame(x, call, c.leaks(x.b, call.whole, label, nil), label, allowed) {
		return true
	}
	if allowed == 0 {
		return false
	}
	for _, k := range x.b.calls {
		for _, a := range k.args {
			if within(k.whole, call.whole) && c.valueTwice(x.b, core.SpanOf(a), a, label) {
				return true
			}
		}
	}
	shown := c.show(label)[0]
	if c.inTypeArgument(x.b, call.whole, label, shown) {
		return true
	}
	c.add(diag.Errorf(CodeUnhandledEffect, call.span, "two different %s arrive here, and there is a handler for one", shown).
		WithNote("two of one name arise where a function requires %s itself and is given a function that performs it, without saying so in the type of the parameter", shown).
		WithNote("find that function, and name %s in its parameter, too: a fn[%s, r]() action", shown, shown))
	return true
}

// inTypeArgument reports a function in a field, fn[Log, r](...) handle, of a value
// whose type has Log for the r, too: Handler<[Log]>.
func (c *checker) inTypeArgument(b *body, region diag.Span, label types.Type, shown string) bool {
	for _, k := range b.calls {
		sel, ok := bare(k.fn).(*core.Select)
		if !ok || !within(k.whole, region) || countType(types.ZonkRow(k.row).Labels, label) < 2 {
			continue
		}
		if f, _ := c.declaredFunc(sel); f == nil || f.Effects == nil || f.Effects.Tail == nil || named(f.Effects, label) == 0 {
			continue
		}
		name, held := c.calleeText(sel), c.show(core.TypeOf(sel.Record))[0]
		c.add(diag.Errorf(CodeUnhandledEffect, k.span, "%s requires %s twice: the field names it, and so does the type %s", name, shown, held).
			WithNote("what the type names comes on top of what the field names: write %s", c.show(without(core.TypeOf(sel.Record), label))[0]))
		return true
	}
	return false
}

// without returns an applied type without the effect label in its arguments.
func without(t, label types.Type) types.Type {
	switch t := types.Zonk(t).(type) {
	case *types.App:
		return &types.App{Fun: without(t.Fun, label), Arg: without(t.Arg, label)}
	case *types.EffectRow:
		return &types.EffectRow{Labels: slices.DeleteFunc(slices.Clone(t.Labels), func(l types.Type) bool { return types.Equal(l, label) }), Tail: t.Tail}
	default:
		return t
	}
}

// secondIn reports a value of a type with label more often than the place it is
// given to allows, when the cause is in this body.
func (c *checker) secondIn(x *ctx, span diag.Span, ce core.Expr, label types.Type, sup *types.EffectRow) bool {
	if label == nil {
		return false
	}
	allowed := countType(types.ZonkRow(sup).Labels, label)
	whole := span
	if l, ok := ce.(*core.Lambda); ok {
		whole = span.Join(core.SpanOf(l.Body)) // that of a step "with" is below it
	}
	ls := append(c.leaks(x.b, whole, label, nil), c.leaksOf(x.b, ce, label, nil)...)
	return allowed > 0 && (c.blame(x, &effectCall{span: span, whole: whole}, ls, label, allowed) || c.valueTwice(x.b, span, ce, label))
}

// valueTwice reports a function that is not called but given on, jobs.map(run), when it
// is what makes two of one effect: it requires label, and so may the action that
// it takes, whose type does not name it.
func (c *checker) valueTwice(b *body, span diag.Span, fn core.Expr, label types.Type) bool {
	if y, ok := fn.(*coerceExpr); ok {
		fn = y.x
	}
	s := c.beside(fn, label)
	if s == nil {
		return false
	}
	if slices.Contains(b.seconds, span) {
		return true
	}
	b.seconds = append(b.seconds, span)
	shown, p, name := c.show(label)[0], c.printer(), c.calleeText(fn)
	d := diag.Errorf(CodeUnhandledEffect, span, "%s requires %s itself, and the function that it is given requires a second one", name, shown)
	module := ""
	if g, ok := bare(fn).(*core.Global); ok {
		module = g.Name.Module
	}
	if _, decl := c.calleeDecl(fn); decl != nil {
		d = d.WithRelated(decl.Name.Span(), "%s requires %s itself", name, shown)
	}
	d = d.WithNote("each needs a handler, and there is one here")
	if strings.HasPrefix(module, "Std.") || strings.HasPrefix(module, "Lib.") {
		c.add(d.WithNote("handle the second one inside the function that %s is given", name))
		return true
	}
	in := ""
	if module != "" && module != c.name {
		in = ", in " + module
	}
	var params []string
	for _, i := range s.params {
		params = append(params, p.Type(withEffect(s.fn.Params[i], s.row, s.own, s.own)))
	}
	text := p.Type(s.own)
	d = d.WithNote("to make them one, name %s in the type of the parameter of %s, too%s: %s", text, name, in, strings.Join(params, " and "))
	c.add(c.nameFix(d, s, name, text))
	return true
}

// blame reports the call among ls that makes two of one effect, of which more
// than allowed reach the call at.
func (c *checker) blame(x *ctx, at *effectCall, ls []leak, label types.Type, allowed int) bool {
	ls = slices.DeleteFunc(ls, func(l leak) bool { return l.n <= allowed || allowed == 0 && l.server == nil })
	if len(ls) == 0 {
		return false
	}
	l := slices.MinFunc(ls, func(a, b leak) int { return cmp.Compare(size(a.call.whole), size(b.call.whole)) })
	if i := slices.IndexFunc(ls, func(l leak) bool { return l.call == at }); i >= 0 {
		l = ls[i]
	}
	if slices.Contains(x.b.seconds, l.call.span) {
		return true
	}
	x.b.seconds = append(x.b.seconds, l.call.span)
	call, s := l.call, c.beside(l.call.fn, label)
	shown, p := c.show(label)[0], c.printer()
	name, decl := c.calleeDecl(call.fn)
	module := ""
	switch fn := bare(call.fn).(type) {
	case *core.Global:
		module = fn.Name.Module
	case *core.Method:
		module = fn.Class.Module
	default:
		name = c.calleeText(fn)
	}

	d := diag.Errorf(CodeUnhandledEffect, call.span, "the %s of the function given to %s is a second one, beside the %s that %s requires itself", shown, name, shown, name)
	if where, ok := c.performer(x.b, call, s, label); ok {
		d = d.WithRelated(where, "the second one: this performs %s", shown)
	}
	if decl != nil {
		d = d.WithRelated(decl.Name.Span(), "%s requires %s itself", name, shown)
	}
	server := l.server
	if server == nil {
		server = c.serverOf(x.b, call.whole, label)
	}
	other := "nothing handles the other"
	switch {
	case server == nil && x.b.owner != nil && x.b.owner.fn != nil:
		d = d.WithNote("each needs a handler: the %s that %s requires serves %s itself, and %s", shown, x.b.owner.name, name, other)
	case server == nil:
		d = d.WithNote("each needs a handler: there is one, for %s itself, and %s", name, other)
	case server.handles != nil:
		i := slices.IndexFunc(server.handles, func(he *handledEffect) bool { return types.Equal(he.label, label) })
		d = d.WithRelated(server.handles[i].first.Effect.Span(), "this handles the %s of %s itself", shown, name).
			WithNote("each needs a handler, and %s", other)
	default:
		by := c.calleeText(server.fn)
		d = d.WithNote("each needs a handler: %s handles the %s of %s itself, and %s", by, shown, name, other)
	}

	// All that is there twice for the same reason is named at once.
	owns := []types.Type{s.own}
	for _, o := range types.ZonkRow(call.row).Labels {
		if t := c.beside(call.fn, o); t != nil && countType(types.ZonkRow(call.row).Labels, o) > 1 && !containsType(owns, t.own) && slices.Equal(t.params, s.params) {
			owns = append(owns, t.own)
		}
	}
	if len(owns) > 1 && l.server != nil {
		owns = owns[:1] // the others may have their handlers
	}
	var words, params []string
	for _, o := range owns {
		words = append(words, p.Type(o))
	}
	text := strings.Join(words, ", ")
	if alias := c.aliasOf(decl, owns); alias != "" && len(owns) > 1 {
		text = alias
	}
	for _, i := range s.params {
		t := s.fn.Params[i]
		for _, o := range slices.Backward(owns) {
			if u := withEffect(t, s.row, o, generic(o)); u != nil {
				t = u
			}
		}
		params = append(params, p.Type(t))
	}
	if strings.HasPrefix(module, "Std.") || strings.HasPrefix(module, "Lib.") {
		how := "a match"
		if q, _ := labelQName(label); q == types.FailEffect {
			how = "try(() -> ...)"
		}
		c.add(d.WithNote("handle the second one inside the function that %s is given, with %s around what performs it", name, how))
		return true
	}
	in := ""
	if module != "" && module != c.name {
		in = ", in " + module
	}
	d = d.WithNote("to make them one, name %s in the type of the parameter of %s, too%s: %s", text, name, in, strings.Join(params, " and "))
	c.add(c.nameFix(d, s, name, text))
	return true
}

// nameFix adds the edits that write text into the types of the parameters.
func (c *checker) nameFix(d diag.Diagnostic, s *besideRow, name, text string) diag.Diagnostic {
	var edits []diag.TextEdit
	for _, i := range s.params {
		if i < len(s.src) {
			edits = append(edits, c.nameInType(s.src[i], s.row.Name, text)...)
		}
	}
	if len(edits) == 0 {
		return d
	}
	return d.WithFix("name "+text+" in the parameter of "+name, edits...)
}

// aliasOf is the alias in the requirements of a function that stands for the
// effects owns there, or "".
func (c *checker) aliasOf(decl *syntax.FuncDecl, owns []types.Type) string {
	if decl == nil || decl.Reqs == nil {
		return ""
	}
	alias := ""
	for _, i := range decl.Reqs.Items {
		n, ok := i.(*syntax.TypeName)
		if !ok {
			continue
		}
		t, _ := c.lookupType(n.Name)
		switch {
		case t == nil:
			return ""
		case t.what() == "requirement alias":
			if alias != "" {
				return ""
			}
			alias = c.mod.Text(n.Span())
		case slices.ContainsFunc(owns, func(o types.Type) bool { q, _ := labelQName(o); return t.q == q }):
			return ""
		}
	}
	return alias
}

// wantedBeside completes the errors after the first `from` about argument i of a
// call of fn, a function with an effect that its parameter does not allow, when fn
// requires that effect itself: handle(note), where handle is a fn[Log, r](fn[Memory, r]()).
// Any other error inside the argument says nothing about the parameter.
func (c *checker) wantedBeside(fn core.Expr, i int, param types.Type, from int) {
	f, _ := c.declaredFunc(fn)
	if f == nil {
		return
	}
	for _, r := range c.refused {
		if r.at < from || r.at >= len(c.diags) || c.diags[r.at].Fix != nil || !hasPart(param, r.by) {
			continue
		}
		s := c.beside(fn, r.label)
		if s == nil || !slices.Contains(s.params, i) {
			continue
		}
		s.params = []int{i}
		name, p := c.calleeText(fn), c.printer()
		d := c.diags[r.at].WithNote("%s requires %s itself, and its parameter does not name it: %s would do", name, p.Type(s.own), p.Type(withEffect(f.Params[i], s.row, s.own, s.own)))
		c.diags[r.at] = c.nameFix(d, s, name, p.Type(s.own))
	}
}

// refusal is an effect that a type does not allow, as an error says.
type refusal struct {
	at    int        // which of the errors
	label types.Type // the effect
	by    types.Type // the type, or the row of the function, that has no place for it
}

// refuse adds the error about an effect that by does not allow.
func (c *checker) refuse(d diag.Diagnostic, label, by types.Type) {
	// Errors of an attempt that was given up are gone.
	c.refused = slices.DeleteFunc(c.refused, func(r refusal) bool { return r.at >= len(c.diags) })
	at := len(c.diags)
	if c.add(d); len(c.diags) > at {
		c.refused = append(c.refused, refusal{at: at, label: label, by: by})
	}
}

// hasPart reports whether part is t itself or stands somewhere in it, the same one
// and not only an equal one.
func hasPart(t, part types.Type) bool {
	t = types.Resolve(t)
	if t == types.Resolve(part) {
		return true
	}
	return slices.ContainsFunc(partsOf(t), func(p types.Type) bool { return hasPart(p, part) })
}

func partsOf(t types.Type) []types.Type {
	switch t := t.(type) {
	case *types.Func:
		parts := append(slices.Clone(t.Params), t.Result)
		if t.Effects != nil {
			parts = append(parts, t.Effects)
		}
		return parts
	case *types.App:
		return []types.Type{t.Fun, t.Arg}
	case *types.Tuple:
		return t.Elems
	case *types.Record:
		var parts []types.Type
		for _, f := range t.Fields {
			parts = append(parts, f.Type)
		}
		return parts
	}
	return nil
}

// calleeText is the name of a called function, also of one that is a value.
func (c *checker) calleeText(fn core.Expr) string {
	switch fn := bare(fn).(type) {
	case *core.Local:
		return fn.Var.Name
	case *core.Select:
		return c.mod.Text(core.SpanOf(fn))
	}
	name, _ := c.calleeDecl(fn)
	return name
}

// bare is a function reference without its dictionaries.
func bare(fn core.Expr) core.Expr {
	if app, ok := fn.(*core.DictApp); ok {
		return app.Fn
	}
	return fn
}

// serverOf finds the call or match around at that handles label.
func (c *checker) serverOf(b *body, at diag.Span, label types.Type) *effectCall {
	for _, k := range b.around(at) {
		if taken, needs := c.takes(k, at, label); taken > needs {
			return k
		}
	}
	return nil
}

// performer finds what performs label in the functions given to a call: the
// smallest expression there, or the function itself.
func (c *checker) performer(b *body, call *effectCall, s *besideRow, label types.Type) (diag.Span, bool) {
	for _, i := range s.params {
		if i >= len(call.given) {
			continue
		}
		arg := call.given[i].Value.Span()
		if best, ok := c.performerIn(b, syntax.Whole(call.given[i].Value), label); ok {
			return best, true
		}
		if t := types.Zonk(core.TypeOf(call.args[i])); performs(t, label) {
			return arg, true
		}
	}
	return diag.Span{}, false
}

// performerIn finds the smallest expression in a region that performs label
// without handling it there.
func (c *checker) performerIn(b *body, region diag.Span, label types.Type) (diag.Span, bool) {
	var best *effectCall
	for _, k := range b.calls {
		if k.row == nil || !within(k.whole, region) || !containsType(types.ZonkRow(k.row).Labels, label) || best != nil && size(k.whole) >= size(best.whole) {
			continue
		}
		if c.outOf(b, k.whole, region, leak{n: 1}, label).n > 0 {
			best = k
		}
	}
	if best == nil {
		return diag.Span{}, false
	}
	return best.span, true
}

// performs reports whether label is in a row of the type of a value.
func performs(t types.Type, label types.Type) bool {
	switch t := t.(type) {
	case *types.Func:
		return t.Effects != nil && containsType(types.ZonkRow(t.Effects).Labels, label)
	case *types.App:
		return performs(t.Fun, label) || performs(t.Arg, label)
	case *types.EffectRow:
		return containsType(types.ZonkRow(t).Labels, label)
	}
	return false
}
