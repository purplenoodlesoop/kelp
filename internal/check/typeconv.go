package check

import (
	"fmt"
	"slices"
	"strings"

	"kelp/internal/diag"
	"kelp/internal/goimport"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// tvScope maps type variable names to rigid variables while converting a
// written type. When allowNew is set, unknown lower-case names introduce
// new variables (implicit quantification in declarations); otherwise they
// are errors (variant and alias bodies, local annotations).
type tvScope struct {
	parent   *tvScope
	vars     map[string]*types.Var
	order    []*types.Var
	allowNew bool
}

func newTV(parent *tvScope, allowNew bool) *tvScope {
	return &tvScope{parent: parent, vars: map[string]*types.Var{}, allowNew: allowNew}
}

func (s *tvScope) lookup(name string) *types.Var {
	for ; s != nil; s = s.parent {
		if v, ok := s.vars[name]; ok {
			return v
		}
	}
	return nil
}

func (s *tvScope) add(v *types.Var) {
	s.vars[v.Name] = v
	s.order = append(s.order, v)
}

// names returns every variable name visible in the scope.
func (s *tvScope) names() map[string]bool {
	out := map[string]bool{}
	for ; s != nil; s = s.parent {
		for n := range s.vars {
			out[n] = true
		}
	}
	return out
}

func (c *checker) kmeta() types.Kind { return c.supply.KindMeta() }

// convType converts a written type, checking that its kind is want.
func (c *checker) convType(t syntax.Type, sc *tvScope, want types.Kind) types.Type {
	switch t := t.(type) {
	case *syntax.TypeName:
		return c.convTypeName(t, sc, want)
	case *syntax.TypeVar:
		v := sc.lookup(t.Name)
		if v == nil {
			if !sc.allowNew {
				c.unknownTypeVar(t.Name, t.Span())
				return types.ErrorType
			}
			v = &types.Var{Name: t.Name, Kind: c.kmeta()}
			sc.add(v)
		}
		res, k := c.applyArgs(v, v.Kind, t.Name, t.Args, sc)
		return c.expectKind(t.Span(), res, k, want)
	case *syntax.FuncType:
		ps := make([]types.Type, len(t.Params))
		for i, p := range t.Params {
			ps[i] = c.convType(p, sc, types.KStar)
		}
		r := c.convResult(t.Result, sc)
		eff := types.PureRow()
		if t.Reqs != nil {
			eff = c.convRowReqs(t.Reqs, sc, "in a function type's requirements")
		}
		return c.expectKind(t.Span(), &types.Func{Params: ps, Result: r, Effects: eff}, types.KStar, want)
	case *syntax.RowType:
		row := c.convRowReqs(&syntax.Requirements{Loc: t.Loc, Items: t.Items}, sc, "among the effects of a type argument")
		if types.IsError(row.Tail) {
			return types.ErrorType
		}
		var res types.Type = row
		if len(row.Labels) == 0 && row.Tail != nil {
			res = row.Tail
		}
		return c.expectKind(t.Span(), res, types.KEffectRow, want)
	case *syntax.TupleType:
		es := make([]types.Type, len(t.Elems))
		for i, e := range t.Elems {
			es[i] = c.convType(e, sc, types.KStar)
		}
		return c.expectKind(t.Span(), &types.Tuple{Elems: es}, types.KStar, want)
	case *syntax.UnitType:
		return c.expectKind(t.Span(), types.Unit, types.KStar, want)
	case *syntax.ParenType:
		return c.convType(t.Inner, sc, want)
	case *syntax.RecordType:
		return c.expectKind(t.Span(), types.Zonk(c.convFields(t.Fields, sc)), types.KStar, want)
	case *syntax.StringType:
		return c.expectKind(t.Span(), types.LabelCon(types.FieldLabel(t.Value, "", false)), types.KStar, want)
	case *syntax.SizeType:
		c.errorf(CodeTypeMismatch, t.Span(), "a number is not a type; only the size of a fixed-size Go array is written so, Go.Array<Byte, 32>")
		return types.ErrorType
	case *syntax.BadType, nil:
		return types.ErrorType
	}
	c.errorf(CodeTypeMismatch, t.Span(), "internal error: the checker does not know this kind of type")
	return types.ErrorType
}

// convResult converts a result type; none written means "()".
func (c *checker) convResult(t syntax.Type, sc *tvScope) types.Type {
	if t == nil {
		return types.Unit
	}
	return c.convType(t, sc, types.KStar)
}

// convFields converts the fields of a record type, reporting duplicates.
func (c *checker) convFields(fields []*syntax.FieldType, sc *tvScope) *types.Record {
	var fs []types.Field
	seen := map[string]diag.Span{}
	for _, f := range fields {
		if f.Name == nil {
			continue
		}
		if prev, dup := seen[f.Name.Text]; dup {
			c.add(diag.Errorf(CodeDuplicateField, f.Name.Span(), "the field %s appears twice in a record type", f.Name.Text).
				WithRelated(prev, "first occurrence"))
			continue
		}
		seen[f.Name.Text] = f.Name.Span()
		fs = append(fs, types.Field{Label: f.Name.Text, Type: c.convType(f.Type, sc, types.KStar)})
	}
	return &types.Record{Fields: fs}
}

// rowVar resolves the row variable of a requirement list.
func (c *checker) rowVar(name string, span diag.Span, sc *tvScope) types.Type {
	k := types.Kind(types.KEffectRow)
	v := sc.lookup(name)
	if v == nil {
		if !sc.allowNew {
			c.unknownTypeVar(name, span)
			return types.ErrorType
		}
		v = &types.Var{Name: name, Kind: k}
		sc.add(v)
	}
	if err := types.UnifyKinds(v.Kind, k); err != nil {
		c.errorf(CodeKindMismatch, span, "kind mismatch: %s is used as a row variable but has kind %s",
			name, types.KindString(types.ZonkKind(v.Kind)))
		return types.ErrorType
	}
	return v
}

// reqs is a classified requirement list.
type reqs struct {
	labels []types.Type
	cons   []types.Constraint
	consAt []diag.Span
	row    types.Type // the row variable, or nil
	rowAt  diag.Span
	hasErr bool
}

// convReqs classifies and converts a requirement list (doc/architecture.md,
// "Requirements"): a lower-case name without arguments is the row
// variable; any other name must resolve to an effect, a class or a
// requirement alias, which stands for its effects. An effect listed twice,
// directly or through an alias, counts once.
func (c *checker) convReqs(r *syntax.Requirements, sc *tvScope) *reqs {
	out := &reqs{}
	if r == nil {
		return out
	}
	for _, it := range r.Items {
		switch it := it.(type) {
		case *syntax.TypeVar:
			if len(it.Args) > 0 {
				c.errorf(CodeBadRequirement, it.Span(), "a row variable in requirements takes no type arguments")
				out.hasErr = true
				continue
			}
			if out.row != nil {
				c.add(diag.Errorf(CodeBadRequirement, it.Span(), "a requirement list can name at most one row variable").
					WithRelated(out.rowAt, "the first row variable").
					WithNote("one variable stands for whatever all the actions need: name[r](fn[r]() first, fn[r]() second)"))
				out.hasErr = true
				continue
			}
			out.row = c.rowVar(it.Name, it.Span(), sc)
			out.rowAt = it.Span()
		case *syntax.TypeName:
			q := it.Name
			if q.Qualifier != "" {
				if _, isGo := c.goQuals[q.Qualifier]; isGo {
					c.errorf(CodeNotEffectOrClass, it.Span(), "%s is a Go type, neither an effect nor a class", q.String())
					out.hasErr = true
					continue
				}
			}
			what := "effect"
			if len(it.Args) > 0 {
				what = "effect or class"
			}
			ent, ok := c.lookupTypeAs(q, what)
			if !ok {
				out.hasErr = true
				continue
			}
			switch {
			case ent.effect != nil:
				out.addLabel(c.convTypeName(it, sc, types.KEffect))
			case ent.what() == "requirement alias":
				row, isRow := c.convTypeName(it, sc, types.KEffectRow).(*types.EffectRow)
				if !isRow {
					out.hasErr = true
					continue
				}
				for _, l := range row.Labels {
					out.addLabel(l)
				}
				if row.Tail != nil {
					out.hasErr = true
				}
			case ent.class != nil:
				if len(it.Args) != 1 {
					c.errorf(CodeArityMismatch, it.Span(), "the class constraint %s takes one type argument, as in %s<a>", q.String(), q.String())
					out.hasErr = true
					continue
				}
				t := c.convType(it.Args[0], sc, ent.class.Param.Kind)
				if types.IsError(t) {
					out.hasErr = true
					continue
				}
				out.cons = append(out.cons, types.Constraint{Class: ent.class.Name, Type: t})
				out.consAt = append(out.consAt, it.Span())
			default:
				c.add(diag.Errorf(CodeNotEffectOrClass, it.Span(), "%s is a %s; requirements name effects, classes, requirement aliases and a row variable", q.String(), ent.what()))
				out.hasErr = true
			}
		case *syntax.BadType:
			out.hasErr = true
		default:
			c.errorf(CodeNotEffectOrClass, it.Span(), "requirements name effects, classes and a row variable")
			out.hasErr = true
		}
	}
	return out
}

// addLabel adds an effect unless the list has it already.
func (r *reqs) addLabel(l types.Type) {
	for _, m := range r.labels {
		if types.Equal(l, m) {
			return
		}
	}
	r.labels = append(r.labels, l)
}

// convRowReqs converts the brackets of a function type, a requirement alias
// or a type argument: effects and a row variable only. where names the place
// in messages.
func (c *checker) convRowReqs(r *syntax.Requirements, sc *tvScope, where string) *types.EffectRow {
	rq := c.convReqs(r, sc)
	for i, k := range rq.cons {
		c.add(diag.Errorf(CodeBadRequirement, rq.consAt[i], "a class constraint cannot appear %s", where).
			WithNote("put %s in the requirements of a function, class or instance", c.printer().Constraint(k)))
	}
	row := &types.EffectRow{Labels: rq.labels, Tail: rq.row}
	if rq.hasErr {
		row.Tail = types.ErrorType
	}
	return row
}

// applyArgs applies a head of kind k to written arguments, inferring kinds.
func (c *checker) applyArgs(head types.Type, k types.Kind, name string, args []syntax.Type, sc *tvScope) (types.Type, types.Kind) {
	res := head
	goHead := false
	if con, ok := head.(*types.Con); ok {
		_, named := con.Name.GoPackage()
		goHead = named || con.Name.Module == types.GoModule
		if con.Name == types.GoInterface.Name && len(args) == 1 {
			return c.goInterface(args[0], sc), types.KStar
		}
		if con.Name == types.GoArray.Name && len(args) == 2 {
			if size, ok := args[1].(*syntax.SizeType); ok {
				el := c.exactGo(args[0], c.convType(args[0], sc, types.KStar))
				t, _ := goimport.ExactType(types.GoType{Kind: types.GoArrayType, Len: int64(size.Value),
					Elem: &types.GoType{Kind: types.GoKelpType, Kelp: el}})
				return t, types.KStar
			}
		}
	}
	for i, a := range args {
		var from, to types.Kind
		switch kk := types.ResolveKind(k).(type) {
		case *types.KArrow:
			from, to = kk.From, kk.To
		case *types.KMeta:
			from, to = c.kmeta(), c.kmeta()
			_ = types.UnifyKinds(kk, &types.KArrow{From: from, To: to})
		default:
			c.errorf(CodeArityMismatch, a.Span(), "%s takes %d type argument%s, but %d are given", name, i, plural(i), len(args))
			return types.ErrorType, types.KStar
		}
		arg := c.convType(a, sc, from)
		if goHead {
			arg = c.exactGo(a, arg)
		}
		res = &types.App{Fun: res, Arg: arg}
		k = to
	}
	return res, k
}

// goInterface is the unnamed Go interface that Go.Interface<(...)> stands for:
// one function type per method.
func (c *checker) goInterface(a syntax.Type, sc *tvScope) types.Type {
	bad := func() types.Type {
		c.add(diag.Errorf(CodeTypeMismatch, a.Span(), "Go.Interface takes a record of function types that require Go, one for each method").
			WithNote("as in Go.Interface<(Int fn[Go, Fail<Go.Error>](Go.Bytes) Write)>"))
		return types.ErrorType
	}
	t := c.convType(a, sc, types.KStar)
	if types.ContainsError(t) {
		return types.ErrorType
	}
	for {
		p, ok := a.(*syntax.ParenType)
		if !ok {
			break
		}
		a = p.Inner
	}
	rt, isRecord := a.(*syntax.RecordType)
	rec, ok := t.(*types.Record)
	if !isRecord || !ok {
		return bad()
	}
	g := types.GoType{Kind: types.GoInterfaceType}
	for _, f := range rt.Fields {
		if f.Name == nil {
			return bad()
		}
		ft, _ := recordField(rec, f.Name.Text)
		m := goimport.ExactGoType(c.exactGo(f.Type, ft))
		if m.Kind != types.GoFuncType || !syntax.IsUpperName(f.Name.Text) {
			return bad()
		}
		g.Methods = append(g.Methods, types.GoMethod{Name: f.Name.Text, Sig: *m.Sig})
	}
	slices.SortFunc(g.Methods, func(a, b types.GoMethod) int { return strings.Compare(a.Name, b.Name) })
	e, err := goimport.ExactType(g)
	if err != nil {
		return bad()
	}
	return e
}

// exactGo is the type t, written as a, where a Go container or the type
// argument of a Go type holds it: a function type that a Go function can have
// and a record there are the Go func and struct types they describe
// (internal/types/goexact.go).
func (c *checker) exactGo(a syntax.Type, t types.Type) types.Type {
	for {
		p, ok := a.(*syntax.ParenType)
		if !ok {
			break
		}
		a = p.Inner
	}
	kelp := func(t types.Type) types.GoType { return types.GoType{Kind: types.GoKelpType, Kelp: t} }
	var g types.GoType
	switch t := t.(type) {
	case *types.Func:
		fails, isGo := false, false
		labels, tail := flatRow(t.Effects)
		for _, l := range labels {
			h, args := types.Spine(l)
			con, _ := h.(*types.Con)
			switch {
			case con != nil && (con.Name == types.GoEffect || con.Name == types.AsyncEffect):
				isGo = true
			case con != nil && con.Name == types.FailEffect && len(args) == 1 && types.Equal(args[0], types.GoError):
				fails = true
			default:
				return t
			}
		}
		if !isGo || tail != nil {
			return t
		}
		sig := types.GoSignature{Params: []types.GoType{}, Results: []types.GoType{}}
		ft, _ := a.(*syntax.FuncType)
		part := func(i int, t types.Type) types.GoType {
			if ft != nil && i < len(ft.Params) {
				return kelp(c.exactGo(ft.Params[i], t))
			}
			return kelp(c.exactGo(nil, t))
		}
		for i, p := range t.Params {
			sig.Params = append(sig.Params, part(i, p))
		}
		switch r := t.Result.(type) {
		case *types.Tuple:
			for _, e := range r.Elems {
				sig.Results = append(sig.Results, kelp(c.exactGo(nil, e)))
			}
		default:
			if !types.Equal(r, types.Unit) {
				sig.Results = append(sig.Results, kelp(c.exactGo(nil, r)))
			}
		}
		if fails {
			sig.Results = append(sig.Results, goimport.ErrorType())
		}
		g = types.GoType{Kind: types.GoFuncType, Sig: &sig}
	case *types.Record:
		g = types.GoType{Kind: types.GoStructType}
		if rt, ok := a.(*syntax.RecordType); ok {
			// Go's structs have an order, the written one.
			for _, f := range rt.Fields {
				if f.Name == nil {
					continue
				}
				if fd, ok := recordField(t, f.Name.Text); ok {
					g.Fields = append(g.Fields, types.GoField{Name: f.Name.Text, Type: kelp(c.exactGo(f.Type, fd))})
				}
			}
			break
		}
		for _, f := range t.Fields {
			g.Fields = append(g.Fields, types.GoField{Name: f.Label, Type: kelp(c.exactGo(nil, f.Type))})
		}
	default:
		return t
	}
	for _, f := range g.Fields {
		if f.Name == "" || !syntax.IsUpperName(f.Name) {
			// Not a struct that another Go package could have.
			return t
		}
	}
	if e, err := goimport.ExactType(g); err == nil {
		return e
	}
	return t
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func (c *checker) expectKind(span diag.Span, t types.Type, got, want types.Kind) types.Type {
	if types.IsError(t) || want == nil {
		return t
	}
	if err := types.UnifyKinds(got, want); err != nil {
		g, w := types.ZonkKind(got), types.ZonkKind(want)
		d := diag.Errorf(CodeKindMismatch, span, "kind mismatch: expected a type of kind %s, found %s of kind %s",
			types.KindString(w), c.printer().Type(t), types.KindString(g))
		if _, ok := types.ResolveKind(g).(*types.KArrow); ok && w == types.KStar {
			kinds := strings.TrimPrefix(d.Message, "kind mismatch: ")
			n, args := 0, ""
			for k, ok := types.ResolveKind(g).(*types.KArrow); ok; k, ok = types.ResolveKind(k.To).(*types.KArrow) {
				args += ", " + string(rune('a'+n%26))
				n++
			}
			name := c.printer().Type(t)
			d.Message = fmt.Sprintf("%s takes %d type argument%s: %s<%s>", name, n, plural(n), name, args[2:])
			d = d.WithNote("%s", kinds)
		}
		if types.ResolveKind(g) == types.KEffect && w != types.Kind(types.KEffectRow) {
			d = d.WithNote("%s is an effect; effects belong in requirement brackets", c.printer().Type(t))
		}
		switch row := types.Kind(types.KEffectRow); {
		case w == row:
			d = d.WithNote("this type parameter stands for effects; write them in brackets, as in [Go], or [] for none")
		case types.ResolveKind(g) == row:
			d = d.WithNote("a list of effects is a type argument only where the parameter stands for effects")
		}
		c.add(d)
		return types.ErrorType
	}
	return t
}

func (c *checker) convTypeName(t *syntax.TypeName, sc *tvScope, want types.Kind) types.Type {
	q := t.Name
	if q.Qualifier != "" {
		if g, ok := c.goQuals[q.Qualifier]; ok {
			res, k := c.goNamedType(g, q, t, sc)
			return c.expectKind(t.Span(), res, k, want)
		}
	}
	ent, ok := c.lookupType(q)
	if !ok {
		return types.ErrorType
	}
	if ent.class != nil {
		c.add(diag.Errorf(CodeTypeMismatch, t.Span(), "%s is a class, not a type", q.String()).
			WithNote("a class constraint goes in the requirements: [%s<a>]", q.String()))
		return types.ErrorType
	}
	if ent.each {
		return c.expectKind(t.Span(), c.convEach(t, sc), types.KStar, want)
	}
	if ent.lalias != nil || ent.alias != nil {
		a, k := c.aliasInfo(ent)
		if a == nil {
			return types.ErrorType
		}
		if len(t.Args) != len(a.Params) {
			c.errorf(CodeArityMismatch, t.Span(), "the type %s takes %d type argument%s, but %d are given",
				q.String(), len(a.Params), plural(len(a.Params)), len(t.Args))
			return types.ErrorType
		}
		args := make([]types.Type, len(t.Args))
		for i, at := range t.Args {
			args[i] = c.convType(at, sc, a.Params[i].Kind)
		}
		body := types.ExpandAlias(a, args)
		if c.hasEach && types.HasEach(body) {
			c.writtenEach(t, body)
		}
		return c.expectKind(t.Span(), body, k, want)
	}
	res, k := c.applyArgs(ent.con, ent.con.Kind, q.String(), t.Args, sc)
	if len(t.Args) > 0 && ent.data != nil && (c.hasEach || !c.datasDone) {
		c.writtenEach(t, res)
	}
	return c.expectKind(t.Span(), res, k, want)
}

// goNamedType resolves Name.Member in type position for a Go import.
func (c *checker) goNamedType(g *goImportInfo, q *syntax.QualName, t *syntax.TypeName, sc *tvScope) (types.Type, types.Kind) {
	bad := func() (types.Type, types.Kind) { return types.ErrorType, types.KStar }
	if !g.ok {
		return bad()
	}
	obj, err := c.cfg.Go.Member(g.path, q.Name)
	if err != nil {
		c.goError(err, q.NameSpan)
		return bad()
	}
	if obj.Kind != types.GoObjType {
		c.errorf(CodeTypeMismatch, q.Span(), "%s is a Go value, not a type", q.String())
		return bad()
	}
	if obj.Unsupported != "" {
		c.errorf(codeUnsupportedMember, q.Span(), "the Go type %s cannot be used: %s", q.String(), obj.Unsupported)
		return bad()
	}
	if obj.Type == nil {
		return bad()
	}
	n := len(obj.TypeParams)
	if n == 0 {
		if len(t.Args) > 0 {
			c.errorf(CodeArityMismatch, t.Span(), "the Go type %s takes no type arguments", q.String())
		}
		return obj.Type, types.KStar
	}
	if len(t.Args) != n {
		c.errorf(CodeArityMismatch, t.Span(), "the Go type %s takes %d type argument%s, but %d %s given", q.String(), n, plural(n), len(t.Args), isAre(len(t.Args)))
		return bad()
	}
	sub := map[*types.Var]types.Type{}
	for i, a := range t.Args {
		sub[obj.TypeParams[i].Var] = c.exactGo(a, c.convType(a, sc, types.KStar))
	}
	apply := func(t types.Type) types.Type { return types.Subst(t, sub) }
	for i, tp := range obj.TypeParams {
		arg := sub[tp.Var]
		if tp = tp.MapKelp(apply); types.ContainsError(arg) {
			continue
		}
		if why := c.unsatisfied(arg, &tp); why != "" {
			c.add(diag.Errorf(codeTypeArgument, t.Args[i].Span(), "%s cannot be the type argument %s of %s: %s", c.show(arg)[0], tp.Name, q.String(), why))
		}
	}
	return apply(obj.Type), types.KStar
}

// aliasInfo returns an alias descriptor and the kind of its body,
// converting a local alias on first use.
func (c *checker) aliasInfo(ent *typeEnt) (*types.AliasInfo, types.Kind) {
	if ent.alias != nil {
		return ent.alias, types.KindOf(ent.alias.Type)
	}
	la := ent.lalias
	switch la.state {
	case aliasDone:
		return la.info, la.kind
	case aliasBusy:
		c.errorf(CodeTypeMismatch, la.decl.Name.Span(), "the alias %s refers to itself; declare a type with variants for recursive data", la.decl.Name.Text)
		la.state = aliasFailed
		return nil, nil
	case aliasFailed:
		return nil, nil
	}
	la.state = aliasBusy
	sc := newTV(nil, false)
	for _, p := range la.info.Params {
		sc.add(p)
	}
	var body types.Type
	if la.decl.Kind == syntax.TypeRequirements {
		la.kind = types.KEffectRow
		row := c.convRowReqs(la.decl.Reqs, sc, "in a requirement alias")
		if row.Tail != nil && !types.IsError(row.Tail) {
			c.errorf(CodeBadRequirement, la.decl.Reqs.Span(), "a requirement alias holds effects only, not a row variable")
			row.Tail = types.ErrorType
		}
		body = row
	} else {
		la.kind = c.kmeta()
		body = c.convType(la.decl.Alias, sc, la.kind)
	}
	if la.state == aliasFailed {
		la.info.Type = types.ErrorType
		return nil, nil
	}
	la.info.Type = body
	la.state = aliasDone
	return la.info, la.kind
}
