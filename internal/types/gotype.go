package types

import (
	"strconv"
	"strings"
)

// This file describes Go types and Go package members in a form that the
// checker can reason about and core can carry to the emitter, without
// either depending on go/types. internal/goimport produces these values
// from go/packages; nothing else constructs them except tests.

// GoKind classifies a GoType.
type GoKind uint8

const (
	// GoUnsupportedType is a Go type that no value can have (a constraint
	// interface). Why says which.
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
	// GoArrayType is [Len]Elem.
	GoArrayType
	// GoChanType is a channel of Elem in direction Dir.
	GoChanType
	// GoStructType is an unnamed struct with Fields.
	GoStructType
	// GoInterfaceType is an unnamed interface with Methods, sorted by name.
	GoInterfaceType
	// GoTypeParamType is type parameter Index, called Name, of the generic
	// function or type it occurs in.
	GoTypeParamType
	// GoKelpType is the Go type that values of the Kelp type Kelp have: a type
	// argument of a generic function or type, which need not have a Go name.
	// It never occurs in what the importer extracts, only in what it answers.
	GoKelpType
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
	Kind GoKind `json:"k"`
	// Rune is set on the basic type int32 where Go code writes rune: the two
	// are one Go type, but a rune is a Kelp Char and an int32 an Int32.
	Rune    bool         `json:"u,omitempty"`
	Basic   string       `json:"b,omitempty"`   // GoBasicType
	Pkg     string       `json:"p,omitempty"`   // GoNamedType: import path; "" for error
	Name    string       `json:"n,omitempty"`   // GoNamedType, GoTypeParamType
	Args    []GoType     `json:"a,omitempty"`   // GoNamedType: the type arguments of a generic type
	Elem    *GoType      `json:"e,omitempty"`   // pointer, slice, array, channel, map (value)
	Key     *GoType      `json:"m,omitempty"`   // GoMapType
	Sig     *GoSignature `json:"s,omitempty"`   // GoFuncType
	Len     int64        `json:"l,omitempty"`   // GoArrayType
	Dir     GoChanDir    `json:"d,omitempty"`   // GoChanType
	Fields  []GoField    `json:"f,omitempty"`   // GoStructType
	Methods []GoMethod   `json:"i,omitempty"`   // GoInterfaceType
	Index   int          `json:"x,omitempty"`   // GoTypeParamType
	Why     string       `json:"why,omitempty"` // GoUnsupportedType: reason, for diagnostics
	// Hidden is set on a named type that generated code cannot name: it is
	// unexported, or belongs to a package that cannot be imported.
	Hidden bool `json:"h,omitempty"`
	Kelp   Type `json:"-"` // GoKelpType
}

// GoField is a field of a struct type.
type GoField struct {
	Name string `json:"n"`
	// Pkg is the import path of the package an unexported field belongs to,
	// and empty for an exported field.
	Pkg      string `json:"p,omitempty"`
	Embedded bool   `json:"e,omitempty"`
	Tag      string `json:"t,omitempty"`
	Type     GoType `json:"y"`
}

// GoMethod is a method of an interface type.
type GoMethod struct {
	Name string      `json:"n"`
	Pkg  string      `json:"p,omitempty"` // as in GoField
	Sig  GoSignature `json:"s"`
}

// GoTypeParam is a type parameter of a generic Go function or type.
type GoTypeParam struct {
	Name string `json:"n"`
	// Comparable requires type arguments that == can compare.
	Comparable bool `json:"c,omitempty"`
	// Methods are the methods a type argument must have.
	Methods []GoMethod `json:"m,omitempty"`
	// Terms are the types a type argument may be; nil means any type.
	Terms []GoTerm `json:"t,omitempty"`
	// Var is the type variable that stands for the parameter in a GoObject.
	Var *Var `json:"-"`
}

// GoTerm is one type of a constraint: Type itself or, with Tilde, every type
// whose underlying type is Type.
type GoTerm struct {
	Tilde bool   `json:"t,omitempty"`
	Type  GoType `json:"y"`
}

