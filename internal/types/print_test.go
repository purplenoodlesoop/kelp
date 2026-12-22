package types

import "testing"

// The printed form is a formatting contract: diagnostics, golden files and
// interface dumps depend on it.
func TestPrinter(t *testing.T) {
	a := &Var{Name: "a", Kind: KStar}
	b := &Var{Name: "b", Kind: KStar}
	f := &Var{Name: "f", Kind: Arrow(KStar, KStar)}
	r := &Var{Name: "r", Kind: KEffectRow}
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
			"Main.User fn[Main.Users, Fail<String>](String, String)"},
		{&Func{Params: []Type{Apply(f, a), &Func{Params: []Type{a}, Result: b, Effects: &EffectRow{Tail: r}}}, Result: Apply(f, b), Effects: &EffectRow{Tail: r}},
			"f<b> fn[r](f<a>, b fn[r](a))"},
		{&Func{Params: []Type{&Func{Params: []Type{a}, Result: b, Effects: PureRow()}}, Result: b, Effects: PureRow()},
			"b fn(b fn(a))"},
		{&Func{Result: &Func{Params: []Type{Int}, Result: Unit, Effects: PureRow()}, Effects: &EffectRow{Labels: []Type{users}}},
			"fn(Int) fn[Main.Users]()"},
		{&Func{Params: []Type{Int}, Result: Int, Effects: &EffectRow{Labels: []Type{users}, Tail: &Meta{ID: 3, Kind: KEffectRow}}},
			"Int fn[Main.Users, ?3](Int)"},
		{&Func{Params: []Type{&Record{Fields: []Field{{Label: "y", Type: Int}, {Label: "x", Type: Int}}}}, Result: &Func{Params: []Type{Int}, Result: Int, Effects: PureRow()}, Effects: PureRow()},
			"Int fn(Int) fn((Int x, Int y))"},
		{&Func{Result: Unit, Effects: PureRow()}, "fn()"},
		{Apply(Array, Unit), "Array<()>"},
		{&Record{Fields: []Field{{Label: "id", Type: String}, {Label: "name", Type: String}}}, "(String id, String name)"},
		{&Record{Fields: []Field{{Label: "id", Type: String}}}, "(String id)"},
		{&Tuple{Elems: []Type{a, Apply(option, solved)}}, "(a, Option<Int>)"},
		{Apply(GoPtr, request), "Go.Ptr<net/http.Request>"},
		{Apply(GoMap, String, Int32), "Go.Map<String, Int32>"},
		{&EffectRow{Labels: []Type{users}, Tail: r}, "[Main.Users, r]"},
		{&EffectRow{Tail: r}, "r"},
		{&EffectRow{}, "[]"},
	}
	for _, c := range cases {
		if got := TypeString(c.t); got != c.want {
			t.Errorf("got %s, want %s", got, c.want)
		}
	}

	sc := &Scheme{Vars: []*Var{a}, Constraints: []Constraint{{ShowClass, a}},
		Type: &Func{Params: []Type{Apply(Array, a)}, Result: String, Effects: PureRow()}}
	if got, want := SchemeString(sc), "String fn[Show<a>](Array<a>)"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	constant := &Scheme{Vars: []*Var{a}, Constraints: []Constraint{{ShowClass, a}}, Type: Apply(Array, a)}
	if got, want := SchemeString(constant), "[Show<a>] Array<a>"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	if got, want := KindString(Arrow(KStar, Arrow(KStar, KStar))), "(Type -> Type) -> Type"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
