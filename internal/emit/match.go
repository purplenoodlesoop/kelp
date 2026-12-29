package emit

// Matches with arms. The arms of a match are compiled to a decision tree:
// each test of the scrutinee or one of its parts splits the arms into those
// that can still match and those that cannot, so no path through the tree
// tests anything twice. The tree is planned first (planner) and written
// after (writer), because an arm may be reached at several places and its
// body is written once.
//
// The order of the arms is kept: a leaf is the first arm whose pattern
// matches, and a false guard goes on with the arms after it, knowing all
// that was tested before. A tree can be much larger than the patterns; when
// it would be, the arms are tried one after another instead, each with a
// tree of its own.

import (
	"slices"
	"strconv"
	"strings"

	"kelp/internal/core"
	"kelp/internal/types"
)

// occ is the scrutinee or a part of it. Its Go expression is known once the
// code around the place where it is looked at is written.
type occ struct {
	typ  types.Type
	code gexpr
}

// binding of a variable to a part of the scrutinee.
type varOcc struct {
	v *core.Var
	o *occ
}

// matchRow is an arm, or one combination of its alternatives, with the
// patterns that remain to be tested, one per column.
type matchRow struct {
	arm   int
	pats  []core.Pattern // nil: matches anything
	binds []varOcc
}

// plan is a node of a decision tree.
type plan interface{ planNode() }

// planLeaf takes an arm, or goes on with rest when its guard is false.
type planLeaf struct {
	arm   int
	binds []varOcc
	rest  plan // set when the arm has a guard
}

// planParts names the parts of a value that is known to have them.
type planParts struct {
	of    *occ
	parts []*occ // nil for a part nothing looks at
	// where the parts are: one of these is set.
	ctor  *core.PCtor
	tuple bool
	rec   []string // labels
	array bool
	after int // array: so many of the parts are its last elements
	rests []arrayRest
	next  plan
}

// arrayRest is an array without its first and its last elements.
type arrayRest struct {
	from, after int
	o           *occ
}

// planTest chooses the first case whose condition holds, otherwise other;
// other is nil when one of the cases always holds.
type planTest struct {
	of    *occ
	cases []planCase
	other plan
}

type planCase struct {
	labels []caseLabel
	next   plan
}

// caseLabel is one value a case stands for.
type caseLabel struct {
	kind labelKind
	data types.QName // labelCtor
	n    int         // labelCtor: the tag; labelLen: the length
	to   int         // labelLen: the longest length, -1 for no limit
	lit  *core.Lit
}

type labelKind uint8

const (
	labelCtor labelKind = iota
	labelLit
	labelLen
)

// planGoType tests the dynamic type of a Go value and names the value found.
type planGoType struct {
	of      *occ
	pat     *core.PGoType
	found   *occ
	yes, no plan
}

// planNone is reached by no value, or, when a match tries arm by arm, by
// those that go on to the next arm.
type planNone struct{}

func (*planLeaf) planNode()   {}
func (*planParts) planNode()  {}
func (*planTest) planNode()   {}
func (*planGoType) planNode() {}
func (planNone) planNode()    {}

// planner builds the decision tree of a match.
type planner struct {
	e      *emitter
	arms   []*core.Arm
	leaves []int // how often each arm is reached
	size   int
	limit  int
}

// treeTooLarge stops planning.
type treeTooLarge struct{}

// planArms plans the rows; ok is false when the tree would have more than
// limit nodes.
func (e *emitter) planArms(arms []*core.Arm, rows []matchRow, occs []*occ, limit int) (p *planner, t plan, ok bool) {
	p = &planner{e: e, arms: arms, leaves: make([]int, len(arms)), limit: limit}
	defer func() {
		switch r := recover().(type) {
		case nil:
		case treeTooLarge:
			t, ok = nil, false
		default:
			panic(r)
		}
	}()
	return p, p.tree(rows, occs), true
}

// simplify looks through what needs no test: a variable or `as` becomes a
// binding, and a pattern that matches anything becomes nil.
func (e *emitter) simplify(r *matchRow, col int, o *occ) {
	for {
		p := r.pats[col]
		if p == nil {
			return
		}
		if v := e.boundVar(p); v != nil {
			switch p.(type) {
			case *core.PVar, *core.PAs:
				r.binds = append(slices.Clip(r.binds), varOcc{v, o})
			}
		}
		switch p := p.(type) {
		case *core.PVar, *core.PWild:
			r.pats[col] = nil
		case *core.PAs:
			r.pats[col] = p.Pat
			continue
		default:
			if e.trivial(p) {
				r.pats[col] = nil
			}
		}
		return
	}
}