// GoSignature is a raw Go function signature. For a variadic function the
// last parameter has its slice type ([]T), as in go/types.
type GoSignature struct {
	Params   []GoType `json:"p,omitempty"`
	Results  []GoType `json:"r,omitempty"`
	Variadic bool     `json:"v,omitempty"`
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
		if len(t.Args) > 0 {
			b.WriteByte('[')
			for i := range t.Args {
				if i > 0 {
					b.WriteString(", ")
				}
				t.Args[i].write(b)
			}
			b.WriteByte(']')
		}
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
	case GoArrayType:
		b.WriteString("[" + strconv.FormatInt(t.Len, 10) + "]")
		t.Elem.write(b)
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
		b.WriteString("struct{")
		for i := range t.Fields {
			f := &t.Fields[i]
			if i > 0 {
				b.WriteString("; ")
			}
			if !f.Embedded {
				if f.Pkg != "" {
					b.WriteString(f.Pkg + ".")
				}
				b.WriteString(f.Name + " ")
			}
			f.Type.write(b)
			if f.Tag != "" {
				b.WriteString(" " + strconv.Quote(f.Tag))
			}
		}
		b.WriteByte('}')
	case GoInterfaceType:
		b.WriteString("interface{")
		for i := range t.Methods {
			m := &t.Methods[i]
			if i > 0 {
				b.WriteString("; ")
			}
			if m.Pkg != "" {
				b.WriteString(m.Pkg + ".")
			}
			b.WriteString(m.Name)
			m.Sig.write(b)
		}
		b.WriteByte('}')
	case GoTypeParamType:
		b.WriteString(t.Name)
	case GoKelpType:
		b.WriteString((&Printer{Qualify: QName.String}).Type(t.Kelp))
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
	// ConvBasic converts between basic types of one kind, either way: uintptr
	// and UInt64, complex64 and Go.Complex.
	ConvBasic
	// ConvWrapKelpFunc wraps a Kelp function value as a Go func of the
	// parameter's type; GoValue.Func describes the callback's own
	// conversions (its parameters convert Go to Kelp, its results Kelp to
	// Go). When the callback returns an error the Kelp function fails
	// instead, and Func.Error is set.
	ConvWrapKelpFunc
	// ConvWrapGoFunc wraps a Go func result as a Kelp function value;
	// GoValue.Func describes the conversions.
	ConvWrapGoFunc
	// ConvArrayToGo turns a Go.Array, which knows its size at run time, into
	// a Go array, and stops the program when the size differs. ConvArrayFromGo
	// copies a Go array into a Go.Array.
	ConvArrayToGo
	ConvArrayFromGo
	// ConvStructToGo builds an unnamed Go struct from an anonymous record and
	// ConvStructFromGo a record from a struct, field by field as
	// GoValue.Fields says.
	ConvStructToGo
	ConvStructFromGo
)

// GoFieldValue is the conversion of one field of an unnamed struct.
type GoFieldValue struct {
	Name  string
	Value GoValue
}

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
	// Fields is set for ConvStructToGo and ConvStructFromGo, in the order of
	// the struct.
	Fields []GoFieldValue
	// Nullable is set on a result, field or variable that may be nil by the
	// facts (kelp.facts): it arrives as an Option without being asked for.
	Nullable bool
	// ReadOnly is set on a slice parameter that the function is proved, or
	// declared, not to write to: a Kelp array may be passed there.
	ReadOnly bool
	// Elem is set on a slice parameter of a function: how the items of a Kelp
	// array given there become the items of the slice.
	Elem *GoValue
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
	// Rest describes the same parameter as one Go slice: what a variadic
	// callback receives its extra arguments as, and what a variadic Go
	// function used as a value takes. Set whenever Variadic is.
	Rest *GoValue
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
	// PureCopied is set when a call is pure if every slice parameter is given
	// a Kelp array, which the call copies, and every type argument is a type
	// of immutable values.
	PureCopied bool
	// PureFresh is PureCopied for a function that returns a slice of its own
	// making: the call is pure when, besides, that slice is only read, and at
	// once, by the function of Std.Go that the call is an argument of.
	PureFresh bool
	// Slices are the slice parameters that PureCopied and PureFresh are
	// about, those of a named slice type included.
	Slices []int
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
	GoObjCall                       // a Go function value being called: the receiver is called itself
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
	// Reading a variable or field has the Go effect, unless the variable is
	// Constant; reading a constant is pure. Untyped constants have their default Go type.
	Value *GoValue
	// Constant is set on a variable that nothing in the program changes, nor
	// what it holds: reading it has no effect.
	Constant bool
	// Const is, for constants, the exact value as go/constant prints it.
	Const string
	// Untyped is set for an untyped numeric constant, which takes the type
	// expected of it like a Kelp literal. Const then has every digit.
	Untyped bool
	// Type is set for GoObjType: the Kelp type the Go type maps to (a *Con
	// with a "go:" QName). Func is then the conversion Type(value), for a type
	// that has one.
	Type Type
	// TypeParams are the type parameters of a generic function or type. The
	// plans mention them as their Vars; a call substitutes them (Instantiate).
	TypeParams []GoTypeParam
	// TypeArgs are the types that a call gives the type parameters. Builtin
	// marks a function built into Go, which takes no written ones.
	TypeArgs []Type
	Builtin  bool
	// Spread is set on a call of a variadic function whose last argument is
	// the slice of the extra arguments, f(xs...) in Go.
	Spread bool
	// Addr is set on a variable or field of a struct type that must not be
	// copied: what is read is a pointer to it.
	Addr bool
	// PtrRecv is set on a method declared on a pointer and selected on a
	// value: it runs on a copy of the value, which nobody else has.
	PtrRecv bool
	// MayWrite is set together with PtrRecv unless the method is proved, or
	// declared, not to write to its receiver.
	MayWrite bool
	// ViaPtr is set on a field reached through a pointer, so that reading it
	// has the Go effect; a field of a struct held by value is read purely.
	ViaPtr bool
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

