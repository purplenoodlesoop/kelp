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
	// keyOnly suppresses queueing while computing exact keys of types that
	// Kelp never sees (unexported methods, underlying struct types).
	keyOnly bool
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
	d.Types = make([]typeDesc, 0, len(tr.descs))
	for _, td := range tr.descs {
		d.Types = append(d.Types, *td)
	}
	sort.Slice(d.Types, func(i, j int) bool { return d.Types[i].key() < d.Types[j].key() })
	return d
}

func (tr *translator) member(obj gotypes.Object) memberDesc {
	m := memberDesc{Name: obj.Name()}
	switch obj := obj.(type) {
	case *gotypes.Func:
		m.Kind = types.GoObjFunc
		sig := obj.Type().(*gotypes.Signature)
		if sig.TypeParams().Len() > 0 {
			m.Unsupported = "generic functions are not supported in v0"
			return m
		}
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
		if obj.IsAlias() {
			if a, ok := obj.Type().(*gotypes.Alias); ok && a.TypeParams().Len() > 0 {
				m.Unsupported = "generic type aliases are not supported in v0"
				return m
			}
		} else if n, ok := obj.Type().(*gotypes.Named); ok && n.TypeParams().Len() > 0 {
			m.Unsupported = "generic types are not supported in v0"
			return m
		}
		t := tr.goType(obj.Type())
		m.Type = &t
	default: // *types.Builtin (package unsafe), *types.Nil
		m.Kind = types.GoObjFunc
		m.Unsupported = "builtin functions of package unsafe cannot be used from Kelp"
	}
	return m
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

// qualifier writes full import paths, matching types.GoType.String.
func qualifier(p *gotypes.Package) string { return p.Path() }

func typeString(t gotypes.Type) string { return gotypes.TypeString(t, qualifier) }

func unsupported(why string) types.GoType {
	return types.GoType{Kind: types.GoUnsupportedType, Why: why}
}

// goType converts a go/types type. Everything types.GoType can express is
// converted exactly; the rest becomes GoUnsupportedType whose Why names
// the construct and contains the full type, so that the String of the
// result is still an (almost always) exact identity key.
func (tr *translator) goType(t gotypes.Type) types.GoType {
	switch t := gotypes.Unalias(t).(type) {
	case *gotypes.Basic:
		if t.Info()&gotypes.IsUntyped != 0 {
			if t.Kind() == gotypes.UntypedNil {
				return unsupported("untyped nil")
			}
			t = gotypes.Default(t).(*gotypes.Basic)
		}
		if t == universeRune {
			return Rune()
		}
		if t.Kind() == gotypes.UnsafePointer {
			return types.GoType{Kind: types.GoBasicType, Basic: "unsafe.Pointer"}
		}
		return types.GoType{Kind: types.GoBasicType, Basic: gotypes.Typ[t.Kind()].Name()}
	case *gotypes.Named:
		obj := t.Obj()
		if obj.Pkg() == nil {
			if obj.Name() == "error" {
				return ErrorType()
			}
			return unsupported("predeclared type " + obj.Name())
		}
		if t.TypeParams().Len() > 0 || t.TypeArgs().Len() > 0 {
			return unsupported("generic type " + tr.exact(t) + " is not supported in v0")
		}
		if why := tr.nameable(obj); why != "" {
			return unsupported(why)
		}
		if !tr.keyOnly && !tr.queued[obj] {
			tr.queued[obj] = true
			tr.pending = append(tr.pending, t)
		}
		return Named(obj.Pkg().Path(), obj.Name())
	case *gotypes.Pointer:
		e := tr.goType(t.Elem())
		return types.GoType{Kind: types.GoPointerType, Elem: &e}
	case *gotypes.Slice:
		e := tr.goType(t.Elem())
		return types.GoType{Kind: types.GoSliceType, Elem: &e}
	case *gotypes.Map:
		k, e := tr.goType(t.Key()), tr.goType(t.Elem())
		return types.GoType{Kind: types.GoMapType, Key: &k, Elem: &e}
	case *gotypes.Signature:
		if t.TypeParams().Len() > 0 {
			return unsupported("generic func type " + typeString(t) + " is not supported in v0")
		}
		s := tr.sig(t)
		return types.GoType{Kind: types.GoFuncType, Sig: &s}
	case *gotypes.Interface:
		if t.IsMethodSet() && t.NumMethods() == 0 {
			return types.GoType{Kind: types.GoAnyType}
		}
		if !t.IsMethodSet() {
			return unsupported("constraint interface " + typeString(t) + " is not supported")
		}
		return unsupported("unnamed interface type " + tr.exact(t) + " is not supported in v0 (only any and named interfaces are)")
	case *gotypes.Struct:
		if t.NumFields() == 0 {
			return types.GoType{Kind: types.GoStructType}
		}
		return unsupported("unnamed struct type " + tr.exact(t) + " is not supported in v0")
	case *gotypes.Array:
		return unsupported("array type " + tr.exact(t) + " is not supported in v0")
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
	case *gotypes.TypeParam:
		return unsupported("type parameter " + t.Obj().Name() + " is not supported in v0")
	}
	return unsupported("Go type " + typeString(t) + " is not supported")
}

// universeRune is the type rune, which go/types keeps apart from int32
// although the two are identical.
var universeRune = gotypes.Universe.Lookup("rune").Type().(*gotypes.Basic)

// exact renders a type that types.GoType cannot express in Go syntax with
// full import paths and canonical basic names (uint8, not byte), so that
// the Why of an unsupported type, and with it the GoType's String, is an
// exact identity.
func (tr *translator) exact(t gotypes.Type) string {
	switch t := gotypes.Unalias(t).(type) {
	case *gotypes.Array:
		return "[" + strconv.FormatInt(t.Len(), 10) + "]" + tr.exact(t.Elem())
	case *gotypes.Chan:
		prefix := "chan "
		switch t.Dir() {
		case gotypes.SendOnly:
			prefix = "chan<- "
		case gotypes.RecvOnly:
			prefix = "<-chan "
		}
		elem := tr.exact(t.Elem())
		if c, ok := t.Elem().(*gotypes.Chan); ok && c.Dir() == gotypes.RecvOnly {
			elem = "(" + elem + ")"
		}
		return prefix + elem
	case *gotypes.Struct:
		var fs []string
		for i := 0; i < t.NumFields(); i++ {
			f := t.Field(i)
			s := tr.exact(f.Type())
			if !f.Embedded() {
				name := f.Name()
				if !f.Exported() && f.Pkg() != nil {
					name = f.Pkg().Path() + "." + name
				}
				s = name + " " + s
			}
			if tag := t.Tag(i); tag != "" {
				s += " " + strconv.Quote(tag)
			}
			fs = append(fs, s)
		}
		return "struct{" + strings.Join(fs, "; ") + "}"
	case *gotypes.Interface:
		if !t.IsMethodSet() || t.NumMethods() == 0 {
			break
		}
		var ms []string
		for i := 0; i < t.NumMethods(); i++ { // sorted by Id
			m := t.Method(i)
			name := m.Name()
			if !m.Exported() && m.Pkg() != nil {
				name = m.Pkg().Path() + "." + name
			}
			ms = append(ms, name+strings.TrimPrefix(tr.sigKey(m.Type().(*gotypes.Signature)), "func"))
		}
		return "interface{" + strings.Join(ms, "; ") + "}"
	case *gotypes.Named:
		if t.TypeArgs().Len() > 0 {
			var as []string
			for i := 0; i < t.TypeArgs().Len(); i++ {
				as = append(as, tr.exact(t.TypeArgs().At(i)))
			}
			return t.Obj().Pkg().Path() + "." + t.Obj().Name() + "[" + strings.Join(as, ", ") + "]"
		}
		if t.TypeParams().Len() > 0 {
			return t.Obj().Pkg().Path() + "." + t.Obj().Name()
		}
	case *gotypes.TypeParam:
		return t.Obj().Name()
	}
	return tr.key(t)
}

// key is the exact identity of a type, in types.GoType String syntax.
func (tr *translator) key(t gotypes.Type) string {
	saved := tr.keyOnly
	tr.keyOnly = true
	g := tr.goType(t)
	tr.keyOnly = saved
	return g.String()
}

// nameable reports why generated Go code (a package inside the user's
// module) cannot name the type, or "" when it can.
func (tr *translator) nameable(obj *gotypes.TypeName) string {
	path := obj.Pkg().Path()
	if !obj.Exported() {
		return fmt.Sprintf("unexported Go type %s.%s cannot be named outside its package", path, obj.Name())
	}
	if obj.Parent() != nil && obj.Parent() != obj.Pkg().Scope() {
		return fmt.Sprintf("Go type %s.%s is local to a function", path, obj.Name())
	}
	if why := importable(path, tr.mainModule); why != "" {
		return fmt.Sprintf("Go type %s.%s: %s", path, obj.Name(), why)
	}
	return ""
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
	obj := n.Obj()
	d := &typeDesc{Pkg: obj.Pkg().Path(), Name: obj.Name()}
	u := n.Underlying()
	if b, ok := u.(*gotypes.Basic); ok && b.Info()&gotypes.IsNumeric != 0 && types.NumberOfGo(gotypes.Typ[b.Kind()].Name()) != nil {
		d.Number = gotypes.Typ[b.Kind()].Name()
	}
	iface := false
	switch u := u.(type) {
	case *gotypes.Pointer:
		d.Under = UnderPointer
	case *gotypes.Slice:
		d.Under = UnderSlice
	case *gotypes.Map:
		d.Under = UnderMap
	case *gotypes.Signature:
		d.Under = UnderFunc
		s := tr.sig(u)
		d.UnderSig = &s
	case *gotypes.Interface:
		d.Under = UnderInterface
		iface = true
	}
	d.UnderKey = tr.key(u)

	d.ValueSet = tr.methodKeys(gotypes.NewMethodSet(n))
	if !iface && d.Under != UnderPointer {
		d.PtrSet = tr.methodKeys(gotypes.NewMethodSet(gotypes.NewPointer(n)))
	}

	// Candidate selector names: exported methods of the addressable
	// method set and exported fields at any embedding depth; Go's own
	// lookup then decides depth and ambiguity.
	names := map[string]bool{}
	set := gotypes.NewMethodSet(n)
	if !iface && d.Under != UnderPointer {
		set = gotypes.NewMethodSet(gotypes.NewPointer(n))
	}
	for i := 0; i < set.Len(); i++ {
		if m := set.At(i).Obj(); m.Exported() {
			names[m.Name()] = true
		}
	}
	fieldNames(u, map[*gotypes.Named]bool{n: true}, names)
	sorted := make([]string, 0, len(names))
	for name := range names {
		sorted = append(sorted, name)
	}
	sort.Strings(sorted)
	for _, name := range sorted {
		o, _, _ := gotypes.LookupFieldOrMethod(n, true, nil, name)
		switch o := o.(type) {
		case *gotypes.Var:
			t := tr.goType(o.Type())
			d.Selectors = append(d.Selectors, selDesc{Name: name, Field: true, Pkg: o.Pkg().Path(), Type: &t})
		case *gotypes.Func:
			s := tr.sig(o.Type().(*gotypes.Signature))
			pkg := ""
			if o.Pkg() != nil {
				pkg = o.Pkg().Path()
			}
			d.Selectors = append(d.Selectors, selDesc{Name: name, Pkg: pkg, Sig: &s})
		}
	}
	return d
}

func (tr *translator) methodKeys(set *gotypes.MethodSet) []methodKey {
	var ks []methodKey
	for i := 0; i < set.Len(); i++ {
		f := set.At(i).Obj().(*gotypes.Func)
		name := f.Name()
		if !f.Exported() && f.Pkg() != nil {
			name = f.Pkg().Path() + "." + name
		}
		ks = append(ks, methodKey{Name: name, Sig: tr.sigKey(f.Type().(*gotypes.Signature))})
	}
	sort.Slice(ks, func(i, j int) bool { return ks[i].Name < ks[j].Name })
	return ks
}

// sigKey is the exact identity of a method signature without receiver.
func (tr *translator) sigKey(s *gotypes.Signature) string {
	saved := tr.keyOnly
	tr.keyOnly = true
	g := tr.sig(s)
	tr.keyOnly = saved
	t := types.GoType{Kind: types.GoFuncType, Sig: &g}
	return t.String()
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
