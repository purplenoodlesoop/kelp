package goimport

import (
	"fmt"
	"strings"

	"kelp/internal/types"
)

// This file turns Go types (types.GoType, already extracted from go/types
// or written by hand in tests) into Kelp types and conversion plans
// (types.GoValue, types.GoFunc, types.GoObject). It is the single place
// where SPEC.md section 9 and the "Go calls" table of doc/architecture.md
// are implemented; the real importer, the cache and the exported
// constructors used to build Fake tables all go through it, so they cannot
// disagree.

// UnderKind classifies the underlying type of a Go named type, as far as
// planning needs it: whether its values can be nil and whether it is a
// named func type that a Kelp function can be converted to.
type UnderKind uint8

const (
	// UnderOther is any underlying type that is never nil: basic types,
	// structs, arrays, channels are treated as such (channels can be nil
	// but are unsupported in v0, so their named types are opaque).
	UnderOther UnderKind = iota
	UnderPointer
	UnderSlice
	UnderMap
	UnderFunc
	UnderInterface
)

// Underlying describes the underlying type of a Go named type.
type Underlying struct {
	Kind UnderKind
	// Sig is the underlying signature when Kind is UnderFunc.
	Sig *types.GoSignature
	// Number is the underlying basic type of a named number type ("int64" for
	// time.Duration), and "" for other types.
	Number string
}

// Planner builds Kelp descriptors from Go types. Named, when set, tells it
// the underlying type of a named type (needed for nil checks and for named
// func types); nil, or an answer of UnderOther, makes the named type an
// opaque, never-nil value. The real importer passes its type index; tests
// building Fake tables may use the zero Planner.
type Planner struct {
	Named func(pkg, name string) Underlying
	// ErrorValues lists the functions whose trailing error result is a
	// plain value; nil means ErrorValueFuncs.
	ErrorValues ErrorValueList
}

func (p *Planner) errorValues() ErrorValueList {
	if p == nil || p.ErrorValues == nil {
		return ErrorValueFuncs
	}
	return p.ErrorValues
}

// ErrorValueList names package-level functions that build or transform
// errors: for them the trailing-error rule does not apply and the error is
// returned as a plain Go.Error value (SPEC.md section 9). A signature
// cannot tell errors.New from db.Ping, so this is data. Keys are import
// paths; a value of {"*"} lists every function of the package.
type ErrorValueList map[string][]string

// Has reports whether pkg.name is listed.
func (l ErrorValueList) Has(pkg, name string) bool {
	for _, n := range l[pkg] {
		if n == "*" || n == name {
			return true
		}
	}
	return false
}

// With returns a copy of l extended by more (for a per-package override
// file).
func (l ErrorValueList) With(more ErrorValueList) ErrorValueList {
	out := ErrorValueList{}
	for _, m := range []ErrorValueList{l, more} {
		for pkg, names := range m {
			out[pkg] = append(append([]string(nil), out[pkg]...), names...)
		}
	}
	return out
}

// ErrorValueFuncs is the built-in list: every function of package errors,
// and fmt.Errorf.
var ErrorValueFuncs = ErrorValueList{
	"errors": {"*"},
	"fmt":    {"Errorf"},
}

func (p *Planner) under(pkg, name string) Underlying {
	if p == nil || p.Named == nil {
		return Underlying{}
	}
	return p.Named(pkg, name)
}

// direction of a value position.
type direction uint8

const (
	toGo   direction = iota // parameter, callback result: Kelp value converted to Go
	fromGo                  // result, read, callback parameter: Go value converted to Kelp
)

var (
	goEffectCon = &types.Con{Name: types.GoEffect, Kind: types.KEffect}
	failCon     = &types.Con{Name: types.FailEffect, Kind: types.Arrow(types.KEffect, types.KStar)}
)

// GoRow returns the effect row [Go].
func GoRow() *types.EffectRow {
	return &types.EffectRow{Labels: []types.Type{goEffectCon}}
}

// GoFailRow returns the effect row [Fail<Go.Error>, Go], labels in
// normalized (QName) order.
func GoFailRow() *types.EffectRow {
	return &types.EffectRow{Labels: []types.Type{&types.App{Fun: failCon, Arg: types.GoError}, goEffectCon}}
}