// Subst replaces the type parameters in t by args, by index.
func (t GoType) Subst(args []GoType) GoType {
	if len(args) == 0 {
		return t
	}
	return t.Map(func(x GoType) (GoType, bool) {
		if x.Kind == GoTypeParamType && x.Index < len(args) {
			return args[x.Index], true
		}
		return x, false
	})
}

// Map rebuilds t from the outside in: f gives a replacement and true, or
// false to go on with the parts of the type.
func (t GoType) Map(f func(GoType) (GoType, bool)) GoType {
	if r, ok := f(t); ok {
		return r
	}
	list := func(ts []GoType) []GoType {
		if ts == nil {
			return nil
		}
		out := make([]GoType, len(ts))
		for i := range ts {
			out[i] = ts[i].Map(f)
		}
		return out
	}
	one := func(p *GoType) *GoType {
		if p == nil {
			return nil
		}
		e := p.Map(f)
		return &e
	}
	t.Args, t.Elem, t.Key = list(t.Args), one(t.Elem), one(t.Key)
	if t.Sig != nil {
		s := t.Sig.Map(f)
		t.Sig = &s
	}
	if t.Fields != nil {
		fs := make([]GoField, len(t.Fields))
		for i, fd := range t.Fields {
			fd.Type = fd.Type.Map(f)
			fs[i] = fd
		}
		t.Fields = fs
	}
	if t.Methods != nil {
		ms := make([]GoMethod, len(t.Methods))
		for i, m := range t.Methods {
			m.Sig = m.Sig.Map(f)
			ms[i] = m
		}
		t.Methods = ms
	}
	return t
}

// Map applies GoType.Map to every type of the signature.
func (s GoSignature) Map(f func(GoType) (GoType, bool)) GoSignature {
	out := GoSignature{Variadic: s.Variadic, Params: make([]GoType, len(s.Params)), Results: make([]GoType, len(s.Results))}
	for i := range s.Params {
		out.Params[i] = s.Params[i].Map(f)
	}
	for i := range s.Results {
		out.Results[i] = s.Results[i].Map(f)
	}
	return out
}

// Subst is GoType.Subst for every type of the signature.
func (s GoSignature) Subst(args []GoType) GoSignature {
	return s.Map(func(x GoType) (GoType, bool) {
		if x.Kind == GoTypeParamType && x.Index < len(args) {
			return args[x.Index], true
		}
		return x, false
	})
}

