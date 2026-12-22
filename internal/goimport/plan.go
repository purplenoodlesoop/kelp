package goimport

import (
	"fmt"
	"sync"

	"kelp/internal/types"
)

// This file turns Go types (types.GoType, already extracted from go/types
// or written by hand in tests) into Kelp types and conversion plans
// (types.GoValue, types.GoFunc, types.GoObject). It is the single place
// where SPEC.md section 9 and the "Go calls" table of doc/architecture.md
// are implemented; the real importer, the cache and the exported
// constructors used to build Fake tables all go through it, so they cannot
// disagree.

// Planner builds Kelp descriptors from Go types. Named, when set, tells it
// the underlying type of a named type (needed for nil checks and for named
// func types); nil, or the answer nil, makes the named type an opaque,
// never-nil value. The real importer passes its type index; tests
// building Fake tables may use the zero Planner.
type Planner struct {
	Named func(t types.GoType) *types.GoType
	// Facts are the facts about Go members; nil means those of the standard
	// library.
	Facts *factList
}

var stdFacts = sync.OnceValue(func() *factList { return newFactList(stdFactList()) })

func (p *Planner) facts() *factList {
	if p == nil || p.Facts == nil {
		return stdFacts()
	}
	return p.Facts
}

// mayBeNil makes a value that the facts say may be nil an Option.
func mayBeNil(v *types.GoValue) {
	if v.Kelp == nil || v.Nullable {
		return
	}
	option := &types.Con{Name: types.OptionName, Kind: types.Arrow(types.KStar, types.KStar)}
	v.Nullable, v.NilCheck, v.Kelp = true, false, types.Apply(option, v.Kelp)
}

// callMode is how a member is called: one that makes errors returns them.
func (p *Planner) callMode(key string) planMode {
	if p.facts().is(key, factErrorValue, -1) {
		return callErrorValue
	}
	return call
}

// applyNullable applies the nullable facts of a function to its results.
func (p *Planner) applyNullable(f *types.GoFunc, key string) {
	if !p.facts().is(key, factNullable, -1) {
		return
	}
	for i := range f.Results {
		if r := &f.Results[i]; p.canBeNil(r.Go) {
			mayBeNil(r)
		}
	}
	f.Result = resultType(f.Results)
}

// canBeNil reports whether Go has a nil of the type.
func (p *Planner) canBeNil(t types.GoType) bool {
	if t.Kind == types.GoNamedType && !IsError(t) {
		if u := p.under(t); u != nil {
			t = *u
		}
	}
	return IsError(t) || nilable(&t) || t.Kind == types.GoSliceType || t.Kind == types.GoMapType || t.Kind == types.GoChanType
}

// under returns the underlying type of a named type, or nil.
func (p *Planner) under(t types.GoType) *types.GoType {
	if p == nil || p.Named == nil {
		return nil
	}
	return p.Named(t)
}

// nilable reports whether a value of a type with underlying type u may be
// nil where that is not a normal value of it.
func nilable(u *types.GoType) bool {
	if u == nil {
		return false
	}
	switch u.Kind {
	case types.GoPointerType, types.GoFuncType, types.GoInterfaceType, types.GoAnyType:
		return true
	}
	// Not a channel: Go gives a nil one on purpose, as the Done of a context
	// that is never cancelled.
	return false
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

// namedType maps a named type, applied to its type arguments.
func namedType(t types.GoType) (types.Type, error) {
	c := NamedCon(t.Pkg, t.Name)
	if t.Hidden {
		c.Name.Name = types.GoHiddenPrefix + t.Name
	}
	if len(t.Args) == 0 {
		return c, nil
	}
	args := make([]types.Type, len(t.Args))
	ks := make([]types.Kind, len(t.Args))
	for i := range t.Args {
		a, err := exactType(&t.Args[i])
		if err != nil {
			return nil, err
		}
		args[i], ks[i] = a, types.KStar
	}
	c.Kind = types.Arrow(types.KStar, ks...)
	return types.Apply(c, args...), nil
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
	case "uint", "uintptr":
		return types.UInt64, true
	case "complex64", "complex128":
		return types.GoComplex, true
	}
	if n := types.NumberOfGo(t.Basic); n != nil {
		return n.Con, true
	}
	return nil, false
}

