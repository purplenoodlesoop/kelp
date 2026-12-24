package goimport

import (
	"fmt"
	"go/constant"
	gotypes "go/types"
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"

	"kelp/internal/types"
)

// translator extracts a pkgDesc from a type-checked package.
type translator struct {
	// mainModule is the module path of the user's project: packages
	// internal to it may be named by generated code, other internal
	// packages may not.
	mainModule string
	descs      map[string]*typeDesc
	queued     map[*gotypes.TypeName]bool
	pending    []*gotypes.Named
	// keyOnly suppresses queueing while translating what Kelp never sees
	// (unexported methods and fields).
	keyOnly bool
	// own numbers the type parameters of a generic method, which follow those
	// of the type it belongs to.
	own map[*gotypes.TypeParam]int
}

func translate(pkg *gotypes.Package, mainModule string) *pkgDesc {
	tr := &translator{mainModule: mainModule, descs: map[string]*typeDesc{}, queued: map[*gotypes.TypeName]bool{}}
	d := &pkgDesc{Path: pkg.Path(), Name: pkg.Name(), Members: []memberDesc{}}
	scope := pkg.Scope()
	for _, name := range scope.Names() { // sorted
		obj := scope.Lookup(name)
		if !obj.Exported() {
			continue
		}
		d.Members = append(d.Members, tr.member(obj))
	}
	for len(tr.pending) > 0 {
		n := tr.pending[0]
		tr.pending = tr.pending[1:]
		td := tr.typeDesc(n)
		tr.descs[td.key()] = td
	}
	d.Types = make([]*typeRef, 0, len(tr.descs))
	for key, td := range tr.descs {
		d.Types = append(d.Types, &typeRef{key: key, d: td})
	}
	sort.Slice(d.Types, func(i, j int) bool { return d.Types[i].key < d.Types[j].key })
	return d
}

func (tr *translator) member(obj gotypes.Object) memberDesc {
	m := memberDesc{Name: obj.Name()}
	switch obj := obj.(type) {
	case *gotypes.Func:
		m.Kind = types.GoObjFunc
		sig := obj.Type().(*gotypes.Signature)
		m.TypeParams = tr.typeParams(sig.TypeParams())
		s := tr.sig(sig)
		m.Sig = &s
	case *gotypes.Var:
		m.Kind = types.GoObjVar
		t := tr.goType(obj.Type())
		m.Type = &t
	case *gotypes.Const:
		m.Kind = types.GoObjConst
		m.Const = constString(obj.Val())
		ct := obj.Type()
		if b, ok := ct.(*gotypes.Basic); ok && b.Info()&gotypes.IsUntyped != 0 {
			ct = gotypes.Default(b)
			if b.Kind() == gotypes.UntypedInt || b.Kind() == gotypes.UntypedFloat {
				m.Untyped = true
				m.Const = exactNumber(obj.Val())
				if reason := untypedReason(obj.Val(), b.Kind()); reason != "" {
					m.Unsupported = reason
					return m
				}
				t := tr.goType(ct)
				m.Type = &t
				return m
			}
		}
		if reason := constReason(obj.Val(), ct); reason != "" {
			m.Unsupported = reason
			return m
		}
		t := tr.goType(ct)
		m.Type = &t
	case *gotypes.TypeName:
		m.Kind = types.GoObjType
		ot := obj.Type()
		if a, ok := ot.(*gotypes.Alias); ok {
			m.TypeParams = tr.typeParams(a.TypeParams())
		} else if n, ok := ot.(*gotypes.Named); ok {
			m.TypeParams = tr.typeParams(n.TypeParams())
		}
		if it, ok := ot.Underlying().(*gotypes.Interface); ok && !it.IsMethodSet() {
			m.Unsupported = "it is a constraint, which limits the type arguments of generic functions and types; Go has no values of such a type"
			return m
		}
		t := tr.goType(ot)
		m.Type = &t
	default: // *types.Builtin (package unsafe), *types.Nil
		m.Kind = types.GoObjFunc
		if ps, s, ok := unsafeBuiltin(obj.Name()); ok {
			m.Builtin, m.TypeParams, m.Sig = true, ps, &s
			return m
		}
		m.Unsupported = "it takes a selector, not a value"
	}
	return m
}