// openRows prepares a column: alternatives become rows of their own.
func (e *emitter) openRows(rows []matchRow, col int, o *occ) []matchRow {
	out := make([]matchRow, 0, len(rows))
	for _, r := range rows {
		e.simplify(&r, col, o)
		alts, ok := r.pats[col].(*core.POr)
		if !ok {
			out = append(out, r)
			continue
		}
		var more []matchRow
		for _, a := range alts.Alts {
			x := matchRow{arm: r.arm, pats: slices.Clone(r.pats), binds: slices.Clip(r.binds)}
			x.pats[col] = a
			more = append(more, x)
		}
		out = append(out, e.openRows(more, col, o)...)
	}
	return out
}

// dropColumns leaves out the columns no row looks at, so that equal rests of
// different cases are seen to be equal, and rows no value reaches because a
// row before them matches the same.
func dropColumns(rows []matchRow, occs []*occ) ([]matchRow, []*occ) {
	var keep []int
	for c := range occs {
		if slices.ContainsFunc(rows, func(r matchRow) bool { return r.pats[c] != nil }) {
			keep = append(keep, c)
		}
	}
	outOccs := make([]*occ, len(keep))
	for i, c := range keep {
		outOccs[i] = occs[c]
	}
	out := make([]matchRow, len(rows))
	for i, r := range rows {
		pats := make([]core.Pattern, len(keep))
		for j, c := range keep {
			pats[j] = r.pats[c]
		}
		out[i] = matchRow{arm: r.arm, pats: pats, binds: r.binds}
	}
	return out, outOccs
}

func (p *planner) count() {
	if p.size++; p.size > p.limit {
		panic(treeTooLarge{})
	}
}

func (p *planner) tree(rows []matchRow, occs []*occ) plan {
	p.count()
	// Rows are prepared column by column; opening alternatives in one column
	// copies the others.
	rows = slices.Clone(rows)
	for i := range rows {
		rows[i].pats = slices.Clone(rows[i].pats)
	}
	for c, o := range occs {
		for i := range rows {
			p.e.simplify(&rows[i], c, o)
		}
	}
	rows, occs = dropColumns(rows, occs)
	if len(rows) == 0 {
		return planNone{}
	}
	first := rows[0]
	col := slices.IndexFunc(first.pats, func(q core.Pattern) bool { return q != nil })
	if col < 0 {
		p.leaves[first.arm]++
		l := &planLeaf{arm: first.arm, binds: first.binds}
		if g := p.arms[first.arm].Guard; g != nil {
			walkExpr(g, func(core.Expr) { p.count() })
			// The first alternative that matches decides; the others of the
			// arm are not tried with the same guard.
			l.rest = p.tree(slices.DeleteFunc(slices.Clone(rows[1:]), func(r matchRow) bool { return r.arm == first.arm }), occs)
		}
		return l
	}
	o := occs[col]
	rows = p.e.openRows(rows, col, o)
	if rows[0].pats[col] == nil {
		// An alternative that matches anything here.
		return p.tree(rows, occs)
	}
	switch q := rows[0].pats[col].(type) {
	case *core.PTuple, *core.PRecord:
		return p.parts(rows, occs, col, q)
	case *core.PCtor:
		if len(p.e.dataOf(q.Data).Ctors) == 1 {
			return p.parts(rows, occs, col, q)
		}
		return p.ctors(rows, occs, col, q.Data)
	case *core.PLit:
		return p.lits(rows, occs, col)
	case *core.PArray:
		return p.arrays(rows, occs, col)
	case *core.PGoType:
		return p.goType(rows, occs, col, q)
	}
	p.e.fail("unknown pattern %T", rows[0].pats[col])
	return nil
}

// without returns the rest of a row's columns after those that replace
// column col.
func without[T any](xs []T, col int, in ...T) []T {
	out := make([]T, 0, len(xs)-1+len(in))
	out = append(out, in...)
	out = append(out, xs[:col]...)
	return append(out, xs[col+1:]...)
}

// parts replaces column col, whose values all have the shape of like, by
// columns for its parts.
func (p *planner) parts(rows []matchRow, occs []*occ, col int, like core.Pattern) plan {
	n := &planParts{of: occs[col]}
	var labels []string
	size := len(core.SubPatterns(like))
	switch q := like.(type) {
	case *core.PCtor:
		n.ctor = q
	case *core.PTuple:
		n.tuple = true
	case *core.PRecord:
		// Patterns list different fields.
		for _, r := range rows {
			if q, ok := r.pats[col].(*core.PRecord); ok {
				for _, f := range q.Fields {
					if !slices.Contains(labels, f.Label) {
						labels = append(labels, f.Label)
					}
				}
			}
		}
		n.rec, size = labels, len(labels)
	}
	out := make([]matchRow, 0, len(rows))
	n.parts = make([]*occ, size)
	for _, r := range rows {
		subs := make([]core.Pattern, size)
		if q, ok := r.pats[col].(*core.PRecord); ok {
			for _, f := range q.Fields {
				subs[slices.Index(labels, f.Label)] = f.Pat
			}
		} else if q := r.pats[col]; q != nil {
			copy(subs, core.SubPatterns(q))
		}
		p.look(n.parts, subs)
		out = append(out, matchRow{arm: r.arm, pats: without(r.pats, col, subs...), binds: r.binds})
	}
	n.next = p.tree(out, without(occs, col, n.parts...))
	return n
}

