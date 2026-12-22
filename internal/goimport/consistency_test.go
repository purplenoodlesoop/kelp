package goimport

import (
	"strings"
	"testing"

	"kelp/internal/types"
)

// fixtureFake describes part of the fixture by hand, the way tests of the
// checker and driver build Fake tables: Go declarations in, descriptors
// from the exported constructors (with a Planner for the named types whose
// nature matters: interfaces and named func types).
func fixtureFake() *Fake {
	sh := func(n string) types.GoType { return Named(shapes, n) }
	p := Planner{Named: func(t types.GoType) *types.GoType {
		under := map[string]types.GoType{
			shapes + ".Shape":   {Kind: types.GoInterfaceType},
			"io.Writer":         {Kind: types.GoInterfaceType},
			"fmt.Stringer":      {Kind: types.GoInterfaceType},
			shapes + ".Visitor": Func([]types.GoType{sh("Shape")}, []types.GoType{Basic("bool")}, false),
			shapes + ".Names":   Slice(Basic("string")),
		}
		if u, ok := under[t.Pkg+"."+t.Name]; ok {
			return &u
		}
		return nil
	}}
	sig := func(params, results []types.GoType, variadic bool) types.GoSignature {
		return types.GoSignature{Params: params, Results: results, Variadic: variadic}
	}
	str, i, i64, f64 := Basic("string"), Basic("int"), Basic("int64"), Basic("float64")
	circle := sh("Circle")
	pcircle := Pointer(circle)
	str2 := func(t types.GoType) string { return t.String() }
	return &Fake{
		Packages: map[string]string{shapes: "shapes"},
		Members: map[string]*types.GoObject{
			shapes + ".Parse":    p.Func(shapes, "Parse", sig([]types.GoType{str}, []types.GoType{sh("Shape"), ErrorType()}, false)),
			shapes + ".Split":    p.Func(shapes, "Split", sig([]types.GoType{str, i}, []types.GoType{Slice(str), ErrorType()}, false)),
			shapes + ".MinMax":   p.Func(shapes, "MinMax", sig([]types.GoType{i, i}, []types.GoType{i, i}, false)),
			shapes + ".Join":     p.Func(shapes, "Join", sig([]types.GoType{str, Slice(str)}, []types.GoType{str}, true)),
			shapes + ".Printf":   p.Func(shapes, "Printf", sig([]types.GoType{str, Slice(Any())}, []types.GoType{i, ErrorType()}, true)),
			shapes + ".Each":     p.Func(shapes, "Each", sig([]types.GoType{Slice(str), Func([]types.GoType{i, str}, []types.GoType{ErrorType()}, false)}, []types.GoType{ErrorType()}, false)),
			shapes + ".Apply":    p.Func(shapes, "Apply", sig([]types.GoType{Func([]types.GoType{str}, []types.GoType{str}, false)}, []types.GoType{Func([]types.GoType{str}, []types.GoType{str}, false)}, false)),
			shapes + ".Walk":     p.Func(shapes, "Walk", sig([]types.GoType{Slice(sh("Shape")), sh("Visitor")}, []types.GoType{i}, false)),
			shapes + ".Format":   p.Func(shapes, "Format", sig([]types.GoType{Named("io", "Writer"), Named("fmt", "Stringer")}, []types.GoType{ErrorType()}, false)),
			shapes + ".Lookup":   p.Func(shapes, "Lookup", sig([]types.GoType{Map(str, Pointer(sh("Point"))), str}, []types.GoType{Pointer(sh("Point")), Basic("bool")}, false)),
			shapes + ".Ints":     p.Func(shapes, "Ints", sig([]types.GoType{Slice(i)}, nil, false)),
			shapes + ".Registry": p.Var(shapes, "Registry", Map(str, sh("Shape"))),
			shapes + ".Hook":     p.Var(shapes, "Hook", Func([]types.GoType{str}, []types.GoType{ErrorType()}, false)),
			shapes + ".Answer":   p.UntypedConst(shapes, "Answer", i, "42"),
			shapes + ".Pi":       p.UntypedConst(shapes, "Pi", f64, "3.14159"),
			shapes + ".Kind":     p.Const(shapes, "Kind", sh("ShapeKind"), "2"),
			shapes + ".Circle":   p.Type(shapes, "Circle", circle),
			shapes + ".Names":    p.Type(shapes, "Names", sh("Names")),
			shapes + ".Strings":  p.Type(shapes, "Strings", Slice(str)),
		},
		Selectors: map[string]*types.GoObject{
			str2(circle) + ".Area":         p.Method(circle, shapes, "Area", sig(nil, []types.GoType{f64}, false)),
			str2(circle) + ".Move":         p.Method(circle, shapes, "Move", sig([]types.GoType{i64, i64}, nil, false)),
			str2(circle) + ".ID":           p.Field(circle, shapes, "ID", Basic("int32")),
			str2(circle) + ".Point":        p.Field(circle, shapes, "Point", Pointer(sh("Point"))),
			str2(pcircle) + ".Radius":      p.Field(Pointer(circle), shapes, "Radius", f64),
			str2(sh("Shape")) + ".Name":    p.Method(sh("Shape"), shapes, "Name", sig(nil, []types.GoType{str}, false)),
			str2(sh("Handler")) + ".Serve": p.Method(sh("Handler"), shapes, "Serve", sig([]types.GoType{Named("io", "Writer")}, []types.GoType{ErrorType()}, false)),
		},
	}
}

// TestFakeAgreesWithReal checks that descriptors built with the exported
// constructors are exactly what the real importer returns for the same
// declarations, so Fake-based tests of other packages exercise the real
// shapes.
func TestFakeAgreesWithReal(t *testing.T) {
	fake := fixtureFake()
	real := newReal(t, fixtureDir(t), "")
	members, err := fake.ListMembers(shapes)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range members {
		r, err := real.Member(shapes, f.Name)
		if err != nil {
			t.Errorf("real %s: %v", f.Name, err)
			continue
		}
		if got, want := noPurity(DescribeObject(f)), noPurity(DescribeObject(r)); got != want {
			t.Errorf("Fake and real importer disagree on %s:\nfake: %sreal: %s", f.Name, got, want)
		}
	}
	for key, f := range fake.Selectors {
		r, err := real.Selector(*f.Recv, f.Name)
		if err != nil {
			t.Errorf("real %s: %v", key, err)
			continue
		}
		if got, want := noPurity(DescribeObject(f)), noPurity(DescribeObject(r)); got != want {
			t.Errorf("Fake and real importer disagree on %s:\nfake: %sreal: %s", key, got, want)
		}
	}
	// Both answer the assignability cases a Fake can express the same way.
	for _, c := range [][2]types.GoType{
		{Named(shapes, "Square"), Any()},
		{Basic("string"), Basic("string")},
		{Func(nil, nil, false), Any()},
		{Basic("int64"), Basic("int32")},
	} {
		if f, r := fake.AssignableTo(c[0], c[1]), real.AssignableTo(c[0], c[1]); f != r {
			t.Errorf("AssignableTo(%s, %s): fake %v, real %v", c[0].String(), c[1].String(), f, r)
		}
	}
}

// noPurity drops the purity line: Fake objects carry no analysis.
func noPurity(s string) string {
	var out []string
	for _, l := range strings.SplitAfter(s, "\n") {
		if !strings.HasPrefix(l, "    pure: ") {
			out = append(out, l)
		}
	}
	return strings.Join(out, "")
}
