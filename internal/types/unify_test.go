package types

import (
	"strings"
	"testing"
)

var (
	users  = &Con{Name: QName{"Main", "Users"}, Kind: KEffect}
	logEff = &Con{Name: QName{"Main", "Log"}, Kind: KEffect}
	failC  = &Con{Name: FailEffect, Kind: Arrow(KEffect, KStar)}
	option = &Con{Name: QName{PreludeModule, "Option"}, Kind: Arrow(KStar, KStar)}
	result = &Con{Name: QName{PreludeModule, "Result"}, Kind: Arrow(KStar, KStar, KStar)}
)

func fn(ps []Type, r Type, eff *EffectRow) *Func { return &Func{Params: ps, Result: r, Effects: eff} }

func mustUnify(t *testing.T, s *Supply, a, b Type) {
	t.Helper()
	if err := s.Unify(a, b); err != nil {
		t.Fatalf("unify %s with %s: %v", TypeString(a), TypeString(b), err)
	}
}

func mustFail(t *testing.T, s *Supply, a, b Type, k MismatchKind) *UnifyError {
	t.Helper()
	err := s.Unify(a, b)
	if err == nil {
		t.Fatalf("unify %s with %s: unexpected success", TypeString(a), TypeString(b))
	}
	ue := err.(*UnifyError)
	if ue.Kind != k {
		t.Fatalf("unify %s with %s: kind %d, want %d", TypeString(a), TypeString(b), ue.Kind, k)
	}
	return ue
}

func TestUnifyBasic(t *testing.T) {
	s := &Supply{}
	m := s.Meta(KStar, 1)
	mustUnify(t, s, Apply(option, m), Apply(option, Int))
	if got := TypeString(Zonk(m)); got != "Int" {
		t.Errorf("m = %s", got)
	}
	mustFail(t, s, Apply(option, m), Apply(option, String), Mismatch)
	mustFail(t, s, fn([]Type{Int}, Int, PureRow()), fn(nil, Int, PureRow()), ArityMismatch)
	m2 := s.Meta(KStar, 1)
	mustFail(t, s, m2, Apply(option, m2), Occurs)
	// Partial application: f<a> against Result<String, Int>.
	f := s.Meta(Arrow(KStar, KStar), 1)
	a := s.Meta(KStar, 1)
	mustUnify(t, s, Apply(f, a), Apply(result, String, Int))
	if got := TypeString(Zonk(f)); got != "Result<String>" {
		t.Errorf("f = %s", got)
	}
	// Kind check: a meta of kind Type cannot be Option.
	k := s.Meta(KStar, 1)
	mustFail(t, s, k, option, KindMismatch)
	// Error type unifies with anything and is absorbed by metas.
	e := s.Meta(KStar, 1)
	mustUnify(t, s, e, ErrorType)
	mustUnify(t, s, e, Int)
	mustUnify(t, s, Apply(option, ErrorType), Apply(option, String))
}

func TestUnifyRecords(t *testing.T) {
	s := &Supply{}
	x := s.Meta(KStar, 1)
	// Structural: the order fields are written in does not matter.
	mustUnify(t, s,
		&Record{Fields: []Field{{Label: "name", Type: x}, {Label: "id", Type: String}}},
		&Record{Fields: []Field{{Label: "id", Type: String}, {Label: "name", Type: Int}}})
	if got := TypeString(Zonk(x)); got != "Int" {
		t.Errorf("x = %s", got)
	}
	id := &Record{Fields: []Field{{Label: "id", Type: String}}}
	both := &Record{Fields: []Field{{Label: "id", Type: String}, {Label: "name", Type: String}}}
	if ue := mustFail(t, s, id, both, ExtraField); ue.Label != "name" {
		t.Errorf("label %s", ue.Label)
	}
	if ue := mustFail(t, s, both, id, MissingField); ue.Label != "name" {
		t.Errorf("label %s", ue.Label)
	}
	mustFail(t, s, both, &Record{Fields: []Field{{Label: "id", Type: String}, {Label: "name", Type: Int}}}, Mismatch)
	// A declared type is not the anonymous record with its fields.
	user := &Con{Name: QName{"Main", "User"}, Kind: KStar}
	mustFail(t, s, user, both, Mismatch)
	mustFail(t, s, &Con{Name: QName{"Main", "Admin"}, Kind: KStar}, user, Mismatch)
}