// KelpType is the type of the Kelp function that a plan describes:
// Result fn[Go](Params), with Fail<Go.Error> when Error is set. A variadic
// function takes a Go.Slice for its last parameter.
func (f *GoFunc) KelpType() *Func {
	ps := make([]Type, 0, len(f.Params)+1)
	for i := range f.Params {
		ps = append(ps, f.Params[i].KelpOrAny())
	}
	if f.Rest != nil {
		ps = append(ps, f.Rest.Kelp)
	}
	row := &EffectRow{}
	if f.Error {
		row.Labels = append(row.Labels, &App{Fun: &Con{Name: FailEffect, Kind: Arrow(KEffect, KStar)}, Arg: GoError})
	}
	row.Labels = append(row.Labels, &Con{Name: GoEffect, Kind: KEffect})
	if f.Context {
		row.Labels = append([]Type{&Con{Name: AsyncEffect, Kind: KEffect}}, row.Labels...)
	}
	return &Func{Params: ps, Result: f.Result, Effects: row}
}

// KelpOrAny is the Kelp type of the position, Go.Any when it accepts any
// value.
func (v *GoValue) KelpOrAny() Type {
	if v.Kelp == nil {
		return GoAny
	}
	return v.Kelp
}

// MapKelp returns a copy of the object whose Kelp types are mapped by f, also
// inside its Go types.
func (o *GoObject) MapKelp(f func(Type) Type) *GoObject {
	c := *o
	if o.Recv != nil {
		r := o.Recv.mapKelp(f)
		c.Recv = &r
	}
	c.Func = o.Func.mapKelp(f)
	if o.Value != nil {
		v := o.Value.MapKelp(f)
		c.Value = &v
	}
	if o.Type != nil {
		c.Type = f(o.Type)
	}
	if o.TypeArgs != nil {
		c.TypeArgs = make([]Type, len(o.TypeArgs))
		for i, t := range o.TypeArgs {
			c.TypeArgs[i] = f(t)
		}
	}
	return &c
}

func (t GoType) mapKelp(f func(Type) Type) GoType {
	return t.Map(func(x GoType) (GoType, bool) {
		if x.Kind != GoKelpType {
			return x, false
		}
		x.Kelp = f(x.Kelp)
		return x, true
	})
}

// MapKelp is GoObject.MapKelp for one value.
func (v GoValue) MapKelp(f func(Type) Type) GoValue {
	v.Go = v.Go.mapKelp(f)
	if v.Kelp != nil {
		v.Kelp = f(v.Kelp)
	}
	v.Func = v.Func.mapKelp(f)
	if v.Elem != nil {
		e := v.Elem.MapKelp(f)
		v.Elem = &e
	}
	if v.Fields != nil {
		fs := make([]GoFieldValue, len(v.Fields))
		for i, fd := range v.Fields {
			fs[i] = GoFieldValue{Name: fd.Name, Value: fd.Value.MapKelp(f)}
		}
		v.Fields = fs
	}
	return v
}

func (fn *GoFunc) mapKelp(f func(Type) Type) *GoFunc {
	if fn == nil {
		return nil
	}
	c := *fn
	list := func(vs []GoValue) []GoValue {
		out := make([]GoValue, len(vs))
		for i := range vs {
			out[i] = vs[i].MapKelp(f)
		}
		return out
	}
	c.Params, c.Results = list(fn.Params), list(fn.Results)
	if fn.Variadic != nil {
		v := fn.Variadic.MapKelp(f)
		c.Variadic = &v
	}
	if fn.Rest != nil {
		v := fn.Rest.MapKelp(f)
		c.Rest = &v
	}
	if fn.Result != nil {
		c.Result = f(fn.Result)
	}
	return &c
}

// MapKelp is GoObject.MapKelp for a type parameter's constraint.
func (p GoTypeParam) MapKelp(f func(Type) Type) GoTypeParam {
	if p.Methods != nil {
		ms := make([]GoMethod, len(p.Methods))
		for i, m := range p.Methods {
			t := GoType{Kind: GoFuncType, Sig: &m.Sig}.mapKelp(f)
			m.Sig = *t.Sig
			ms[i] = m
		}
		p.Methods = ms
	}
	if p.Terms != nil {
		ts := make([]GoTerm, len(p.Terms))
		for i, t := range p.Terms {
			ts[i] = GoTerm{Tilde: t.Tilde, Type: t.Type.mapKelp(f)}
		}
		p.Terms = ts
	}
	return p
}
