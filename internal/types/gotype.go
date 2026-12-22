package types

import "strings"

// This file describes Go types and Go package members in a form that the
// checker can reason about and core can carry to the emitter, without
// either depending on go/types. internal/goimport produces these values
// from go/packages; nothing else constructs them except tests.

// GoKind classifies a GoType.
type GoKind uint8

const (
	// GoUnsupportedType is a Go type that v0 cannot map (other numeric types,
	// channels, arrays, unnamed structs, non-empty unnamed interfaces,
	// generic types). Why says which.
	GoUnsupportedType GoKind = iota
	// GoBasicType is a predeclared basic type: Basic is its go/types name with
	// aliases resolved ("int32" for rune, "uint8" for byte).
	GoBasicType
	// GoNamedType is a defined (named) type: Pkg.Name. The predeclared "error"
	// is GoNamedType with Pkg "" and Name "error".
	GoNamedType
	// GoPointerType is *Elem.
	GoPointerType
	// GoSliceType is []Elem. []byte is GoSliceType of GoBasicType "uint8".
	GoSliceType
	// GoMapType is map[Key]Elem.
	GoMapType
	// GoFuncType is an unnamed func type with signature Sig.
	GoFuncType
	// GoAnyType is any / interface{}.
	GoAnyType
	// GoChanType is a channel of Elem in direction Dir.
	GoChanType
	// GoStructType is the unnamed struct without fields, struct{}.
	GoStructType
)

// GoChanDir is the direction of a channel type.
type GoChanDir uint8

const (
	GoChanBoth GoChanDir = iota
	GoChanSend
	GoChanReceive
)

// GoType is a Go type.
type GoType struct {
	Kind  GoKind
	Basic string // GoBasicType
	// Rune is set on the basic type int32 where Go code writes rune: the two
	// are one Go type, but a rune is a Kelp Char and an int32 an Int32.
	Rune bool         `json:",omitempty"`
	Pkg  string       // GoNamedType: import path; "" for error
	Name string       // GoNamedType
	Elem *GoType      // GoPointerType, GoSliceType, GoMapType (value), GoChanType
	Key  *GoType      // GoMapType
	Sig  *GoSignature // GoFuncType
	Dir  GoChanDir    // GoChanType
	Why  string       // GoUnsupportedType: reason, for diagnostics
}

// GoSignature is a raw Go function signature. For a variadic function the
// last parameter has its slice type ([]T), as in go/types.
type GoSignature struct {
	Params   []GoType
	Results  []GoType
	Variadic bool
}

// String renders the type in Go syntax with full import paths
// ("*net/http.Request", "map[string][]byte", "func(int) error"). It is
// deterministic and used in diagnostics and dumps.
func (t *GoType) String() string {
	var b strings.Builder
	t.write(&b)
	return b.String()
}

func (t *GoType) write(b *strings.Builder) {
	switch t.Kind {
	case GoBasicType:
		b.WriteString(t.Basic)
	case GoNamedType:
		if t.Pkg != "" {
			b.WriteString(t.Pkg)
			b.WriteByte('.')
		}
		b.WriteString(t.Name)
	case GoPointerType:
		b.WriteByte('*')
		t.Elem.write(b)
	case GoSliceType:
		b.WriteString("[]")
		t.Elem.write(b)
	case GoMapType:
		b.WriteString("map[")
		t.Key.write(b)
		b.WriteByte(']')
		t.Elem.write(b)
	case GoFuncType:
		b.WriteString("func")
		t.Sig.write(b)
	case GoAnyType:
		b.WriteString("any")
	case GoChanType:
		switch t.Dir {
		case GoChanSend:
			b.WriteString("chan<- ")
		case GoChanReceive:
			b.WriteString("<-chan ")
		default:
			b.WriteString("chan ")
		}
		if t.Elem.Kind == GoChanType && t.Elem.Dir == GoChanReceive {
			b.WriteByte('(')
			t.Elem.write(b)
			b.WriteByte(')')
			return
		}
		t.Elem.write(b)
	case GoStructType:
		b.WriteString("struct{}")
	default:
		b.WriteString("<unsupported")
		if t.Why != "" {
			b.WriteString(": ")
			b.WriteString(t.Why)
		}
		b.WriteByte('>')
	}
}

