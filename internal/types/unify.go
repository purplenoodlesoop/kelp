package types

import (
	"fmt"
	"slices"
	"strings"
)

// This file is the unification and substitution API. Its signatures are the
// contract; the checker engineer implements the bodies and may add
// unexported helpers and new exported functions.
//
// Model: metas are mutable cells. Unify solves a meta by setting its Ref;
// there is no separate substitution object. Callers that need a fully
// resolved type (for interfaces, core, or printing in a stable form) call
// Zonk.

// Supply hands out fresh metas, kind metas and variables with IDs that are
// deterministic for a given sequence of calls. Each module check owns one
// Supply, so parallel checking never changes printed IDs.
type Supply struct {
	next  int
	binds int
	// Bound, when set, receives an inclusion of one row in another that
	// Unify established but that has to hold for later solutions of their
	// tails too; the caller keeps it with the inclusions of SubRowDeferred.
	// expected and actual are the types that were unified.
	Bound func(sub, sup *EffectRow, expected, actual Type)
	// Excludes, when set, reports that an unsolved meta cannot be t: the type
	// of a number literal is no String. It only tells effect labels apart.
	Excludes func(m *Meta, t Type) bool
	// Elsewhere, when set, reports that a label with unknown type arguments
	// could be another one than m, which it met first in an open row.
	Elsewhere func(l, m Type) bool
	// Later, when set, is asked for what reports that two types do not unify,
	// when that shows only once more is solved (each.go).
	Later func(expected, actual Type) (fail func(error))
	waits []waiting
}

// Binds counts the metas solved so far; it tells whether trying a deferred
// inclusion again made progress.
func (s *Supply) Binds() int { return s.binds }

func (s *Supply) id() int {
	s.next++
	return s.next
}

// Meta returns a fresh unsolved meta of kind k at the given level.
func (s *Supply) Meta(k Kind, level int) *Meta { return &Meta{ID: s.id(), Kind: k, Level: level} }

// KindMeta returns a fresh unsolved kind meta.
func (s *Supply) KindMeta() *KMeta { return &KMeta{ID: s.id()} }

// Var returns a fresh rigid variable with the given source name.
func (s *Supply) Var(name string, k Kind) *Var { return &Var{Name: name, ID: s.id(), Kind: k} }

// ErrorType stands for a type that could not be determined because an
// error was already reported. It unifies with every type (and absorbs
// every label when it is the tail of a row), so one mistake does not
// cascade into many diagnostics. It never appears in the interface or core
// of a module that checked without errors.
var ErrorType = &Con{Name: QName{Name: "?error"}, Kind: KStar}

// IsError reports whether t is ErrorType (after resolving metas).
func IsError(t Type) bool {
	c, ok := Resolve(t).(*Con)
	return ok && c.Name == ErrorType.Name
}

// ContainsError reports whether ErrorType occurs anywhere in t.
func ContainsError(t Type) bool {
	found := false
	walk(t, func(t Type) {
		if IsError(t) {
			found = true
		}
	})
	return found
}

// MismatchKind classifies a unification failure.
type MismatchKind uint8

const (
	// Mismatch: two different type constructors or shapes.
	Mismatch MismatchKind = iota
	// Occurs: solving a meta would build an infinite type.
	Occurs
	// ArityMismatch: function types with different numbers of parameters,
	// or tuples of different sizes.
	ArityMismatch
	// MissingField: the actual record lacks Label.
	MissingField
	// ExtraField: the actual record has Label that the expected one lacks.
	ExtraField
	// MissingEffect: a closed effect row lacks the effect Label (this is
	// how "effect not handled" surfaces).
	MissingEffect
	// KindMismatch: the kinds of the two types differ.
	KindMismatch
	// Escape: a skolem would escape its scope.
	Escape
	// AmbiguousEffect: an effect label whose type arguments are not known
	// could reach more than one label of the same effect in the other row
	// (Fail<?a> against [Fail<String>, Fail<Go.Error>]). Label is the
	// effect's QName string, LabelType the label.
	AmbiguousEffect
)

// UnifyError explains why two types do not unify. Expected and Actual are
// the outermost types passed to Unify; Left and Right the innermost
// sub-terms that clashed. The checker turns it into a diagnostic.
type UnifyError struct {
	Kind             MismatchKind
	Expected, Actual Type
	Left, Right      Type
	// Label is the record label or the effect QName string for
	// MissingField, ExtraField and MissingEffect.
	Label string
	// LabelType is, for MissingEffect, the effect label itself (Fail<String>),
	// or the row variable that is not included.
	LabelType Type
}

func (e *UnifyError) Error() string {
	return fmt.Sprintf("cannot unify %s with %s", TypeString(e.Expected), TypeString(e.Actual))
}

// Unify makes expected and actual equal by solving metas, or returns a
// *UnifyError. Anonymous records unify when they have the same labels;
// effect rows unify with scoped labels; type applications unify structurally, so a meta of
// kind KStar -> KStar can stand for a partially applied constructor. Kinds
// are checked. On failure, metas solved before the clash stay solved.
//
// Fresh row metas that Unify needs are numbered from a private supply;
// checkers use Supply.Unify so that numbering stays deterministic.
func Unify(expected, actual Type) error {
	return (&Supply{next: 1 << 30}).Unify(expected, actual)
}

// Unify is the package-level Unify with fresh metas drawn from s.
func (s *Supply) Unify(expected, actual Type) error {
	u := &unifier{s: s, expected: expected, actual: actual}
	return u.unify(expected, actual)
}