// NamedCon returns the opaque Kelp type constructor of Go named type
// pkg.name.
func NamedCon(pkg, name string) *types.Con {
	return &types.Con{Name: types.GoQName(pkg, name), Kind: types.KStar}
}

// IsError reports whether t is the predeclared error type.
func IsError(t types.GoType) bool {
	return t.Kind == types.GoNamedType && t.Pkg == "" && t.Name == "error"
}

// ErrorType is the predeclared error type.
func ErrorType() types.GoType { return types.GoType{Kind: types.GoNamedType, Name: "error"} }

// IsContext reports whether t is context.Context.
func IsContext(t types.GoType) bool {
	return t.Kind == types.GoNamedType && t.Pkg == "context" && t.Name == "Context"
}

// unsupportedErr builds the error for an unmappable type.
func unsupportedErr(format string, args ...any) *Error {
	return &Error{Code: CodeUnsupportedType, Message: fmt.Sprintf(format, args...)}
}

// basicKelp maps a basic type to the Kelp type of a direct parameter or
// result.
func basicKelp(t types.GoType) (types.Type, bool) {
	if t.Rune {
		return types.Char, true
	}
	switch t.Basic {
	case "string":
		return types.String, true
	case "bool":
		return types.Bool, true
	case "int":
		return types.Int, true
	case "uint":
		return types.UInt64, true
	}
	if n := types.NumberOfGo(t.Basic); n != nil {
		return n.Con, true
	}
	return nil, false
}

func basicReason(name string) string {
	switch {
	case strings.HasPrefix(name, "complex"):
		return fmt.Sprintf("Go type %s: complex numbers are not supported yet", name)
	case name == "unsafe.Pointer":
		return "Go type unsafe.Pointer is not supported"
	}
	return fmt.Sprintf("Go type %s has no Kelp counterpart", name)
}

// basicConvs are the conversions of the basic types whose Kelp values have
// another Go type.
func basicConvs(t types.GoType) (toGo, fromGo types.GoConv) {
	switch {
	case t.Rune:
		return types.ConvCharToGo, types.ConvCharFromGo
	case t.Basic == "int":
		return types.ConvIntToGo, types.ConvIntFromGo
	case t.Basic == "uint":
		return types.ConvUIntToGo, types.ConvUIntFromGo
	}
	return types.ConvAssert, types.ConvNone
}

// value plans one value position. top is set for the direct parameters
// (and variadic elements) of a called function or method, the only
// positions where any maps to "any Kelp value" (Kelp == nil).
func (p *Planner) value(t types.GoType, dir direction, top bool) (types.GoValue, error) {
	v := types.GoValue{Go: t}
	switch t.Kind {
	case types.GoBasicType:
		lt, ok := basicKelp(t)
		if !ok {
			return v, unsupportedErr("%s", basicReason(t.Basic))
		}
		v.Kelp = lt
		to, from := basicConvs(t)
		v.Conv = from
		if dir == toGo {
			v.Conv = to
		}
		return v, nil
	case types.GoNamedType:
		if IsError(t) {
			v.Kelp = types.GoError
			if dir == toGo {
				v.Conv = types.ConvAssert
			}
			// A nil error is the normal "no error" value, never a broken
			// promise (decisions-goimport.md), so it is not nil-checked.
			return v, nil
		}
		if t.Pkg == "" {
			return v, unsupportedErr("Go type %s has no Kelp counterpart", t.Name)
		}
		v.Kelp = NamedCon(t.Pkg, t.Name)
		u := p.under(t.Pkg, t.Name)
		if dir == toGo {
			v.Conv = types.ConvAssert
			if u.Kind == UnderFunc && u.Sig != nil {
				// A Kelp function may be passed where a named func type
				// is expected (Go assignability of an unnamed func
				// value); Func tells the emitter how to wrap it.
				if f, err := p.funcPlan(*u.Sig, wrapKelp); err == nil {
					v.Func = f
				}
			}
		} else {
			// Slices and maps are not checked: nil is their valid empty
			// value in Go.
			v.NilCheck = u.Kind == UnderPointer || u.Kind == UnderFunc || u.Kind == UnderInterface
		}
		return v, nil
	case types.GoStructType:
		v.Kelp = types.Unit
		return v, nil
	case types.GoPointerType, types.GoSliceType, types.GoMapType, types.GoChanType:
		// A nil channel is not checked: Go gives one on purpose, as the Done
		// of a context that is never cancelled.
		lt, err := p.container(t)
		if err != nil {
			return v, err
		}
		v.Kelp = lt
		if dir == toGo {
			v.Conv = types.ConvAssert
		} else {
			v.NilCheck = t.Kind == types.GoPointerType
		}
		return v, nil
	case types.GoFuncType:
		mode := wrapGo
		if dir == toGo {
			mode = wrapKelp
		}
		f, err := p.funcPlan(*t.Sig, mode)
		if err != nil {
			return v, err
		}
		v.Func = f
		v.Kelp = funcKelpType(f)
		if dir == toGo {
			v.Conv = types.ConvWrapKelpFunc
		} else {
			v.Conv = types.ConvWrapGoFunc
			v.NilCheck = true
		}
		return v, nil
	case types.GoAnyType:
		if top && dir == toGo {
			return v, nil // Kelp == nil: any Kelp value of a primitive or Go type
		}
		v.Kelp = types.GoAny
		if dir == fromGo {
			v.NilCheck = true
		}
		return v, nil
	}
	why := t.Why
	if why == "" {
		why = "unsupported Go type"
	}
	return v, unsupportedErr("%s", why)
}