func (s *GoSignature) write(b *strings.Builder) {
	b.WriteByte('(')
	for i := range s.Params {
		if i > 0 {
			b.WriteString(", ")
		}
		if s.Variadic && i == len(s.Params)-1 && s.Params[i].Kind == GoSliceType {
			b.WriteString("...")
			s.Params[i].Elem.write(b)
			continue
		}
		s.Params[i].write(b)
	}
	b.WriteByte(')')
	switch len(s.Results) {
	case 0:
	case 1:
		b.WriteByte(' ')
		s.Results[0].write(b)
	default:
		b.WriteString(" (")
		for i := range s.Results {
			if i > 0 {
				b.WriteString(", ")
			}
			s.Results[i].write(b)
		}
		b.WriteByte(')')
	}
}

// GoConv says how a value crosses the boundary between Kelp and Go, where the
// Go types on the two sides may differ (int against Int's int64, functions).
// Conversions
// for parameters run Kelp to Go; for results, fields, variables and
// constants they run Go to Kelp. doc/architecture.md, "Go calls", gives the
// Go code the emitter writes for each.
type GoConv uint8

const (
	// ConvNone passes the value unchanged: a Go result already is a valid
	// Kelp value (string, bool, float64, int32, int64, and every opaque Go
	// value), and a Kelp value passed to an any parameter needs nothing.
	ConvNone GoConv = iota
	// ConvAssert passes a Kelp value to a parameter of its own Go type or of
	// one it is assignable to: basic types that need no numeric change and
	// every opaque Go type, interfaces included.
	ConvAssert
	// ConvIntToGo converts an Int to a Go int parameter: int(x).
	ConvIntToGo
	// ConvIntFromGo converts a Go int result to Int: int64(r).
	ConvIntFromGo
	// ConvUIntToGo and ConvUIntFromGo do the same between UInt64 and Go's uint.
	ConvUIntToGo
	ConvUIntFromGo
	// ConvCharToGo converts a Char to a Go rune. ConvCharFromGo converts back,
	// and stops the program when the rune is no character (-1, a surrogate).
	ConvCharToGo
	ConvCharFromGo
	// ConvWrapKelpFunc wraps a Kelp function value as a Go func of the
	// parameter's type; GoValue.Func describes the callback's own
	// conversions (its parameters convert Go to Kelp, its results Kelp to
	// Go).
	ConvWrapKelpFunc
	// ConvWrapGoFunc wraps a Go func result as a Kelp function value;
	// GoValue.Func describes the conversions.
	ConvWrapGoFunc
)

// GoValue describes one value position at the Go boundary: a parameter, a
// result, or the value read from a variable, constant or field.
type GoValue struct {
	Go GoType
	// Kelp is the Kelp type of the position. It is nil for a parameter of
	// type any, which accepts any Kelp value of a primitive or Go type.
	Kelp Type
	Conv GoConv
	// Func is set for ConvWrapKelpFunc and ConvWrapGoFunc. It is also set
	// on a ConvAssert parameter whose Go type is a named func type
	// (http.HandlerFunc): when the checker accepted a Kelp function there
	// (Importer.AssignableTo), the emitter wraps it as for ConvWrapKelpFunc
	// with this plan and converts the func literal to the named type;
	// an argument that already is a Go value of the named type is asserted.
	Func *GoFunc
	// NilCheck is set on results (and variable or field reads) of pointer,
	// interface or func type, named or not: the emitted code checks the
	// value right after the call and stops the program with a message
	// naming the Go object when it is nil. Slices and maps are not checked
	// (nil is their valid empty value, SPEC.md section 9), nor are values
	// of type error: nil is the normal "no error" value. Inside a
	// ConvWrapKelpFunc plan it is set on the callback's parameters, which
	// are the values arriving from Go there.
	NilCheck bool
}

