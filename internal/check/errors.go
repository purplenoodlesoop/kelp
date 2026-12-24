package check

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"kelp/internal/diag"
	"kelp/internal/goimport"
	"kelp/internal/types"
)

func (c *checker) add(d diag.Diagnostic) { c.diags = append(c.diags, d) }

func (c *checker) errorf(code diag.Code, span diag.Span, format string, args ...any) {
	c.add(diag.Errorf(code, span, format, args...))
}

func (c *checker) sortedDiags() []diag.Diagnostic {
	// Identical diagnostics (the same problem found twice) are reported
	// once.
	seen := map[string]bool{}
	var out []diag.Diagnostic
	for _, d := range c.diags {
		k := fmt.Sprintf("%s|%s|%d|%d|%s", d.Code, d.Span.File, d.Span.Start.Offset, d.Span.End.Offset, d.Message)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, d)
	}
	diag.Sort(out)
	return out
}

// goError reports an importer error at span with the importer's code.
func (c *checker) goError(err error, span diag.Span) {
	var ge *goimport.Error
	if errors.As(err, &ge) {
		c.errorf(ge.Code, span, "%s", ge.Message)
		return
	}
	c.errorf(goimport.CodePackageErrors, span, "%s", err.Error())
}

// suggest adds a "did you mean" note and fix when a candidate is close to
// name.
func (c *checker) suggest(d diag.Diagnostic, span diag.Span, name string, cands []string) diag.Diagnostic {
	best, bestDist := "", 0
	// Sorted in a copy: cands may be the field names of an interface, which other
	// modules read and the steps of a build write down.
	for _, k := range slices.Sorted(slices.Values(cands)) {
		if k == name || k == "" {
			continue
		}
		dist := editDistance(strings.ToLower(name), strings.ToLower(k))
		limit := 1
		switch {
		case len(name) <= 2 && len(k) <= 2:
			limit = 0 // every short name is close to every other
		case len(name) > 4:
			limit = 2
		}
		if dist <= limit && (best == "" || dist < bestDist) {
			best, bestDist = k, dist
		}
	}
	if best == "" {
		return d
	}
	return d.WithNote("did you mean %s?", best).
		WithFix("replace with "+best, diag.TextEdit{Span: span, NewText: best})
}

func editDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

// show renders types for one diagnostic: metas become ?a, ?b, ... shared
// across the types of the message, and names are qualified as the user
// writes them.
func (c *checker) show(ts ...types.Type) []string {
	var metas []*types.Meta
	seen := map[*types.Meta]bool{}
	zs := make([]types.Type, len(ts))
	for i, t := range ts {
		if t == nil {
			continue
		}
		zs[i] = types.Zonk(t)
		for _, m := range types.FreeMetas(zs[i]) {
			if !seen[m] {
				seen[m] = true
				metas = append(metas, m)
			}
		}
	}
	names := map[*types.Meta]int{}
	counters := map[types.Kind]int{}
	for _, m := range metas {
		k := types.ResolveKind(m.Kind)
		class := types.Kind(types.KStar)
		if k == types.Kind(types.KEffectRow) {
			class = k
		}
		names[m] = counters[class]
		counters[class]++
	}
	p := c.printer()
	out := make([]string, len(ts))
	for i, z := range zs {
		if z == nil {
			continue
		}
		disp := displayMetas(z, names)
		out[i] = p.Type(disp)
	}
	return out
}

// displayMetas replaces unsolved metas by variables named "?a", "?e", ...
func displayMetas(t types.Type, names map[*types.Meta]int) types.Type {
	if len(names) == 0 {
		return t
	}
	tmp := map[*types.Meta]*types.Var{}
	for meta, i := range names {
		v := &types.Var{Name: "?" + types.VarName(classOf(meta.Kind), i), Kind: meta.Kind}
		tmp[meta] = v
	}
	return replaceMetas(t, tmp)
}

func classOf(k types.Kind) types.Kind {
	k = types.ResolveKind(k)
	if k == types.Kind(types.KEffectRow) {
		return k
	}
	return types.KStar
}

