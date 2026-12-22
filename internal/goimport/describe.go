package goimport

import (
	"fmt"
	"io"
	"strings"

	"kelp/internal/types"
)

// Lister is an Importer that can also enumerate what it knows; both Real
// and Fake implement it.
type Lister interface {
	Importer
	// ListMembers lists a package's exported members, sorted by name.
	ListMembers(pkgPath string) ([]*types.GoObject, error)
}

var (
	_ Lister = (*Real)(nil)
	_ Lister = (*Fake)(nil)
)

// Describe prints everything Kelp sees in a Go package: every exported
// member with its Kelp type, Go type and conversion plan, or the reason it
// is unavailable, and under each type the fields and methods of its values.
// It is how imports are debugged:
//
//	nix develop -c go run ./internal/goimport/describe net/http
//	nix develop -c go test ./internal/goimport -run TestDescribe -describe=net/http
func Describe(w io.Writer, imp Lister, pkgPath string) error {
	p, err := imp.Package(pkgPath)
	if err != nil {
		return err
	}
	members, err := imp.ListMembers(pkgPath)
	if err != nil {
		return err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "package %s (%s)\n", p.Path, p.Name)
	for _, o := range members {
		b.WriteString("\n")
		b.WriteString(DescribeObject(o))
		if o.Kind != types.GoObjType || o.Unsupported != "" {
			continue
		}
		recv := ExactGoType(o.Type)
		if recv.Kind != types.GoNamedType || recv.Pkg != o.Pkg || recv.Name != o.Name {
			continue // an alias: its target is described where it is declared
		}
		for _, s := range imp.ListSelectors(recv) {
			b.WriteString(indent(DescribeObject(s)))
		}
	}
	_, err = io.WriteString(w, b.String())
	return err
}

func indent(s string) string {
	lines := strings.SplitAfter(s, "\n")
	var b strings.Builder
	for _, l := range lines {
		if l != "" {
			b.WriteString("  " + l)
		}
	}
	return b.String()
}

var objKinds = map[types.GoObjectKind]string{
	types.GoObjFunc: "func", types.GoObjVar: "var", types.GoObjConst: "const",
	types.GoObjType: "type", types.GoObjMethod: "method", types.GoObjField: "field",
}

// DescribeObject renders one member or selector over one or more lines,
// each ending in a newline:
//
//	func net/http.Get: Go.Ptr<net/http.Response> fn[Fail<Go.Error>, Go](String)
//	    go:   func(string) (*net/http.Response, error)
//	    conv: (assert) -> (-+nil) fail
//
// Conversions: "-" none, "assert", "int>go", "int>kelp", "wrap-kelp[plan]",
// "wrap-go[plan]", "any" for a parameter accepting any Kelp value; "+nil"
// marks a nil check; "fail" a removed trailing error. A read of a variable
// or field has the Go effect; a constant read is pure.
func DescribeObject(o *types.GoObject) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s%s: ", objKinds[o.Kind], o.String(), typeParams(o.TypeParams))
	if o.Unsupported != "" {
		fmt.Fprintf(&b, "unavailable: %s\n", o.Unsupported)
		return b.String()
	}
	switch {
	case o.Kind == types.GoObjType && o.Type != nil:
		b.WriteString(types.TypeString(o.Type) + "\n")
		if o.Func != nil {
			b.WriteString("    from: " + types.TypeString(o.Func.Params[0].Kelp) + "\n")
		}
	case o.Func != nil:
		b.WriteString(KelpSignature(o.Func) + "\n")
		b.WriteString("    go:   " + goSignature(o.Func) + "\n")
		b.WriteString("    conv: " + planString(o.Func) + "\n")
		b.WriteString("    pure: " + pureString(o.Func) + "\n")
	case o.Value != nil:
		b.WriteString(types.TypeString(o.Value.Kelp))
		if o.Kind == types.GoObjConst {
			b.WriteString(" = " + o.Const)
			if o.Untyped {
				b.WriteString(" (untyped)")
			}
		}
		b.WriteString("\n    go:   " + o.Value.Go.String() + "\n")
		b.WriteString("    conv: " + convString(*o.Value) + "\n")
	default:
		b.WriteString("<empty>\n")
	}
	return b.String()
}