func TestUnifyEffectRows(t *testing.T) {
	s := &Supply{}
	rho := s.Meta(KEffectRow, 1)
	e := s.Meta(KStar, 1)
	a := &EffectRow{Labels: []Type{Apply(failC, e)}, Tail: rho}
	b := &EffectRow{Labels: []Type{users, Apply(failC, String)}}
	mustUnify(t, s, a, b)
	if got := TypeString(Zonk(a)); got != "[Main.Users, Fail<String>]" {
		t.Errorf("a = %s", got)
	}
	// A closed row lacking an effect: effect not handled.
	ue := mustFail(t, s, &EffectRow{Labels: []Type{users}}, &EffectRow{Labels: []Type{users, logEff}}, MissingEffect)
	if ue.Label != "Main.Log" {
		t.Errorf("label %s", ue.Label)
	}
	// Scoped labels: duplicates match in order.
	x, y := s.Meta(KStar, 1), s.Meta(KStar, 1)
	mustUnify(t, s,
		&EffectRow{Labels: []Type{Apply(failC, x), Apply(failC, y)}},
		&EffectRow{Labels: []Type{Apply(failC, Int), Apply(failC, String)}})
	if TypeString(Zonk(x)) != "Int" || TypeString(Zonk(y)) != "String" {
		t.Errorf("x = %s, y = %s", TypeString(Zonk(x)), TypeString(Zonk(y)))
	}
	// Normalization sorts labels stably by QName.
	z := Zonk(&EffectRow{Labels: []Type{users, Apply(failC, Int), logEff, Apply(failC, String)}})
	if got := TypeString(z); got != "[Main.Log, Main.Users, Fail<Int>, Fail<String>]" {
		t.Errorf("normalized %s", got)
	}
}

