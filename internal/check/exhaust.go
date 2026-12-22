package check

import (
	"slices"
	"sort"
	"strconv"
	"strings"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// Exhaustiveness and redundancy follow Maranget's usefulness algorithm
// ("Warnings for pattern matching", 2007) on a simplified view of core
// patterns: variants, tuples, records, Bool and () literals have finite
// signatures; other literals have infinite ones.

type ctorKind uint8

const (
	kData ctorKind = iota
	kTuple
	kRecord
	kBool
	kLit
)

type xctor struct {
	kind   ctorKind
	data   *types.DataInfo
	tag    int
	n      int      // tuple arity
	labels []string // record labels (sorted)
	b      bool
	lit    string
}

type xpat struct {
	wild bool
	c    xctor
	args []xpat
	// fields holds a record pattern's sub-patterns by label.
	fields map[string]xpat
}

var wildPat = xpat{wild: true}

func (c *checker) xpatOf(p core.Pattern) xpat {
	if types.IsError(core.TypeOf(p)) {
		return wildPat
	}
	switch p := p.(type) {
	case *core.PLit:
		switch p.Lit.Kind {
		case core.LitBool:
			return xpat{c: xctor{kind: kBool, b: p.Lit.Bool}}
		case core.LitUnit:
			return wildPat
		case core.LitString:
			return xpat{c: xctor{kind: kLit, lit: strconv.Quote(p.Lit.Str)}}
		case core.LitFloat:
			return xpat{c: xctor{kind: kLit, lit: strconv.FormatFloat(p.Lit.Float, 'g', -1, 64)}}
		case core.LitChar:
			return xpat{c: xctor{kind: kLit, lit: strconv.QuoteRune(rune(p.Lit.Int))}}
		default:
			if n := p.Lit.Number; n != nil && !n.Signed {
				return xpat{c: xctor{kind: kLit, lit: strconv.FormatUint(uint64(p.Lit.Int), 10)}}
			}
			return xpat{c: xctor{kind: kLit, lit: strconv.FormatInt(p.Lit.Int, 10)}}
		}
	case *core.PCtor:
		d := c.dataByQ[p.Data]
		if d == nil {
			return wildPat
		}
		out := xpat{c: xctor{kind: kData, data: d, tag: p.Tag}}
		for _, a := range p.Args {
			out.args = append(out.args, c.xpatOf(a))
		}
		return out
	case *core.PTuple:
		out := xpat{c: xctor{kind: kTuple, n: len(p.Elems)}}
		for _, a := range p.Elems {
			out.args = append(out.args, c.xpatOf(a))
		}
		return out
	case *core.PRecord:
		out := xpat{c: xctor{kind: kRecord}, fields: map[string]xpat{}}
		if r, ok := types.Resolve(p.Type).(*types.Record); ok {
			for _, f := range r.Fields {
				out.fields[f.Label] = wildPat
			}
		}
		for _, f := range p.Fields {
			out.fields[f.Label] = c.xpatOf(f.Pat)
		}
		return out
	}
	return wildPat
}

func sameCtor(a, b xctor) bool {
	if a.kind != b.kind {
		return false
	}
	switch a.kind {
	case kData:
		return a.tag == b.tag
	case kBool:
		return a.b == b.b
	case kLit:
		return a.lit == b.lit
	}
	return true
}

func arity(c xctor) int {
	switch c.kind {
	case kData:
		return len(c.data.Ctors[c.tag].Fields)
	case kTuple:
		return c.n
	case kRecord:
		return len(c.labels)
	}
	return 0
}

// expand returns the sub-patterns of p seen as constructor c.
func expand(p xpat, c xctor) []xpat {
	n := arity(c)
	out := make([]xpat, n)
	if p.wild {
		for i := range out {
			out[i] = wildPat
		}
		return out
	}
	if c.kind == kRecord {
		for i, l := range c.labels {
			if f, ok := p.fields[l]; ok {
				out[i] = f
			} else {
				out[i] = wildPat
			}
		}
		return out
	}
	copy(out, p.args)
	for i := len(p.args); i < n; i++ {
		out[i] = wildPat
	}
	return out
}

func specialize(rows [][]xpat, c xctor) [][]xpat {
	var out [][]xpat
	for _, r := range rows {
		h := r[0]
		if !h.wild && !sameCtor(h.c, c) {
			continue
		}
		out = append(out, append(expand(h, c), r[1:]...))
	}
	return out
}

func defaultRows(rows [][]xpat) [][]xpat {
	var out [][]xpat
	for _, r := range rows {
		if r[0].wild {
			out = append(out, r[1:])
		}
	}
	return out
}

// signature returns the constructors present in the first column, the
// complete signature (nil when infinite), and whether the present ones
// cover it.
func signature(rows [][]xpat, extra *xpat) ([]xctor, []xctor, bool) {
	var heads []xctor
	add := func(p xpat) {
		if p.wild {
			return
		}
		for _, h := range heads {
			if sameCtor(h, p.c) {
				return
			}
		}
		heads = append(heads, p.c)
	}
	for _, r := range rows {
		add(r[0])
	}
	if extra != nil {
		add(*extra)
	}
	if len(heads) == 0 {
		return nil, nil, false
	}
	first := heads[0]
	switch first.kind {
	case kTuple:
		return heads, []xctor{first}, true
	case kRecord:
		labels := map[string]bool{}
		collect := func(p xpat) {
			for l := range p.fields {
				labels[l] = true
			}
		}
		for _, r := range rows {
			if !r[0].wild {
				collect(r[0])
			}
		}
		if extra != nil && !extra.wild {
			collect(*extra)
		}
		rc := xctor{kind: kRecord}
		for l := range labels {
			rc.labels = append(rc.labels, l)
		}
		sort.Strings(rc.labels)
		return []xctor{rc}, []xctor{rc}, true
	case kBool:
		sig := []xctor{{kind: kBool, b: true}, {kind: kBool, b: false}}
		return heads, sig, len(heads) == 2
	case kData:
		var sig []xctor
		for i := range first.data.Ctors {
			sig = append(sig, xctor{kind: kData, data: first.data, tag: i})
		}
		return heads, sig, len(heads) == len(sig)
	}
	return heads, nil, false
}

func wilds(n int) []xpat {
	out := make([]xpat, n)
	for i := range out {
		out[i] = wildPat
	}
	return out
}

func build(c xctor, args []xpat) xpat {
	p := xpat{c: c, args: args}
	if c.kind == kRecord {
		p.fields = map[string]xpat{}
		for i, l := range c.labels {
			p.fields[l] = args[i]
		}
		p.args = nil
	}
	return p
}

// columns returns the types of the fields of constructor x at type t; nil
// for a type that is not known.
func (c *checker) columns(x xctor, t types.Type) []types.Type {
	out := make([]types.Type, arity(x))
	switch x.kind {
	case kData:
		if _, args := types.Spine(t); len(args) == len(x.data.Params) {
			sub := map[*types.Var]types.Type{}
			for i, p := range x.data.Params {
				sub[p] = args[i]
			}
			for i, f := range x.data.Ctors[x.tag].Fields {
				out[i] = types.Subst(f, sub)
			}
		}
	case kTuple:
		if tu, ok := types.Resolve(t).(*types.Tuple); ok && len(tu.Elems) == len(out) {
			copy(out, tu.Elems)
		}
	case kRecord:
		if r, ok := types.Resolve(t).(*types.Record); ok {
			for i, l := range x.labels {
				out[i], _ = recordField(r, l)
			}
		}
	}
	return out
}

// possible is signature for a column of type t, without the constructors
// of which no value exists because it would need a value of Never.
func (c *checker) possible(rows [][]xpat, extra *xpat, t types.Type) (heads, sig []xctor, complete bool) {
	heads, sig, complete = signature(rows, extra)
	if sig == nil || !c.mentionsNever(t) {
		return heads, sig, complete
	}
	var out []xctor
	complete = true
	for _, x := range sig {
		if slices.ContainsFunc(c.columns(x, t), c.empty) {
			continue
		}
		out = append(out, x)
		complete = complete && slices.ContainsFunc(heads, func(h xctor) bool { return sameCtor(h, x) })
	}
	return heads, out, complete
}

// missing returns a vector of patterns matched by no row, or nil when the
// rows are exhaustive for values of types ts, one per column.
func (c *checker) missing(rows [][]xpat, ts []types.Type) []xpat {
	if len(ts) == 0 {
		if len(rows) == 0 {
			return []xpat{}
		}
		return nil
	}
	if c.empty(ts[0]) {
		return nil
	}
	heads, sig, complete := c.possible(rows, nil, ts[0])
	if complete {
		for _, x := range sig {
			a := arity(x)
			if w := c.missing(specialize(rows, x), append(c.columns(x, ts[0]), ts[1:]...)); w != nil {
				return append([]xpat{build(x, w[:a])}, w[a:]...)
			}
		}
		return nil
	}
	w := c.missing(defaultRows(rows), ts[1:])
	if w == nil {
		return nil
	}
	if len(heads) == 0 || sig == nil {
		return append([]xpat{wildPat}, w...)
	}
	for _, x := range sig {
		if !slices.ContainsFunc(heads, func(h xctor) bool { return sameCtor(h, x) }) {
			return append([]xpat{build(x, wilds(arity(x)))}, w...)
		}
	}
	return append([]xpat{wildPat}, w...)
}

// useful reports whether q matches a value of types ts that no row matches.
func (c *checker) useful(rows [][]xpat, q []xpat, ts []types.Type) bool {
	if len(q) == 0 {
		return len(rows) == 0
	}
	if c.empty(ts[0]) {
		return false
	}
	if !q[0].wild {
		_, sig, _ := signature(rows, &q[0])
		x := q[0].c
		if x.kind == kRecord && len(sig) == 1 {
			x = sig[0]
		}
		return c.useful(specialize(rows, x), append(expand(q[0], x), q[1:]...), append(c.columns(x, ts[0]), ts[1:]...))
	}
	_, sig, complete := c.possible(rows, nil, ts[0])
	if complete {
		for _, x := range sig {
			if c.useful(specialize(rows, x), append(wilds(arity(x)), q[1:]...), append(c.columns(x, ts[0]), ts[1:]...)) {
				return true
			}
		}
		return false
	}
	return c.useful(defaultRows(rows), q[1:], ts[1:])
}

// showFields renders named fields, "..." standing for those that may hold
// anything.
func (c *checker) showFields(names []string, args []xpat) string {
	var parts []string
	for i, a := range args {
		if !a.wild {
			parts = append(parts, names[i]+" = "+c.showPat(a))
		}
	}
	if len(parts) < len(args) {
		parts = append(parts, "...")
	}
	return "(" + strings.Join(parts, ", ") + ")"
}

func (c *checker) showPat(p xpat) string {
	if p.wild {
		return "_"
	}
	switch p.c.kind {
	case kData:
		ct := p.c.data.Ctors[p.c.tag]
		if len(ct.Fields) == 0 {
			return ct.Name
		}
		if ct.Named() {
			return ct.Name + c.showFields(ct.FieldNames, p.args)
		}
		return ct.Name + "(" + c.showPat(p.args[0]) + ")"
	case kTuple:
		parts := make([]string, len(p.args))
		for i, a := range p.args {
			parts[i] = c.showPat(a)
		}
		return "(" + strings.Join(parts, ", ") + ")"
	case kRecord:
		var labels []string
		for l := range p.fields {
			labels = append(labels, l)
		}
		sort.Strings(labels)
		args := make([]xpat, len(labels))
		wild := true
		for i, l := range labels {
			args[i] = p.fields[l]
			wild = wild && args[i].wild
		}
		if wild {
			return "_"
		}
		return c.showFields(labels, args)
	case kBool:
		if p.c.b {
			return "True"
		}
		return "False"
	}
	return p.c.lit
}

// These checks run at the end of a body, when every type is known.

// exhaustive checks an ordinary match: every value must reach an arm, and
// every arm must be reachable.
func (c *checker) exhaustive(e *syntax.Match, m *core.Match, st types.Type) {
	c.exhaustiveArms(e, e.Arms, m, st)
}

// exhaustiveArms checks the result arms of a match (as) elaborated to m.
func (c *checker) exhaustiveArms(e *syntax.Match, as []syntax.Arm, m *core.Match, st types.Type) {
	if types.ContainsError(st) {
		return
	}
	for _, a := range m.Arms {
		if patternHasError(a.Pat) {
			// The error is reported already; the pattern would count as a
			// wildcard and make later arms look unreachable.
			return
		}
	}
	var rows [][]xpat
	for i, a := range m.Arms {
		row := []xpat{c.xpatOf(a.Pat)}
		if !c.useful(rows, row, []types.Type{st}) && i < len(as) {
			d := diag.Errorf(CodeUnreachableArm, as[i].Span(), "this arm is unreachable: the arms before it match every value it matches").
				WithNote("remove it, or move it before the arm that covers it")
			if !c.useful(nil, row, []types.Type{st}) {
				d = diag.Errorf(CodeUnreachableArm, as[i].Span(), "this arm is unreachable: a value it matches would need a value of Never").
					WithNote("remove it; Never has no values, so the case needs no arm")
			}
			c.add(d)
		}
		rows = append(rows, row)
	}
	w := c.missing(rows, []types.Type{st})
	if w == nil {
		return
	}
	shown := c.showPat(w[0])
	span := e.Span()
	span.End = e.Scrutinee.Span().End
	d := diag.Errorf(CodeNonExhaustive, span, "this match does not cover every case: %s is missing", shown)
	if shown == "_" {
		d = diag.Errorf(CodeNonExhaustive, span, "this match does not cover every value of type %s", c.show(st)[0])
		d = d.WithNote("add an `else -> ...` arm")
	} else {
		d = d.WithNote("add an arm `%s -> ...`, or an `else -> ...` arm", shown)
	}
	c.add(d)
}

// irrefutable reports a pattern that can fail where one cannot (a binding,
// a lambda or operation-arm parameter).
func (c *checker) irrefutable(x *ctx, p core.Pattern, span diag.Span, what string) {
	x.b.late = append(x.b.late, func() { c.checkIrrefutable(p, span, what) })
}

func (c *checker) checkIrrefutable(p core.Pattern, span diag.Span, what string) {
	if patternHasError(p) {
		return
	}
	w := c.missing([][]xpat{{c.xpatOf(p)}}, []types.Type{core.TypeOf(p)})
	if w == nil {
		return
	}
	c.add(diag.Errorf(CodeRefutable, span, "this %s pattern can fail: it does not match %s", what, c.showPat(w[0])).
		WithNote("use a match to handle the other cases"))
}

// patternHasError reports whether a pattern or one of its parts failed to
// check.
func patternHasError(p core.Pattern) bool {
	if p == nil || types.ContainsError(core.TypeOf(p)) {
		return true
	}
	switch p := p.(type) {
	case *core.PCtor:
		for _, a := range p.Args {
			if patternHasError(a) {
				return true
			}
		}
	case *core.PTuple:
		for _, a := range p.Elems {
			if patternHasError(a) {
				return true
			}
		}
	case *core.PRecord:
		for _, f := range p.Fields {
			if patternHasError(f.Pat) {
				return true
			}
		}
	}
	return false
}