// look makes an occ for every part that a pattern looks at.
func (p *planner) look(parts []*occ, subs []core.Pattern) {
	for i, s := range subs {
		if s != nil && !p.e.trivial(s) && parts[i] == nil {
			parts[i] = &occ{typ: core.TypeOf(s)}
		}
	}
	for i := range subs {
		if subs[i] != nil && p.e.trivial(subs[i]) {
			subs[i] = nil
		}
	}
}

// caseRows is a case with the rows that remain for it. Cases with equal rows
// are joined: "1 | 2 -> e" is one case with two labels.
type caseRows struct {
	labels []caseLabel
	rows   []matchRow
}

func sameRows(a, b []matchRow) bool {
	return slices.EqualFunc(a, b, func(x, y matchRow) bool {
		return x.arm == y.arm && slices.Equal(x.pats, y.pats) && slices.Equal(x.binds, y.binds)
	})
}

// dedupe leaves out rows equal to one before them, as alternatives leave
// when only their tested parts differ.
func dedupe(rows []matchRow) []matchRow {
	var out []matchRow
	for _, r := range rows {
		if !slices.ContainsFunc(out, func(x matchRow) bool { return sameRows([]matchRow{x}, []matchRow{r}) }) {
			out = append(out, r)
		}
	}
	return out
}

// restRows returns the rows of col that match anything there, without it.
func restRows(rows []matchRow, col int) []matchRow {
	var out []matchRow
	for _, r := range rows {
		if r.pats[col] == nil {
			out = append(out, matchRow{arm: r.arm, pats: without(r.pats, col), binds: r.binds})
		}
	}
	return out
}

// finish turns the cases into a test. all says that they are all the values
// there are; the last case then needs no test.
func (p *planner) finish(o *occ, cases []planCase, other []matchRow, occs []*occ, all bool) plan {
	t := &planTest{of: o, cases: cases}
	if !all && len(other) > 0 {
		t.other = p.tree(other, occs)
		return t
	}
	if !all {
		t.other = planNone{}
	}
	return t
}

func (p *planner) ctors(rows []matchRow, occs []*occ, col int, data types.QName) plan {
	o := occs[col]
	d := p.e.dataOf(data)
	var tags []int
	for _, r := range rows {
		if q, ok := r.pats[col].(*core.PCtor); ok && !slices.Contains(tags, q.Tag) {
			tags = append(tags, q.Tag)
		}
	}
	other := restRows(rows, col)
	rest := without(occs, col)
	var plain []caseRows
	var cases []planCase
	for _, tag := range tags {
		var like *core.PCtor
		looked := false
		for _, r := range rows {
			if q, ok := r.pats[col].(*core.PCtor); ok && q.Tag == tag {
				like = q
				looked = looked || slices.ContainsFunc(q.Args, func(a core.Pattern) bool { return !p.e.trivial(a) })
			}
		}
		label := caseLabel{kind: labelCtor, data: data, n: tag}
		var sub []matchRow
		for _, r := range rows {
			if q, ok := r.pats[col].(*core.PCtor); ok && q.Tag != tag {
				continue
			}
			sub = append(sub, r)
		}
		if looked {
			cases = append(cases, planCase{labels: []caseLabel{label}, next: p.parts(sub, occs, col, like)})
			continue
		}
		for i := range sub {
			sub[i] = matchRow{arm: sub[i].arm, pats: without(sub[i].pats, col), binds: sub[i].binds}
		}
		sub = dedupe(sub)
		if i := slices.IndexFunc(plain, func(c caseRows) bool { return sameRows(c.rows, sub) }); i >= 0 {
			plain[i].labels = append(plain[i].labels, label)
		} else {
			plain = append(plain, caseRows{[]caseLabel{label}, sub})
		}
	}
	for _, c := range plain {
		cases = append(cases, planCase{labels: c.labels, next: p.tree(c.rows, rest)})
	}
	return p.finish(o, cases, other, rest, len(tags) == len(d.Ctors))
}

func litKey(l *core.Lit) string {
	switch l.Kind {
	case core.LitBool:
		return strconv.FormatBool(l.Bool)
	case core.LitString:
		return "s" + l.Str
	case core.LitNumber:
		return numberText(l)
	}
	return strconv.FormatInt(l.Int, 10)
}

// litText is the Go constant a value is compared with for a literal in a
// pattern other than () and a Bool.
func (e *emitter) litText(l *core.Lit) string {
	switch l.Kind {
	case core.LitInt, core.LitInt32:
		return strconv.FormatInt(l.Int, 10)
	case core.LitNumber:
		return numberText(l)
	case core.LitChar:
		return charText(l)
	case core.LitString:
		return quote(l.Str)
	}
	e.fail("unknown literal pattern kind %d", l.Kind)
	return ""
}

