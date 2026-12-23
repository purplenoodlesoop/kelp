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

// Building products (SPEC.md section 6, "Building, updating and matching"):
// constructors, anonymous records, and "...value" in both.

// ---------------------------------------------------------------------------
// Messages shared by building and matching

func (c *checker) unknownType(span diag.Span, format string, args ...any) {
	c.add(diag.Errorf(CodeAmbiguousType, span, format, args...).
		WithNote("state the type, with a typed parameter or a typed binding"))
}

// duplicateField records a field name and reports one given twice.
func (c *checker) duplicateField(seen map[string]diag.Span, n *syntax.Name) bool {
	if prev, dup := seen[n.Text]; dup {
		c.add(diag.Errorf(CodeDuplicateField, n.Span(), "the field %s is given twice", n.Text).
			WithRelated(prev, "first occurrence"))
		return true
	}
	seen[n.Text] = n.Span()
	return false
}

func (c *checker) unknownField(span diag.Span, owner, name string, fields []string) diag.Diagnostic {
	d := c.suggest(diag.Errorf(CodeUnknownField, span, "%s has no field %s", owner, name), span, name, slices.Clone(fields))
	if d.Fix == nil && len(fields) > 0 && len(fields) <= 12 {
		d = d.WithNote("its fields: %s", strings.Join(fields, ", "))
	}
	return d
}

// unknownCtorField reports a name that is not a field of a constructor.
// bare is set when it was written as a lone variable. given are the names of the
// others.
func (c *checker) unknownCtorField(span diag.Span, ct *types.CtorInfo, name string, bare bool, given []string) diag.Diagnostic {
	d := diag.Errorf(CodeUnknownField, span, "%s has no field %s", ct.Name, name)
	if bare {
		d = d.WithNote("a bare name stands for the field of that name; the fields of %s are %s", ct.Name, strings.Join(ct.FieldNames, ", "))
		left := slices.DeleteFunc(slices.Clone(ct.FieldNames), func(f string) bool { return slices.Contains(given, f) })
		if len(left) == 1 && len(given) == len(ct.FieldNames) { // name is among the given
			fixed := left[0] + " = " + name
			return d.WithFix("write "+fixed, diag.TextEdit{Span: span, NewText: fixed})
		}
		return d
	}
	return c.suggest(d, span, name, ct.FieldNames)
}

func argNames(args []*syntax.Arg) []string {
	var out []string
	for _, a := range args {
		if a.Name != nil {
			out = append(out, a.Name.Text)
		} else {
			out = append(out, a.BareName())
		}
	}
	return out
}

// positionalField reports a field given by position where fields are named. args
// are all that is written between the parentheses, as far as it has no name, and
// name is that of the variant as written.
func (c *checker) positionalField(span diag.Span, ct *types.CtorInfo, name, doing string, args []string) {
	d := diag.Errorf(CodeFieldNaming, span, "the fields of %s are named, so each is given by name when %s", ct.Name, doing)
	if len(args) == len(ct.FieldNames) {
		named := make([]string, len(args))
		for i, a := range args {
			if named[i] = ct.FieldNames[i] + " = " + a; a == ct.FieldNames[i] {
				named[i] = a
			}
		}
		if text := name + "(" + strings.Join(named, ", ") + ")"; len(text) <= 80 && !strings.Contains(text, "\n") {
			c.add(d.WithNote("write %s", text))
			return
		}
	}
	c.add(d.WithNote("write `%s = ...`; the fields are %s", ct.FieldNames[0], strings.Join(ct.FieldNames, ", ")))
}

// givenByPosition reports a product built with values where its fields have
// names: one error for all of them, whose fix names them in order.
func (c *checker) givenByPosition(e *syntax.Call, ct *types.CtorInfo) bool {
	first, named := -1, e.Spread != nil
	for i, a := range e.Args {
		if first < 0 && a.Name == nil && a.BareName() == "" {
			first = i
		}
		named = named || a.Name != nil
	}
	if first < 0 {
		return false
	}
	var texts []string
	for _, a := range e.Args {
		if a.Name == nil && e.Spread == nil {
			texts = append(texts, c.mod.Text(a.Span()))
		}
	}
	c.positionalField(e.Args[first].Span(), ct, c.mod.Text(e.Fn.Span()), "building", texts)
	if named || len(e.Args) != len(ct.FieldNames) {
		return true
	}
	var edits []diag.TextEdit
	for i, a := range e.Args {
		if a.BareName() != ct.FieldNames[i] {
			edits = append(edits, c.insert(a.Span().Start, ct.FieldNames[i]+" = "))
		}
	}
	last := len(c.diags) - 1
	c.diags[last] = c.diags[last].WithFix("name the fields", edits...)
	return true
}