// unsafeBuiltin gives the functions of package unsafe, which are built into
// Go, the signatures they behave as.
func unsafeBuiltin(name string) ([]types.GoTypeParam, types.GoSignature, bool) {
	t := types.GoType{Kind: types.GoTypeParamType, Name: "T"}
	pointer := Named("unsafe", "Pointer")
	any1 := []types.GoTypeParam{{Name: "T"}}
	sig := func(result types.GoType, params ...types.GoType) types.GoSignature {
		return types.GoSignature{Params: params, Results: []types.GoType{result}}
	}
	switch name {
	case "Add":
		return nil, sig(pointer, pointer, Basic("int")), true
	case "Alignof", "Sizeof":
		return any1, sig(Basic("uintptr"), t), true
	case "Slice":
		return any1, sig(Slice(t), Pointer(t), Basic("int")), true
	case "SliceData":
		return any1, sig(Pointer(t), Slice(t)), true
	case "String":
		return nil, sig(Basic("string"), Pointer(Basic("uint8")), Basic("int")), true
	case "StringData":
		return nil, sig(Pointer(Basic("uint8")), Basic("string")), true
	}
	return nil, types.GoSignature{}, false
}

// typeParams describes the type parameters of a generic declaration.
func (tr *translator) typeParams(l *gotypes.TypeParamList) []types.GoTypeParam {
	var out []types.GoTypeParam
	for i := 0; i < l.Len(); i++ {
		tp := l.At(i)
		p := types.GoTypeParam{Name: tp.Obj().Name()}
		it := tp.Constraint().Underlying().(*gotypes.Interface)
		p.Comparable = it.IsComparable()
		p.Methods = tr.methods(it)
		if terms, all := tr.terms(it); !all {
			p.Terms = terms
			if terms == nil {
				p.Terms = []types.GoTerm{}
			}
		}
		out = append(out, p)
	}
	return out
}

// terms computes the types that satisfy the unions of a constraint; all is
// set when it has none.
func (tr *translator) terms(it *gotypes.Interface) (out []types.GoTerm, all bool) {
	all = true
	for i := 0; i < it.NumEmbeddeds(); i++ {
		var ts []types.GoTerm
		any1 := false
		switch e := gotypes.Unalias(it.EmbeddedType(i)).(type) {
		case *gotypes.Union:
			for j := 0; j < e.Len(); j++ {
				if ut, ok := e.Term(j).Type().Underlying().(*gotypes.Interface); ok {
					inner, innerAll := tr.terms(ut)
					ts, any1 = append(ts, inner...), any1 || innerAll
					continue
				}
				ts = append(ts, types.GoTerm{Tilde: e.Term(j).Tilde(), Type: tr.goType(e.Term(j).Type())})
			}
		default:
			if ut, ok := e.Underlying().(*gotypes.Interface); ok {
				ts, any1 = tr.terms(ut)
				break
			}
			ts = []types.GoTerm{{Type: tr.goType(e)}}
		}
		if any1 {
			continue
		}
		if all {
			out, all = ts, false
			continue
		}
		var both []types.GoTerm
		for _, a := range out {
			for _, b := range ts {
				if a.Type.String() == b.Type.String() {
					both = append(both, types.GoTerm{Tilde: a.Tilde && b.Tilde, Type: a.Type})
				}
			}
		}
		out = both
	}
	return out, all
}

// methods describes the methods of an interface, sorted by name.
func (tr *translator) methods(it *gotypes.Interface) []types.GoMethod {
	var ms []types.GoMethod
	for i := 0; i < it.NumMethods(); i++ {
		m := it.Method(i)
		g := types.GoMethod{Name: m.Name(), Sig: tr.sig(m.Type().(*gotypes.Signature))}
		if !m.Exported() && m.Pkg() != nil {
			g.Pkg = m.Pkg().Path()
		}
		ms = append(ms, g)
	}
	sort.Slice(ms, func(i, j int) bool { return methodName(ms[i]) < methodName(ms[j]) })
	return ms
}