// SubRow makes sub included in sup: every label of sub matches a label of
// sup (the first one with the same effect, which is then used up), and the
// tail of sub, if any, is included in what remains of sup. An effect that
// counts once is not used up. This is the relation between the effects of a
// callee and the effects of the context that calls it: a function that does
// less may be called where more is allowed.
//
// The solution is the smallest one. An open tail of sup is extended with the
// labels it lacks. An open tail of sub is left open: the empty row fits, and
// more may be added to it later. So the inclusion has to be tried again
// after sub has grown; trying it again is harmless.
func (s *Supply) SubRow(sub, sup *EffectRow) error {
	u := &unifier{s: s, expected: sup, actual: sub, labels: labelsForce}
	return u.subRow(sub, sup)
}

// SubRowDeferred is SubRow for a context that is not complete. It reports
// pending when the inclusion has to be tried again: when the tail of sub is
// open; when a rigid row variable has to be included in an open tail, which
// would close it before later effects are added; and when a label is
// ambiguous, in which case nothing is solved. A label is ambiguous too when it
// meets one with unknown type arguments in a row with an open tail: it can be
// that one or stand beside it.
func (s *Supply) SubRowDeferred(sub, sup *EffectRow) (pending bool, err error) {
	u := &unifier{s: s, expected: sup, actual: sub, deferRigid: true, labels: labelsDefer}
	err = u.subRow(sub, sup)
	return u.pending, err
}

// SubRowLabels is SubRowDeferred, except that ambiguous labels are decided
// as in SubRow. It comes between the two: all labels have to be in place
// before a row variable closes a row.
func (s *Supply) SubRowLabels(sub, sup *EffectRow) error {
	u := &unifier{s: s, expected: sup, actual: sub, deferRigid: true, labels: labelsForce}
	return u.subRow(sub, sup)
}

type unifier struct {
	s                *Supply
	expected, actual Type
	deferRigid       bool
	pending          bool
	open             bool // the row that labels are placed in has an open tail
	split            bool // the labels are a part of a row whose rest is open: any division will do
	// labels says how matchLabels resolves an ambiguous label.
	labels labelMode
}

// labelMode is how an ambiguous effect label is resolved (see pickLabel).
type labelMode uint8

const (
	// labelsFirst takes the first compatible label: row unification, where
	// the two rows must be equal and positions decide.
	labelsFirst labelMode = iota
	// labelsDefer reports pending and solves nothing when a label is
	// ambiguous: the caller retries once more is known.
	labelsDefer
	// labelsForce takes the first compatible label when the label being
	// placed has no unknown type arguments (the unknowns are on the
	// other side, typically a handler whose type arguments nothing fixed),
	// and fails with AmbiguousEffect otherwise.
	labelsForce
)

func (u *unifier) fail(k MismatchKind, l, r Type, label string) *UnifyError {
	return &UnifyError{Kind: k, Expected: u.expected, Actual: u.actual, Left: l, Right: r, Label: label}
}

func (u *unifier) unify(a, b Type) error {
	a, b = Resolve(a), Resolve(b)
	if a == b {
		return nil
	}
	if IsError(a) || IsError(b) {
		if m, ok := a.(*Meta); ok {
			m.Ref = ErrorType
		}
		if m, ok := b.(*Meta); ok {
			m.Ref = ErrorType
		}
		return nil
	}
	if m, ok := a.(*Meta); ok {
		return u.bind(m, b, false)
	}
	if m, ok := b.(*Meta); ok {
		return u.bind(m, a, true)
	}
	if isEach(a) || isEach(b) {
		return u.unifyEach(a, b)
	}
	switch a := a.(type) {
	case *Con:
		if b, ok := b.(*Con); ok && a.Name == b.Name {
			return nil
		}
	case *App:
		if b, ok := b.(*App); ok {
			if err := u.unify(a.Fun, b.Fun); err != nil {
				return err
			}
			return u.unify(a.Arg, b.Arg)
		}
	case *Var:
		if b, ok := b.(*Var); ok && a == b {
			return nil
		}
	case *Func:
		if b, ok := b.(*Func); ok {
			if len(a.Params) != len(b.Params) {
				return u.fail(ArityMismatch, a, b, "")
			}
			for i := range a.Params {
				if err := u.unify(a.Params[i], b.Params[i]); err != nil {
					return err
				}
			}
			if err := u.unify(a.Result, b.Result); err != nil {
				return err
			}
			return u.unifyRows(rowOrPure(a.Effects), rowOrPure(b.Effects))
		}
	case *Tuple:
		if b, ok := b.(*Tuple); ok {
			if len(a.Elems) != len(b.Elems) {
				return u.fail(ArityMismatch, a, b, "")
			}
			for i := range a.Elems {
				if err := u.unify(a.Elems[i], b.Elems[i]); err != nil {
					return err
				}
			}
			return nil
		}
	case *Record:
		if b, ok := b.(*Record); ok {
			return u.unifyRecords(a, b)
		}
	case *EffectRow:
		if b, ok := b.(*EffectRow); ok {
			return u.unifyRows(a, b)
		}
	}
	return u.fail(Mismatch, a, b, "")
}

func rowOrPure(r *EffectRow) *EffectRow {
	if r == nil {
		return PureRow()
	}
	return r
}

// bind solves m := t. flipped says that m came from the actual side, for
// the orientation of error reports.
func (u *unifier) bind(m *Meta, t Type, flipped bool) error {
	left, right := Type(m), t
	if flipped {
		left, right = t, m
	}
	if occurs(m, t) {
		return u.fail(Occurs, left, right, "")
	}
	if !kindCompatible(m.Kind, t) {
		return u.fail(KindMismatch, left, right, "")
	}
	adjustLevels(t, m.Level)
	m.Ref = t
	u.s.binds++
	if len(u.s.waits) > 0 {
		u.s.Retry()
	}
	return nil
}