// missingFields reports fields left out without "...". after is the last
// field written, where the fix goes when matching.
func (c *checker) missingFields(span diag.Span, owner string, missing []string, verb string, after diag.Span) {
	d := diag.Errorf(CodeMissingField, span, "the field%s %s of %s %s not %s", plural(len(missing)), joinNames(missing), owner, isAre(len(missing)), verb)
	if verb == "given" {
		d = d.WithNote("a value has all its fields; %s(...other, name = value) takes the rest from another one, and what may be missing is an Option, None", owner)
	}
	if verb == "matched" {
		d = d.WithNote("`...` at the end skips the fields that are not mentioned")
		if after.IsValid() {
			d = d.WithFix("skip the other fields", diag.TextEdit{Span: diag.Span{File: after.File, Start: after.End, End: after.End}, NewText: ", ..."})
		}
	}
	c.add(d)
}

// opaqueUse reports the use of a variant or field of an opaque type of
// another module.
func (c *checker) opaqueUse(d *types.DataInfo, span diag.Span, verb string) bool {
	if !c.isOpaque(d) {
		return false
	}
	c.add(diag.Errorf(CodeOpaque, span, "%s is opaque: its values cannot be %s outside the module %s", c.qualify(d.Name), verb, d.Name.Module).
		WithNote("use the functions of %s", d.Name.Module))
	return true
}

func (c *checker) isOpaque(d *types.DataInfo) bool { return d.Opaque && d.Name.Module != c.name }

// declaredType returns the descriptor of a declared type and its type
// arguments, or nil for any other type.
func (c *checker) declaredType(t types.Type) (*types.DataInfo, []types.Type) {
	h, args := types.Spine(types.Zonk(t))
	con, ok := h.(*types.Con)
	if !ok {
		return nil, nil
	}
	d := c.dataOf(con.Name)
	if d == nil || d.Builtin || len(args) != len(d.Params) {
		return nil, nil
	}
	return d, args
}

// namedFields returns the named fields of a value: of an anonymous record,
// or of a type with one variant whose fields are named (data is then set).
func (c *checker) namedFields(t types.Type) (fields []types.Field, data *types.DataInfo, ok bool) {
	if r, isRec := types.Zonk(t).(*types.Record); isRec {
		if r.Hidden != nil {
			return nil, nil, false
		}
		return r.Fields, nil, true
	}
	d, args := c.declaredType(t)
	if d == nil || d.Single() == nil {
		return nil, nil, false
	}
	sub := map[*types.Var]types.Type{}
	for i, p := range d.Params {
		sub[p] = args[i]
	}
	ct := d.Single()
	for i, n := range ct.FieldNames {
		fields = append(fields, types.Field{Label: n, Type: types.Subst(ct.Fields[i], sub)})
	}
	return fields, d, true
}

// ---------------------------------------------------------------------------
// Constructors