// container maps a pointer, slice or map type. Their values are held by
// Kelp as the Go value itself, so the element types must map to Kelp
// types injectively: Go's int is the opaque Go.Int there (Int is Go's
// int64, and a Go []int is not a []int64), uint likewise, and func types are
// refused (their Kelp types merge int and int64).
func (p *Planner) container(t types.GoType) (types.Type, error) {
	elem := func(e types.GoType) (types.Type, error) {
		switch e.Kind {
		case types.GoBasicType:
			// Kelp holds the container as the Go value itself, so Go's int
			// and uint keep types of their own there (Int is int64).
			switch e.Basic {
			case "int":
				return types.GoInt, nil
			case "uint":
				return types.GoUInt, nil
			}
			lt, ok := basicKelp(e)
			if !ok {
				return nil, unsupportedErr("Go type %s: %s", t.String(), basicReason(e.Basic))
			}
			return lt, nil
		case types.GoFuncType:
			return nil, unsupportedErr("Go type %s: func types inside a pointer, slice, map or channel are not supported in v0", t.String())
		case types.GoAnyType:
			return types.GoAny, nil
		case types.GoNamedType:
			if IsError(e) {
				return types.GoError, nil
			}
			if e.Pkg == "" {
				return nil, unsupportedErr("Go type %s has no Kelp counterpart", e.Name)
			}
			return NamedCon(e.Pkg, e.Name), nil
		case types.GoStructType:
			return types.Unit, nil
		case types.GoPointerType, types.GoSliceType, types.GoMapType, types.GoChanType:
			return p.container(e)
		}
		why := e.Why
		if why == "" {
			why = "unsupported Go type"
		}
		return nil, unsupportedErr("%s", why)
	}
	switch t.Kind {
	case types.GoChanType:
		e, err := elem(*t.Elem)
		if err != nil {
			return nil, err
		}
		return types.Apply(chanCon[t.Dir], e), nil
	case types.GoPointerType:
		e, err := elem(*t.Elem)
		if err != nil {
			return nil, err
		}
		return types.Apply(types.GoPtr, e), nil
	case types.GoSliceType:
		if t.Elem.Kind == types.GoBasicType && t.Elem.Basic == "uint8" {
			return types.GoBytes, nil
		}
		e, err := elem(*t.Elem)
		if err != nil {
			return nil, err
		}
		return types.Apply(types.GoSlice, e), nil
	default:
		k, err := elem(*t.Key)
		if err != nil {
			return nil, err
		}
		e, err := elem(*t.Elem)
		if err != nil {
			return nil, err
		}
		return types.Apply(types.GoMap, k, e), nil
	}
}

var chanCon = map[types.GoChanDir]*types.Con{
	types.GoChanBoth: types.Chan, types.GoChanSend: types.ChanSend, types.GoChanReceive: types.ChanReceive,
}

