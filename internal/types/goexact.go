package types

import (
	"encoding/json"
	"strconv"
	"strings"
)

// Exact Go types. Inside a Go slice, map, pointer or type argument Kelp holds
// the Go value itself, so the Kelp type there must say exactly which Go type
// it is. Most do: Go.Int is int, Go.Ptr<T> is *T. Functions, fixed-size
// arrays and unnamed structs do not: a value of one is converted where it
// crosses to or from Go, and the Kelp type of the converted value (a Kelp
// function type, Go.Array<T>, a record) says too little about the Go type.
// Inside a container each has a type constructor of its own, whose name holds
// what a Kelp type cannot say and whose arguments are the exact types of its
// parts. The checker converts such a value where one of the converted type is
// expected, and the other way round. Unnamed interfaces have a constructor of
// this family as well, and are never converted.

// GoExactKind classifies an exact Go type.
type GoExactKind string

const (
	GoExactFunc      GoExactKind = "go=func"
	GoExactArray     GoExactKind = "go=array"
	GoExactStruct    GoExactKind = "go=struct"
	GoExactInterface GoExactKind = "go=interface"
	// GoExactBasic is a basic type that no Kelp type is alone: uintptr, whose
	// values are UInt64, and complex64, whose values are Go.Complex.
	GoExactBasic GoExactKind = "go=basic"
)

// goShape is what the name of an exact constructor holds.
type goShape struct {
	Name     string `json:"n,omitempty"`
	Pkg      string `json:"p,omitempty"`
	Embedded bool   `json:"e,omitempty"`
	Tag      string `json:"t,omitempty"`
	Params   int    `json:"i,omitempty"`
	Results  int    `json:"o,omitempty"`
	Variadic bool   `json:"v,omitempty"`
}

func exactCon(kind GoExactKind, name string, args []Type) Type {
	ks := make([]Kind, len(args))
	for i := range ks {
		ks[i] = KStar
	}
	return Apply(&Con{Name: QName{Module: string(kind), Name: name}, Kind: Arrow(KStar, ks...)}, args...)
}