// construct checks a constructor applied to its fields.
func (c *checker) construct(x *ctx, e *syntax.Call, d *types.DataInfo, ct *types.CtorInfo) (core.Expr, types.Type) {
	hint := c.takeHint()
	c.noTypeArgs(e)
	fields, res, targs := c.instCtor(d, ct)
	c.usesEach(x.b, e.Fn.Span(), ct.Name, fields...)
	if hint != nil && holdsGoForm(hint) {
		c.useHint(hint, res)
	}
	bad := func() (core.Expr, types.Type) {
		if e.Spread != nil {
			c.infer(x, e.Spread)
		}
		c.inferArgs(x, e.Args)
		return errExpr(e.Span()), res
	}
	if c.opaqueUse(d, e.Fn.Span(), "built") {
		return bad()
	}
	if len(ct.Fields) == 0 {
		c.add(diag.Errorf(CodeArityMismatch, e.Span(), "%s has no fields: write it without parentheses", ct.Name).
			WithFix("remove the parentheses", diag.TextEdit{Span: diag.Span{File: e.Span().File, Start: e.Fn.Span().End, End: e.Span().End}, NewText: ""}))
		return bad()
	}
	node := &core.Construct{Info: core.Info{Span: e.Span(), Type: res}, Data: d.Name, Ctor: ct.Name, Tag: ct.Tag, TypeArgs: targs}
	if !ct.Named() {
		if e.Spread != nil {
			c.add(diag.Errorf(CodeFieldNaming, e.Spread.Span(), "`...` takes fields by name, and the field of %s has no name", ct.Name))
			return bad()
		}
		for _, a := range e.Args {
			if a.Name != nil {
				c.add(diag.Errorf(CodeFieldNaming, a.Name.Span(), "the field of %s has no name", ct.Name).
					WithNote("give it by position, as in %s(value)", ct.Name))
				return bad()
			}
		}
		if len(e.Args) != len(fields) {
			c.arityError(e, ct.Name, len(fields))
			return bad()
		}
		fit := c.openPlaces(x.b, e.Span(), fields, res, ct.Name)
		for i, a := range e.Args {
			node.Args = append(node.Args, c.check(x, a.Value, fields[i]))
		}
		fit()
		return node, res
	}

	if c.givenByPosition(e, ct) {
		return bad()
	}

	// "..." is evaluated before the fields, as written.
	var sp *spreadExpr
	if e.Spread != nil {
		base, bt := c.infer(x, e.Spread)
		sp = &spreadExpr{Lit: &core.Lit{Info: node.Info}, base: base, baseType: bt, at: e.Spread.Span(), ctor: node, info: ct, fieldTypes: fields}
	}
	given := map[string]diag.Span{}
	var values []core.Field
	failed := false
	fit := c.openPlaces(x.b, e.Span(), fields, res, ct.Name)
	defer fit()
	for _, a := range e.Args {
		name, at := a.BareName(), a.Span()
		if a.Name != nil {
			name, at = a.Name.Text, a.Name.Span()
		}
		i := ct.FieldIndex(name)
		switch {
		case i < 0:
			c.add(c.unknownCtorField(at, ct, name, a.Name == nil, argNames(e.Args)))
		case c.duplicateField(given, &syntax.Name{Loc: syntax.Loc{Range: at}, Text: name}):
		default:
			values = append(values, core.Field{Label: name, Value: c.check(x, a.Value, fields[i])})
			continue
		}
		failed = true
		if a.Name != nil {
			c.infer(x, a.Value)
		}
	}
	var missing []string
	for _, n := range ct.FieldNames {
		if _, ok := given[n]; !ok {
			missing = append(missing, n)
		}
	}
	if sp != nil {
		sp.given = values
		x.b.whenKnown(sp.baseType, func() { c.resolveSpread(x, sp, missing, !failed) })
		return sp, res
	}
	if failed {
		return errExpr(e.Span()), res
	}
	if len(missing) > 0 {
		c.missingFields(e.Span(), ct.Name, missing, "given", diag.Span{})
		return errExpr(e.Span()), res
	}
	return c.buildInOrder(node, ct, values, nil), res
}

// buildInOrder fills a Construct with its fields in declaration order,
// keeping the source's evaluation order: when it differs, the values are
// bound first. rest supplies the fields that are not given.
func (c *checker) buildInOrder(node *core.Construct, ct *types.CtorInfo, given []core.Field, rest func(i int) core.Expr) core.Expr {
	inOrder, last := true, -1
	for _, f := range given {
		if c.isAtomic(f.Value) {
			continue
		}
		i := ct.FieldIndex(f.Label)
		inOrder = inOrder && i > last
		last = i
	}
	node.Args = make([]core.Expr, len(ct.Fields))
	var lets []core.Stmt
	for _, f := range given {
		v := f.Value
		if !inOrder && !c.isAtomic(v) {
			v = c.letVar(&lets, f.Label, v)
		}
		node.Args[ct.FieldIndex(f.Label)] = v
	}
	for i := range node.Args {
		if node.Args[i] == nil {
			node.Args[i] = rest(i)
		}
	}
	if len(lets) == 0 {
		return node
	}
	return &core.Block{Info: node.Info, Stmts: lets, Result: node}
}