func basicReason(name string) string {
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
	case t.Basic == "uintptr" || t.Basic == "complex64":
		return types.ConvBasic, types.ConvBasic
	}
	return types.ConvAssert, types.ConvNone
}

// value plans one value position. top is set for the direct parameters
// (and variadic elements) of a called function or method, the only
// positions where any maps to "any Kelp value" (Kelp == nil).
func (p *Planner) value(t types.GoType, dir direction, top bool) (types.GoValue, error) {
	v := types.GoValue{Go: t}
	if dir == toGo {
		v.Conv = types.ConvAssert
	}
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
	case types.GoFuncType:
		mode := wrapGo
		v.Conv, v.NilCheck = types.ConvWrapGoFunc, true
		if dir == toGo {
			mode = wrapKelp
			v.Conv, v.NilCheck = types.ConvWrapKelpFunc, false
		}
		f, err := p.funcPlan(*t.Sig, mode)
		if err != nil {
			return v, err
		}
		v.Func = f
		v.Kelp = f.KelpType()
		return v, nil
	case types.GoAnyType:
		if top && dir == toGo {
			v.Conv = types.ConvNone
			return v, nil // Kelp == nil: any Kelp value of a primitive or Go type
		}
		if dir == toGo {
			v.Conv = types.ConvNone
		}
		v.Kelp = types.GoAny
		v.NilCheck = dir == fromGo
		return v, nil
	case types.GoArrayType:
		e, err := exactType(t.Elem)
		if err != nil {
			return v, err
		}
		v.Kelp = types.Apply(types.GoArray, e)
		v.Conv = types.ConvArrayFromGo
		if dir == toGo {
			v.Conv = types.ConvArrayToGo
		}
		return v, nil
	case types.GoStructType:
		if len(t.Fields) == 0 {
			v.Kelp = types.Unit
			return v, nil
		}
		if unexportedFields(t) {
			break
		}
		r := &types.Record{}
		for _, fd := range t.Fields {
			fv, err := p.value(fd.Type, dir, false)
			if err != nil {
				return v, posErr("field "+fd.Name, err)
			}
			v.Fields = append(v.Fields, types.GoFieldValue{Name: fd.Name, Value: fv})
			r.Fields = append(r.Fields, types.Field{Label: fd.Name, Type: fv.Kelp})
		}
		v.Kelp = types.Zonk(r)
		v.Conv = types.ConvStructFromGo
		if dir == toGo {
			v.Conv = types.ConvStructToGo
		}
		return v, nil
	}
	lt, err := exactType(&t)
	if err != nil {
		return v, err
	}
	v.Kelp = lt
	u := &t
	if t.Kind == types.GoNamedType {
		// A nil error is the normal "no error" value, never a broken promise
		// (decisions-goimport.md), so it is not nil-checked.
		u = nil
		if !IsError(t) {
			u = p.under(t)
		}
	}
	if dir == fromGo {
		// Slices and maps are not checked: nil is their valid empty value in
		// Go.
		v.NilCheck = nilable(u)
	} else if u != nil && u.Kind == types.GoFuncType {
		// A Kelp function may be passed where a named func type is expected;
		// Func tells the emitter how to wrap it.
		if f, err := p.funcPlan(*u.Sig, wrapKelp); err == nil {
			for i := range f.Params {
				if p.facts().is(factKey(t.Pkg, "", t.Name), factNullable, i) {
					mayBeNil(&f.Params[i])
				}
			}
			v.Func = f
		}
	}
	return v, nil
}

// unexportedFields reports whether an unnamed struct has fields that only its
// own package can name, so that no other can build or convert one.
func unexportedFields(t types.GoType) bool {
	for i := range t.Fields {
		if t.Fields[i].Pkg != "" {
			return true
		}
	}
	return false
}