// methodName identifies a method: an unexported one belongs to its package.
func methodName(m types.GoMethod) string {
	if m.Pkg != "" {
		return m.Pkg + "." + m.Name
	}
	return m.Name
}

// constString is the exact constant value (go/constant's ExactString),
// except that floats print as the float64 Kelp reads ("3.14159", not
// "314159/100000").
func constString(v constant.Value) string {
	if v.Kind() == constant.Float {
		f, _ := constant.Float64Val(v)
		return strconv.FormatFloat(f, 'g', -1, 64)
	}
	return v.ExactString()
}

// exactNumber writes an untyped constant as a literal, with more digits than
// any float type holds.
func exactNumber(v constant.Value) string {
	if v.Kind() == constant.Int {
		return v.ExactString()
	}
	f, _ := new(big.Float).SetPrec(512).SetString(v.ExactString())
	if f == nil {
		r, _ := new(big.Rat).SetString(v.ExactString())
		if r == nil {
			return constString(v)
		}
		f = new(big.Float).SetPrec(512).SetRat(r)
	}
	return f.Text('g', 60)
}

// untypedReason rejects untyped constants that no Kelp number type holds.
func untypedReason(v constant.Value, k gotypes.BasicKind) string {
	if k == gotypes.UntypedInt {
		if _, ok := constant.Uint64Val(v); ok {
			return ""
		}
		if _, ok := constant.Int64Val(v); ok {
			return ""
		}
		return fmt.Sprintf("value %s does not fit in 64 bits", v.String())
	}
	if f, _ := constant.Float64Val(constant.ToFloat(v)); math.IsInf(f, 0) {
		return fmt.Sprintf("value %s overflows float64", v.String())
	}
	return ""
}

// constReason rejects constant values that do not fit their Go type.
func constReason(v constant.Value, t gotypes.Type) string {
	b, ok := gotypes.Unalias(t).Underlying().(*gotypes.Basic)
	if !ok {
		return ""
	}
	switch b.Kind() {
	case gotypes.Int, gotypes.Int64:
		if _, exact := constant.Int64Val(constant.ToInt(v)); !exact {
			return fmt.Sprintf("value %s overflows %s", v.String(), b.Name())
		}
	case gotypes.Float64:
		if f, _ := constant.Float64Val(constant.ToFloat(v)); math.IsInf(f, 0) {
			return fmt.Sprintf("value %s overflows float64", v.String())
		}
	}
	return ""
}

func (tr *translator) sig(s *gotypes.Signature) types.GoSignature {
	g := types.GoSignature{Params: []types.GoType{}, Results: []types.GoType{}, Variadic: s.Variadic()}
	for i := 0; i < s.Params().Len(); i++ {
		g.Params = append(g.Params, tr.goType(s.Params().At(i).Type()))
	}
	for i := 0; i < s.Results().Len(); i++ {
		g.Results = append(g.Results, tr.goType(s.Results().At(i).Type()))
	}
	return g
}