// replaceMetas rebuilds t with metas replaced; t is zonked.
func replaceMetas(t types.Type, m map[*types.Meta]*types.Var) types.Type {
	switch t := types.Resolve(t).(type) {
	case *types.Meta:
		if v, ok := m[t]; ok {
			return v
		}
		return t
	case *types.App:
		return &types.App{Fun: replaceMetas(t.Fun, m), Arg: replaceMetas(t.Arg, m)}
	case *types.Each:
		return &types.Each{Fun: replaceMetas(t.Fun, m), Of: replaceMetas(t.Of, m)}
	case *types.Func:
		ps := make([]types.Type, len(t.Params))
		for i, p := range t.Params {
			ps[i] = replaceMetas(p, m)
		}
		row := replaceMetas(t.Effects, m).(*types.EffectRow)
		if v, ok := row.Tail.(*types.Var); ok && strings.HasPrefix(v.Name, "?") {
			// "and whatever else is needed where it is used" says nothing to the
			// reader of a message.
			row = &types.EffectRow{Labels: row.Labels}
		}
		return &types.Func{Params: ps, Result: replaceMetas(t.Result, m), Effects: row}
	case *types.Tuple:
		es := make([]types.Type, len(t.Elems))
		for i, e := range t.Elems {
			es[i] = replaceMetas(e, m)
		}
		return &types.Tuple{Elems: es}
	case *types.Record:
		if t.Hidden != nil {
			return &types.Each{Fun: replaceMetas(t.Hidden.Fun, m), Of: replaceMetas(t.Hidden.Of, m)}
		}
		fs := make([]types.Field, len(t.Fields))
		for i, f := range t.Fields {
			fs[i] = f.WithType(replaceMetas(f.Type, m))
		}
		return &types.Record{Fields: fs}
	case *types.EffectRow:
		if t == nil {
			return types.PureRow()
		}
		ls := make([]types.Type, len(t.Labels))
		for i, l := range t.Labels {
			ls[i] = replaceMetas(l, m)
		}
		var tail types.Type
		if t.Tail != nil {
			tail = replaceMetas(t.Tail, m)
		}
		return &types.EffectRow{Labels: ls, Tail: tail}
	default:
		return t
	}
}

// mismatch reports a failed unification of expected against found at span.
// It returns false (and reports nothing) when either type is already
// erroneous.
func (c *checker) mismatch(span diag.Span, expected, found types.Type, err error) {
	e := c.fitted
	if e != nil && e.Span() != span {
		e = nil
	}
	ue, ok := err.(*types.UnifyError)
	if !ok {
		c.errorf(CodeTypeMismatch, span, "type mismatch: %v", err)
		return
	}
	if types.ContainsError(expected) || types.ContainsError(found) {
		return
	}
	s := c.show(expected, found, ue.Left, ue.Right)
	exp, fnd, l, r := s[0], s[1], s[2], s[3]
	var d diag.Diagnostic
	switch ue.Kind {
	case types.Occurs:
		d = diag.Errorf(CodeInfiniteType, span, "infinite type: %s would have to contain itself (%s)", l, r)
		d = d.WithNote("expected %s, found %s", exp, fnd)
		d = d.WithNote("a function that is given itself has no type; one that calls itself is bound to a name. Often a whole collection or function stands where its element or result was meant")
	case types.KindMismatch:
		d = diag.Errorf(CodeKindMismatch, span, "kind mismatch: expected %s, found %s", exp, fnd)
	case types.MissingField:
		d = diag.Errorf(CodeTypeMismatch, span, "type mismatch: expected %s, found %s", exp, fnd)
		d = d.WithNote("field %s is missing", ue.Label)
	case types.ExtraField:
		d = diag.Errorf(CodeTypeMismatch, span, "type mismatch: expected %s, found %s", exp, fnd)
		d = d.WithNote("field %s is not expected", ue.Label)
	case types.MissingEffect:
		lbl := ue.Label
		if ue.LabelType != nil {
			lbl = c.show(ue.LabelType)[0]
		}
		d = diag.Errorf(CodeTypeMismatch, span, "type mismatch: expected %s, found %s", exp, fnd)
		if note := c.heldRowNote(e, found); note != "" && heldRowIn(expected) {
			d = d.WithNote("%s", note)
		} else if _, isVar := types.Resolve(ue.LabelType).(*types.Var); isVar {
			d = d.WithNote("the function performs the effects %s, which the expected type does not allow", lbl)
		} else if sup, ok := ue.Left.(*types.EffectRow); ok && containsType(types.ZonkRow(sup).Labels, ue.LabelType) {
			d = d.WithNote("the function requires %s more often than the expected type allows; each is an effect of its own", lbl)
		} else {
			d = d.WithNote("the function requires %s, which the expected type does not allow", lbl)
		}
	case types.ArityMismatch:
		d = diag.Errorf(CodeTypeMismatch, span, "type mismatch: expected %s, found %s", exp, fnd)
		if l != exp || r != fnd {
			d = d.WithNote("%s and %s have different numbers of components", l, r)
		}
	default:
		code := CodeTypeMismatch
		if isRigid(ue.Left) || isRigid(ue.Right) {
			code = CodeSignatureTooGeneral
		}
		d = diag.Errorf(code, span, "type mismatch: expected %s, found %s", exp, fnd)
		if l != exp || r != fnd {
			d = d.WithNote("%s does not match %s", l, r)
		}
		if code == CodeSignatureTooGeneral {
			v := ue.Left
			if !isRigid(v) {
				v = ue.Right
			}
			name := c.show(v)[0]
			if note := typeVarNote(name); note != "" {
				d = d.WithNote("%s", note)
			} else {
				d = d.WithNote("%s is a type variable of the declaration: the body must work for every %s", name, name)
			}
		} else {
			d = c.foreignMismatch(d, e, expected, found)
		}
	}
	if ue.Kind == types.MissingEffect {
		c.refuse(d, ue.LabelType, expected)
		return
	}
	c.add(d)
}

func isRigid(t types.Type) bool {
	_, ok := types.Resolve(t).(*types.Var)
	return ok
}