func shapeName(shapes []goShape) string {
	b, err := json.Marshal(shapes)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// IsGoExact reports whether q is the constructor of an exact Go type.
func (q QName) IsGoExact() bool { return strings.HasPrefix(q.Module, "go=") }

// ExactGo returns the Go type that an exact constructor applied to args is.
// The types of its parts are GoKelpTypes of the arguments.
func ExactGo(q QName, args []Type) (GoType, bool) {
	part := func(i int) GoType { return GoType{Kind: GoKelpType, Kelp: args[i]} }
	if GoExactKind(q.Module) == GoExactArray {
		n, err := strconv.ParseInt(q.Name, 10, 64)
		if err != nil || len(args) != 1 {
			return GoType{}, false
		}
		e := part(0)
		return GoType{Kind: GoArrayType, Len: n, Elem: &e}, true
	}
	if GoExactKind(q.Module) == GoExactBasic {
		return GoType{Kind: GoBasicType, Basic: q.Name}, len(args) == 0
	}
	if !q.IsGoExact() {
		return GoType{}, false
	}
	var shapes []goShape
	if json.Unmarshal([]byte(q.Name), &shapes) != nil {
		return GoType{}, false
	}
	next := 0
	take := func(n int) []GoType {
		out := make([]GoType, 0, n)
		for range n {
			if next < len(args) {
				out = append(out, part(next))
			}
			next++
		}
		return out
	}
	sig := func(s goShape) GoSignature {
		ps := take(s.Params)
		return GoSignature{Params: ps, Results: take(s.Results), Variadic: s.Variadic}
	}
	var t GoType
	switch GoExactKind(q.Module) {
	case GoExactFunc:
		if len(shapes) != 1 {
			return GoType{}, false
		}
		s := sig(shapes[0])
		t = GoType{Kind: GoFuncType, Sig: &s}
	case GoExactStruct:
		t = GoType{Kind: GoStructType}
		for _, s := range shapes {
			f := GoField{Name: s.Name, Pkg: s.Pkg, Embedded: s.Embedded, Tag: s.Tag}
			if ts := take(1); len(ts) == 1 {
				f.Type = ts[0]
			}
			t.Fields = append(t.Fields, f)
		}
	case GoExactInterface:
		t = GoType{Kind: GoInterfaceType}
		for _, s := range shapes {
			t.Methods = append(t.Methods, GoMethod{Name: s.Name, Pkg: s.Pkg, Sig: sig(s)})
		}
	default:
		return GoType{}, false
	}
	return t, next == len(args)
}

// ExactType builds the exact Kelp type of an unnamed Go func, array, struct
// or interface type, given the exact types of its parts.
func ExactType(t *GoType, part func(*GoType) (Type, error)) (Type, error) {
	var args []Type
	add := func(ts []GoType) error {
		for i := range ts {
			a, err := part(&ts[i])
			if err != nil {
				return err
			}
			args = append(args, a)
		}
		return nil
	}
	sig := func(s *GoSignature, shape goShape) (goShape, error) {
		shape.Params, shape.Results, shape.Variadic = len(s.Params), len(s.Results), s.Variadic
		if err := add(s.Params); err != nil {
			return shape, err
		}
		return shape, add(s.Results)
	}
	var shapes []goShape
	switch t.Kind {
	case GoBasicType:
		return exactCon(GoExactBasic, t.Basic, nil), nil
	case GoArrayType:
		if err := add([]GoType{*t.Elem}); err != nil {
			return nil, err
		}
		return exactCon(GoExactArray, strconv.FormatInt(t.Len, 10), args), nil
	case GoFuncType:
		s, err := sig(t.Sig, goShape{})
		if err != nil {
			return nil, err
		}
		return exactCon(GoExactFunc, shapeName([]goShape{s}), args), nil
	case GoStructType:
		if len(t.Fields) == 0 {
			return Unit, nil
		}
		for i := range t.Fields {
			f := &t.Fields[i]
			if err := add([]GoType{f.Type}); err != nil {
				return nil, err
			}
			shapes = append(shapes, goShape{Name: f.Name, Pkg: f.Pkg, Embedded: f.Embedded, Tag: f.Tag})
		}
		return exactCon(GoExactStruct, shapeName(shapes), args), nil
	case GoInterfaceType:
		for i := range t.Methods {
			m := &t.Methods[i]
			s, err := sig(&m.Sig, goShape{Name: m.Name, Pkg: m.Pkg})
			if err != nil {
				return nil, err
			}
			shapes = append(shapes, s)
		}
		return exactCon(GoExactInterface, shapeName(shapes), args), nil
	}
	panic("types: " + t.String() + " has no exact constructor")
}

// GoHiddenPrefix begins the name, in the QName, of a Go type that generated
// code cannot name (GoType.Hidden).
const GoHiddenPrefix = "."

// GoHidden reports whether q is a Go type that generated code cannot name.
func (q QName) GoHidden() bool {
	_, ok := q.GoPackage()
	return ok && strings.HasPrefix(q.Name, GoHiddenPrefix)
}

// HoldsHidden reports whether the Go type that values of t have cannot be
// written in generated code, because a type in it cannot be named. Kelp's own
// types hold such a value as any.
func HoldsHidden(t Type) bool {
	head, args := Spine(Resolve(t))
	c, ok := head.(*Con)
	if !ok {
		return false
	}
	if c.Name.GoHidden() {
		return true
	}
	if _, isGo := c.Name.GoPackage(); !isGo && !c.Name.IsGoExact() && c.Name.Module != GoModule {
		return false
	}
	for _, a := range args {
		if HoldsHidden(a) {
			return true
		}
	}
	return false
}

// writeExact renders an exact Go type the way a program writes it, as far as
// it can.
func (p *Printer) writeExact(b *strings.Builder, q QName, args []Type) {
	t, ok := ExactGo(q, args)
	if !ok {
		b.WriteString("<malformed Go type>")
		return
	}
	switch t.Kind {
	case GoBasicType:
		b.WriteString(t.Basic)
	case GoArrayType:
		b.WriteString(p.qualify(GoArray.Name) + "<")
		p.write(b, t.Elem.Kelp)
		b.WriteString(", " + strconv.FormatInt(t.Len, 10) + ">")
	case GoFuncType:
		p.writeGoFunc(b, t.Sig)
	case GoStructType:
		b.WriteByte('(')
		for i, f := range t.Fields {
			if i > 0 {
				b.WriteString(", ")
			}
			p.write(b, f.Type.Kelp)
			b.WriteString(" " + f.Name)
		}
		b.WriteByte(')')
	default:
		b.WriteString(p.qualify(GoInterface.Name) + "<(")
		for i, m := range t.Methods {
			if i > 0 {
				b.WriteString(", ")
			}
			p.writeGoFunc(b, &m.Sig)
			b.WriteString(" " + m.Name)
		}
		b.WriteString(")>")
	}
}

func (p *Printer) writeGoFunc(b *strings.Builder, s *GoSignature) {
	f := &Func{Effects: &EffectRow{Labels: []Type{&Con{Name: GoEffect, Kind: KEffect}}}, Result: Unit}
	for _, x := range s.Params {
		f.Params = append(f.Params, x.Kelp)
	}
	var rs []Type
	for _, x := range s.Results {
		rs = append(rs, x.Kelp)
	}
	if n := len(rs); n > 0 && Equal(rs[n-1], GoError) {
		rs = rs[:n-1]
		f.Effects.Labels = append(f.Effects.Labels, &App{Fun: &Con{Name: FailEffect, Kind: Arrow(KEffect, KStar)}, Arg: GoError})
	}
	switch len(rs) {
	case 0:
	case 1:
		f.Result = rs[0]
	default:
		f.Result = &Tuple{Elems: rs}
	}
	p.writeFunc(b, f, nil)
}