// kindCompatible checks (and unifies) the kind of a meta against the type
// it is about to be bound to. An effect-row meta may be bound to an
// effect row.
func kindCompatible(k Kind, t Type) bool {
	k = ResolveKind(k)
	switch t := t.(type) {
	case *EffectRow:
		if k == KEffectRow {
			return true
		}
	case *Con:
		if IsError(t) {
			return true
		}
	}
	return UnifyKinds(k, KindOf(t)) == nil
}

func occurs(m *Meta, t Type) bool {
	found := false
	walk(t, func(t Type) {
		if t == Type(m) {
			found = true
		}
	})
	return found
}

func adjustLevels(t Type, level int) {
	walk(t, func(t Type) {
		if m, ok := t.(*Meta); ok && m.Level > level {
			m.Level = level
		}
	})
}

// Size is the number of names and other parts that a type is made of.
func Size(t Type) int {
	n := 0
	walk(t, func(Type) { n++ })
	return n
}

// walk calls f on every type node of t, resolving metas (so f sees
// unsolved metas but never solved ones).
func walk(t Type, f func(Type)) {
	t = Resolve(t)
	if t == nil {
		return
	}
	f(t)
	switch t := t.(type) {
	case *App:
		walk(t.Fun, f)
		walk(t.Arg, f)
	case *Each:
		walk(t.Fun, f)
		walk(t.Of, f)
	case *Func:
		for _, p := range t.Params {
			walk(p, f)
		}
		walk(t.Result, f)
		if t.Effects != nil {
			walk(t.Effects, f)
		}
	case *Tuple:
		for _, e := range t.Elems {
			walk(e, f)
		}
	case *Record:
		for _, fd := range t.Fields {
			walk(fd.Type, f)
		}
	case *EffectRow:
		for _, l := range t.Labels {
			walk(l, f)
		}
		if t.Tail != nil {
			walk(t.Tail, f)
		}
	}
}

func isMeta(t Type) bool {
	_, ok := t.(*Meta)
	return ok
}

func isEach(t Type) bool {
	_, ok := t.(*Each)
	return ok
}

func minLevel(a, b Type) int {
	l := 1 << 30
	if m, ok := a.(*Meta); ok && m.Level < l {
		l = m.Level
	}
	if m, ok := b.(*Meta); ok && m.Level < l {
		l = m.Level
	}
	if l == 1<<30 {
		l = 0
	}
	return l
}

// ---------------------------------------------------------------------------
// Records

// unifyRecords unifies two anonymous records, which must have the same
// labels.
func (u *unifier) unifyRecords(a, b *Record) error {
	for _, f := range a.Fields {
		if _, ok := findField(b.Fields, f.Label); !ok {
			return u.fail(MissingField, a, b, f.Label)
		}
	}
	for _, g := range b.Fields {
		if _, ok := findField(a.Fields, g.Label); !ok {
			return u.fail(ExtraField, a, b, g.Label)
		}
	}
	for _, f := range a.Fields {
		g, _ := findField(b.Fields, f.Label)
		if err := u.unify(f.Type, g.Type); err != nil {
			return err
		}
	}
	return nil
}

func (u *unifier) absorbError(t Type) {
	if m, ok := t.(*Meta); ok {
		m.Ref = ErrorType
	}
}

// WithType returns the field with another type.
func (f Field) WithType(t Type) Field { f.Type = t; return f }

func findField(fs []Field, label string) (Field, bool) {
	for _, f := range fs {
		if f.Label == label {
			return f, true
		}
	}
	return Field{}, false
}

// unifyTails unifies two resolved effect row tails when no labels are left over.
// A nil tail is a closed row.
func (u *unifier) unifyTails(ta, tb Type) error {
	switch {
	case ta == nil && tb == nil:
		return nil
	case ta == nil:
		if m, ok := tb.(*Meta); ok {
			return u.bind(m, PureRow(), true)
		}
	case tb == nil:
		if m, ok := ta.(*Meta); ok {
			return u.bind(m, PureRow(), false)
		}
	default:
		return u.unify(ta, tb)
	}
	e := u.fail(MissingEffect, ta, tb, "")
	if ta != nil {
		e.Label, e.LabelType = TypeString(ta), ta
	} else {
		e.Label, e.LabelType = TypeString(tb), tb
	}
	return e
}

// ---------------------------------------------------------------------------
// Effect rows

// flattenRow returns the labels and the resolved tail of a row. A row with
// an erroneous label gets ErrorType as its tail, so that it absorbs
// everything.
func flattenRow(r *EffectRow) ([]Type, Type) {
	labels, tail := flattenEffects(r)
	tail = Resolve(tail)
	var out []Type
	for _, l := range labels {
		if h, _ := Spine(l); IsError(h) {
			tail = ErrorType
			continue
		}
		out = append(out, l)
	}
	return out, tail
}

func labelHead(l Type) (QName, bool) {
	h, _ := Spine(l)
	if c, ok := h.(*Con); ok {
		return c.Name, true
	}
	return QName{}, false
}

func sameEffect(a, b Type) bool {
	qa, oka := labelHead(a)
	qb, okb := labelHead(b)
	return oka && okb && qa == qb
}

