package types

import "fmt"

// This file is the unification and substitution API. Its signatures are the
// contract; the checker engineer implements the bodies (everything that
// panics) and may add unexported helpers and new exported functions.
//
// Model: metas are mutable cells. Unify solves a meta by setting its Ref;
// there is no separate substitution object. Callers that need a fully
// resolved type (for interfaces, core, or printing in a stable form) call
// Zonk.

// Supply hands out fresh metas, kind metas and variables with IDs that are
// deterministic for a given sequence of calls. Each module check owns one
// Supply, so parallel checking never changes printed IDs.
type Supply struct {
	next int
}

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
	// MissingField: a closed record lacks Label.
	MissingField
	// ExtraField: a closed record has Label that the other side lacks.
	ExtraField
	// MissingEffect: a closed effect row lacks the effect Label (this is
	// how "effect not handled" surfaces).
	MissingEffect
	// KindMismatch: the kinds of the two types differ.
	KindMismatch
	// Escape: a skolem would escape its scope.
	Escape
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
}

func (e *UnifyError) Error() string {
	return fmt.Sprintf("cannot unify %s with %s", TypeString(e.Expected), TypeString(e.Actual))
}

// Unify makes expected and actual equal by solving metas, or returns a
// *UnifyError. Records unify by label (row polymorphism); effect rows unify
// with scoped labels; type applications unify structurally, so a meta of
// kind KStar -> KStar can stand for a partially applied constructor. Kinds
// are checked. On failure, metas solved before the clash stay solved.
func Unify(expected, actual Type) error {
	panic("not implemented: types.Unify")
}

// UnifyKinds makes two kinds equal by solving kind metas.
func UnifyKinds(a, b Kind) error {
	panic("not implemented: types.UnifyKinds")
}

// Zonk returns t with every solved meta replaced by its solution,
// recursively, and every row flattened and normalized (record fields
// sorted by label, effect labels stably sorted by QName, tails that are
// solved metas merged). Unsolved metas stay.
func Zonk(t Type) Type {
	panic("not implemented: types.Zonk")
}

// ZonkKind returns k with solved kind metas replaced. Unsolved kind metas
// that remain after a declaration group is checked default to KStar; that
// defaulting is the checker's, not ZonkKind's.
func ZonkKind(k Kind) Kind {
	panic("not implemented: types.ZonkKind")
}

// KindOf returns the kind of a well-kinded type.
func KindOf(t Type) Kind {
	panic("not implemented: types.KindOf")
}

// Instantiate replaces the scheme's variables with fresh metas at level and
// returns the instantiated type and constraints. The metas are returned in
// the order of s.Vars so that callers can record type arguments.
func Instantiate(s *Supply, sc *Scheme, level int) (Type, []Constraint, []*Meta) {
	panic("not implemented: types.Instantiate")
}

// Generalize quantifies the unsolved metas of t (and of cs) whose level is
// greater than level, replacing them with fresh variables named a, b, c,
// ... in order of first occurrence, and returns the scheme with its
// constraints in canonical order. Constraints that mention no generalized
// variable are not included; the caller must have resolved or reported
// them.
func Generalize(s *Supply, t Type, cs []Constraint, level int) *Scheme {
	panic("not implemented: types.Generalize")
}

// Subst replaces variables in t by the mapped types.
func Subst(t Type, m map[*Var]Type) Type {
	panic("not implemented: types.Subst")
}

// SubstConstraints applies Subst to each constraint's type.
func SubstConstraints(cs []Constraint, m map[*Var]Type) []Constraint {
	panic("not implemented: types.SubstConstraints")
}

// ExpandAlias returns the alias body with its parameters replaced by args.
// len(args) must equal len(a.Params): aliases are always fully applied.
func ExpandAlias(a *AliasInfo, args []Type) Type {
	panic("not implemented: types.ExpandAlias")
}

// FreeMetas returns the unsolved metas of t in order of first occurrence.
func FreeMetas(t Type) []*Meta {
	panic("not implemented: types.FreeMetas")
}

// FreeVars returns the variables of t in order of first occurrence.
func FreeVars(t Type) []*Var {
	panic("not implemented: types.FreeVars")
}

// Equal reports whether a and b are the same type after resolving metas,
// without solving anything. Rows compare in normalized form.
func Equal(a, b Type) bool {
	panic("not implemented: types.Equal")
}

// IsPure reports whether a row is empty and closed after resolving metas.
func IsPure(r *EffectRow) bool {
	panic("not implemented: types.IsPure")
}
