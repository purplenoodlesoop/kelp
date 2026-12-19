package check

import (
	"line/internal/diag"
	"line/internal/syntax"
	"line/internal/types"
)

// tvScope maps type variable names to rigid variables while converting a
// written type. When allowNew is set, unknown lower-case names introduce
// new variables (implicit quantification in signatures, operations and
// methods); otherwise they are errors (data and alias bodies).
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
				c.errorf(CodeUnknownName, t.Span(), "unknown type variable %s", t.Name)
				return types.ErrorType
			}
			v = &types.Var{Name: t.Name, Kind: c.kmeta()}
			sc.add(v)
		}
		res, k := c.applyArgs(v, v.Kind, t.Name, t.Args, sc, t.Span())
		return c.expectKind(t.Span(), res, k, want)
	case *syntax.FuncType:
		ps := make([]types.Type, len(t.Params))
		for i, p := range t.Params {
			ps[i] = c.convType(p, sc, types.KStar)
		}
		r := c.convType(t.Result, sc, types.KStar)
		eff := types.PureRow()
		if t.Effects != nil {
			eff = c.convRow(t.Effects, sc)
		}
		return c.expectKind(t.Span(), &types.Func{Params: ps, Result: r, Effects: eff}, types.KStar, want)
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
		if len(t.Fields) == 0 && t.Tail == nil && types.ResolveKind(want) == types.KEffectRow {
			return &types.EffectRow{}
		}
		var fs []types.Field
		seen := map[string]diag.Span{}
		for _, f := range t.Fields {
			if prev, dup := seen[f.Name.Text]; dup {
				c.add(diag.Errorf(CodeDuplicateField, f.Name.Span(), "the field %s appears twice in a record type", f.Name.Text).
					WithRelated(prev, "first occurrence"))
				continue
			}
			seen[f.Name.Text] = f.Name.Span()
			fs = append(fs, types.Field{Label: f.Name.Text, Type: c.convType(f.Type, sc, types.KStar)})
		}
		var tail types.Type
		if t.Tail != nil {
			tail = c.rowVar(t.Tail, sc, types.KFieldRow)
		}
		return c.expectKind(t.Span(), types.Zonk(&types.Record{Fields: fs, Tail: tail}), types.KStar, want)
	case *syntax.RowType:
		return c.expectKind(t.Span(), c.convRow(t, sc), types.KEffectRow, want)
	case *syntax.BadType:
		return types.ErrorType
	case nil:
		return types.ErrorType
	}
	c.errorf(CodeTypeMismatch, t.Span(), "unsupported type syntax")
	return types.ErrorType
}

// rowVar resolves the tail variable of a record or effect row.
func (c *checker) rowVar(n *syntax.Name, sc *tvScope, k types.Kind) types.Type {
	v := sc.lookup(n.Text)
	if v == nil {
		if !sc.allowNew {
			c.errorf(CodeUnknownName, n.Span(), "unknown type variable %s", n.Text)
			return types.ErrorType
		}
		v = &types.Var{Name: n.Text, Kind: k}
		sc.add(v)
	}
	if err := types.UnifyKinds(v.Kind, k); err != nil {
		c.errorf(CodeKindMismatch, n.Span(), "kind mismatch: %s is used as a row of kind %s but has kind %s",
			n.Text, types.KindString(k), types.KindString(types.ZonkKind(v.Kind)))
		return types.ErrorType
	}
	return v
}

func (c *checker) convRow(r *syntax.RowType, sc *tvScope) *types.EffectRow {
	row := &types.EffectRow{}
	for _, e := range r.Effects {
		row.Labels = append(row.Labels, c.convTypeName(e, sc, types.KEffect))
	}
	if r.Tail != nil {
		row.Tail = c.rowVar(r.Tail, sc, types.KEffectRow)
	}
	return row
}

// applyArgs applies a head of kind k to written arguments, inferring kinds.
func (c *checker) applyArgs(head types.Type, k types.Kind, name string, args []syntax.Type, sc *tvScope, span diag.Span) (types.Type, types.Kind) {
	res := head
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
		res = &types.App{Fun: res, Arg: arg}
		k = to
	}
	return res, k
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
			d = d.WithNote("%s needs type arguments", c.printer().Type(t))
		}
		if types.ResolveKind(g) == types.KEffect {
			d = d.WithNote("%s is an effect; effects belong in a row after `!`", c.printer().Type(t))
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
			return c.expectKind(t.Span(), c.goNamedType(g, q, t), types.KStar, want)
		}
	}
	ent, ok := c.lookupType(q)
	if !ok {
		return types.ErrorType
	}
	if ent.lalias != nil || ent.alias != nil {
		a, k := c.aliasInfo(ent)
		if a == nil {
			return types.ErrorType
		}
		if len(t.Args) != len(a.Params) {
			c.errorf(CodeArityMismatch, t.Span(), "the type alias %s takes %d type argument%s, but %d are given",
				q.String(), len(a.Params), plural(len(a.Params)), len(t.Args))
			return types.ErrorType
		}
		args := make([]types.Type, len(t.Args))
		for i, at := range t.Args {
			args[i] = c.convType(at, sc, a.Params[i].Kind)
		}
		return c.expectKind(t.Span(), types.ExpandAlias(a, args), k, want)
	}
	res, k := c.applyArgs(ent.con, ent.con.Kind, q.String(), t.Args, sc, t.Span())
	return c.expectKind(t.Span(), res, k, want)
}

// goNamedType resolves Name.Member in type position for a Go import.
func (c *checker) goNamedType(g *goImportInfo, q *syntax.QualName, t *syntax.TypeName) types.Type {
	if !g.ok {
		return types.ErrorType
	}
	obj, err := c.cfg.Go.Member(g.path, q.Name)
	if err != nil {
		c.goError(err, q.NameSpan)
		return types.ErrorType
	}
	if obj.Kind != types.GoObjType {
		c.errorf(CodeTypeMismatch, q.Span(), "%s is a Go value, not a type", q.String())
		return types.ErrorType
	}
	if obj.Unsupported != "" {
		c.errorf(codeUnsupportedMember, q.Span(), "the Go type %s cannot be used: %s", q.String(), obj.Unsupported)
		return types.ErrorType
	}
	if len(t.Args) > 0 {
		c.errorf(CodeArityMismatch, t.Span(), "the Go type %s takes no type arguments", q.String())
	}
	if obj.Type == nil {
		return types.ErrorType
	}
	return obj.Type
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
		c.errorf(CodeTypeMismatch, la.decl.Name.Span(), "the type alias %s refers to itself", la.decl.Name.Text)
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
	la.kind = c.kmeta()
	body := c.convType(la.decl.Type, sc, la.kind)
	if la.state == aliasFailed {
		la.info.Type = types.ErrorType
		return nil, nil
	}
	la.info.Type = body
	la.state = aliasDone
	return la.info, la.kind
}