// isAtomic reports whether evaluating e has no effect and cannot depend on
// when it happens.
func (c *checker) isAtomic(e core.Expr) bool {
	switch e := e.(type) {
	case *core.Lit, *core.Local, *core.Global, *core.Lambda:
		return true
	case *core.Call:
		_, lit := c.litCalls[e]
		return lit
	case *core.Construct:
		return len(e.Args) == 0
	}
	return false
}

// letVar binds a value to a fresh variable and returns a reference to it.
func (c *checker) letVar(lets *[]core.Stmt, name string, value core.Expr) *core.Local {
	info := core.Info{Span: core.SpanOf(value), Type: core.TypeOf(value)}
	v := c.freshVar(name, info.Type)
	*lets = append(*lets, &core.Let{Span: info.Span, Pat: &core.PVar{Info: info, Var: v}, Value: value})
	return &core.Local{Info: info, Var: v}
}

// ---------------------------------------------------------------------------
// Anonymous records

func (c *checker) inferRecord(x *ctx, e *syntax.RecordLit) (core.Expr, types.Type) {
	var sp *spreadExpr
	if e.Spread != nil {
		base, bt := c.infer(x, e.Spread)
		sp = &spreadExpr{Lit: &core.Lit{Info: core.Info{Span: e.Span(), Type: c.meta()}}, base: base, baseType: bt, at: e.Spread.Span()}
	}
	var fields []core.Field
	var tfs []types.Field
	seen := map[string]diag.Span{}
	for _, f := range e.Fields {
		val, vt := c.infer(x, f.Value)
		if c.duplicateField(seen, f.Name) {
			continue
		}
		fields = append(fields, core.Field{Label: f.Name.Text, Value: val})
		tfs = append(tfs, types.Field{Label: f.Name.Text, Type: vt})
	}
	if sp != nil {
		sp.given, sp.givenTypes = fields, tfs
		x.b.whenKnown(sp.baseType, func() { c.resolveSpread(x, sp, nil, true) })
		return sp, sp.Type
	}
	t := types.Zonk(&types.Record{Fields: tfs})
	return &core.Record{Info: core.Info{Span: e.Span(), Type: t}, Fields: fields}, t
}

// ---------------------------------------------------------------------------
// "...value"

// spreadExpr is a product built with "...value" while the body is being
// checked; finishExpr turns it into an Update, a Construct or a Record. The
// embedded Lit only carries its span and type.
type spreadExpr struct {
	*core.Lit
	base     core.Expr
	baseType types.Type
	baseData *types.DataInfo // the declared type of base; nil for a record
	at       diag.Span
	given    []core.Field // in source order
	bad      bool

	// A declared type is built: its node without arguments, its constructor
	// and field types.
	ctor       *core.Construct
	info       *types.CtorInfo
	fieldTypes []types.Type

	// An anonymous record is built: the types of the given fields.
	givenTypes []types.Field

	// fromBase holds the types, in base, of the fields taken from it.
	fromBase []types.Field
}