// goType converts a go/types type exactly: the String of the result is the
// identity of the type.
func (tr *translator) goType(t gotypes.Type) types.GoType {
	switch t := gotypes.Unalias(t).(type) {
	case *gotypes.Basic:
		if t.Info()&gotypes.IsUntyped != 0 {
			t = gotypes.Default(t).(*gotypes.Basic)
		}
		if t == universeRune {
			return Rune()
		}
		if t.Kind() == gotypes.UnsafePointer {
			return Named("unsafe", "Pointer")
		}
		return types.GoType{Kind: types.GoBasicType, Basic: gotypes.Typ[t.Kind()].Name()}
	case *gotypes.Named:
		obj := t.Obj()
		if obj.Pkg() == nil {
			if obj.Name() == "error" {
				return ErrorType()
			}
			return types.GoType{Kind: types.GoUnsupportedType, Why: "the constraint " + obj.Name()}
		}
		if !tr.keyOnly && !tr.queued[obj] {
			tr.queued[obj] = true
			tr.pending = append(tr.pending, t.Origin())
		}
		g := Named(obj.Pkg().Path(), obj.Name())
		g.Hidden = !tr.nameable(obj)
		if obj.Parent() != nil && obj.Parent() != obj.Pkg().Scope() {
			// Types of two functions may share a name.
			g.Name += "·" + strconv.Itoa(int(obj.Pos()))
		}
		for i := 0; i < t.TypeArgs().Len(); i++ {
			g.Args = append(g.Args, tr.goType(t.TypeArgs().At(i)))
		}
		return g
	case *gotypes.Pointer:
		e := tr.goType(t.Elem())
		return types.GoType{Kind: types.GoPointerType, Elem: &e}
	case *gotypes.Slice:
		e := tr.goType(t.Elem())
		return types.GoType{Kind: types.GoSliceType, Elem: &e}
	case *gotypes.Array:
		e := tr.goType(t.Elem())
		return types.GoType{Kind: types.GoArrayType, Len: t.Len(), Elem: &e}
	case *gotypes.Map:
		k, e := tr.goType(t.Key()), tr.goType(t.Elem())
		return types.GoType{Kind: types.GoMapType, Key: &k, Elem: &e}
	case *gotypes.Chan:
		e := tr.goType(t.Elem())
		dir := types.GoChanBoth
		switch t.Dir() {
		case gotypes.SendOnly:
			dir = types.GoChanSend
		case gotypes.RecvOnly:
			dir = types.GoChanReceive
		}
		return types.GoType{Kind: types.GoChanType, Dir: dir, Elem: &e}
	case *gotypes.Signature:
		s := tr.sig(t)
		return types.GoType{Kind: types.GoFuncType, Sig: &s}
	case *gotypes.Interface:
		if !t.IsMethodSet() {
			return types.GoType{Kind: types.GoUnsupportedType, Why: "a constraint"}
		}
		if t.NumMethods() == 0 {
			return types.GoType{Kind: types.GoAnyType}
		}
		return types.GoType{Kind: types.GoInterfaceType, Methods: tr.methods(t)}
	case *gotypes.Struct:
		g := types.GoType{Kind: types.GoStructType}
		for i := 0; i < t.NumFields(); i++ {
			f := t.Field(i)
			gf := types.GoField{Name: f.Name(), Embedded: f.Embedded(), Tag: t.Tag(i)}
			saved := tr.keyOnly
			if !f.Exported() && f.Pkg() != nil {
				gf.Pkg = f.Pkg().Path()
				tr.keyOnly = tr.keyOnly || !f.Embedded()
			}
			gf.Type = tr.goType(f.Type())
			tr.keyOnly = saved
			g.Fields = append(g.Fields, gf)
		}
		return g
	case *gotypes.TypeParam:
		return types.GoType{Kind: types.GoTypeParamType, Name: t.Obj().Name(), Index: t.Index() + tr.own[t]}
	}
	return types.GoType{Kind: types.GoUnsupportedType, Why: gotypes.TypeString(t, func(p *gotypes.Package) string { return p.Path() })}
}

// universeRune is the type rune, which go/types keeps apart from int32
// although the two are identical.
var universeRune = gotypes.Universe.Lookup("rune").Type().(*gotypes.Basic)

// nameable reports whether generated Go code (a package inside the user's
// module) can name the type.
func (tr *translator) nameable(obj *gotypes.TypeName) bool {
	return obj.Exported() && (obj.Parent() == nil || obj.Parent() == obj.Pkg().Scope()) &&
		importable(obj.Pkg().Path(), tr.mainModule) == ""
}

