package goimport

import (
	"errors"
	"strings"
	"testing"

	"kelp/internal/types"
)

// These tests need no go command.

// structOf builds an unnamed struct of (name, type) pairs.
func structOf(pairs ...any) types.GoType {
	t := types.GoType{Kind: types.GoStructType}
	for i := 0; i < len(pairs); i += 2 {
		t.Fields = append(t.Fields, types.GoField{Name: pairs[i].(string), Type: pairs[i+1].(types.GoType)})
	}
	return t
}

func TestKelpType(t *testing.T) {
	http := func(n string) types.GoType { return Named("net/http", n) }
	cases := []struct {
		in   types.GoType
		want string // printed Kelp type, or "error: <substring>"
	}{
		{Basic("string"), "String"},
		{Basic("bool"), "Bool"},
		{Basic("float64"), "Float"},
		{Basic("int32"), "Int32"},
		{Basic("int"), "Int"},
		{Basic("int64"), "Int"},
		{ErrorType(), "Go.Error"},
		{Any(), "Go.Any"},
		{http("Request"), "net/http.Request"},
		{Pointer(http("Request")), "Go.Ptr<net/http.Request>"},
		{Slice(Basic("uint8")), "Go.Bytes"},
		{Slice(Slice(Basic("uint8"))), "Go.Slice<Go.Bytes>"},
		{Slice(Basic("string")), "Go.Slice<String>"},
		{Map(Basic("string"), Slice(Basic("string"))), "Go.Map<String, Go.Slice<String>>"},
		{Pointer(Basic("int64")), "Go.Ptr<Int>"},
		{Slice(Any()), "Go.Slice<Go.Any>"},
		{Slice(ErrorType()), "Go.Slice<Go.Error>"},
		{Func([]types.GoType{Basic("string")}, []types.GoType{Basic("int"), ErrorType()}, false), "Int fn[Fail<Go.Error>, Go](String)"},
		{Func(nil, nil, false), "fn[Go]()"},
		{Func([]types.GoType{Func([]types.GoType{Basic("int32")}, nil, false)}, nil, false), "fn[Go](fn[Go](Int32))"},
		{Basic("int8"), "Int8"}, {Basic("int16"), "Int16"}, {Basic("uint8"), "UInt8"}, {Basic("uint16"), "UInt16"},
		{Basic("uint32"), "UInt32"}, {Basic("uint64"), "UInt64"}, {Basic("uint"), "UInt64"}, {Basic("float32"), "Float32"},
		{Rune(), "Char"}, {Slice(Rune()), "Go.Slice<Char>"}, {Slice(Basic("int32")), "Go.Slice<Int32>"},
		{Slice(Basic("uint")), "Go.Slice<Go.UInt>"}, {Pointer(Basic("float32")), "Go.Ptr<Float32>"},
		{Basic("uintptr"), "UInt64"}, {Slice(Basic("uintptr")), "Go.Slice<uintptr>"},
		{Basic("complex128"), "Go.Complex"}, {Basic("complex64"), "Go.Complex"}, {Slice(Basic("complex128")), "Go.Slice<Go.Complex>"}, {Slice(Basic("complex64")), "Go.Slice<complex64>"},
		{Named("unsafe", "Pointer"), "unsafe.Pointer"},
		{Slice(Basic("int")), "Go.Slice<Go.Int>"},
		{Map(Basic("int"), Slice(Basic("int"))), "Go.Map<Go.Int, Go.Slice<Go.Int>>"},
		{Pointer(Basic("int")), "Go.Ptr<Go.Int>"},
		{Slice(Basic("int64")), "Go.Slice<Int>"},
		{Slice(Func([]types.GoType{Basic("int")}, []types.GoType{ErrorType()}, false)), "Go.Slice<fn[Go, Fail<Go.Error>](Go.Int)>"},
		{Func([]types.GoType{Basic("string"), Slice(Any())}, nil, true), "fn[Go](String, Go.Slice<Go.Any>)"},
		{Array(4, Basic("int")), "Go.Array<Go.Int>"},
		{Pointer(Array(4, Basic("int"))), "Go.Ptr<Go.Array<Go.Int, 4>>"},
		{structOf("Y", Basic("int"), "X", Basic("string")), "(String X, Int Y)"},
		{Slice(structOf("Y", Basic("int"), "X", Basic("string"))), "Go.Slice<(Go.Int Y, String X)>"},
		{structOf(), "()"},
		{types.GoType{Kind: types.GoNamedType, Pkg: "a", Name: "thing", Hidden: true}, "a.thing"},
		{types.GoType{Kind: types.GoNamedType, Pkg: "sync/atomic", Name: "Pointer", Args: []types.GoType{Basic("int")}}, "sync/atomic.Pointer<Go.Int>"},
		{types.GoType{Kind: types.GoUnsupportedType, Why: "the constraint comparable"}, "error: the constraint comparable"},
	}
	for _, c := range cases {
		lt, err := KelpType(c.in)
		got := ""
		if err != nil {
			var e *Error
			if !errors.As(err, &e) || e.Code != CodeUnsupportedType {
				t.Errorf("KelpType(%s): error %v is not an *Error with %s", c.in.String(), err, CodeUnsupportedType)
			}
			got = "error: " + err.Error()
		} else {
			got = types.TypeString(lt)
		}
		if strings.HasPrefix(c.want, "error: ") {
			if !strings.HasPrefix(got, "error: ") || !strings.Contains(got, strings.TrimPrefix(c.want, "error: ")) {
				t.Errorf("KelpType(%s) = %q, want an error containing %q", c.in.String(), got, c.want)
			}
		} else if got != c.want {
			t.Errorf("KelpType(%s) = %q, want %q", c.in.String(), got, c.want)
		}
	}
}