// planMode says what a signature is planned for.
type planMode uint8

const (
	// call: a Go function or method called from Kelp.
	call planMode = iota
	// wrapKelp: a Kelp function wrapped as a Go func (ConvWrapKelpFunc):
	// Go calls it, so its parameters convert Go to Kelp and its results
	// Kelp to Go.
	wrapKelp
	// wrapGo: a Go func value wrapped as a Kelp function (ConvWrapGoFunc):
	// Kelp calls it like a Go function.
	wrapGo
	// callErrorValue: a call of a function that builds or transforms
	// errors (ErrorValueFuncs): its error result is a plain value.
	callErrorValue
)

// funcPlan plans a signature. A trailing error result is removed and sets
// Error: a call fails with it, and a Kelp function given to Go fails to
// return it. A leading context of a function that Kelp calls is removed and
// sets Context. For a call, any parameters accept any Kelp value; for a
// func-typed value passed to or returned from Go any is Go.Any, and variadic
// signatures are refused.
func (p *Planner) funcPlan(sig types.GoSignature, mode planMode) (*types.GoFunc, error) {
	callback := mode == wrapKelp || mode == wrapGo
	f := &types.GoFunc{}
	params := sig.Params
	if sig.Variadic && len(params) > 0 {
		last := params[len(params)-1]
		params = params[:len(params)-1]
		if callback {
			return nil, unsupportedErr("variadic func type func%s is not supported as a callback in v0", sigString(sig))
		}
		if last.Kind != types.GoSliceType {
			return nil, unsupportedErr("malformed variadic parameter %s", last.String())
		}
		v, err := p.value(*last.Elem, toGo, true)
		if err != nil {
			return nil, posErr("variadic parameter "+typeLabel(*last.Elem, "..."), err)
		}
		f.Variadic = &v
	}
	if mode != wrapKelp && len(params) > 0 && IsContext(params[0]) {
		f.Context = true
		params = params[1:]
	}
	pdir, rdir := toGo, fromGo
	if mode == wrapKelp {
		pdir, rdir = fromGo, toGo
	}
	for i, t := range params {
		v, err := p.value(t, pdir, !callback)
		if err != nil {
			return nil, posErr(fmt.Sprintf("parameter %d", i+1)+typeLabel(t, " "), err)
		}
		f.Params = append(f.Params, v)
	}
	results := sig.Results
	if mode != callErrorValue && len(results) > 0 && IsError(results[len(results)-1]) {
		f.Error = true
		results = results[:len(results)-1]
	}
	for i, t := range results {
		v, err := p.value(t, rdir, false)
		if err != nil {
			return nil, posErr(fmt.Sprintf("result %d", i+1)+typeLabel(t, " "), err)
		}
		f.Results = append(f.Results, v)
	}
	f.Result = resultType(f.Results)
	if f.Params == nil {
		f.Params = []types.GoValue{}
	}
	if f.Results == nil {
		f.Results = []types.GoValue{}
	}
	return f, nil
}

// typeLabel renders " (T)" after a position, unless T contains an
// unsupported part (whose reason follows anyway).
func typeLabel(t types.GoType, prefix string) string {
	if hasUnsupported(t) {
		return ""
	}
	if prefix == "..." {
		return "(..." + t.String() + ")"
	}
	return " (" + t.String() + ")"
}

func posErr(pos string, err error) error {
	e, ok := err.(*Error)
	if !ok {
		return err
	}
	return &Error{Code: e.Code, Message: pos + ": " + e.Message}
}

func resultType(rs []types.GoValue) types.Type {
	switch len(rs) {
	case 0:
		return types.Unit
	case 1:
		return rs[0].Kelp
	}
	elems := make([]types.Type, len(rs))
	for i, r := range rs {
		elems[i] = r.Kelp
	}
	return &types.Tuple{Elems: elems}
}

// funcKelpType is the Kelp type of a callback plan:
// "result fn[Go](params)", with Fail<Go.Error> when Error is set and Async
// when Context is. Callback plans have no any-typed (nil) parameters.
func funcKelpType(f *types.GoFunc) *types.Func {
	ps := make([]types.Type, len(f.Params))
	for i, v := range f.Params {
		ps[i] = v.Kelp
	}
	return &types.Func{Params: ps, Result: f.Result, Effects: funcRow(f)}
}

