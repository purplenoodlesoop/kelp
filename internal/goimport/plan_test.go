package goimport

import (
	"errors"
	"strings"
	"testing"

	"line/internal/types"
)

// These tests need no go command.

func TestLineType(t *testing.T) {
	http := func(n string) types.GoType { return Named("net/http", n) }
	cases := []struct {
		in   types.GoType
		want string // printed Line type, or "error: <substring>"
	}{
		{Basic("string"), "String"},
		{Basic("bool"), "Bool"},
		{Basic("float64"), "Float"},
		{Basic("int32"), "Int"},
		{Basic("int"), "Int64"},
		{Basic("int64"), "Int64"},
		{ErrorType(), "Go.Error"},
		{Any(), "Go.Any"},
		{http("Request"), "net/http.Request"},
		{Pointer(http("Request")), "Go.Ptr<net/http.Request>"},
		{Slice(Basic("uint8")), "Go.Bytes"},
		{Slice(Slice(Basic("uint8"))), "Go.Slice<Go.Bytes>"},
		{Slice(Basic("string")), "Go.Slice<String>"},
		{Map(Basic("string"), Slice(Basic("string"))), "Go.Map<String, Go.Slice<String>>"},
		{Pointer(Basic("int64")), "Go.Ptr<Int64>"},
		{Slice(Any()), "Go.Slice<Go.Any>"},
		{Slice(ErrorType()), "Go.Slice<Go.Error>"},
		{Func([]types.GoType{Basic("string")}, []types.GoType{Basic("int"), ErrorType()}, false), "(String) -> (Int64, Go.Error) ! {Go}"},
		{Func(nil, nil, false), "() -> Unit ! {Go}"},
		{Func([]types.GoType{Func([]types.GoType{Basic("int32")}, nil, false)}, nil, false), "((Int) -> Unit ! {Go}) -> Unit ! {Go}"},
		{Basic("uint16"), "error: uint16 has no Line counterpart"},
		{Basic("float32"), "error: float32"},
		{Basic("complex128"), "error: complex numbers"},
		{Basic("unsafe.Pointer"), "error: unsafe.Pointer"},
		{Slice(Basic("int")), "error: int inside a pointer, slice or map"},
		{Map(Basic("string"), Basic("int")), "error: int inside"},
		{Pointer(Basic("int")), "error: int inside"},
		{Slice(Func(nil, nil, false)), "error: func types inside"},
		{Func([]types.GoType{Basic("string"), Slice(Any())}, nil, true), "error: variadic func type"},
		{types.GoType{Kind: types.GoUnsupportedType, Why: "channel type chan int is not supported in v0"}, "error: channel type chan int"},
		{Slice(types.GoType{Kind: types.GoUnsupportedType, Why: "array type [4]int"}), "error: array type [4]int"},
	}
	for _, c := range cases {
		lt, err := LineType(c.in)
		got := ""
		if err != nil {
			var e *Error
			if !errors.As(err, &e) || e.Code != CodeUnsupportedType {
				t.Errorf("LineType(%s): error %v is not an *Error with %s", c.in.String(), err, CodeUnsupportedType)
			}
			got = "error: " + err.Error()
		} else {
			got = types.TypeString(lt)
		}
		if strings.HasPrefix(c.want, "error: ") {
			if !strings.HasPrefix(got, "error: ") || !strings.Contains(got, strings.TrimPrefix(c.want, "error: ")) {
				t.Errorf("LineType(%s) = %q, want an error containing %q", c.in.String(), got, c.want)
			}
		} else if got != c.want {
			t.Errorf("LineType(%s) = %q, want %q", c.in.String(), got, c.want)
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
		{types.Int, "int32"},
		{types.Int64, "int64"},
		{types.Float, "float64"},
		{types.String, "string"},
		{types.Bool, "bool"},
		{types.GoError, "error"},
		{types.GoAny, "any"},
		{types.GoBytes, "[]uint8"},
		{req, "net/http.Request"},
		{types.Apply(types.GoPtr, req), "*net/http.Request"},
		{types.Apply(types.GoSlice, types.String), "[]string"},
		{types.Apply(types.GoMap, types.String, types.Apply(types.GoSlice, types.String)), "map[string][]string"},
		{&types.Func{Params: []types.Type{NamedCon("net/http", "ResponseWriter"), types.Apply(types.GoPtr, req)}, Result: types.Unit, Effects: GoRow()}, "func(net/http.ResponseWriter, *net/http.Request)"},
		{&types.Func{Params: []types.Type{types.Int64}, Result: &types.Tuple{Elems: []types.Type{types.String, types.GoError}}, Effects: types.PureRow()}, "func(int64) (string, error)"},
		{&types.Func{Params: nil, Result: types.Bool, Effects: &types.EffectRow{Tail: meta}}, "func() bool"},
		{&types.Meta{ID: 2, Kind: types.KStar, Ref: types.String}, "string"},
		{types.Unit, ""},
		{types.Apply(types.Array, types.Int), ""},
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

// LineType and GoTypeOf are inverse on every type whose mapping is
// injective (everything but int, which LineType merges into Int64).
func TestRoundTrip(t *testing.T) {
	for _, g := range []types.GoType{
		Basic("string"), Basic("int32"), Basic("int64"), Basic("float64"), Basic("bool"),
		ErrorType(), Any(), Named("os", "File"), Pointer(Named("os", "File")),
		Slice(Basic("uint8")), Slice(Pointer(Named("os", "File"))), Map(Basic("string"), Any()),
		Func([]types.GoType{Basic("string")}, []types.GoType{Basic("bool"), ErrorType()}, false),
	} {
		lt, err := LineType(g)
		if err != nil {
			t.Fatalf("LineType(%s): %v", g.String(), err)
		}
		back, ok := GoTypeOf(lt)
		if !ok || back.String() != g.String() {
			t.Errorf("GoTypeOf(LineType(%s)) = %s, %v", g.String(), back.String(), ok)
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
			"func os.Open: (String) -> Go.Ptr<os.File> ! {Fail<Go.Error>, Go}\n    go:   func(string) (*os.File, error)\n    conv: (assert) -> (-+nil) fail\n"},
		{iface.Func("fmt", "Println", sig([]types.GoType{Slice(Any())}, []types.GoType{Basic("int"), ErrorType()}, true)),
			"func fmt.Println: (...any) -> Int64 ! {Fail<Go.Error>, Go}\n    go:   func(...any) (int, error)\n    conv: (...any) -> (int>line) fail\n"},
		{iface.Func("p", "F", sig(nil, nil, false)),
			"func p.F: () -> Unit ! {Go}\n    go:   func()\n    conv: () -> ()\n"},
		{iface.Func("p", "Pair", sig([]types.GoType{Basic("int")}, []types.GoType{Basic("int"), Basic("string")}, false)),
			"func p.Pair: (Int64) -> (Int64, String) ! {Go}\n    go:   func(int) (int, string)\n    conv: (int>go) -> (int>line, -)\n"},
		{iface.Func("net/http", "Handle", sig([]types.GoType{Basic("string"), Named("net/http", "Handler")}, nil, false)),
			"func net/http.Handle: (String, net/http.Handler) -> Unit ! {Go}\n    go:   func(string, net/http.Handler)\n    conv: (assert, assert) -> ()\n"},
		{iface.Func("p", "Serve", sig([]types.GoType{Named("net/http", "HandlerFunc")}, []types.GoType{Named("net/http", "Handler")}, false)),
			"func p.Serve: (net/http.HandlerFunc) -> net/http.Handler ! {Go}\n    go:   func(net/http.HandlerFunc) net/http.Handler\n    conv: (assert[(-, -+nil) -> ()]) -> (-+nil)\n"},
		{iface.Func("p", "Err", sig(nil, []types.GoType{ErrorType(), ErrorType()}, false)),
			"func p.Err: () -> Go.Error ! {Fail<Go.Error>, Go}\n    go:   func() (error, error)\n    conv: () -> (-) fail\n"},
		{iface.Func("p", "Cb", sig([]types.GoType{Func([]types.GoType{Basic("int")}, []types.GoType{ErrorType()}, false)}, []types.GoType{Func(nil, []types.GoType{Basic("int")}, false)}, false)),
			"func p.Cb: ((Int64) -> Go.Error ! {Go}) -> (() -> Int64 ! {Go}) ! {Go}\n    go:   func(func(int) error) func() int\n    conv: (wrap-line[(int>line) -> (assert)]) -> (wrap-go[() -> (int>line)]+nil)\n"},
		{iface.Var("net/http", "Hdr", Named("net/http", "Header")),
			"var net/http.Hdr: net/http.Header\n    go:   net/http.Header\n    conv: -+nil\n"},
		{iface.Const("net/http", "StatusOK", Basic("int"), "200"),
			"const net/http.StatusOK: Int64 = 200\n    go:   int\n    conv: int>line\n"},
		{iface.Field(Pointer(Named("net/http", "Request")), "net/http", "Method", Basic("string")),
			"field (*net/http.Request).Method: String\n    go:   string\n    conv: -\n"},
		{iface.Func("p", "Bad", sig([]types.GoType{Basic("string"), Basic("uint8")}, nil, false)),
			"func p.Bad: unavailable: parameter 2 (uint8): Go type uint8 has no Line counterpart in v0 (only int, int32, int64, float64, string and bool map to Line types)\n"},
		{TypeObject("net/http", "Request"), "type net/http.Request: net/http.Request\n"},
	}
	for _, c := range cases {
		if got := DescribeObject(c.o); got != c.want {
			t.Errorf("got:\n%s\nwant:\n%s", got, c.want)
		}
	}
}

func TestFakeDefaults(t *testing.T) {
	f := &Fake{Packages: map[string]string{"fmt": "fmt"}}
	if o, err := f.Selector(ErrorType(), "Error"); err != nil || o.Func == nil || types.TypeString(o.Func.Result) != "String" {
		t.Errorf("Fake error.Error = %v, %v", o, err)
	}
	fn := Func(nil, nil, false)
	if f.AssignableTo(fn, Any()) {
		t.Error("Fake: a Line function must not be assignable to any")
	}
	if !f.AssignableTo(Basic("string"), Any()) || !f.AssignableTo(Named("os", "File"), Named("os", "File")) {
		t.Error("Fake: identical types and any targets are assignable")
	}
	if _, err := f.Member("nope", "X"); err == nil || err.(*Error).Code != CodePackageNotFound {
		t.Errorf("Fake missing package: %v", err)
	}
}
