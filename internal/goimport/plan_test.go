package goimport

import (
	"errors"
	"strings"
	"testing"

	"kelp/internal/types"
)

// These tests need no go command.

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
		{Basic("uintptr"), "error: uintptr has no Kelp counterpart"},
		{Basic("complex128"), "error: complex numbers"},
		{Basic("unsafe.Pointer"), "error: unsafe.Pointer"},
		{Slice(Basic("int")), "Go.Slice<Go.Int>"},
		{Map(Basic("int"), Slice(Basic("int"))), "Go.Map<Go.Int, Go.Slice<Go.Int>>"},
		{Pointer(Basic("int")), "Go.Ptr<Go.Int>"},
		{Slice(Basic("int64")), "Go.Slice<Int>"},
		{Slice(Func(nil, nil, false)), "error: func types inside"},
		{Func([]types.GoType{Basic("string"), Slice(Any())}, nil, true), "error: variadic func type"},
		{Chan(types.GoChanBoth, Basic("int")), "Std.Chan.Chan<Go.Int>"},
		{Chan(types.GoChanReceive, Chan(types.GoChanReceive, Basic("string"))), "Std.Chan.Receive<Std.Chan.Receive<String>>"},
		{Chan(types.GoChanSend, types.GoType{Kind: types.GoStructType}), "Std.Chan.Send<()>"},
		{Slice(Chan(types.GoChanBoth, ErrorType())), "Go.Slice<Std.Chan.Chan<Go.Error>>"},
		{Chan(types.GoChanBoth, Func(nil, nil, false)), "error: func types inside"},
		{types.GoType{Kind: types.GoStructType}, "()"},
		{Func([]types.GoType{Named("context", "Context"), Basic("string")}, nil, false), "fn[Async, Go](String)"},
		{Slice(types.GoType{Kind: types.GoUnsupportedType, Why: "array type [4]int"}), "error: array type [4]int"},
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
	meta := &types.Meta{ID: 1, Kind: types.KEffectRow}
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
		{&types.Func{Params: []types.Type{NamedCon("net/http", "ResponseWriter"), types.Apply(types.GoPtr, req)}, Result: types.Unit, Effects: GoRow()}, "func(net/http.ResponseWriter, *net/http.Request)"},
		{&types.Func{Params: []types.Type{types.Int}, Result: &types.Tuple{Elems: []types.Type{types.String, types.GoError}}, Effects: types.PureRow()}, "func(int64) (string, error)"},
		{&types.Func{Params: nil, Result: types.Bool, Effects: &types.EffectRow{Tail: meta}}, "func() bool"},
		{&types.Meta{ID: 2, Kind: types.KStar, Ref: types.String}, "string"},
		{types.Unit, "struct{}"},
		{types.Apply(types.Array, types.Int), ""},
		{&types.Tuple{Elems: []types.Type{types.Int, types.Int}}, ""},
		{&types.Record{}, ""},
		{&types.Con{Name: types.QName{Module: "Main", Name: "User"}, Kind: types.KStar}, ""},
		{&types.Func{Result: types.Unit, Effects: GoFailRow()}, "func() error"},
		{types.Apply(types.Chan, types.GoInt), "chan int"},
		{types.Apply(types.ChanReceive, types.Apply(types.ChanReceive, types.String)), "<-chan (<-chan string)"},
		{types.Apply(types.Chan, types.Apply(types.ChanReceive, types.Unit)), "chan (<-chan struct{})"},
		{types.Apply(types.ChanSend, types.Apply(types.Array, types.Int)), ""},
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

// KelpType and GoTypeOf are inverse on every type whose mapping is
// injective (everything but a direct int, which KelpType merges into
// Int; inside containers int is Go.Int and round-trips).
func TestRoundTrip(t *testing.T) {
	for _, g := range []types.GoType{
		Basic("string"), Basic("int32"), Basic("int64"), Basic("float64"), Basic("bool"),
		ErrorType(), Any(), Named("os", "File"), Pointer(Named("os", "File")),
		Slice(Basic("uint8")), Slice(Pointer(Named("os", "File"))), Map(Basic("string"), Any()),
		Slice(Basic("int")), Slice(Basic("int64")), Map(Basic("int"), Pointer(Basic("int"))),
		Func([]types.GoType{Basic("string")}, []types.GoType{Basic("bool"), ErrorType()}, false),
		Func([]types.GoType{Named("context", "Context"), Basic("string")}, []types.GoType{ErrorType()}, false),
		Chan(types.GoChanBoth, Basic("int")), Chan(types.GoChanSend, Any()), Chan(types.GoChanBoth, Chan(types.GoChanReceive, types.GoType{Kind: types.GoStructType})),
	} {
		lt, err := KelpType(g)
		if err != nil {
			t.Fatalf("KelpType(%s): %v", g.String(), err)
		}
		back, ok := GoTypeOf(lt)
		if !ok || back.String() != g.String() {
			t.Errorf("GoTypeOf(KelpType(%s)) = %s, %v", g.String(), back.String(), ok)
		}
	}
}