func TestGoTypeOf(t *testing.T) {
	req := NamedCon("net/http", "Request")
	cases := []struct {
		in   types.Type
		want string // "" for no Go type
	}{
		{types.Int32, "int32"},
		{types.Int, "int64"},
		{types.Float, "float64"},
		{types.String, "string"},
		{types.Bool, "bool"},
		{types.GoError, "error"},
		{types.GoAny, "any"},
		{types.GoBytes, "[]uint8"},
		{types.UInt8, "uint8"}, {types.Float32, "float32"}, {types.UInt64, "uint64"}, {types.GoUInt, "uint"}, {types.Char, "int32"},
		{types.GoInt, "int"},
		{types.Apply(types.GoSlice, types.GoInt), "[]int"},
		{req, "net/http.Request"},
		{types.Apply(types.GoPtr, req), "*net/http.Request"},
		{types.Apply(types.GoSlice, types.String), "[]string"},
		{types.Apply(types.GoMap, types.String, types.Apply(types.GoSlice, types.String)), "map[string][]string"},
		{&types.Func{Params: []types.Type{types.Int}, Result: types.Unit, Effects: types.PureRow()}, ""},
		{&types.Meta{ID: 2, Kind: types.KStar, Ref: types.String}, "string"},
		{types.Unit, "struct{}"},
		{types.Apply(types.Array, types.Int), ""},
		{types.Apply(types.GoSlice, types.Apply(types.Array, types.Int)), ""},
		{&types.Tuple{Elems: []types.Type{types.Int, types.Int}}, ""},
		{&types.Record{}, ""},
		{&types.Con{Name: types.QName{Module: "Main", Name: "User"}, Kind: types.KStar}, ""},
		{&types.Func{Result: types.Unit, Effects: GoFailRow()}, ""},
		{&types.Func{Result: types.Unit, Effects: &types.EffectRow{Tail: &types.Var{Name: "e", Kind: types.KEffectRow}}}, ""},
		{&types.Meta{ID: 3, Kind: types.KStar}, ""},
	}
	for _, c := range cases {
		g, ok := GoTypeOf(c.in)
		got := ""
		if ok {
			got = g.String()
		}
		if got != c.want {
			t.Errorf("GoTypeOf(%s) = %q, want %q", types.TypeString(c.in), got, c.want)
		}
	}
}