// funcRow is the effects of a planned function.
func funcRow(f *types.GoFunc) *types.EffectRow {
	row := GoRow()
	if f.Error {
		row = GoFailRow()
	}
	if f.Context {
		row.Labels = append([]types.Type{&types.Con{Name: types.AsyncEffect, Kind: types.KEffect}}, row.Labels...)
	}
	return row
}

func sigString(s types.GoSignature) string {
	t := types.GoType{Kind: types.GoFuncType, Sig: &s}
	return strings.TrimPrefix(t.String(), "func")
}

// ---------------------------------------------------------------------------
// Objects

// unsupportedReason is the GoObject.Unsupported text; the checker's
// diagnostic names the object itself.
func unsupportedReason(_ string, err error) string {
	return err.Error()
}

// Func returns the descriptor of package-level function pkg.name.
//
// The trailing-error rule applies unless the function is listed as an
// error constructor (the Planner's ErrorValues, else ErrorValueFuncs).
func (p *Planner) Func(pkg, name string, sig types.GoSignature) *types.GoObject {
	o := &types.GoObject{Kind: types.GoObjFunc, Pkg: pkg, Name: name}
	mode := call
	if p.errorValues().Has(pkg, name) {
		mode = callErrorValue
	}
	f, err := p.funcPlan(sig, mode)
	if err != nil {
		o.Unsupported = unsupportedReason("func "+pkg+"."+name, err)
		return o
	}
	o.Func = f
	return o
}

// Method returns the descriptor of method name, declared in package pkg,
// selected on a value of Go type recv.
func (p *Planner) Method(recv types.GoType, pkg, name string, sig types.GoSignature) *types.GoObject {
	r := recv
	o := &types.GoObject{Kind: types.GoObjMethod, Pkg: pkg, Name: name, Recv: &r}
	f, err := p.funcPlan(sig, call)
	if err != nil {
		o.Unsupported = unsupportedReason("method ("+recv.String()+")."+name, err)
		return o
	}
	o.Func = f
	return o
}

func (p *Planner) read(o *types.GoObject, what string, t types.GoType) *types.GoObject {
	v, err := p.value(t, fromGo, false)
	if err != nil {
		o.Unsupported = unsupportedReason(what, err)
		return o
	}
	o.Value = &v
	return o
}

// Var returns the descriptor of package-level variable pkg.name of type t.
func (p *Planner) Var(pkg, name string, t types.GoType) *types.GoObject {
	return p.read(&types.GoObject{Kind: types.GoObjVar, Pkg: pkg, Name: name}, "var "+pkg+"."+name, t)
}

// Const returns the descriptor of constant pkg.name of type t (for an
// untyped constant, its default type) with exact value val.
func (p *Planner) Const(pkg, name string, t types.GoType, val string) *types.GoObject {
	return p.read(&types.GoObject{Kind: types.GoObjConst, Pkg: pkg, Name: name, Const: val}, "const "+pkg+"."+name, t)
}

// UntypedConst returns the descriptor of an untyped numeric constant: t is
// its default type and val its value with every digit.
func (p *Planner) UntypedConst(pkg, name string, t types.GoType, val string) *types.GoObject {
	o := p.Const(pkg, name, t, val)
	o.Untyped = true
	return o
}

// Field returns the descriptor of field name, declared in package pkg,
// selected on a value of Go type recv.
func (p *Planner) Field(recv types.GoType, pkg, name string, t types.GoType) *types.GoObject {
	r := recv
	return p.read(&types.GoObject{Kind: types.GoObjField, Pkg: pkg, Name: name, Recv: &r}, "field ("+recv.String()+")."+name, t)
}

// Type returns the descriptor of the type member pkg.name whose Go type is
// t: the named type itself, or for an alias the type it denotes.
func (p *Planner) Type(pkg, name string, t types.GoType) *types.GoObject {
	o := &types.GoObject{Kind: types.GoObjType, Pkg: pkg, Name: name}
	lt, err := p.KelpType(t)
	if err != nil {
		o.Unsupported = unsupportedReason("type "+pkg+"."+name, err)
		return o
	}
	o.Type = lt
	if t.Kind == types.GoNamedType {
		if n := p.under(t.Pkg, t.Name).Number; n != "" {
			// The conversion Type(value).
			f, err := p.funcPlan(types.GoSignature{Params: []types.GoType{Basic(n)}, Results: []types.GoType{t}}, call)
			if err == nil {
				f.Pure = true
				o.Func = f
			}
		}
	}
	return o
}