func TestSubRow(t *testing.T) {
	s := &Supply{}
	ev := &Var{Name: "e", Kind: KEffectRow}
	// Pure callee in any context.
	if err := s.SubRow(PureRow(), &EffectRow{Labels: []Type{users}}); err != nil {
		t.Fatal(err)
	}
	// Callee row e included in context {Users | e}.
	if err := s.SubRow(&EffectRow{Tail: ev}, &EffectRow{Labels: []Type{users}, Tail: ev}); err != nil {
		t.Fatal(err)
	}
	// Callee performs Log, context closed {Users}: not handled.
	err := s.SubRow(&EffectRow{Labels: []Type{logEff}}, &EffectRow{Labels: []Type{users}})
	if ue, ok := err.(*UnifyError); !ok || ue.Kind != MissingEffect || ue.Label != "Main.Log" {
		t.Fatalf("got %v", err)
	}
	// Open context grows.
	amb := s.Meta(KEffectRow, 1)
	ctx := &EffectRow{Tail: amb}
	if err := s.SubRow(&EffectRow{Labels: []Type{users}}, ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.SubRow(&EffectRow{Labels: []Type{logEff}}, ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.SubRow(&EffectRow{Labels: []Type{users}}, ctx); err != nil {
		t.Fatal(err)
	}
	if got := TypeString(Zonk(ctx)); got != "[Main.Log, Main.Users, ?"+itoa(lastMeta(Zonk(ctx)))+"]" {
		t.Errorf("ctx = %s", got)
	}
	// The open tail of a callee is left open: the smallest solution.
	cal := s.Meta(KEffectRow, 1)
	if err := s.SubRow(&EffectRow{Tail: cal}, &EffectRow{Labels: []Type{users}}); err != nil {
		t.Fatal(err)
	}
	if got := TypeString(Zonk(&EffectRow{Tail: cal})); got != "?"+itoa(cal.ID) {
		t.Errorf("callee = %s", got)
	}
	// A rigid callee tail is not included in a closed context.
	if err := s.SubRow(&EffectRow{Tail: ev}, &EffectRow{Labels: []Type{users}}); err == nil {
		t.Fatal("expected failure")
	}
}

func lastMeta(t Type) int {
	ms := FreeMetas(t)
	return ms[len(ms)-1].ID
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

func TestGeneralizeInstantiate(t *testing.T) {
	s := &Supply{}
	a, b := s.Meta(KStar, 1), s.Meta(KStar, 1)
	e := s.Meta(KEffectRow, 1)
	outer := s.Meta(KStar, 0)
	ty := fn([]Type{fn([]Type{a}, b, &EffectRow{Tail: e}), Apply(Array, a), outer}, Apply(Array, b), &EffectRow{Tail: e})
	sc := Generalize(s, ty, []Constraint{{ShowClass, b}, {EqClass, a}, {ShowClass, outer}}, 0)
	if got, want := SchemeString(sc), "Array<b> fn[Eq<a>, Show<b>, r](b fn[r](a), Array<a>, ?"+itoa(outer.ID)+")"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	inst, cs, metas := Instantiate(s, sc, 2)
	if len(metas) != 3 || len(cs) != 2 {
		t.Fatalf("metas %d cs %d", len(metas), len(cs))
	}
	mustUnify(t, s, metas[0], Int)
	if got := TypeString(Zonk(inst)); !strings.Contains(got, "](Int), Array<Int>") {
		t.Errorf("inst = %s", got)
	}
	if FreeVars(inst) != nil {
		t.Errorf("vars remain in %s", TypeString(inst))
	}
}

func TestSubstFlattensRows(t *testing.T) {
	ev := &Var{Name: "e", Kind: KEffectRow}
	alias := &AliasInfo{Name: QName{"Main", "Action"}, Params: []*Var{ev},
		Type: fn(nil, Unit, &EffectRow{Labels: []Type{logEff}, Tail: ev})}
	got := ExpandAlias(alias, []Type{&EffectRow{Labels: []Type{users}}})
	f := got.(*Func)
	if len(f.Effects.Labels) != 2 || f.Effects.Tail != nil {
		t.Errorf("not flattened: %s", TypeString(got))
	}
	if !Equal(got, fn(nil, Unit, &EffectRow{Labels: []Type{users, logEff}})) {
		t.Errorf("not equal: %s", TypeString(got))
	}
	if !IsPure(&EffectRow{Tail: &Meta{ID: 1, Kind: KEffectRow, Ref: &EffectRow{}}}) {
		t.Error("solved empty row should be pure")
	}
}

func TestKinds(t *testing.T) {
	s := &Supply{}
	k1, k2 := s.KindMeta(), s.KindMeta()
	if err := UnifyKinds(&KArrow{From: k1, To: KStar}, Arrow(KStar, Arrow(KStar, KStar))); err != nil {
		t.Fatal(err)
	}
	if got := KindString(ZonkKind(k1)); got != "Type -> Type" {
		t.Errorf("k1 = %s", got)
	}
	if UnifyKinds(KStar, KEffect) == nil {
		t.Error("Type ~ Effect")
	}
	if DefaultKind(k2) != KStar {
		t.Error("default")
	}
	if KindOf(Apply(result, Int)) == nil || KindString(KindOf(Apply(result, Int))) != "Type -> Type" {
		t.Errorf("KindOf = %s", KindString(KindOf(Apply(result, Int))))
	}
}

// Labels of one effect are told apart by their type arguments
// (SPEC.md section 7, "Several effects of one name").
func TestLabelsByTypeArguments(t *testing.T) {
	s := &Supply{}
	both := func() *EffectRow {
		return &EffectRow{Labels: []Type{Apply(failC, String), Apply(failC, GoError)}}
	}
	// A ground label reaches the label with equal arguments, wherever it is.
	if err := s.SubRow(&EffectRow{Labels: []Type{Apply(failC, GoError)}}, both()); err != nil {
		t.Fatal(err)
	}
	// An unknown argument with two candidates is pending, then ambiguous.
	m := s.Meta(KStar, 1)
	if pending, err := s.SubRowDeferred(&EffectRow{Labels: []Type{Apply(failC, m)}}, both()); !pending || err != nil {
		t.Fatalf("pending %v err %v", pending, err)
	}
	if Resolve(m) != Type(m) {
		t.Fatal("a pending inclusion solved a meta")
	}
	err := s.SubRow(&EffectRow{Labels: []Type{Apply(failC, m)}}, both())
	if ue, ok := err.(*UnifyError); !ok || ue.Kind != AmbiguousEffect {
		t.Fatalf("got %v", err)
	}
	// Once the argument is known the label resolves.
	mustUnify(t, s, m, String)
	if pending, err := s.SubRowDeferred(&EffectRow{Labels: []Type{Apply(failC, m)}}, both()); pending || err != nil {
		t.Fatalf("pending %v err %v", pending, err)
	}
	// A handler label with unknown arguments in front of a matching outer
	// label: a ground call takes the innermost (the handler).
	h := s.Meta(KStar, 1)
	ctx := &EffectRow{Labels: []Type{Apply(failC, h), Apply(failC, String)}}
	if err := s.SubRow(&EffectRow{Labels: []Type{Apply(failC, String)}}, ctx); err != nil {
		t.Fatal(err)
	}
	if TypeString(Zonk(h)) != "String" {
		t.Errorf("handler label = %s", TypeString(Zonk(h)))
	}
	// A label with no compatible partner is missing, not mismatched.
	err = s.SubRow(&EffectRow{Labels: []Type{Apply(failC, Int)}}, both())
	if ue, ok := err.(*UnifyError); !ok || ue.Kind != MissingEffect {
		t.Fatalf("got %v", err)
	}
}

// Labels that differ only in what a function type requires are two effects:
// a fully known label matches the one that equals it, not the innermost.
func TestLabelsOfFunctionTypes(t *testing.T) {
	failC := &Con{Name: FailEffect, Kind: Arrow(KEffect, KStar)}
	pure := &Func{Result: Int, Effects: PureRow()}
	effectful := &Func{Result: Int, Effects: &EffectRow{Labels: []Type{&Con{Name: GoEffect, Kind: KEffect}}}}
	both := &EffectRow{Labels: []Type{Apply(failC, pure), Apply(failC, effectful)}}
	s := &Supply{}
	for _, f := range []Type{pure, effectful} {
		if err := s.SubRow(&EffectRow{Labels: []Type{Apply(failC, f)}}, both); err != nil {
			t.Errorf("Fail<%s>: %v", TypeString(f), err)
		}
	}
}