// matchLabels pairs each label of as with the first unused label of bs of
// the same effect and unifies them. It returns the labels of as that found
// no partner and the unused labels of bs.
// pickLabel chooses the partner of label l among the unused labels bs.
// A candidate is a label of the same effect whose type arguments are
// compatible with l's (unknown types match anything). The first candidate
// in row order (innermost first) is taken when it equals l or when it is
// the only candidate; otherwise l is ambiguous and first is that first
// candidate. j is -1 when there is no candidate.
func (u *unifier) pickLabel(l Type, bs []Type, used []bool) (j int, ambiguous bool) {
	j = -1
	for k, m := range bs {
		if used[k] || !sameEffect(l, m) || !Compatible(l, m) || distinct(l, m) || u.excluded(l, m) {
			continue
		}
		if j < 0 {
			j = k
			if Equal(l, m) {
				return j, false
			}
			continue
		}
		return j, true
	}
	return j, false
}

// excluded reports whether two labels of one effect differ in an argument that
// is not known yet but cannot be what it is in the other.
func (u *unifier) excluded(l, m Type) bool {
	if u.s == nil || u.s.Excludes == nil {
		return false
	}
	_, as := Spine(l)
	_, bs := Spine(m)
	for i := range min(len(as), len(bs)) {
		a, b := Resolve(as[i]), Resolve(bs[i])
		x, xok := a.(*Meta)
		y, yok := b.(*Meta)
		if xok != yok && (xok && u.s.Excludes(x, b) || yok && u.s.Excludes(y, a)) {
			return true
		}
	}
	return false
}

// distinct reports whether two labels are fully known and different:
// Compatible does not look at the rows of function types.
func distinct(l, m Type) bool {
	l, m = Zonk(l), Zonk(m)
	return !Equal(l, m) && !ContainsError(l) && !ContainsError(m) && len(FreeMetas(l)) == 0 && len(FreeMetas(m)) == 0
}

// Compatible reports whether a and b could be made equal, treating
// unsolved metas (and ErrorType) as matching anything. It solves nothing
// and does not check that a meta is used consistently.
func Compatible(a, b Type) bool {
	a, b = Resolve(a), Resolve(b)
	if a == b || isMeta(a) || isMeta(b) || IsError(a) || IsError(b) {
		return true
	}
	if y, ok := b.(*Each); ok && !isEach(a) {
		a, b = y, a
	}
	switch a := a.(type) {
	case *Con:
		b, ok := b.(*Con)
		return ok && a.Name == b.Name
	case *Each:
		if b, ok := b.(*Each); ok {
			return a.Unsolved() || b.Unsolved() || Compatible(a.Fun, b.Fun) && Compatible(a.Of, b.Of)
		}
		_, ok := b.(*Record)
		return ok && a.Unsolved()
	case *App:
		b, ok := b.(*App)
		return ok && Compatible(a.Fun, b.Fun) && Compatible(a.Arg, b.Arg)
	case *Var:
		return false
	case *Func:
		b, ok := b.(*Func)
		if !ok || len(a.Params) != len(b.Params) {
			return false
		}
		for i := range a.Params {
			if !Compatible(a.Params[i], b.Params[i]) {
				return false
			}
		}
		return Compatible(a.Result, b.Result)
	case *Tuple:
		b, ok := b.(*Tuple)
		if !ok || len(a.Elems) != len(b.Elems) {
			return false
		}
		for i := range a.Elems {
			if !Compatible(a.Elems[i], b.Elems[i]) {
				return false
			}
		}
		return true
	case *Record:
		b, ok := b.(*Record)
		if !ok || len(a.Fields) != len(b.Fields) {
			return false
		}
		for _, f := range a.Fields {
			g, ok := findField(b.Fields, f.Label)
			if !ok || !Compatible(f.Type, g.Type) {
				return false
			}
		}
		return true
	case *EffectRow:
		_, ok := b.(*EffectRow)
		return ok
	}
	return false
}

// matchLabels pairs each label of as with a label of bs (see pickLabel)
// and unifies them. It returns the labels of as that found no partner and
// the unused labels of bs. In labelsDefer mode it first checks every
// label and, if one is ambiguous, solves nothing and sets u.pending.
func (u *unifier) matchLabels(as, bs []Type) (onlyA, onlyB []Type, err error) {
	if u.labels == labelsDefer {
		used := make([]bool, len(bs))
		for _, l := range as {
			j, amb := u.pickLabel(l, bs, used)
			if amb {
				u.pending = true
				return nil, nil, errPending
			}
			if j >= 0 {
				if u.open && !Equal(l, bs[j]) && (len(FreeMetas(bs[j])) > 0 || len(FreeMetas(l)) > 0 && !u.split && u.s.Elsewhere != nil && u.s.Elsewhere(l, bs[j])) {
					// It could also go into the tail, and another label here.
					u.pending = true
					return nil, nil, errPending
				}
				used[j] = true
			}
		}
	}
	used := make([]bool, len(bs))
	if u.labels == labelsFirst {
		// Equal labels belong together, wherever they stand.
		as = slices.DeleteFunc(slices.Clone(as), func(l Type) bool {
			for k, m := range bs {
				if !used[k] && Equal(l, m) {
					used[k] = true
					return true
				}
			}
			return false
		})
	}
	for _, l := range as {
		j, amb := u.pickLabel(l, bs, used)
		if amb && u.labels == labelsForce && len(FreeMetas(l)) > 0 {
			e := u.fail(AmbiguousEffect, l, bs[j], "")
			e.LabelType = l
			if q, ok := labelHead(l); ok {
				e.Label = q.String()
			}
			return nil, nil, e
		}
		if j < 0 {
			onlyA = append(onlyA, l)
			continue
		}
		used[j] = true
		if err := u.unify(l, bs[j]); err != nil {
			return nil, nil, err
		}
	}
	for k, m := range bs {
		if !used[k] {
			onlyB = append(onlyB, m)
		}
	}
	return onlyA, onlyB, nil
}