func TestPlans(t *testing.T) {
	iface := Planner{Named: func(pkg, name string) Underlying {
		switch name {
		case "Handler":
			return Underlying{Kind: UnderInterface}
		case "HandlerFunc":
			return Underlying{Kind: UnderFunc, Sig: &types.GoSignature{Params: []types.GoType{Named("net/http", "ResponseWriter"), Pointer(Named("net/http", "Request"))}}}
		case "Header":
			return Underlying{Kind: UnderMap}
		}
		return Underlying{}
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
		{iface.Func("p", "Do", sig([]types.GoType{Named("context", "Context"), Basic("string"), Named("context", "Context")}, []types.GoType{ErrorType()}, false)),
			"func p.Do: fn[Async, Fail<Go.Error>, Go](String, context.Context)\n    go:   func(context.Context, string, context.Context) error\n    conv: (assert, assert) -> () fail async\n"},
		{iface.Func("p", "With", sig([]types.GoType{Func([]types.GoType{Named("context", "Context")}, []types.GoType{ErrorType()}, false)}, nil, false)),
			"func p.With: fn[Go](fn[Fail<Go.Error>, Go](context.Context))\n    go:   func(func(context.Context) error)\n    conv: (wrap-kelp[(-) -> () fail]) -> ()\n"},
		{iface.Var("net/http", "Hdr", Named("net/http", "Header")),
			"var net/http.Hdr: net/http.Header\n    go:   net/http.Header\n    conv: -\n"},
		{iface.Const("net/http", "StatusOK", Basic("int"), "200"),
			"const net/http.StatusOK: Int = 200\n    go:   int\n    conv: int>kelp\n"},
		{iface.Field(Pointer(Named("net/http", "Request")), "net/http", "Method", Basic("string")),
			"field (*net/http.Request).Method: String\n    go:   string\n    conv: -\n"},
		{iface.Func("p", "Bad", sig([]types.GoType{Basic("string"), Basic("uintptr")}, nil, false)),
			"func p.Bad: unavailable: parameter 2 (uintptr): Go type uintptr has no Kelp counterpart\n"},
		{TypeObject("net/http", "Request"), "type net/http.Request: net/http.Request\n"},
	}
	for _, c := range cases {
		if got := noPurity(DescribeObject(c.o)); got != c.want {
			t.Errorf("got:\n%s\nwant:\n%s", got, c.want)
		}
	}
}

func TestNilChecks(t *testing.T) {
	p := Planner{Named: func(pkg, name string) Underlying {
		return map[string]Underlying{
			"Ptr": {Kind: UnderPointer}, "Fn": {Kind: UnderFunc, Sig: &types.GoSignature{}}, "If": {Kind: UnderInterface},
			"Sl": {Kind: UnderSlice}, "Mp": {Kind: UnderMap}, "St": {Kind: UnderOther},
		}[name]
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

func TestErrorValueFuncs(t *testing.T) {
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
	// Methods are never listed.
	if o := p.Method(Named("errors", "X"), "errors", "New", errSig); !o.Func.Error {
		t.Errorf("method: %s", DescribeObject(o))
	}
	// An override list extends the built-in one.
	ext := Planner{ErrorValues: ErrorValueFuncs.With(ErrorValueList{"example.com/errs": {"Wrap"}})}
	if o := ext.Func("example.com/errs", "Wrap", errSig); o.Func.Error {
		t.Errorf("extended list: %s", DescribeObject(o))
	}
	if o := ext.Func("errors", "Join", errSig); o.Func.Error {
		t.Errorf("extended list keeps the built-in entries: %s", DescribeObject(o))
	}
	if len(ErrorValueFuncs["fmt"]) != 1 {
		t.Error("With modified the built-in list")
	}
}

func TestFakeDefaults(t *testing.T) {
	f := &Fake{Packages: map[string]string{"fmt": "fmt"}}
	if o, err := f.Selector(ErrorType(), "Error"); err != nil || o.Func == nil || types.TypeString(o.Func.Result) != "String" {
		t.Errorf("Fake error.Error = %v, %v", o, err)
	}
	fn := Func(nil, nil, false)
	if f.AssignableTo(fn, Any()) {
		t.Error("Fake: a Kelp function must not be assignable to any")
	}
	if !f.AssignableTo(Basic("string"), Any()) || !f.AssignableTo(Named("os", "File"), Named("os", "File")) {
		t.Error("Fake: identical types and any targets are assignable")
	}
	if _, err := f.Member("nope", "X"); err == nil || err.(*Error).Code != CodePackageNotFound {
		t.Errorf("Fake missing package: %v", err)
	}
}