// typeParams renders "[S ~[]E, E comparable]", or "".
func typeParams(ps []types.GoTypeParam) string {
	if len(ps) == 0 {
		return ""
	}
	out := make([]string, len(ps))
	for i, p := range ps {
		var limits []string
		if p.Comparable {
			limits = append(limits, "comparable")
		}
		for _, m := range p.Methods {
			limits = append(limits, m.Name+goFunc(&m.Sig))
		}
		if p.Terms != nil {
			ts := make([]string, len(p.Terms))
			for j, t := range p.Terms {
				if t.Tilde {
					ts[j] = "~"
				}
				ts[j] += t.Type.String()
			}
			limits = append(limits, strings.Join(ts, " | "))
		}
		if limits == nil {
			limits = []string{"any"}
		}
		out[i] = p.Name + " " + strings.Join(limits, "; ")
	}
	return "[" + strings.Join(out, ", ") + "]"
}

func goFunc(s *types.GoSignature) string {
	t := types.GoType{Kind: types.GoFuncType, Sig: s}
	return strings.TrimPrefix(t.String(), "func")
}

func pureString(f *types.GoFunc) string {
	switch {
	case f.Pure:
		return "yes"
	case f.ImpureReason == "":
		return "no (not analysed)"
	}
	return "no: " + f.ImpureReason
}

// KelpSignature renders the Kelp type of a call: parameters accepting any
// Kelp value print as "any", the variadic parameter as "...T".
func KelpSignature(f *types.GoFunc) string {
	ps := make([]types.Type, 0, len(f.Params)+1)
	for _, p := range f.Params {
		ps = append(ps, kelpOrAny(p))
	}
	if f.Variadic != nil {
		ps = append(ps, &types.Var{Name: "..." + types.TypeString(kelpOrAny(*f.Variadic))})
	}
	return types.TypeString(&types.Func{Params: ps, Result: f.Result, Effects: f.KelpType().Effects})
}

func kelpOrAny(v types.GoValue) types.Type {
	if v.Kelp == nil {
		return &types.Var{Name: "any"}
	}
	return v.Kelp
}

func goSignature(f *types.GoFunc) string {
	sig := types.GoSignature{Variadic: f.Variadic != nil}
	if f.Context {
		sig.Params = append(sig.Params, Named("context", "Context"))
	}
	for _, p := range f.Params {
		sig.Params = append(sig.Params, p.Go)
	}
	if f.Variadic != nil {
		sig.Params = append(sig.Params, Slice(f.Variadic.Go))
	}
	for _, r := range f.Results {
		sig.Results = append(sig.Results, r.Go)
	}
	if f.Error {
		sig.Results = append(sig.Results, ErrorType())
	}
	t := types.GoType{Kind: types.GoFuncType, Sig: &sig}
	return t.String()
}

func planString(f *types.GoFunc) string {
	var ps []string
	for _, p := range f.Params {
		ps = append(ps, convString(p))
	}
	if f.Variadic != nil {
		ps = append(ps, "..."+convString(*f.Variadic))
	}
	var rs []string
	for _, r := range f.Results {
		rs = append(rs, convString(r))
	}
	s := "(" + strings.Join(ps, ", ") + ") -> (" + strings.Join(rs, ", ") + ")"
	if f.Error {
		s += " fail"
	}
	if f.Context {
		s += " async"
	}
	return s
}

var convNames = map[types.GoConv]string{
	types.ConvNone: "-", types.ConvAssert: "assert", types.ConvIntToGo: "int>go",
	types.ConvIntFromGo: "int>kelp", types.ConvUIntToGo: "uint>go", types.ConvUIntFromGo: "uint>kelp",
	types.ConvCharToGo: "char>go", types.ConvCharFromGo: "char>kelp", types.ConvBasic: "convert", types.ConvWrapKelpFunc: "wrap-kelp", types.ConvWrapGoFunc: "wrap-go",
	types.ConvArrayToGo: "array>go", types.ConvArrayFromGo: "array>kelp",
	types.ConvStructToGo: "struct>go", types.ConvStructFromGo: "struct>kelp",
}

func convString(v types.GoValue) string {
	s := convNames[v.Conv]
	if v.Kelp == nil {
		s = "any"
	}
	if v.Func != nil {
		s += "[" + planString(v.Func) + "]"
	}
	if v.Fields != nil {
		var fs []string
		for _, f := range v.Fields {
			fs = append(fs, f.Name+" "+convString(f.Value))
		}
		s += "{" + strings.Join(fs, ", ") + "}"
	}
	if v.NilCheck {
		s += "+nil"
	}
	return s
}