func (u *unifier) missingEffect(a, b Type, label Type) *UnifyError {
	e := u.fail(MissingEffect, a, b, "")
	e.LabelType = label
	if q, ok := labelHead(label); ok {
		e.Label = q.String()
	} else {
		e.Label = TypeString(label)
	}
	return e
}

func (u *unifier) unifyRows(a, b *EffectRow) error {
	la, ta := flattenRow(a)
	lb, tb := flattenRow(b)
	if (isMeta(ta) || isMeta(tb)) && ta != tb && sharesOnce(la, lb) {
		return u.mutual(a, b)
	}
	if (ta != tb || !isMeta(ta)) && (u.openChoice(la, lb) || u.openChoice(lb, la)) {
		return u.mutual(a, b)
	}
	onlyA, onlyB, err := u.matchLabels(la, lb)
	if err != nil {
		return err
	}
	if IsError(ta) || IsError(tb) {
		u.absorbError(ta)
		u.absorbError(tb)
		return nil
	}
	if len(onlyA) == 0 && len(onlyB) == 0 {
		return u.unifyTails(ta, tb)
	}
	if m, ok := ta.(*Meta); ok && ta == tb && allOnce(onlyA) && allOnce(onlyB) {
		// [Go, r] equals r when r has Go itself.
		return u.bind(m, &EffectRow{Labels: append(onlyA, onlyB...), Tail: u.s.Meta(KEffectRow, m.Level)}, false)
	}
	if ta == tb {
		if len(onlyB) > 0 {
			return u.missingEffect(a, b, onlyB[0])
		}
		return u.missingEffect(a, b, onlyA[0])
	}
	if len(onlyB) > 0 && !isMeta(ta) {
		return u.missingEffect(a, b, onlyB[0])
	}
	if len(onlyA) > 0 && !isMeta(tb) {
		return u.missingEffect(a, b, onlyA[0])
	}
	switch {
	case len(onlyA) == 0:
		return u.bind(ta.(*Meta), &EffectRow{Labels: onlyB, Tail: tb}, false)
	case len(onlyB) == 0:
		return u.bind(tb.(*Meta), &EffectRow{Labels: onlyA, Tail: ta}, true)
	}
	r := u.s.Meta(KEffectRow, minLevel(ta, tb))
	if err := u.bind(ta.(*Meta), &EffectRow{Labels: onlyB, Tail: r}, false); err != nil {
		return err
	}
	return u.bind(tb.(*Meta), &EffectRow{Labels: onlyA, Tail: r}, true)
}

func sharesOnce(as, bs []Type) bool {
	for _, l := range as {
		if countsOnce(l) && hasEffect(bs, l) {
			return true
		}
	}
	return false
}

// openChoice reports whether one of the labels ms, with unknown type arguments,
// could be one of several in ls that have no equal in ms. Which one is a choice
// that waits, as in an inclusion.
func (u *unifier) openChoice(ls, ms []Type) bool {
	if u.s == nil || u.s.Bound == nil {
		return false
	}
	for _, m := range ms {
		n := 0
		for _, l := range ls {
			if sameEffect(l, m) && Compatible(l, m) && !distinct(l, m) && !u.excluded(l, m) && !slices.ContainsFunc(ms, func(o Type) bool { return Equal(o, l) }) {
				n++
			}
		}
		if n > 1 && len(FreeMetas(m)) > 0 {
			return true
		}
	}
	return false
}

func allOnce(ls []Type) bool {
	for _, l := range ls {
		if !countsOnce(l) {
			return false
		}
	}
	return true
}

func hasEffect(ls []Type, l Type) bool {
	for _, m := range ls {
		if sameEffect(l, m) {
			return true
		}
	}
	return false
}

// mutual makes two rows equal that both list an effect that counts once and
// of which one is open: [Go | ?a] = [Go, Log]. Then ?a may be [Log] or
// [Go, Log], and choosing here would make the result depend on what comes
// later. So does [Fail<?e> | ?a] = [Fail<A>, Fail<B>]. Equal rows include each
// other, so the two inclusions are kept instead, and the smallest solution is
// taken at the end.
func (u *unifier) mutual(a, b *EffectRow) error {
	for _, p := range [2][2]*EffectRow{{a, b}, {b, a}} {
		v := &unifier{s: u.s, expected: u.expected, actual: u.actual, deferRigid: true}
		if u.s.Bound != nil {
			v.labels = labelsDefer
		}
		if err := v.subRow(p[0], p[1]); err != nil {
			return err
		}
		if u.s.Bound != nil {
			u.s.Bound(p[0], p[1], u.expected, u.actual)
		}
	}
	return nil
}

// maxRepeats bounds how often a row may repeat one label. Only inclusions
// that no finite row satisfies reach it.
const maxRepeats = 16

// errPending stops a deferred inclusion that found an ambiguous label.
var errPending = fmt.Errorf("pending")