// importable reports why a package inside module mainModule cannot import
// path, or "".
func importable(path, mainModule string) string {
	if strings.HasPrefix(path, "vendor/") {
		return "package " + path + " is vendored into the standard library and cannot be imported"
	}
	elems := strings.Split(path, "/")
	for i := len(elems) - 1; i >= 0; i-- {
		if elems[i] != "internal" {
			continue
		}
		parent := strings.Join(elems[:i], "/")
		if parent != "" && mainModule != "" && (mainModule == parent || strings.HasPrefix(mainModule, parent+"/")) {
			return ""
		}
		return "package " + path + " is internal and cannot be imported from this module"
	}
	return ""
}

func (tr *translator) typeDesc(n *gotypes.Named) *typeDesc {
	named := tr.goType(n)
	d := &typeDesc{Pkg: named.Pkg, Name: named.Name, Hidden: named.Hidden, TypeParams: tr.typeParams(n.TypeParams())}
	u := n.Underlying()
	iface, isPtr := false, false
	switch u := u.(type) {
	case *gotypes.Interface:
		iface = true
		if !u.IsMethodSet() {
			d.Under = types.GoType{Kind: types.GoUnsupportedType, Why: "a constraint"}
			return d
		}
	case *gotypes.Pointer:
		isPtr = true
	}
	d.Under = tr.goType(u)
	d.NoCopy = noCopy(n, map[gotypes.Type]bool{})
	if !iface {
		d.ValueSet = tr.methodSet(gotypes.NewMethodSet(n))
		if !isPtr {
			d.PtrSet = tr.methodSet(gotypes.NewMethodSet(gotypes.NewPointer(n)))
		}
	}
	d.Selectors = tr.selectors(n, n.TypeParams().Len(), !iface && !isPtr)
	return d
}

// selectors lists the exported fields and methods selectable on a value of
// type t. The candidates are the exported methods of the addressable method
// set and exported fields at any embedding depth; Go's own lookup then
// decides depth and ambiguity. params is the number of type parameters of t.
func (tr *translator) selectors(t gotypes.Type, params int, addressable bool) []selDesc {
	names := map[string]bool{}
	value := gotypes.NewMethodSet(t)
	set := value
	if addressable {
		set = gotypes.NewMethodSet(gotypes.NewPointer(t))
	}
	for i := 0; i < set.Len(); i++ {
		if m := set.At(i).Obj(); m.Exported() {
			names[m.Name()] = true
		}
	}
	seen := map[*gotypes.Named]bool{}
	if n, ok := t.(*gotypes.Named); ok {
		seen[n] = true
	}
	fieldNames(t.Underlying(), seen, names)
	sorted := make([]string, 0, len(names))
	for name := range names {
		sorted = append(sorted, name)
	}
	sort.Strings(sorted)
	var out []selDesc
	for _, name := range sorted {
		o, path, indirect := gotypes.LookupFieldOrMethod(t, true, nil, name)
		switch o := o.(type) {
		case *gotypes.Var:
			ft := tr.goType(o.Type())
			out = append(out, selDesc{Name: name, Field: true, Pkg: o.Pkg().Path(), Owner: ownerOf(t, path), Type: &ft, ViaPtr: indirect})
		case *gotypes.Func:
			sig := o.Type().(*gotypes.Signature)
			for i := 0; i < sig.TypeParams().Len(); i++ {
				if tr.own == nil {
					tr.own = map[*gotypes.TypeParam]int{}
				}
				tr.own[sig.TypeParams().At(i)] = params
			}
			s := tr.sig(sig)
			pkg := ""
			if o.Pkg() != nil {
				pkg = o.Pkg().Path()
			}
			out = append(out, selDesc{Name: name, Pkg: pkg, Owner: receiverName(sig), Sig: &s, TypeParams: tr.typeParams(sig.TypeParams()), PtrRecv: addressable && value.Lookup(o.Pkg(), name) == nil})
		}
	}
	return out
}