func (p *planner) lits(rows []matchRow, occs []*occ, col int) plan {
	var keys []string
	byKey := map[string]*core.Lit{}
	for _, r := range rows {
		if q, ok := r.pats[col].(*core.PLit); ok {
			if q.Lit == nil {
				p.e.fail("literal pattern without literal")
			}
			if k := litKey(q.Lit); byKey[k] == nil {
				keys = append(keys, k)
				byKey[k] = q.Lit
			}
		}
	}
	rest := without(occs, col)
	var merged []caseRows
	for _, k := range keys {
		var sub []matchRow
		for _, r := range rows {
			if q, ok := r.pats[col].(*core.PLit); !ok || litKey(q.Lit) == k {
				sub = append(sub, matchRow{arm: r.arm, pats: without(r.pats, col), binds: r.binds})
			}
		}
		sub = dedupe(sub)
		label := caseLabel{kind: labelLit, lit: byKey[k]}
		if i := slices.IndexFunc(merged, func(c caseRows) bool { return sameRows(c.rows, sub) }); i >= 0 {
			merged[i].labels = append(merged[i].labels, label)
		} else {
			merged = append(merged, caseRows{[]caseLabel{label}, sub})
		}
	}
	var cases []planCase
	for _, c := range merged {
		cases = append(cases, planCase{labels: c.labels, next: p.tree(c.rows, rest)})
	}
	all := byKey[keys[0]].Kind == core.LitBool && len(keys) == 2
	return p.finish(occs[col], cases, restRows(rows, col), rest, all)
}

// arrays splits a column of arrays by length. Neighbouring lengths that the
// same rows match are one case.
func (p *planner) arrays(rows []matchRow, occs []*occ, col int) plan {
	o := occs[col]
	most, before, after := 0, 0, 0
	for _, r := range rows {
		if q, ok := r.pats[col].(*core.PArray); ok {
			if n := len(q.Elems); q.HasRest {
				before, after = max(before, n-q.After), max(after, q.After)
				most = max(most, n, before+after)
			} else {
				most = max(most, n+1)
			}
		}
	}
	matches := func(r matchRow, n int) bool {
		q, ok := r.pats[col].(*core.PArray)
		return !ok || n == len(q.Elems) || q.HasRest && n > len(q.Elems)
	}
	type span struct {
		from, to int // to is -1 for no limit
		rows     []int
		arrays   bool
	}
	var spans []span
	for n := range most + 1 {
		s := span{from: n, to: n}
		if n == most {
			s.to = -1
		}
		for i, r := range rows {
			if matches(r, n) {
				s.rows = append(s.rows, i)
				s.arrays = s.arrays || r.pats[col] != nil
			}
		}
		if k := len(spans); k > 0 && slices.Equal(spans[k-1].rows, s.rows) {
			spans[k-1].to = s.to
			continue
		}
		spans = append(spans, s)
	}
	rest := without(occs, col)
	var cases []planCase
	all := true
	for _, s := range spans {
		if !s.arrays {
			all = false
			continue
		}
		// Of one length every part has its place from the beginning.
		n := &planParts{of: o, array: true}
		size, last := 0, func(q *core.PArray) int {
			if s.from == s.to {
				return 0
			}
			return q.After
		}
		for _, i := range s.rows {
			if q, ok := rows[i].pats[col].(*core.PArray); ok {
				n.after = max(n.after, last(q))
				if size = max(size, len(q.Elems)-last(q)); s.from == s.to && q.After > 0 {
					size = s.from
				}
			}
		}
		var sub []matchRow
		size += n.after
		n.parts = make([]*occ, size)
		for _, i := range s.rows {
			r := rows[i]
			subs := make([]core.Pattern, size)
			binds := r.binds
			if q, ok := r.pats[col].(*core.PArray); ok {
				first := len(q.Elems) - q.After
				copy(subs, q.Elems[:first])
				copy(subs[size-q.After:], q.Elems[first:])
				if v := p.e.boundVar(q); v != nil {
					binds = append(slices.Clip(binds), varOcc{v, n.restFrom(first, q.After, v.Type)})
				}
			}
			p.look(n.parts, subs)
			sub = append(sub, matchRow{arm: r.arm, pats: without(r.pats, col, subs...), binds: binds})
		}
		n.next = p.tree(sub, without(occs, col, n.parts...))
		cases = append(cases, planCase{labels: []caseLabel{{kind: labelLen, n: s.from, to: s.to}}, next: n})
	}
	return p.finish(o, cases, restRows(rows, col), rest, all)
}

// restFrom is the part of the array after its first elements and before its
// last ones.
func (n *planParts) restFrom(from, after int, t types.Type) *occ {
	for _, r := range n.rests {
		if r.from == from && r.after == after {
			return r.o
		}
	}
	o := &occ{typ: t}
	n.rests = append(n.rests, arrayRest{from, after, o})
	return o
}