func (u *unifier) subRow(sub, sup *EffectRow) error {
	ls, ts := flattenRow(sub)
	ms, tsup := flattenRow(sup)
	var once, scoped, places []Type
	for _, l := range ls {
		switch {
		case !countsOnce(l):
			scoped = append(scoped, l)
		case !hasEffect(ms, l):
			once = append(once, l)
		}
	}
	for _, m := range ms {
		if !countsOnce(m) {
			places = append(places, m)
		}
	}
	u.open, u.split = isMeta(tsup), isMeta(ts)
	missing, _, err := u.matchLabels(scoped, places)
	if err == errPending {
		return nil
	}
	if err != nil {
		return err
	}
	if IsError(ts) || IsError(tsup) {
		u.absorbError(ts)
		u.absorbError(tsup)
		return nil
	}
	if missing = append(missing, once...); len(missing) > 0 {
		m, ok := tsup.(*Meta)
		if !ok || (m == ts && !allOnce(missing)) {
			return u.missingEffect(sup, sub, missing[0])
		}
		for _, l := range missing {
			n := 0
			for _, o := range ms {
				if Equal(l, o) {
					n++
				}
			}
			if n >= maxRepeats {
				return u.missingEffect(sup, sub, l)
			}
		}
		r := u.s.Meta(KEffectRow, m.Level)
		if err := u.bind(m, &EffectRow{Labels: missing, Tail: r}, false); err != nil {
			return err
		}
		if ts == Type(m) {
			ts = r
		}
		tsup = r
	}
	switch {
	case ts == nil || ts == tsup:
		return nil
	case isMeta(ts):
		u.pending = true
		return nil
	case isMeta(tsup):
		if u.deferRigid {
			u.pending = true
			return nil
		}
		return u.bind(tsup.(*Meta), ts, false)
	}
	return u.missingEffect(sup, sub, ts)
}

// ---------------------------------------------------------------------------
// Kinds

// UnifyKinds makes two kinds equal by solving kind metas.
func UnifyKinds(a, b Kind) error {
	a, b = ResolveKind(a), ResolveKind(b)
	if a == b {
		return nil
	}
	if m, ok := a.(*KMeta); ok {
		return bindKind(m, b)
	}
	if m, ok := b.(*KMeta); ok {
		return bindKind(m, a)
	}
	if x, ok := a.(*KArrow); ok {
		if y, ok := b.(*KArrow); ok {
			if err := UnifyKinds(x.From, y.From); err != nil {
				return err
			}
			return UnifyKinds(x.To, y.To)
		}
	}
	return fmt.Errorf("kind %s does not match kind %s", KindString(a), KindString(b))
}

func bindKind(m *KMeta, k Kind) error {
	if kindOccurs(m, k) {
		return fmt.Errorf("infinite kind")
	}
	m.Ref = k
	return nil
}

func kindOccurs(m *KMeta, k Kind) bool {
	switch k := ResolveKind(k).(type) {
	case *KMeta:
		return k == m
	case *KArrow:
		return kindOccurs(m, k.From) || kindOccurs(m, k.To)
	}
	return false
}

// ZonkKind returns k with solved kind metas replaced. Unsolved kind metas
// that remain after a declaration group is checked default to KStar; that
// defaulting is the checker's, not ZonkKind's.
func ZonkKind(k Kind) Kind {
	switch k := ResolveKind(k).(type) {
	case *KArrow:
		return &KArrow{From: ZonkKind(k.From), To: ZonkKind(k.To)}
	default:
		return k
	}
}

// DefaultKind returns k with solved kind metas replaced and unsolved ones
// solved to KStar.
func DefaultKind(k Kind) Kind {
	switch r := ResolveKind(k).(type) {
	case *KArrow:
		return &KArrow{From: DefaultKind(r.From), To: DefaultKind(r.To)}
	case *KMeta:
		r.Ref = KStar
		return KStar
	case nil:
		return KStar
	default:
		return r
	}
}

// HasKindMeta reports whether k contains a kind meta, solved or not.
func HasKindMeta(k Kind) bool {
	switch k := k.(type) {
	case *KMeta:
		return true
	case *KArrow:
		return HasKindMeta(k.From) || HasKindMeta(k.To)
	}
	return false
}

// KindOf returns the kind of a well-kinded type.
func KindOf(t Type) Kind {
	switch t := Resolve(t).(type) {
	case *Con:
		return t.Kind
	case *Var:
		return t.Kind
	case *Meta:
		return t.Kind
	case *App:
		if IsError(t.Fun) {
			return KStar
		}
		if a, ok := ResolveKind(KindOf(t.Fun)).(*KArrow); ok {
			return a.To
		}
		return KStar
	case *EffectRow:
		return KEffectRow
	}
	return KStar
}

// ---------------------------------------------------------------------------
// Zonking and substitution

// Zonk returns t with every solved meta replaced by its solution,
// recursively, and every row flattened and normalized (record fields
// sorted by label, effect labels stably sorted by QName, tails that are
// solved metas merged). Unsolved metas stay.
func Zonk(t Type) Type {
	switch t := Resolve(t).(type) {
	case *App:
		return &App{Fun: Zonk(t.Fun), Arg: Zonk(t.Arg)}
	case *Each:
		return t.with(Zonk(t.Fun), Zonk(t.Of))
	case *Func:
		return &Func{Params: zonkList(t.Params), Result: Zonk(t.Result), Effects: ZonkRow(t.Effects)}
	case *Tuple:
		return &Tuple{Elems: zonkList(t.Elems)}
	case *Record:
		out := make([]Field, len(t.Fields))
		for i, f := range t.Fields {
			out[i] = f.WithType(Zonk(f.Type))
		}
		slices.SortStableFunc(out, func(a, b Field) int { return strings.Compare(a.Label, b.Label) })
		return &Record{Fields: out, Hidden: t.Hidden}
	case *EffectRow:
		return ZonkRow(t)
	default:
		return t
	}
}