// ownerOf names the type that declares the field at an index path from t.
func ownerOf(t gotypes.Type, path []int) string {
	for {
		if p, ok := t.Underlying().(*gotypes.Pointer); ok {
			t = p.Elem()
		}
		if len(path) == 1 {
			break
		}
		t = t.Underlying().(*gotypes.Struct).Field(path[0]).Type()
		path = path[1:]
	}
	if n, ok := gotypes.Unalias(t).(*gotypes.Named); ok {
		return n.Obj().Name()
	}
	return ""
}

// receiverName names the type that declares a method.
func receiverName(sig *gotypes.Signature) string {
	if sig.Recv() == nil {
		return ""
	}
	t := gotypes.Unalias(sig.Recv().Type())
	if p, ok := t.(*gotypes.Pointer); ok {
		t = gotypes.Unalias(p.Elem())
	}
	if n, ok := t.(*gotypes.Named); ok {
		return n.Obj().Name()
	}
	return ""
}

func (tr *translator) methodSet(set *gotypes.MethodSet) []types.GoMethod {
	var ms []types.GoMethod
	saved := tr.keyOnly
	tr.keyOnly = true
	for i := 0; i < set.Len(); i++ {
		f := set.At(i).Obj().(*gotypes.Func)
		m := types.GoMethod{Name: f.Name(), Sig: tr.sig(f.Type().(*gotypes.Signature))}
		if !f.Exported() && f.Pkg() != nil {
			m.Pkg = f.Pkg().Path()
		}
		ms = append(ms, m)
	}
	tr.keyOnly = saved
	sort.Slice(ms, func(i, j int) bool { return methodName(ms[i]) < methodName(ms[j]) })
	return ms
}

// noCopy reports whether values of t must not be copied, by the rule of go
// vet's copylocks check: t, or a field or array element in it, has Lock and
// Unlock methods on its pointer and not on its value.
func noCopy(t gotypes.Type, seen map[gotypes.Type]bool) bool {
	t = gotypes.Unalias(t)
	if seen[t] {
		return false
	}
	seen[t] = true
	if n, ok := t.(*gotypes.Named); ok {
		if _, isIface := n.Underlying().(*gotypes.Interface); !isIface && locks(gotypes.NewPointer(n)) && !locks(n) {
			return true
		}
	}
	switch u := t.Underlying().(type) {
	case *gotypes.Struct:
		for i := 0; i < u.NumFields(); i++ {
			if noCopy(u.Field(i).Type(), seen) {
				return true
			}
		}
	case *gotypes.Array:
		return noCopy(u.Elem(), seen)
	}
	return false
}

// locks reports whether t has methods Lock and Unlock without parameters and
// results.
func locks(t gotypes.Type) bool {
	set := gotypes.NewMethodSet(t)
	for _, name := range []string{"Lock", "Unlock"} {
		m := set.Lookup(nil, name)
		if m == nil {
			return false
		}
		if s, ok := m.Type().(*gotypes.Signature); !ok || s.Params().Len() > 0 || s.Results().Len() > 0 {
			return false
		}
	}
	return true
}

// fieldNames adds the exported field names of struct type u and of the
// structs embedded in it, at any depth.
func fieldNames(u gotypes.Type, seen map[*gotypes.Named]bool, out map[string]bool) {
	if p, ok := u.(*gotypes.Pointer); ok {
		u = p.Elem().Underlying()
	}
	st, ok := u.(*gotypes.Struct)
	if !ok {
		return
	}
	for i := 0; i < st.NumFields(); i++ {
		f := st.Field(i)
		if f.Exported() {
			out[f.Name()] = true
		}
		if !f.Embedded() {
			continue
		}
		t := gotypes.Unalias(f.Type())
		if p, ok := t.(*gotypes.Pointer); ok {
			t = gotypes.Unalias(p.Elem())
		}
		if n, ok := t.(*gotypes.Named); ok {
			if seen[n] {
				continue
			}
			seen[n] = true
		}
		fieldNames(t.Underlying(), seen, out)
	}
}
