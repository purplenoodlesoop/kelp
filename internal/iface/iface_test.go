package iface

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"kelp/internal/types"
)

func q(name string) types.QName { return types.QName{Module: "Main", Name: name} }

// sample covers every descriptor kind and every type form.
func sample() *Interface {
	star := types.KStar
	a := &types.Var{Name: "a", Kind: star}
	b := &types.Var{Name: "b", Kind: star}
	e := &types.Var{Name: "e", Kind: types.KEffectRow}
	f := &types.Var{Name: "f", Kind: types.Arrow(star, star)}
	option := &types.Con{Name: q("Option"), Kind: types.Arrow(star, star)}
	failE := &types.Var{Name: "e", Kind: star}
	failA := &types.Var{Name: "a", Kind: star}
	user := &types.Con{Name: q("User"), Kind: star}
	point := &types.Record{Fields: []types.Field{{Label: "x", Type: types.Int}, {Label: "y", Type: types.Int32}}}
	users := &types.Con{Name: q("Users"), Kind: types.KEffect}
	failCon := &types.Con{Name: q("Fail"), Kind: types.Arrow(types.KEffect, star)}
	fa := &types.Var{Name: "a", Kind: star}
	fb := &types.Var{Name: "b", Kind: star}
	showA := &types.Var{Name: "a", Kind: star}
	ie := &types.Var{Name: "e", Kind: types.KEffectRow}
	row := &types.Var{Name: "r", Kind: types.KEffectRow}
	return &Interface{
		Module: "Main",
		Values: []*Value{
			{Name: "rename", Scheme: types.Mono(&types.Func{
				Params:  []types.Type{types.String, types.String},
				Result:  user,
				Effects: &types.EffectRow{Labels: []types.Type{users, types.Apply(failCon, types.String)}},
			})},
			{Name: "showAll", Scheme: &types.Scheme{
				Vars:        []*types.Var{a},
				Constraints: []types.Constraint{{Class: types.ShowClass, Type: a}},
				Type:        &types.Func{Params: []types.Type{types.Apply(types.Array, a)}, Result: types.String, Effects: types.PureRow()},
			}},
			{Name: "mixed", Scheme: &types.Scheme{
				Vars: []*types.Var{b, e},
				Type: &types.Func{
					Params:  []types.Type{&types.Record{Fields: []types.Field{{Label: "x", Type: b}}}, &types.Tuple{Elems: []types.Type{b, types.Unit}}},
					Result:  types.Apply(types.GoPtr, &types.Con{Name: types.GoQName("net/http", "Request"), Kind: star}),
					Effects: &types.EffectRow{Labels: []types.Type{&types.Con{Name: types.GoEffect, Kind: types.KEffect}}, Tail: e},
				},
			}},
		},
		Reexports: []Reexport{{Name: "Map", Module: "Std.Map"}, {Name: "insert", Module: "Std.Map"}},
		Aliases: []*types.AliasInfo{
			{Name: q("App"), Params: []*types.Var{row}, Type: &types.EffectRow{Labels: []types.Type{users}, Tail: row}},
			{Name: q("Point"), Type: point},
		},
		Data: []*types.DataInfo{
			{Name: q("Option"), Params: []*types.Var{a}, Ctors: []*types.CtorInfo{
				{Name: "Some", Tag: 0, Fields: []types.Type{a}},
				{Name: "None", Tag: 1},
			}},
			{Name: q("Shape"), Ctors: []*types.CtorInfo{
				{Name: "Circle", Tag: 0, Fields: []types.Type{types.Float}, FieldNames: []string{"radius"}},
				{Name: "Rect", Tag: 1, Fields: []types.Type{types.Float, types.Float}, FieldNames: []string{"width", "height"}},
			}},
			{Name: q("Token"), Opaque: true, Ctors: []*types.CtorInfo{{Name: "Token", Fields: []types.Type{types.String}}}},
			{Name: q("User"), Ctors: []*types.CtorInfo{{Name: "User", Fields: []types.Type{types.String, types.String},
				FieldNames: []string{"id", "name"}, Externals: []string{"user_id", ""}}}},
		},
		Effects: []*types.EffectInfo{
			{Name: q("Users"), Ops: []*types.OpInfo{{Name: "find", Index: 0, Params: []types.Type{types.String}, Result: types.Apply(option, user)}}},
			{Name: q("Fail"), Params: []*types.Var{failE}, Ops: []*types.OpInfo{{Name: "raise", Index: 0, Vars: []*types.Var{failA}, Params: []types.Type{failE}, Result: failA}}},
		},
		Classes: []*types.ClassInfo{{Name: q("Functor"), Param: f, Methods: []*types.MethodInfo{{
			Name: "map", Index: 0, HasDefault: true,
			Scheme: &types.Scheme{Vars: []*types.Var{fa, fb, ie}, Type: &types.Func{
				Params:  []types.Type{types.Apply(f, fa), &types.Func{Params: []types.Type{fa}, Result: fb, Effects: &types.EffectRow{Tail: ie}}},
				Result:  types.Apply(f, fb),
				Effects: &types.EffectRow{Tail: ie},
			}},
		}}}},
		Instances: []*types.InstanceInfo{
			{ID: types.InstanceID{Class: q("Functor"), Head: q("Option")}, Module: "Main", Type: option},
			{ID: types.InstanceID{Class: types.ShowClass, Head: q("Option")}, Module: "Main", Vars: []*types.Var{showA},
				Type: types.Apply(option, showA), Context: []types.Constraint{{Class: types.ShowClass, Type: showA}}},
		},
	}
}