// ZonkRow zonks an effect row; a nil row becomes the empty closed row.
func ZonkRow(r *EffectRow) *EffectRow {
	if r == nil {
		return PureRow()
	}
	labels, tail := flattenEffects(r)
	out := zonkList(labels)
	slices.SortStableFunc(out, func(a, b Type) int {
		qa, _ := labelHead(a)
		qb, _ := labelHead(b)
		return strings.Compare(qa.String(), qb.String())
	})
	var zt Type
	if tail != nil {
		zt = Zonk(tail)
		if IsError(zt) {
			zt = ErrorType
		}
	}
	return &EffectRow{Labels: out, Tail: zt}
}

func zonkList(ts []Type) []Type {
	if ts == nil {
		return nil
	}
	out := make([]Type, len(ts))
	for i, t := range ts {
		out[i] = Zonk(t)
	}
	return out
}

// Instantiate replaces the scheme's variables with fresh metas at level and
// returns the instantiated type and constraints. The metas are returned in
// the order of s.Vars so that callers can record type arguments.
func Instantiate(s *Supply, sc *Scheme, level int) (Type, []Constraint, []*Meta) {
	if len(sc.Vars) == 0 {
		return sc.Type, sc.Constraints, nil
	}
	m := make(map[*Var]Type, len(sc.Vars))
	metas := make([]*Meta, len(sc.Vars))
	for i, v := range sc.Vars {
		metas[i] = s.Meta(v.Kind, level)
		m[v] = metas[i]
	}
	return Subst(sc.Type, m), SubstConstraints(sc.Constraints, m), metas
}

// VarName returns the conventional name of the i-th generated variable of
// kind k: a, b, ..., z, a1, ... for types and constructors; r, r1, ... for
// effect rows.
func VarName(k Kind, i int) string {
	switch ResolveKind(k) {
	case KEffectRow:
		if i == 0 {
			return "r"
		}
		return fmt.Sprintf("r%d", i)
	}
	if i < 26 {
		return string(rune('a' + i))
	}
	return fmt.Sprintf("%c%d", rune('a'+i%26), i/26)
}

// GeneralizeMetas binds each meta to a fresh rigid variable named by
// VarName (skipping names in used), in order, and returns the variables.
// It mutates the metas: afterwards every type that mentions them mentions
// the variables instead.
func GeneralizeMetas(s *Supply, metas []*Meta, used map[string]bool) []*Var {
	counters := map[Kind]int{}
	vars := make([]*Var, len(metas))
	for i, m := range metas {
		k := DefaultKind(m.Kind)
		class := Kind(KStar)
		if k == KEffectRow {
			class = k
		}
		var name string
		for {
			name = VarName(class, counters[class])
			counters[class]++
			if !used[name] {
				break
			}
		}
		v := &Var{Name: name, Kind: k}
		vars[i] = v
		m.Ref = v
	}
	return vars
}

// Generalize quantifies the unsolved metas of t (and of cs) whose level is
// greater than level, replacing them with fresh variables named a, b, c,
// ... in order of first occurrence, and returns the scheme with its
// constraints in canonical order. Constraints that mention no generalized
// variable are not included; the caller must have resolved or reported
// them.
//
// Generalize does not solve the metas; the returned scheme is a copy.
// Row variables are named r, r1, ... (see VarName).
func Generalize(s *Supply, t Type, cs []Constraint, level int) *Scheme {
	t = Zonk(t)
	var metas []*Meta
	for _, m := range FreeMetas(t) {
		if m.Level > level {
			metas = append(metas, m)
		}
	}
	used := map[string]bool{}
	for _, v := range FreeVars(t) {
		used[v.Name] = true
	}
	sub := map[*Meta]Type{}
	counters := map[Kind]int{}
	var vars []*Var
	for _, m := range metas {
		k := ZonkKind(m.Kind)
		class := Kind(KStar)
		if k == KEffectRow {
			class = k
		}
		var name string
		for {
			name = VarName(class, counters[class])
			counters[class]++
			if !used[name] {
				break
			}
		}
		v := &Var{Name: name, Kind: k}
		vars = append(vars, v)
		sub[m] = v
	}
	out := &Scheme{Vars: vars, Type: substMetas(t, sub)}
	for _, c := range cs {
		ct := Zonk(c.Type)
		mentions := false
		for _, m := range FreeMetas(ct) {
			if _, ok := sub[m]; ok {
				mentions = true
			}
		}
		if mentions {
			out.Constraints = append(out.Constraints, Constraint{Class: c.Class, Type: substMetas(ct, sub)})
		}
	}
	SortConstraints(out.Constraints)
	return out
}

// SortConstraints puts constraints into canonical order: by class QName,
// then by printed type. Duplicates are kept.
func SortConstraints(cs []Constraint) {
	slices.SortStableFunc(cs, func(a, b Constraint) int {
		if c := strings.Compare(a.Class.String(), b.Class.String()); c != 0 {
			return c
		}
		return strings.Compare(TypeString(a.Type), TypeString(b.Type))
	})
}

func substMetas(t Type, m map[*Meta]Type) Type {
	return mapType(t, func(t Type) (Type, bool) {
		if mt, ok := t.(*Meta); ok {
			if r, ok := m[mt]; ok {
				return r, true
			}
		}
		return nil, false
	})
}

// Subst replaces variables in t by the mapped types.
func Subst(t Type, m map[*Var]Type) Type {
	if len(m) == 0 {
		return t
	}
	return mapType(t, substVars(m))
}

func substVars(m map[*Var]Type) func(Type) (Type, bool) {
	return func(t Type) (Type, bool) {
		if v, ok := t.(*Var); ok {
			if r, ok := m[v]; ok {
				return r, true
			}
		}
		return nil, false
	}
}

// mapType rebuilds t bottom-up, replacing every node for which f reports
// true. Rows whose tail is replaced by a row are flattened.
func mapType(t Type, f func(Type) (Type, bool)) Type { return mapTypeIn(t, f, nil) }