// ExactType and GoTypeOf are inverse.
func TestRoundTrip(t *testing.T) {
	for _, g := range []types.GoType{
		Basic("string"), Basic("int32"), Basic("int64"), Basic("float64"), Basic("bool"),
		ErrorType(), Any(), Named("os", "File"), Pointer(Named("os", "File")),
		Slice(Basic("uint8")), Slice(Pointer(Named("os", "File"))), Map(Basic("string"), Any()),
		Slice(Basic("int")), Slice(Basic("int64")), Map(Basic("int"), Pointer(Basic("int"))),
		Basic("int"), Basic("uint"), Basic("uintptr"), Slice(Basic("complex64")), Rune(), Slice(Rune()), Named("unsafe", "Pointer"), Slice(Map(Array(3, Basic("int")), structOf())),
		Func([]types.GoType{Basic("string")}, []types.GoType{Basic("bool"), ErrorType()}, false),
		Pointer(Func([]types.GoType{Slice(Any())}, nil, true)),
		{Kind: types.GoStructType, Fields: []types.GoField{{Name: "A", Tag: `json:"a"`, Type: Basic("int")}, {Name: "File", Embedded: true, Type: Pointer(Named("os", "File"))}, {Name: "x", Pkg: "p", Type: Basic("bool")}}},
		{Kind: types.GoInterfaceType, Methods: []types.GoMethod{{Name: "Do", Sig: *Func([]types.GoType{Basic("int")}, []types.GoType{ErrorType()}, false).Sig}, {Name: "x", Pkg: "p"}}},
		{Kind: types.GoNamedType, Pkg: "p", Name: "Pair", Args: []types.GoType{Basic("int"), {Kind: types.GoNamedType, Pkg: "p", Name: "t", Hidden: true}}},
	} {
		lt, err := ExactType(g)
		if err != nil {
			t.Fatalf("ExactType(%s): %v", g.String(), err)
		}
		back, ok := GoTypeOf(lt)
		if !ok || back.String() != g.String() {
			t.Errorf("GoTypeOf(ExactType(%s)) = %s, %v", g.String(), back.String(), ok)
		}
	}
}