func TestRoundTrip(t *testing.T) {
	first, err := Marshal(sample())
	if err != nil {
		t.Fatal(err)
	}
	back, err := Decode(bytes.NewReader(first))
	if err != nil {
		t.Fatal(err)
	}
	second, err := Marshal(back)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, second) {
		t.Fatalf("round trip changed the encoding:\n%s\n---\n%s", first, second)
	}

	cl := back.Class("Functor")
	fn := cl.Methods[0].Scheme.Type.(*types.Func)
	if head, _ := types.Spine(fn.Result); head != cl.Param {
		t.Fatal("class parameter is not shared with its method schemes")
	}
	if got := types.SchemeString(cl.Methods[0].Scheme); got != "f<b> fn[e](f<a>, b fn[e](a))" {
		t.Fatalf("map decoded as %s", got)
	}
	if len(back.Reexports) != 2 || back.Reexports[1] != (Reexport{Name: "insert", Module: "Std.Map"}) {
		t.Fatalf("re-exports decoded as %v", back.Reexports)
	}
	if got := types.TypeString(back.Alias("App").Type); got != "[Main.Users, r]" {
		t.Fatalf("requirement alias decoded as %s", got)
	}
	if !back.DataType("Token").Opaque || back.DataType("User").Opaque {
		t.Fatal("opaque flag lost")
	}
	if _, c := back.Ctor("User"); c.Externals[0] != "user_id" || c.Externals[1] != "" || c.FieldIndex("name") != 1 {
		t.Fatalf("external names decoded as %q", c.Externals)
	}
	if _, c := back.Ctor("Some"); c.Named() {
		t.Fatal("an unnamed field decoded as named")
	}
	if _, c := back.Ctor("Rect"); c.FieldNames[0] != "width" || c.FieldNames[1] != "height" {
		t.Fatalf("field names decoded as %q", c.FieldNames)
	}
	if _, c := back.Ctor("None"); c == nil || c.Tag != 1 {
		t.Fatal("constructor tags not restored")
	}
	if got := types.SchemeString(back.Value("showAll").Scheme); got != "String fn[Show<a>](Array<a>)" {
		t.Fatalf("showAll decoded as %s", got)
	}
}

func TestEncodingIgnoresListOrder(t *testing.T) {
	want, err := Marshal(sample())
	if err != nil {
		t.Fatal(err)
	}
	s := sample()
	slices.Reverse(s.Values)
	slices.Reverse(s.Effects)
	slices.Reverse(s.Instances)
	got, err := Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("encoding depends on list order")
	}
}

func TestEncodeRejectsMetas(t *testing.T) {
	i := &Interface{Module: "Main", Values: []*Value{{Name: "x", Scheme: types.Mono(&types.Meta{ID: 1, Kind: types.KStar})}}}
	if _, err := Marshal(i); err == nil || !strings.Contains(err.Error(), "unsolved") {
		t.Fatalf("got %v, want an unsolved-variable error", err)
	}
}