// mapTypeIn is mapType that has every Each told by in, unless that is nil.
func mapTypeIn(t Type, f func(Type) (Type, bool), in *Fields) Type {
	t = Resolve(t)
	if t == nil {
		return nil
	}
	if r, ok := f(t); ok {
		return r
	}
	if r, ok := t.(*Record); ok && r.Hidden != nil {
		// Where t goes its fields may be seen.
		t = r.Hidden
	}
	switch t := t.(type) {
	case *Each:
		out := t.with(mapTypeIn(t.Fun, f, in), mapTypeIn(t.Of, f, in))
		if in != nil {
			out.In = in
		}
		return out
	case *App:
		return &App{Fun: mapTypeIn(t.Fun, f, in), Arg: mapTypeIn(t.Arg, f, in)}
	case *Func:
		var eff *EffectRow
		if t.Effects != nil {
			eff = mapRow(t.Effects, f, in)
		} else {
			eff = PureRow()
		}
		ps := make([]Type, len(t.Params))
		for i, p := range t.Params {
			ps[i] = mapTypeIn(p, f, in)
		}
		return &Func{Params: ps, Result: mapTypeIn(t.Result, f, in), Effects: eff}
	case *Tuple:
		es := make([]Type, len(t.Elems))
		for i, e := range t.Elems {
			es[i] = mapTypeIn(e, f, in)
		}
		return &Tuple{Elems: es}
	case *Record:
		fs := make([]Field, len(t.Fields))
		for i, fd := range t.Fields {
			fs[i] = fd.WithType(mapTypeIn(fd.Type, f, in))
		}
		return &Record{Fields: fs}
	case *EffectRow:
		return mapRow(t, f, in)
	}
	return t
}

func mapRow(r *EffectRow, f func(Type) (Type, bool), in *Fields) *EffectRow {
	ls := make([]Type, 0, len(r.Labels))
	for _, l := range r.Labels {
		ls = append(ls, mapTypeIn(l, f, in))
	}
	var tail Type
	if r.Tail != nil {
		tail = mapTypeIn(r.Tail, f, in)
		if sub, ok := Resolve(tail).(*EffectRow); ok {
			ls = append(ls, sub.Labels...)
			tail = sub.Tail
		}
	}
	return &EffectRow{Labels: ls, Tail: tail}
}

// SubstConstraints applies Subst to each constraint's type.
func SubstConstraints(cs []Constraint, m map[*Var]Type) []Constraint {
	if cs == nil {
		return nil
	}
	out := make([]Constraint, len(cs))
	for i, c := range cs {
		out[i] = Constraint{Class: c.Class, Type: Subst(c.Type, m)}
	}
	return out
}

// ExpandAlias returns the alias body with its parameters replaced by args.
// len(args) must equal len(a.Params): aliases are always fully applied.
func ExpandAlias(a *AliasInfo, args []Type) Type {
	m := make(map[*Var]Type, len(a.Params))
	for i, p := range a.Params {
		m[p] = args[i]
	}
	return Subst(a.Type, m)
}

// FreeMetas returns the unsolved metas of t in order of first occurrence.
func FreeMetas(t Type) []*Meta {
	var out []*Meta
	seen := map[*Meta]bool{}
	walk(t, func(t Type) {
		if m, ok := t.(*Meta); ok && !seen[m] {
			seen[m] = true
			out = append(out, m)
		}
	})
	return out
}

// FreeVars returns the variables of t in order of first occurrence.
func FreeVars(t Type) []*Var {
	var out []*Var
	seen := map[*Var]bool{}
	walk(t, func(t Type) {
		if v, ok := t.(*Var); ok && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	})
	return out
}

// Equal reports whether a and b are the same type after resolving metas,
// without solving anything. Rows compare in normalized form.
func Equal(a, b Type) bool {
	return equal(Zonk(a), Zonk(b))
}

func equal(a, b Type) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	switch a := a.(type) {
	case *Con:
		b, ok := b.(*Con)
		return ok && a.Name == b.Name
	case *Var:
		return a == b
	case *Meta:
		return a == b
	case *App:
		b, ok := b.(*App)
		return ok && equal(a.Fun, b.Fun) && equal(a.Arg, b.Arg)
	case *Each:
		b, ok := b.(*Each)
		return ok && equal(a.Fun, b.Fun) && equal(a.Of, b.Of)
	case *Func:
		b, ok := b.(*Func)
		return ok && equalList(a.Params, b.Params) && equal(a.Result, b.Result) && equal(a.Effects, b.Effects)
	case *Tuple:
		b, ok := b.(*Tuple)
		return ok && equalList(a.Elems, b.Elems)
	case *Record:
		b, ok := b.(*Record)
		if !ok || len(a.Fields) != len(b.Fields) {
			return false
		}
		for i := range a.Fields {
			if a.Fields[i].Label != b.Fields[i].Label || !equal(a.Fields[i].Type, b.Fields[i].Type) {
				return false
			}
		}
		return true
	case *EffectRow:
		b, ok := b.(*EffectRow)
		return ok && equalList(a.Labels, b.Labels) && equal(a.Tail, b.Tail)
	}
	return false
}

func equalList(a, b []Type) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !equal(a[i], b[i]) {
			return false
		}
	}
	return true
}

// IsPure reports whether a row is empty and closed after resolving metas.
func IsPure(r *EffectRow) bool {
	if r == nil {
		return true
	}
	labels, tail := flattenEffects(r)
	return len(labels) == 0 && Resolve(tail) == nil
}