func TestPlans(t *testing.T) {
	iface := Planner{Named: func(t types.GoType) *types.GoType {
		under := map[string]types.GoType{
			"Handler":     {Kind: types.GoInterfaceType},
			"HandlerFunc": Func([]types.GoType{Named("net/http", "ResponseWriter"), Pointer(Named("net/http", "Request"))}, nil, false),
			"Header":      Map(Basic("string"), Slice(Basic("string"))),
		}
		if u, ok := under[t.Name]; ok {
			return &u
		}
		return nil
	}}
	sig := func(params, results []types.GoType, variadic bool) types.GoSignature {
		return types.GoSignature{Params: params, Results: results, Variadic: variadic}
	}
	cases := []struct {
		o    *types.GoObject
		want string
	}{
		{iface.Func("os", "Open", sig([]types.GoType{Basic("string")}, []types.GoType{Pointer(Named("os", "File")), ErrorType()}, false)),
			"func os.Open: Go.Ptr<os.File> fn[Fail<Go.Error>, Go](String)\n    go:   func(string) (*os.File, error)\n    conv: (assert) -> (-+nil) fail\n"},
		{iface.Func("fmt", "Println", sig([]types.GoType{Slice(Any())}, []types.GoType{Basic("int"), ErrorType()}, true)),
			"func fmt.Println: Int fn[Fail<Go.Error>, Go](...any)\n    go:   func(...any) (int, error)\n    conv: (...any) -> (int>kelp) fail\n"},
		{iface.Func("p", "F", sig(nil, nil, false)),
			"func p.F: fn[Go]()\n    go:   func()\n    conv: () -> ()\n"},
		{iface.Func("p", "Pair", sig([]types.GoType{Basic("int")}, []types.GoType{Basic("int"), Basic("string")}, false)),
			"func p.Pair: (Int, String) fn[Go](Int)\n    go:   func(int) (int, string)\n    conv: (int>go) -> (int>kelp, -)\n"},
		{iface.Func("net/http", "Handle", sig([]types.GoType{Basic("string"), Named("net/http", "Handler")}, nil, false)),
			"func net/http.Handle: fn[Go](String, net/http.Handler)\n    go:   func(string, net/http.Handler)\n    conv: (assert, assert) -> ()\n"},
		{iface.Func("p", "Serve", sig([]types.GoType{Named("net/http", "HandlerFunc")}, []types.GoType{Named("net/http", "Handler")}, false)),
			"func p.Serve: net/http.Handler fn[Go](net/http.HandlerFunc)\n    go:   func(net/http.HandlerFunc) net/http.Handler\n    conv: (assert[(-, -+nil) -> ()]) -> (-+nil)\n"},
		{iface.Func("p", "Err", sig(nil, []types.GoType{ErrorType(), ErrorType()}, false)),
			"func p.Err: Go.Error fn[Fail<Go.Error>, Go]()\n    go:   func() (error, error)\n    conv: () -> (-) fail\n"},
		{iface.Func("p", "Cb", sig([]types.GoType{Func([]types.GoType{Basic("int")}, []types.GoType{ErrorType()}, false)}, []types.GoType{Func(nil, []types.GoType{Basic("int")}, false)}, false)),
			"func p.Cb: Int fn[Go]() fn[Go](fn[Fail<Go.Error>, Go](Int))\n    go:   func(func(int) error) func() int\n    conv: (wrap-kelp[(int>kelp) -> () fail]) -> (wrap-go[() -> (int>kelp)]+nil)\n"},
		{iface.Var("net/http", "Hdr", Named("net/http", "Header")),
			"var net/http.Hdr: net/http.Header\n    go:   net/http.Header\n    conv: -\n"},
		{iface.Const("net/http", "StatusOK", Basic("int"), "200"),
			"const net/http.StatusOK: Int = 200\n    go:   int\n    conv: int>kelp\n"},
		{iface.Field(Pointer(Named("net/http", "Request")), "net/http", "Method", Basic("string")),
			"field (*net/http.Request).Method: String\n    go:   string\n    conv: -\n"},
		{iface.Func("p", "Bad", sig([]types.GoType{Basic("string"), types.GoType{Kind: types.GoUnsupportedType, Why: "a constraint"}}, nil, false)),
			"func p.Bad: unavailable: parameter 2: a constraint\n"},
		{TypeObject("net/http", "Request"), "type net/http.Request: net/http.Request\n"},
	}
	for _, c := range cases {
		if got := noPurity(DescribeObject(c.o)); got != c.want {
			t.Errorf("got:\n%s\nwant:\n%s", got, c.want)
		}
	}
}

func TestNilChecks(t *testing.T) {
	p := Planner{Named: func(t types.GoType) *types.GoType {
		u := map[string]types.GoType{
			"Ptr": Pointer(Basic("int")), "Fn": Func(nil, nil, false), "If": {Kind: types.GoInterfaceType},
			"Sl": Slice(Basic("int")), "Mp": Map(Basic("int"), Basic("int")), "St": structOf(),
		}[t.Name]
		return &u
	}}
	for _, c := range []struct {
		t    types.GoType
		want bool
	}{
		{Pointer(Named("p", "St")), true},
		{Func(nil, nil, false), true},
		{Any(), true},
		{Named("p", "If"), true},
		{Named("p", "Ptr"), true},
		{Named("p", "Fn"), true},
		{Slice(Basic("string")), false},
		{Slice(Basic("uint8")), false},
		{Map(Basic("string"), Basic("string")), false},
		{Named("p", "Sl"), false},
		{Named("p", "Mp"), false},
		{Named("p", "St"), false},
		{ErrorType(), false},
		{Basic("string"), false},
	} {
		o := p.Var("p", "V", c.t)
		if o.Value == nil || o.Value.NilCheck != c.want {
			t.Errorf("%s: NilCheck = %v, want %v", c.t.String(), o.Value != nil && o.Value.NilCheck, c.want)
		}
	}
}

