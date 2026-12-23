package types

import "testing"

// A table for the tests: Pair<a>(a first, String second as "2nd"), a type with
// several variants and an opaque one.
func eachWorld() (in *Fields, pair, shape, token *DataInfo) {
	a := &Var{Name: "a", Kind: KStar}
	main := func(name string) QName { return QName{Module: "Main", Name: name} }
	pair = &DataInfo{Name: main("Pair"), Params: []*Var{a}, Ctors: []*CtorInfo{{Name: "Pair",
		Fields: []Type{a, String}, FieldNames: []string{"first", "second"}, Externals: []string{"", "2nd"}}}}
	shape = &DataInfo{Name: main("Shape"), Ctors: []*CtorInfo{{Name: "Dot"}, {Name: "Line", Tag: 1}}}
	token = &DataInfo{Name: main("Token"), Opaque: true, Ctors: []*CtorInfo{{Name: "Token",
		Fields: []Type{Int}, FieldNames: []string{"code"}}}}
	in = &Fields{}
	in.Set(func(q QName) (*DataInfo, bool) {
		for _, d := range []*DataInfo{pair, shape, token} {
			if d.Name == q {
				return d, d.Opaque
			}
		}
		return nil, false
	})
	return in, pair, shape, token
}

func TestEachReduces(t *testing.T) {
	in, pair, shape, token := eachWorld()
	s := &Supply{}
	m := s.Meta(KStar, 0)
	e := &Each{Fun: Array, Of: m, In: in}
	if got := TypeString(e); Resolve(e) != Type(e) || got != "Each<Array, ?1>" {
		t.Fatalf("an unknown Each is %s", got)
	}
	if err := s.Unify(m, Apply(pair.Con(), Int)); err != nil {
		t.Fatal(err)
	}
	r, ok := Resolve(e).(*Record)
	if !ok || TypeString(r) != "(Array<Int> first, Array<String> second)" {
		t.Fatalf("a known Each is %s", TypeString(e))
	}
	if f := r.Fields[1]; !f.HasExternal || f.External != "2nd" {
		t.Errorf("the external name is lost: %+v", f)
	}
	v := &Var{Name: "row", Kind: KStar}
	general := Apply(GoSlice, &Each{Fun: Array, Of: v})
	for of, want := range map[Type]string{
		token.Con(): "Go.Slice<Each<Array, Main.Token>>",
		shape.Con(): "Go.Slice<Each<Array, Main.Shape>>",
		v:           "Go.Slice<Each<Array, row>>",
		&Record{Fields: []Field{{Label: "x", Type: Int}}}: "Go.Slice<(Array<Int> x)>",
	} {
		if got := TypeString(SubstIn(general, map[*Var]Type{v: of}, in)); got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
	hidden := Resolve(&Each{Fun: Array, Of: token.Con(), In: in}).(*Record)
	if hidden.Hidden == nil || !Equal(hidden, &Record{Fields: []Field{{Label: "code", Type: Apply(Array, Int)}}}) {
		t.Errorf("the record of an opaque type is not the one that its module made")
	}
	if z, ok := Zonk(hidden).(*Record); !ok || z.Hidden == nil {
		t.Errorf("Zonk shows a hidden record")
	}
}

func TestEachUnifies(t *testing.T) {
	in, pair, _, _ := eachWorld()
	each := func(f, of Type) *Each { return &Each{Fun: f, Of: of, In: in} }
	a, b := &Var{Name: "a", Kind: KStar}, &Var{Name: "b", Kind: KStar}
	record := &Record{Fields: []Field{{Label: "first", Type: Apply(Array, Int)}, {Label: "second", Type: Apply(Array, String)}}}

	if err := Unify(each(Array, a), each(Array, a)); err != nil {
		t.Error(err)
	}
	for _, p := range [][2]Type{{each(Array, a), each(Array, b)}, {each(Array, a), each(GoSlice, a)}, {each(Array, a), record}, {each(Array, a), Int}, {each(Array, a), a}} {
		if Unify(p[0], p[1]) == nil || Unify(p[1], p[0]) == nil {
			t.Errorf("%s unifies with %s", TypeString(p[0]), TypeString(p[1]))
		}
	}

	// A pair that waits is unified when the type is known, whichever comes first.
	for _, right := range []bool{true, false} {
		s, failed := &Supply{}, 0
		s.Later = func(_, _ Type) func(error) { return func(error) { failed++ } }
		m, f := s.Meta(KStar, 0), s.Meta(Arrow(KStar, KStar), 0)
		if err := s.Unify(each(f, m), record); err != nil {
			t.Fatal(err)
		}
		arg := Int
		if !right {
			arg = String
		}
		if err := s.Unify(m, Apply(pair.Con(), arg)); err != nil {
			t.Fatal(err)
		}
		if (failed == 0) != right || right && !Equal(f, Array) {
			t.Errorf("right %v: %d failures, f is %s", right, failed, TypeString(f))
		}
	}

	// Two that nothing decides are of the same type in the end.
	s := &Supply{}
	m, n := s.Meta(KStar, 0), s.Meta(KStar, 0)
	if err := s.Unify(each(Array, m), each(Array, n)); err != nil || Resolve(m) != Type(m) {
		t.Fatalf("decided too early: %v", err)
	}
	if !s.Decide() || Resolve(m) != Resolve(n) {
		t.Errorf("not decided")
	}
}