// Unsupported returns a member descriptor that exists but cannot be used.
func Unsupported(kind types.GoObjectKind, pkg, name, reason string) *types.GoObject {
	return &types.GoObject{Kind: kind, Pkg: pkg, Name: name, Unsupported: reason}
}

// KelpType maps a Go type to the Kelp type of its values, with the
// planner's knowledge of named types.
func (p *Planner) KelpType(t types.GoType) (types.Type, error) {
	v, err := p.value(t, fromGo, false)
	if err != nil {
		return nil, err
	}
	return v.Kelp, nil
}

// The zero planner, for the package-level constructors.
var zeroPlanner Planner

// FuncObject returns the descriptor of a package-level function as the real
// importer builds it, for Fake tables. Named types in sig are treated as
// opaque, never-nil values; use a Planner to describe them.
func FuncObject(pkg, name string, sig types.GoSignature) *types.GoObject {
	return zeroPlanner.Func(pkg, name, sig)
}

// MethodObject is FuncObject for a method selected on recv.
func MethodObject(recv types.GoType, pkg, name string, sig types.GoSignature) *types.GoObject {
	return zeroPlanner.Method(recv, pkg, name, sig)
}

// VarObject is FuncObject for a package-level variable.
func VarObject(pkg, name string, t types.GoType) *types.GoObject {
	return zeroPlanner.Var(pkg, name, t)
}

// UntypedConstObject is FuncObject for an untyped numeric constant.
func UntypedConstObject(pkg, name string, t types.GoType, val string) *types.GoObject {
	return zeroPlanner.UntypedConst(pkg, name, t, val)
}

// ConstObject is FuncObject for a constant.
func ConstObject(pkg, name string, t types.GoType, val string) *types.GoObject {
	return zeroPlanner.Const(pkg, name, t, val)
}

// FieldObject is FuncObject for a struct field selected on recv.
func FieldObject(recv types.GoType, pkg, name string, t types.GoType) *types.GoObject {
	return zeroPlanner.Field(recv, pkg, name, t)
}

// TypeObject returns the descriptor of the named type pkg.name.
func TypeObject(pkg, name string) *types.GoObject {
	return zeroPlanner.Type(pkg, name, types.GoType{Kind: types.GoNamedType, Pkg: pkg, Name: name})
}

// Go type shorthands, for tests and Fake tables.

// Basic returns the basic Go type name.
func Basic(name string) types.GoType { return types.GoType{Kind: types.GoBasicType, Basic: name} }

// Named returns the Go named type pkg.name.
func Named(pkg, name string) types.GoType {
	return types.GoType{Kind: types.GoNamedType, Pkg: pkg, Name: name}
}

// Rune returns the basic type int32 written rune.
func Rune() types.GoType { return types.GoType{Kind: types.GoBasicType, Basic: "int32", Rune: true} }

// Pointer returns *elem.
func Pointer(elem types.GoType) types.GoType {
	return types.GoType{Kind: types.GoPointerType, Elem: &elem}
}

// Slice returns []elem.
func Slice(elem types.GoType) types.GoType {
	return types.GoType{Kind: types.GoSliceType, Elem: &elem}
}

// Map returns map[key]elem.
func Map(key, elem types.GoType) types.GoType {
	return types.GoType{Kind: types.GoMapType, Key: &key, Elem: &elem}
}

// Chan returns a channel type.
func Chan(dir types.GoChanDir, elem types.GoType) types.GoType {
	return types.GoType{Kind: types.GoChanType, Dir: dir, Elem: &elem}
}

// Func returns the unnamed func type with the given signature.
func Func(params, results []types.GoType, variadic bool) types.GoType {
	return types.GoType{Kind: types.GoFuncType, Sig: &types.GoSignature{Params: params, Results: results, Variadic: variadic}}
}

// Any returns any.
func Any() types.GoType { return types.GoType{Kind: types.GoAnyType} }