// goType tests for one type. What a value of an interface type holds may
// pass the tests for several, so the rows of other types stay in both ways.
func (p *planner) goType(rows []matchRow, occs []*occ, col int, like *core.PGoType) plan {
	n := &planGoType{of: occs[col], pat: like, found: &occ{typ: like.Type}}
	key := like.Value.Go.String()
	var yes, no []matchRow
	for _, r := range rows {
		q, ok := r.pats[col].(*core.PGoType)
		if !ok || q.Value.Go.String() != key {
			yes, no = append(yes, r), append(no, r)
			continue
		}
		x := matchRow{arm: r.arm, pats: slices.Clone(r.pats), binds: r.binds}
		x.pats[col] = nil
		if v := p.e.boundVar(q); v != nil {
			x.binds = append(slices.Clip(r.binds), varOcc{v, n.found})
		}
		yes = append(yes, x)
	}
	n.yes, n.no = p.tree(yes, occs), p.tree(no, occs)
	return n
}

// ---------------------------------------------------------------------------
// Writing

// matchWriter writes the decision tree of a match.
type matchWriter struct {
	f *tfn
	m *core.Match
	k cont
	// An arm reached at several places is shared: they set its variables and
	// sel, and the bodies stand after the tree. sel is empty when there is
	// one such arm and every other returns, so that only it gets there.
	shared []bool
	sel    string
	// falls: values that match nothing go on with the next arm, and the
	// others leave by a break to label.
	falls bool
	label string
}

// variantNumber compiles a match that gives the place of the variant in the
// declaration, as derived comparisons do: the value has that number in it.
func (f *tfn) variantNumber(b *block, m *core.Match) (gexpr, bool) {
	first, ok := m.Arms[0].Pat.(*core.PCtor)
	if !ok {
		return gexpr{}, false
	}
	d, l := f.e.dataOf(first.Data), f.e.layoutOf(first.Data)
	if len(m.Arms) != len(d.Ctors) || l.kind != layoutEnum && (!l.tagged || l.nilCtor >= 0) {
		return gexpr{}, false
	}
	for i, a := range m.Arms {
		p, ok := a.Pat.(*core.PCtor)
		n, lit := a.Body.(*core.Lit)
		if !ok || !lit || a.Guard != nil || p.Tag != i || n.Kind != core.LitInt || n.Int != int64(i) {
			return gexpr{}, false
		}
		for _, q := range p.Args {
			if _, wild := q.(*core.PWild); !wild {
				return gexpr{}, false
			}
		}
	}
	x := f.expr(b, m.Scrutinee)
	if l.kind == layoutEnum {
		return gexpr{code: "int64(" + x.code + ")"}, true
	}
	return gexpr{code: "int64(" + paren(x.code) + ".Tag)"}, true
}

// match compiles a match whose value goes to k. The checker has proved the
// arms exhaustive.
func (f *tfn) match(b *block, m *core.Match, k cont) {
	e := f.e
	if len(m.Arms) == 0 {
		// A match on a type without values.
		f.add(b, "_ = "+f.expr(b, m.Scrutinee).code)
		f.add(b, f.unreachable(m.Span))
		return
	}
	if n, ok := f.variantNumber(b, m); ok {
		f.apply(b, n, k)
		return
	}
	rows, occs := f.scrutinee(b, m)
	weight := 0
	for _, a := range m.Arms {
		core.EachPattern(a.Pat, func(core.Pattern) { weight++ })
	}
	w := &matchWriter{f: f, m: m, k: k, shared: make([]bool, len(m.Arms))}
	var trees []plan
	limit := 64 + 8*weight
	if e.opt.armByArm {
		limit = 0
	}
	p, t, ok := e.planArms(m.Arms, rows, occs, limit)
	if ok {
		trees = []plan{t}
		w.share(p)
	} else {
		w.falls = true
		for i := range m.Arms {
			own := slices.DeleteFunc(slices.Clone(rows), func(r matchRow) bool { return r.arm != i })
			p, t, _ := e.planArms(m.Arms, own, occs, 1<<30)
			trees = append(trees, t)
			w.share(p)
		}
	}
	number := 0
	for _, s := range w.shared {
		if s {
			number++
		}
	}
	dispatch := number > 0
	if dispatch {
		if number > 1 || k.kind != kRet {
			w.sel = e.temp()
			b.add("var " + w.sel + " int")
		}
		for i, a := range m.Arms {
			if !w.shared[i] {
				continue
			}
			seen := map[*core.Var]bool{}
			core.EachPattern(a.Pat, func(q core.Pattern) {
				if v := e.boundVar(q); v != nil && !seen[v] {
					seen[v] = true
					b.add("var " + e.local(v) + " " + e.gt(f.env, v.Type))
				}
			})
		}
	}
	if w.falls && (dispatch || k.kind != kRet) {
		w.label = e.temp()
	}
	body := b
	if w.label != "" {
		body = &block{}
	}
	reachesEnd := true
	for _, t := range trees {
		w.write(body, t)
		if reachesEnd = w.falls && canFall(t); !reachesEnd {
			break
		}
	}
	if reachesEnd {
		body.add(f.unreachable(m.Span))
	}
	if w.label != "" {
		b.add(w.label + ":\nswitch {\ndefault:\n" + body.String() + "\n}")
	}
	if !dispatch {
		return
	}
	if w.sel == "" {
		w.body(b, m.Arms[slices.Index(w.shared, true)])
		return
	}
	var cases []string
	for i, a := range m.Arms {
		if w.shared[i] {
			cb := &block{}
			w.body(cb, a)
			cases = append(cases, "case "+itoa(i+1)+":\n"+cb.String())
		}
	}
	if k.kind == kRet {
		cases = append(cases, "default:\n"+f.unreachable(m.Span))
	}
	b.add("switch " + w.sel + " {\n" + strings.Join(cases, "\n") + "\n}")
}