// exactType maps a Go type to the Kelp type that stands for exactly it: what
// Kelp holds inside a container (internal/types/goexact.go). There int is
// Go.Int, because Int is Go's int64 and a []int is not a []int64.
func exactType(t *types.GoType) (types.Type, error) {
	elems := func(con types.Type, ts ...*types.GoType) (types.Type, error) {
		args := make([]types.Type, len(ts))
		for i := range ts {
			a, err := exactType(ts[i])
			if err != nil {
				return nil, err
			}
			args[i] = a
		}
		return types.Apply(con, args...), nil
	}
	switch t.Kind {
	case types.GoBasicType:
		switch t.Basic {
		case "int":
			return types.GoInt, nil
		case "uint":
			return types.GoUInt, nil
		case "uintptr", "complex64":
			return types.ExactType(t, exactType)
		}
		lt, ok := basicKelp(*t)
		if !ok {
			return nil, unsupportedErr("%s", basicReason(t.Basic))
		}
		return lt, nil
	case types.GoNamedType:
		if IsError(*t) {
			return types.GoError, nil
		}
		if t.Pkg == "" {
			return nil, unsupportedErr("Go type %s has no Kelp counterpart", t.Name)
		}
		return namedType(*t)
	case types.GoAnyType:
		return types.GoAny, nil
	case types.GoPointerType:
		return elems(types.GoPtr, t.Elem)
	case types.GoSliceType:
		if t.Elem.Kind == types.GoBasicType && t.Elem.Basic == "uint8" {
			return types.GoBytes, nil
		}
		return elems(types.GoSlice, t.Elem)
	case types.GoMapType:
		return elems(types.GoMap, t.Key, t.Elem)
	case types.GoFuncType, types.GoArrayType, types.GoStructType, types.GoInterfaceType:
		return types.ExactType(t, exactType)
	case types.GoChanType:
		return elems(chanCon[t.Dir], t.Elem)
	case types.GoKelpType:
		return t.Kelp, nil
	case types.GoTypeParamType:
		return nil, unsupportedErr("type parameter %s has no argument", t.Name)
	}
	return nil, unsupportedErr("%s", t.Why)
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
	// errors (the error-value fact): its error result is a plain value.
	callErrorValue
)

