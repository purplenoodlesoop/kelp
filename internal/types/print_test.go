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
			"{ Main.Users, Fail<String> } (String, String) -> Main.User"},
		{&Func{Params: []Type{Apply(f, a), &Func{Params: []Type{a}, Result: b, Effects: &EffectRow{Tail: e}}}, Result: Apply(f, b), Effects: &EffectRow{Tail: e}},
			"{ e } (f<a>, { e } (a) -> b) -> f<b>"},
		{&Func{Params: []Type{&Func{Params: []Type{a}, Result: b, Effects: PureRow()}}, Result: b, Effects: PureRow()},
			"({} (a) -> b) -> b"},
		{&Func{Result: &Func{Params: []Type{Int}, Result: Unit, Effects: PureRow()}, Effects: &EffectRow{Labels: []Type{users}}},
			"{ Main.Users } () -> (Int) -> Unit"},
		{&Func{Params: []Type{Int}, Result: Int, Effects: &EffectRow{Labels: []Type{users}, Tail: &Meta{ID: 3, Kind: KEffectRow}}},
			"{ Main.Users, ?3 } (Int) -> Int"},
		{&Record{Fields: []Field{{"id", String}, {"name", String}}}, "{ String id, String name }"},
		{&Record{Fields: []Field{{"id", String}}, Tail: r}, "{ String id | r }"},
		{&Record{Tail: r}, "{ | r }"},
		{&Record{}, "{}"},
		{&Tuple{Elems: []Type{a, Apply(option, solved)}}, "(a, Option<Int>)"},
		{Apply(GoPtr, request), "Go.Ptr<net/http.Request>"},
		{Apply(GoMap, String, Int64), "Go.Map<String, Int64>"},
		{&EffectRow{Labels: []Type{users}, Tail: e}, "{ Main.Users, e }"},
		{&EffectRow{}, "{}"},
	}
	for _, c := range cases {
		if got := TypeString(c.t); got != c.want {
			t.Errorf("got %s, want %s", got, c.want)
		}
	}

	sc := &Scheme{Vars: []*Var{a}, Constraints: []Constraint{{ShowClass, a}},
		Type: &Func{Params: []Type{Apply(Array, a)}, Result: String, Effects: PureRow()}}
	if got, want := SchemeString(sc), "{ Show<a> } (Array<a>) -> String"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	constant := &Scheme{Vars: []*Var{a}, Constraints: []Constraint{{ShowClass, a}}, Type: Apply(Array, a)}
	if got, want := SchemeString(constant), "{ Show<a> } Array<a>"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	if got, want := KindString(Arrow(KStar, Arrow(KStar, KStar))), "(Type -> Type) -> Type"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