// share marks the arms whose body is not written where it is reached.
func (w *matchWriter) share(p *planner) {
	for i, n := range p.leaves {
		if n < 2 {
			continue
		}
		switch w.m.Arms[i].Body.(type) {
		case *core.Lit, *core.Local:
		default:
			w.shared[i] = true
		}
	}
}

// scrutinee evaluates the value matched and returns the arms as rows over
// it. A tuple written in place is not built when the arms only look at its
// elements.
func (f *tfn) scrutinee(b *block, m *core.Match) ([]matchRow, []*occ) {
	e := f.e
	root := &occ{typ: core.TypeOf(m.Scrutinee)}
	rows := make([]matchRow, len(m.Arms))
	for i, a := range m.Arms {
		rows[i] = matchRow{arm: i, pats: []core.Pattern{a.Pat}}
	}
	if tup, ok := m.Scrutinee.(*core.Tuple); ok {
		open := e.openRows(rows, 0, root)
		if !slices.ContainsFunc(open, func(r matchRow) bool {
			q, isTuple := r.pats[0].(*core.PTuple)
			return len(r.binds) > 0 || r.pats[0] != nil && (!isTuple || len(q.Elems) != len(tup.Elems))
		}) {
			occs := make([]*occ, len(tup.Elems))
			looked := make([]bool, len(tup.Elems))
			for i, r := range open {
				pats := make([]core.Pattern, len(tup.Elems))
				if q, ok := r.pats[0].(*core.PTuple); ok {
					copy(pats, q.Elems)
				}
				for j, q := range pats {
					looked[j] = looked[j] || q != nil && !e.trivial(q)
				}
				open[i].pats = pats
			}
			for j, v := range f.values(b, tup.Elems) {
				occs[j] = &occ{typ: core.TypeOf(tup.Elems[j])}
				switch {
				case !looked[j]:
					f.add(b, "_ = "+v.code)
				case isIdent(v.code):
					occs[j].code = v
				default:
					occs[j].code = f.spill(b, v)
				}
			}
			return open, occs
		}
	}
	s := f.expr(b, m.Scrutinee)
	switch {
	case !slices.ContainsFunc(m.Arms, func(a *core.Arm) bool { return !e.trivial(a.Pat) }):
		f.add(b, "_ = "+s.code)
	case !isIdent(s.code):
		s = f.spill(b, s)
	}
	root.code = s
	return rows, []*occ{root}
}

// canFall reports whether a value may match nothing in t.
func canFall(t plan) bool {
	switch t := t.(type) {
	case planNone:
		return true
	case *planLeaf:
		return t.rest != nil && canFall(t.rest)
	case *planParts:
		return canFall(t.next)
	case *planGoType:
		return canFall(t.yes) || canFall(t.no)
	case *planTest:
		return t.other != nil && canFall(t.other) || slices.ContainsFunc(t.cases, func(c planCase) bool { return canFall(c.next) })
	}
	return false
}

// leaves reports whether control never reaches the end of the code for t:
// what follows then needs no else.
func (w *matchWriter) leaves(t plan) bool {
	switch t := t.(type) {
	case planNone:
		return !w.falls
	case *planLeaf:
		return (w.label != "" || w.k.kind == kRet && !w.shared[t.arm]) && (t.rest == nil || w.leaves(t.rest))
	case *planParts:
		return w.leaves(t.next)
	case *planGoType:
		return w.leaves(t.yes) && w.leaves(t.no)
	case *planTest:
		return (t.other == nil || w.leaves(t.other)) && !slices.ContainsFunc(t.cases, func(c planCase) bool { return !w.leaves(c.next) })
	}
	return false
}