// GoFunc is the Kelp view of a Go function or method signature.
type GoFunc struct {
	// Params are the fixed parameters, without the receiver and without a
	// variadic parameter.
	Params []GoValue
	// Variadic describes one element of the variadic parameter (T of
	// ...T); nil when the function is not variadic. A call may pass zero
	// or more extra arguments, each converted with it.
	Variadic *GoValue
	// Results are the Go results without a trailing error. Zero results
	// give (), one gives its value, several give a tuple in order.
	Results []GoValue
	// Error is set when a trailing error result was removed: the call has
	// the effect Fail<Go.Error> and performs Fail.raise(err) when err != nil.
	// In the plan of a Kelp function given to Go it is the other way round:
	// the function has the effect, and its failure is the error Go gets.
	Error bool
	// Context is set when a leading context.Context parameter was removed: the
	// call has the effect Async and is given the context of its scope. In the
	// plan of a Kelp function given to Go such a parameter stays.
	Context bool
	// Result is the Kelp result type described by Results: (), the single
	// result's Kelp type, or a Tuple of them.
	//
	// The Kelp function type of a call is then
	// Result fn[Go](Params[i].Kelp, ...), plus Fail<Go.Error> when Error is
	// set and Async when Context is. The checker
	// builds it per use, substituting a fresh type for each any-typed
	// parameter and appending the variadic arguments.
	Result Type
	// Pure is set when the Go function is pure (SPEC.md section 9): its
	// parameters, receiver and results are immutable values and it has no
	// side effects, so the call needs no Go effect. A pure function may
	// still panic or not terminate (doc/decisions-goimport.md, "Purity").
	// Never set in the plan of a callback.
	Pure bool
	// ImpureReason says why a function or method is not pure, for
	// diagnostics and the importer's debug printer; empty when Pure.
	ImpureReason string
}

// GoObjectKind classifies a Go package member or selector target.
type GoObjectKind uint8

const (
	GoObjFunc   GoObjectKind = iota // package-level function
	GoObjVar                        // package-level variable
	GoObjConst                      // package-level constant
	GoObjType                       // named type
	GoObjMethod                     // method, via a selector on a value
	GoObjField                      // struct field, via a selector on a value
)

// GoObject is a resolved Go package member or selector.
type GoObject struct {
	Kind GoObjectKind
	// Pkg is the import path of the package that declares the object.
	Pkg  string
	Name string
	// Recv is, for methods and fields, the Go type of the receiver value the
	// selector was resolved on (the static type the emitter asserts the
	// receiver to before selecting). Promoted fields and methods are
	// selected by name; Go resolves the path.
	Recv *GoType
	// Func is set for functions and methods.
	Func *GoFunc
	// Value is set for variables, constants and fields: the value read.
	// Reading a variable or field has the Go effect; reading a constant is
	// pure. Untyped constants have their default Go type.
	Value *GoValue
	// Const is, for constants, the exact value as go/constant prints it.
	Const string
	// Untyped is set for an untyped numeric constant, which takes the type
	// expected of it like a Kelp literal. Const then has every digit.
	Untyped bool
	// Type is set for GoObjType: the Kelp type the Go type maps to (a *Con
	// with a "go:" QName). Func is then the conversion Type(value), when the
	// type is a named number type.
	Type Type
	// Unsupported is non-empty when the member exists but cannot be used in
	// v0; it is the reason, and using the member is a diagnostic.
	Unsupported string
}

// String renders "pkg.Name", or "(recv).Name" for methods and fields.
func (o *GoObject) String() string {
	if o.Recv != nil {
		return "(" + o.Recv.String() + ")." + o.Name
	}
	return o.Pkg + "." + o.Name
}