// funcPlan plans a signature. A trailing error result is removed and sets
// Error: a call fails with it, and a Kelp function given to Go fails to
// return it. A leading context of a function that Kelp calls is removed and
// sets Context. For a call, any parameters accept any Kelp value; for a
// func-typed value passed to or returned from Go any is Go.Any. An error that Go
// gives a Kelp function is an Option, since Go passes nil for none.
func (p *Planner) funcPlan(sig types.GoSignature, mode planMode) (*types.GoFunc, error) {
	callback := mode == wrapKelp || mode == wrapGo
	f := &types.GoFunc{}
	pdir, rdir := toGo, fromGo
	if mode == wrapKelp {
		pdir, rdir = fromGo, toGo
	}
	params := sig.Params
	if mode != wrapKelp && len(params) > 0 && IsContext(params[0]) {
		f.Context = true
		params = params[1:]
	}
	if sig.Variadic && len(params) > 0 {
		last := params[len(params)-1]
		params = params[:len(params)-1]
		if last.Kind != types.GoSliceType {
			return nil, unsupportedErr("malformed variadic parameter %s", last.String())
		}
		v, err := p.value(*last.Elem, pdir, !callback)
		if err != nil {
			return nil, posErr("variadic parameter "+typeLabel(*last.Elem, "..."), err)
		}
		rest, err := p.value(last, pdir, false)
		if err != nil {
			return nil, posErr("variadic parameter "+typeLabel(*last.Elem, "..."), err)
		}
		f.Variadic, f.Rest = &v, &rest
	}
	for i, t := range params {
		v, err := p.value(t, pdir, !callback)
		if err != nil {
			return nil, posErr(fmt.Sprintf("parameter %d", i+1)+typeLabel(t, " "), err)
		}
		if mode == wrapKelp && IsError(t) {
			mayBeNil(&v) // nil says that there is no error
		}
		if !callback && t.Kind == types.GoSliceType {
			v.Elem = p.element(t)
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

// element plans the items of a slice parameter, or returns nil.
func (p *Planner) element(slice types.GoType) *types.GoValue {
	e, err := p.value(*slice.Elem, toGo, true)
	if err != nil {
		return nil
	}
	return &e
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

// ---------------------------------------------------------------------------
// Objects

// unsupportedReason is the GoObject.Unsupported text; the checker's
// diagnostic names the object itself.
func unsupportedReason(_ string, err error) string {
	return err.Error()
}

// Func returns the descriptor of package-level function pkg.name.
//
// The trailing-error rule applies unless the facts say that the function
// makes errors.
func (p *Planner) Func(pkg, name string, sig types.GoSignature) *types.GoObject {
	return p.Generic(pkg, name, nil, sig)
}

// Generic is Func for a function with type parameters. Its plan mentions them
// as type variables, which a call replaces.
func (p *Planner) Generic(pkg, name string, params []types.GoTypeParam, sig types.GoSignature) *types.GoObject {
	o := &types.GoObject{Kind: types.GoObjFunc, Pkg: pkg, Name: name}
	args := setTypeParams(o, nil, params)
	key := factKey(pkg, "", name)
	f, err := p.funcPlan(sig.Subst(args), p.callMode(key))
	if err != nil {
		o.Unsupported = unsupportedReason("func "+pkg+"."+name, err)
		return o
	}
	p.applyNullable(f, key)
	// A parameter of a type S ~[]E is a slice as well.
	planned := sig.Params
	if f.Context {
		planned = planned[1:]
	}
	for i, t := range planned {
		if t.Kind != types.GoTypeParamType || i >= len(f.Params) {
			continue
		}
		if ts := o.TypeParams[t.Index].Terms; len(ts) == 1 && ts[0].Type.Kind == types.GoSliceType {
			f.Params[i].Elem = p.element(ts[0].Type)
		}
	}
	o.Func = f
	return o
}

// Method returns the descriptor of method name, declared in package pkg,
// selected on a value of Go type recv.
func (p *Planner) Method(recv types.GoType, pkg, name string, sig types.GoSignature) *types.GoObject {
	return p.genericMethod(recv, pkg, ownerName(recv), name, nil, nil, sig)
}

// ownerName names the type of a receiver.
func ownerName(recv types.GoType) string {
	if recv.Kind == types.GoPointerType {
		return recv.Elem.Name
	}
	return recv.Name
}

// genericMethod is Method for a method with type parameters params, declared
// by the type owner and selected on a type with type arguments args.
func (p *Planner) genericMethod(recv types.GoType, pkg, owner, name string, args []types.GoType, params []types.GoTypeParam, sig types.GoSignature) *types.GoObject {
	r := recv
	o := &types.GoObject{Kind: types.GoObjMethod, Pkg: pkg, Name: name, Recv: &r}
	if len(params) > 0 {
		args = setTypeParams(o, args, params)
	}
	sig = sig.Subst(args)
	key := factKey(pkg, owner, name)
	f, err := p.funcPlan(sig, p.callMode(key))
	if err != nil {
		o.Unsupported = unsupportedReason("method ("+recv.String()+")."+name, err)
		return o
	}
	p.applyNullable(f, key)
	o.Func = f
	return o
}

func (p *Planner) read(o *types.GoObject, what, key string, t types.GoType) *types.GoObject {
	v, err := p.value(t, fromGo, false)
	if err != nil {
		o.Unsupported = unsupportedReason(what, err)
		return o
	}
	if p.facts().is(key, factNullable, -1) {
		mayBeNil(&v)
	}
	o.Value = &v
	return o
}

// Var returns the descriptor of package-level variable pkg.name of type t.
func (p *Planner) Var(pkg, name string, t types.GoType) *types.GoObject {
	return p.read(&types.GoObject{Kind: types.GoObjVar, Pkg: pkg, Name: name}, "var "+pkg+"."+name, factKey(pkg, "", name), t)
}

// Const returns the descriptor of constant pkg.name of type t (for an
// untyped constant, its default type) with exact value val.
func (p *Planner) Const(pkg, name string, t types.GoType, val string) *types.GoObject {
	return p.read(&types.GoObject{Kind: types.GoObjConst, Pkg: pkg, Name: name, Const: val}, "const "+pkg+"."+name, "", t)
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
	return p.field(recv, pkg, ownerName(recv), name, t)
}

func (p *Planner) field(recv types.GoType, pkg, owner, name string, t types.GoType) *types.GoObject {
	r := recv
	return p.read(&types.GoObject{Kind: types.GoObjField, Pkg: pkg, Name: name, Recv: &r}, "field ("+recv.String()+")."+name, factKey(pkg, owner, name), t)
}

// setTypeParams gives an object its type parameters, each with a variable,
// and returns the types to put in their place, after those of outer.
func setTypeParams(o *types.GoObject, outer []types.GoType, params []types.GoTypeParam) []types.GoType {
	args := append([]types.GoType(nil), outer...)
	for i, tp := range params {
		tp.Var = &types.Var{Name: tp.Name, ID: i + 1, Kind: types.KStar}
		o.TypeParams = append(o.TypeParams, tp)
		args = append(args, types.GoType{Kind: types.GoKelpType, Kelp: tp.Var})
	}
	for i := range o.TypeParams {
		tp := &o.TypeParams[i]
		tp.Methods = substMethods(tp.Methods, args)
		if tp.Terms != nil {
			ts := make([]types.GoTerm, len(tp.Terms))
			for j, t := range tp.Terms {
				ts[j] = types.GoTerm{Tilde: t.Tilde, Type: t.Type.Subst(args)}
			}
			tp.Terms = ts
		}
	}
	return args
}

// Type returns the descriptor of the type member pkg.name whose Go type is
// t: the named type itself, or for an alias the type it denotes.
func (p *Planner) Type(pkg, name string, t types.GoType) *types.GoObject {
	return p.GenericType(pkg, name, nil, t)
}

// GenericType is Type for a type with type parameters, which its Type
// mentions as their variables. A type that is not a struct or an interface has
// a conversion, Func, from a value of its underlying type.
func (p *Planner) GenericType(pkg, name string, params []types.GoTypeParam, t types.GoType) *types.GoObject {
	o := &types.GoObject{Kind: types.GoObjType, Pkg: pkg, Name: name}
	args := setTypeParams(o, nil, params)
	if t.Kind == types.GoNamedType && len(params) > 0 && len(t.Args) == 0 {
		t.Args = args
	}
	t = t.Subst(args)
	v, err := p.value(t, fromGo, false)
	if err != nil {
		o.Unsupported = unsupportedReason("type "+pkg+"."+name, err)
		return o
	}
	o.Type = v.Kelp
	if t.Kind != types.GoNamedType || IsError(t) {
		return o
	}
	u := p.under(t)
	if u == nil || u.Kind == types.GoStructType && len(u.Fields) > 0 || isInterface(*u) {
		return o
	}
	if from, err := p.value(*u, toGo, false); err == nil {
		v.NilCheck = false
		o.Func = &types.GoFunc{Params: []types.GoValue{from}, Results: []types.GoValue{v}, Result: v.Kelp, Pure: true}
	}
	return o
}

// Plan plans a value of Go type t crossing to Kelp or to Go.
func (p *Planner) Plan(t types.GoType, toKelp bool) (types.GoValue, error) {
	if toKelp {
		return p.value(t, fromGo, false)
	}
	// A field of type any takes what a parameter of that type does.
	return p.value(t, toGo, true)
}

// Unsupported returns a member descriptor that exists but cannot be used.
func Unsupported(kind types.GoObjectKind, pkg, name, reason string) *types.GoObject {
	return &types.GoObject{Kind: kind, Pkg: pkg, Name: name, Unsupported: reason}
}

// KelpType maps a Go type to the Kelp type of its values, with the
// planner's knowledge of named types.
func (p *Planner) KelpType(t types.GoType) (types.Type, error) {
	v, err := p.Plan(t, true)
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

// Array returns [n]elem.
func Array(n int64, elem types.GoType) types.GoType {
	return types.GoType{Kind: types.GoArrayType, Len: n, Elem: &elem}
}

// Any returns any.
func Any() types.GoType { return types.GoType{Kind: types.GoAnyType} }