func (w *matchWriter) write(b *block, t plan) {
	f := w.f
	switch t := t.(type) {
	case planNone:
		if !w.falls {
			b.add(f.unreachable(w.m.Span))
		}
	case *planLeaf:
		w.leaf(b, t)
	case *planParts:
		w.parts(b, t)
	case *planTest:
		w.test(b, t)
	case *planGoType:
		v := t.pat.Value
		name := "_"
		inner := &block{}
		if usesFound(t.yes, t.found) {
			name = f.e.temp()
			what := "a match on the type " + v.Go.String()
			f.nilCheck(inner, v, name, what)
			t.found.code = f.settled(inner, pure(f.goToKelp(inner, v, name, what)))
		}
		w.write(inner, t.yes)
		ok := f.e.temp()
		w.branch(b, name+", "+ok+" := "+f.goTest(t.of.code.code, v)+"; "+ok, inner, t.yes, func(b *block) { w.write(b, t.no) })
	default:
		f.e.fail("unknown plan %T", t)
	}
}

// branch writes "if c { then } else { other }", without the else when then
// never reaches its end.
func (w *matchWriter) branch(b *block, c string, then *block, t plan, other func(*block)) {
	w.branchAt(b, "", c, then, t, other)
}

// branchAt is branch with a position directive for the condition.
func (w *matchWriter) branchAt(b *block, at, c string, then *block, t plan, other func(*block)) {
	head := at + "if " + c + " {\n" + then.String() + "\n}"
	if w.leaves(t) {
		b.add(head)
		other(b)
		return
	}
	eb := &block{}
	other(eb)
	if len(eb.stmts) > 0 {
		head += " else {\n" + eb.String() + "\n}"
	}
	b.add(head)
}

// usesFound reports whether some leaf of t binds a variable to o.
func usesFound(t plan, o *occ) bool {
	switch t := t.(type) {
	case *planLeaf:
		return slices.ContainsFunc(t.binds, func(b varOcc) bool { return b.o == o }) || t.rest != nil && usesFound(t.rest, o)
	case *planParts:
		return usesFound(t.next, o)
	case *planGoType:
		return usesFound(t.yes, o) || usesFound(t.no, o)
	case *planTest:
		return t.other != nil && usesFound(t.other, o) || slices.ContainsFunc(t.cases, func(c planCase) bool { return usesFound(c.next, o) })
	}
	return false
}

func (w *matchWriter) leaf(b *block, t *planLeaf) {
	f, a := w.f, w.m.Arms[t.arm]
	op := " := "
	if w.shared[t.arm] {
		op = " = "
	}
	for _, x := range t.binds {
		b.add(f.e.local(x.v) + op + x.o.code.code)
	}
	take := &block{}
	if w.shared[t.arm] {
		if w.sel != "" {
			take.add(w.sel + " = " + itoa(t.arm+1))
		}
	} else {
		w.body(take, a)
	}
	if w.label != "" && (w.shared[t.arm] || w.k.kind != kRet) {
		take.add("break " + w.label)
	}
	if a.Guard == nil {
		b.stmts = append(b.stmts, take.stmts...)
		return
	}
	old, oldStmt := f.at(core.SpanOf(a.Guard)), f.stmt
	f.stmt = f.span
	g := f.expr(b, a.Guard)
	at := f.e.directive(f.span)
	f.span, f.stmt = old, oldStmt
	w.branchAt(b, at, cond(g.code), take, &planLeaf{arm: t.arm}, func(b *block) { w.write(b, t.rest) })
}

// body writes the body of an arm.
func (w *matchWriter) body(b *block, a *core.Arm) {
	old := w.f.at(a.Span)
	w.f.tail(b, a.Body, w.k)
	w.f.span = old
}

// unused mentions a value that has to be of some shape and is not looked at:
// Go rejects a variable that nothing mentions.
func (w *matchWriter) unused(b *block, subj gexpr) {
	if isIdent(subj.code) {
		b.add("_ = " + subj.code)
	}
}

func (w *matchWriter) parts(b *block, t *planParts) {
	f := w.f
	subj := t.of.code
	if slices.ContainsFunc(t.parts, func(o *occ) bool { return o != nil }) || len(t.rests) > 0 {
		subj = f.settled(b, subj)
	} else {
		w.unused(b, subj)
	}
	var codes []gexpr
	switch {
	case t.ctor != nil:
		ts := make([]types.Type, len(t.parts))
		for i, o := range t.parts {
			if o != nil {
				ts[i] = o.typ
			}
		}
		codes = f.ctorFields(t.ctor.Data, t.ctor.Tag, t.ctor.TypeArgs, subj, ts)
	case t.tuple:
		for i := range t.parts {
			codes = append(codes, tuplePart(subj, i))
		}
	case t.array:
		for i, o := range t.parts {
			var c gexpr
			if o != nil {
				el := f.e.norm(view{t.of.typ, f.env}).args[0]
				at := itoa(i)
				if back := len(t.parts) - i; back <= t.after {
					at = "len(" + subj.code + ")-" + itoa(back)
				}
				c = pure(f.e.conv(paren(subj.code)+"["+at+"]", el, view{o.typ, f.env}))
			}
			codes = append(codes, c)
		}
		for _, r := range t.rests {
			end := ""
			if r.after > 0 {
				// No room after the end, which an item added there would take.
				end = "len(" + subj.code + ")-" + itoa(r.after)
				end += ":" + end
			}
			r.o.code = pure(paren(subj.code) + "[" + itoa(r.from) + ":" + end + "]")
		}
	default:
		for _, l := range t.rec {
			codes = append(codes, recordPart(subj, l))
		}
	}
	for i, o := range t.parts {
		if o != nil {
			o.code = f.settled(b, codes[i])
		}
	}
	w.write(b, t.next)
}