// resolveSpread checks the value after "..." once its type is known.
// missing are the fields the constructor needs from it.
func (c *checker) resolveSpread(x *ctx, sp *spreadExpr, missing []string, report bool) {
	fail := func() {
		sp.bad = true
		if sp.ctor == nil {
			setErrors([]types.Type{sp.Type})
		}
	}
	if types.ContainsError(sp.baseType) {
		fail()
		return
	}
	src, data, ok := c.namedFields(sp.baseType)
	if data != nil && c.opaqueUse(data, sp.at, "taken apart") {
		fail()
		return
	}
	if !ok {
		switch {
		case isMetaType(sp.baseType):
			c.unknownType(sp.at, "the type of the value after `...` is not known, so its fields are not either")
		case isGoOpaque(sp.baseType):
			c.add(notBuilt(sp.at, "`...` with a Go struct"))
		default:
			if note := c.noFieldsNote(sp.baseType); note != "" {
				c.add(diag.Errorf(CodeTypeMismatch, sp.at, "a value of type %s cannot follow `...`", c.show(sp.baseType)[0]).WithNote("%s", note))
				break
			}
			c.add(diag.Errorf(CodeTypeMismatch, sp.at, "a value of type %s cannot follow `...`", c.show(sp.baseType)[0]).
				WithNote("`...` takes the fields of an anonymous record or of a type with one variant whose fields are named"))
		}
		fail()
		return
	}
	sp.baseData = data
	given := map[string]bool{}
	for _, f := range sp.given {
		given[f.Label] = true
	}
	if sp.ctor == nil {
		fields := append([]types.Field(nil), sp.givenTypes...)
		for _, f := range src {
			if !given[f.Label] {
				fields = append(fields, f)
				sp.fromBase = append(sp.fromBase, f)
			}
		}
		c.unify(sp.Span, sp.Type, types.Zonk(&types.Record{Fields: fields}))
		return
	}
	have := map[string]types.Type{}
	for _, f := range src {
		have[f.Label] = f.Type
		if sp.info.FieldIndex(f.Label) < 0 {
			c.add(diag.Errorf(CodeUnknownField, sp.at, "%s has no field %s, which the value after `...` has", sp.info.Name, f.Label).
				WithNote("every field of the value must be a field of %s", sp.info.Name))
			sp.bad = true
		}
	}
	var lacking []string
	for _, n := range missing {
		ft, ok := have[n]
		if !ok {
			lacking = append(lacking, n)
			continue
		}
		want := sp.fieldTypes[sp.info.FieldIndex(n)]
		if err := c.subtype(x, want, ft, func(err error) { c.mismatch(sp.at, want, ft, err) }); err != nil {
			c.mismatch(sp.at, want, ft, err)
			c.noteField(n)
			sp.bad = true
		}
		sp.fromBase = append(sp.fromBase, types.Field{Label: n, Type: ft})
	}
	if len(lacking) > 0 && report && !sp.bad {
		c.missingFields(sp.Span, sp.info.Name, lacking, "given", diag.Span{})
		c.addNote("the value after `...` has type %s", c.show(sp.baseType)[0])
		sp.bad = true
	}
}

// noteField says which field the last diagnostic is about.
func (c *checker) noteField(name string) { c.addNote("this is the field %s", name) }

// addNote adds a note to the last diagnostic.
func (c *checker) addNote(format string, args ...any) {
	if n := len(c.diags); n > 0 {
		c.diags[n-1] = c.diags[n-1].WithNote(format, args...)
	}
}

// finishSpread builds the final core of a spread. Its parts are finished
// here.
func (c *checker) finishSpread(sp *spreadExpr) core.Expr {
	info := core.Info{Span: sp.Span, Type: c.finalType(sp.Type)}
	base := c.finishExpr(sp.base)
	for i := range sp.given {
		sp.given[i].Value = c.finishExpr(sp.given[i].Value)
	}
	if sp.bad {
		return errExpr(sp.Span)
	}
	baseType := c.finalType(sp.baseType)
	var data types.QName
	if sp.baseData != nil {
		data = sp.baseData.Name
	}
	if types.Equal(info.Type, baseType) {
		if len(sp.given) == 0 {
			return base
		}
		return &core.Update{Info: info, Record: base, Fields: sp.given, Data: data}
	}
	var lets []core.Stmt
	local, isLocal := base.(*core.Local)
	if !isLocal {
		local = c.letVar(&lets, "base", base)
	}
	used := false
	field := func(f types.Field) core.Expr {
		ref := local
		if used {
			copied := *local
			ref = &copied
		}
		used = true
		return &core.Select{Info: core.Info{Span: sp.at, Type: c.finalType(f.Type)}, Record: ref, Label: f.Label, Data: data}
	}
	var out core.Expr
	if sp.ctor == nil {
		r := &core.Record{Info: info, Fields: sp.given}
		for _, f := range sp.fromBase {
			r.Fields = append(r.Fields, core.Field{Label: f.Label, Value: field(f)})
		}
		out = r
	} else {
		c.finishTargs(sp.ctor.TypeArgs)
		sp.ctor.Info = info
		out = c.buildInOrder(sp.ctor, sp.info, sp.given, func(i int) core.Expr {
			for _, f := range sp.fromBase {
				if f.Label == sp.info.FieldNames[i] {
					return c.convertFunc(field(f), c.finalType(f.Type), c.finalType(sp.fieldTypes[i]))
				}
			}
			panic(fmt.Sprintf("check: no value for the field %s of %s", sp.info.FieldNames[i], sp.info.Name))
		})
	}
	if len(lets) == 0 {
		return out
	}
	return &core.Block{Info: info, Stmts: lets, Result: out}
}