func TestFactsInPlans(t *testing.T) {
	errSig := types.GoSignature{Params: []types.GoType{Basic("string")}, Results: []types.GoType{ErrorType()}}
	var p Planner
	if o := p.Func("errors", "New", errSig); o.Func.Error || types.TypeString(o.Func.Result) != "Go.Error" {
		t.Errorf("errors.New: %s", DescribeObject(o))
	}
	if o := p.Func("fmt", "Errorf", errSig); o.Func.Error {
		t.Errorf("fmt.Errorf: %s", DescribeObject(o))
	}
	if o := p.Func("fmt", "Println", errSig); !o.Func.Error {
		t.Errorf("fmt.Println keeps the trailing-error rule: %s", DescribeObject(o))
	}
	if o := p.Method(Named("errors", "X"), "errors", "New", errSig); !o.Func.Error {
		t.Errorf("a fact about a function is not one about a method: %s", DescribeObject(o))
	}
	own, diags := parseFacts("kelp.facts", []byte(`
example.com/errs.Wrap func(string) error: error-value  # wraps
example.com/errs.(*Box).Cause func(string) error: error-value  # unwraps
example.com/errs.(Box).Owner var *example.com/errs.Box: nullable  # only inner boxes have one
example.com/errs.Find func(string) (*example.com/errs.Box, bool): nullable  # nil when missing
example.com/errs.Walk type func(b *example.com/errs.Box, depth int): nullable b  # nil at the end
`))
	if len(diags) > 0 {
		t.Fatal(diags)
	}
	box := Pointer(Named("example.com/errs", "Box"))
	walk := Func([]types.GoType{box, Basic("int")}, nil, false)
	ext := Planner{Facts: newFactList(stdFactList(), own), Named: func(t types.GoType) *types.GoType {
		if t.Name == "Walk" {
			return &walk
		}
		return nil
	}}
	const pkg = "example.com/errs"
	find := types.GoSignature{Params: []types.GoType{Basic("string")}, Results: []types.GoType{box, Basic("bool")}}
	for _, c := range []struct {
		o    *types.GoObject
		want string
	}{
		{ext.Func(pkg, "Wrap", errSig), "Go.Error fn[Go](String)"},
		{ext.Method(box, pkg, "Cause", errSig), "Go.Error fn[Go](String)"},
		{ext.Func("errors", "New", errSig), "Go.Error fn[Go](String)"},
		{ext.Func(pkg, "Find", find), "(Option<Go.Ptr<example.com/errs.Box>>, Bool) fn[Go](String)"},
	} {
		if got := types.TypeString(c.o.Func.KelpType()); got != c.want {
			t.Errorf("%s: %s, want %s", c.o, got, c.want)
		}
	}
	if o := ext.Field(box, pkg, "Owner", box); types.TypeString(o.Value.Kelp) != "Option<Go.Ptr<example.com/errs.Box>>" || o.Value.NilCheck {
		t.Errorf("Owner: %s", DescribeObject(o))
	}
	v, err := ext.Plan(Named(pkg, "Walk"), false)
	if err != nil || types.TypeString(v.Func.KelpType()) != "fn[Go](Option<Go.Ptr<example.com/errs.Box>>, Int)" {
		t.Errorf("Walk: %v %v", types.TypeString(v.Func.KelpType()), err)
	}
}

func TestFakeDefaults(t *testing.T) {
	f := &Fake{Packages: map[string]string{"fmt": "fmt"}}
	if o, err := f.Selector(ErrorType(), "Error"); err != nil || o.Func == nil || types.TypeString(o.Func.Result) != "String" {
		t.Errorf("Fake error.Error = %v, %v", o, err)
	}
	fn := Func(nil, nil, false)
	if !f.AssignableTo(fn, Any()) || !f.AssignableTo(Basic("string"), Any()) || !f.AssignableTo(Named("os", "File"), Named("os", "File")) {
		t.Error("Fake: identical types and any targets are assignable")
	}
	if _, err := f.Member("nope", "X"); err == nil || err.(*Error).Code != CodePackageNotFound {
		t.Errorf("Fake missing package: %v", err)
	}
}