// test writes a choice between cases: a Go switch on a tag or a literal when
// there are several, otherwise tests one after another.
func (w *matchWriter) test(b *block, t *planTest) {
	f := w.f
	subj := f.settled(b, t.of.code)
	cases, other := t.cases, t.other
	if _, none := other.(planNone); other == nil || none && !w.falls {
		// The last case needs no test: no other value gets here.
		last := cases[len(cases)-1]
		cases, other = cases[:len(cases)-1], last.next
	}
	if len(cases) == 0 {
		w.unused(b, subj)
	}
	labels := 0
	for _, c := range cases {
		labels += len(c.labels)
	}
	if on, values := w.switchOn(cases, subj.code); on != "" && labels > 2 {
		var out []string
		all := true
		for i, c := range cases {
			cb := &block{}
			w.write(cb, c.next)
			all = all && w.leaves(c.next)
			out = append(out, "case "+strings.Join(values[i], ", ")+":\n"+cb.String())
		}
		if !all {
			ob := &block{}
			w.write(ob, other)
			if len(ob.stmts) > 0 {
				out = append(out, "default:\n"+ob.String())
			}
		}
		b.add("switch " + on + " {\n" + strings.Join(out, "\n") + "\n}")
		if all {
			w.write(b, other)
		}
		return
	}
	var chain func(b *block, i int)
	chain = func(b *block, i int) {
		if i == len(cases) {
			w.write(b, other)
			return
		}
		var cs []string
		for _, l := range cases[i].labels {
			cs = append(cs, w.condition(l, subj.code))
		}
		c := cs[0]
		if len(cs) > 1 {
			for j := range cs {
				cs[j] = paren(cs[j])
			}
			c = strings.Join(cs, " || ")
		}
		cb := &block{}
		w.write(cb, cases[i].next)
		w.branch(b, cond(c), cb, cases[i].next, func(b *block) { chain(b, i+1) })
	}
	chain(b, 0)
}

// switchOn returns what a Go switch can choose between the cases on, and the
// values of each; "" when their conditions are not values of one thing.
func (w *matchWriter) switchOn(cases []planCase, subj string) (string, [][]string) {
	on := ""
	values := make([][]string, len(cases))
	for i, c := range cases {
		for _, l := range c.labels {
			switch {
			case l.kind == labelCtor:
				switch y := w.f.e.layoutOf(l.data); {
				case y.kind == layoutEnum:
					on = subj
				case y.nilCtor < 0:
					on = paren(subj) + ".Tag"
				default:
					return "", nil
				}
				values[i] = append(values[i], itoa(l.n))
			case l.kind == labelLit && l.lit.Kind != core.LitBool:
				on = subj
				values[i] = append(values[i], w.f.e.litText(l.lit))
			default:
				return "", nil
			}
		}
	}
	return on, values
}

func (w *matchWriter) condition(l caseLabel, subj string) string {
	switch l.kind {
	case labelCtor:
		return w.f.ctorTest(l.data, l.n, subj)
	case labelLen:
		n := "len(" + subj + ")"
		switch {
		case l.to == l.n:
			return n + " == " + itoa(l.n)
		case l.to < 0:
			return n + " >= " + itoa(l.n)
		case l.n == 0:
			return n + " <= " + itoa(l.to)
		}
		return n + " >= " + itoa(l.n) + " && " + n + " <= " + itoa(l.to)
	}
	if l.lit.Kind == core.LitBool {
		if l.lit.Bool {
			return subj
		}
		return "!" + paren(subj)
	}
	return paren(subj) + " == " + w.f.e.litText(l.lit)
}

// goTest is the Go expression that tests an interface value for the type of v
// and gives the value and whether it is one.
func (f *tfn) goTest(code string, v *types.GoValue) string {
	switch v.Conv {
	case types.ConvIntFromGo:
		return f.e.rt("AsInt") + "(" + code + ")"
	case types.ConvUIntFromGo:
		return f.e.rt("AsUInt") + "(" + code + ")"
	}
	return paren(code) + ".(" + f.e.goType(f.env, &v.Go) + ")"
}
