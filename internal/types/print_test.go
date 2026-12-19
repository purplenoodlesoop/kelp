package types

import "testing"

// The printed form is a formatting contract: diagnostics, golden files and
// interface dumps depend on it.
func TestPrinter(t *testing.T) {
	a := &Var{Name: "a", Kind: KStar}
	b := &Var{Name: "b", Kind: KStar}
	f := &Var{Name: "f", Kind: Arrow(KStar, KStar)}
	e := &Var{Name: "e", Kind: KEffectRow}
	r := &Var{Name: "r", Kind: KFieldRow}
	users := &Con{Name: QName{"Main", "Users"}, Kind: KEffect}
	fail := &Con{Name: FailEffect, Kind: Arrow(KEffect, KStar)}
	option := &Con{Name: QName{PreludeModule, "Option"}, Kind: Arrow(KStar, KStar)}
	user := &Con{Name: QName{"Main", "User"}, Kind: KStar}
	request := &Con{Name: GoQName("net/http", "Request"), Kind: KStar}
	solved := &Meta{ID: 7, Kind: KStar, Ref: Int}

	cases := []struct {
		t    Type
		want string
	}{
		{&Func{Params: []Type{String, String}, Result: user, Effects: &EffectRow{Labels: []Type{users, Apply(fail, String)}}},
			"(String, String) -> Main.User ! {Main.Users, Fail<String>}"},
		{&Func{Params: []Type{&Func{Params: []Type{a}, Result: b, Effects: &EffectRow{Tail: e}}, Apply(f, a)}, Result: Apply(f, b), Effects: &EffectRow{Tail: e}},
			"((a) -> b ! e, f<a>) -> f<b> ! e"},
		{&Func{Result: &Func{Params: []Type{Int}, Result: Unit, Effects: PureRow()}, Effects: &EffectRow{Labels: []Type{users}}},
			"() -> ((Int) -> Unit) ! {Main.Users}"},
		{&Record{Fields: []Field{{"id", String}, {"name", String}}}, "{ id: String, name: String }"},
		{&Record{Fields: []Field{{"id", String}}, Tail: r}, "{ id: String | r }"},
		{&Record{}, "{}"},
		{&Tuple{Elems: []Type{a, Apply(option, solved)}}, "(a, Option<Int>)"},
		{Apply(GoPtr, request), "Go.Ptr<net/http.Request>"},
		{Apply(GoMap, String, Int64), "Go.Map<String, Int64>"},
		{&EffectRow{Labels: []Type{users}, Tail: &Meta{ID: 3, Kind: KEffectRow}}, "{Main.Users | ?3}"},
	}
	for _, c := range cases {
		if got := TypeString(c.t); got != c.want {
			t.Errorf("got %s, want %s", got, c.want)
		}
	}

	sc := &Scheme{Vars: []*Var{a}, Constraints: []Constraint{{ShowClass, a}},
		Type: &Func{Params: []Type{Apply(Array, a)}, Result: String, Effects: PureRow()}}
	if got, want := SchemeString(sc), "(Array<a>) -> String where Show<a>"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	if got, want := KindString(Arrow(KStar, Arrow(KStar, KStar))), "(Type -> Type) -> Type"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
