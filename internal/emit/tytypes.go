package emit

// The typed representation (doc/typed-representation.md): how Kelp types
// become Go types, and the layouts of variant types.

import (
	"sort"
	"strings"

	"kelp/internal/core"
	"kelp/internal/types"
)

// temitter emits one module in the typed representation. It shares the
// boxed emitter's bookkeeping (temporaries, package markers, directives,
// variable uses).
type temitter struct {
	*emitter
	data    map[types.QName]*types.DataInfo
	effects map[types.QName]*types.EffectInfo
	classes map[types.QName]*types.ClassInfo
	layouts map[types.QName]*layout
	defs    map[types.QName]*core.Def
	// convs records the data types whose box/unbox converters this module
	// declares (its own data types with a kind-* parameter).
	convs map[types.QName]bool
}

// tenv maps the type variables in scope to their Go form.
type tenv struct {
	parent *tenv
	// goType of a variable of kind *: a Go type parameter, a concrete Go
	// type (an instantiation), or "any" (boxed).
	vars map[*types.Var]string
	// hkt marks higher-kinded variables: every application of one is boxed.
	hkt map[*types.Var]bool
	// recs maps an open record type (recordKey) to its Go type parameter
	// and the evidence for its labels.
	recs map[string]*openRec
	// hinst instantiates higher-kinded variables (with types of the
	// enclosing environment), for converting between boxed and typed forms.
	hinst map[*types.Var]types.Type
}

type openRec struct {
	param string
	ev    map[string]string // label -> Go expression of the rt.Field evidence
}

func newEnv(parent *tenv) *tenv {
	return &tenv{parent: parent, vars: map[*types.Var]string{}, hkt: map[*types.Var]bool{}, recs: map[string]*openRec{},
		hinst: map[*types.Var]types.Type{}}
}

func (env *tenv) hktInstOf(v *types.Var) (types.Type, bool) {
	for e := env; e != nil; e = e.parent {
		if t, ok := e.hinst[v]; ok {
			return t, true
		}
		if e.hkt[v] {
			return nil, false
		}
	}
	return nil, false
}

func (env *tenv) lookup(v *types.Var) (string, bool) {
	for e := env; e != nil; e = e.parent {
		if g, ok := e.vars[v]; ok {
			return g, true
		}
	}
	return "", false
}

func (env *tenv) isHKT(v *types.Var) bool {
	for e := env; e != nil; e = e.parent {
		if _, ok := e.hinst[v]; ok {
			return false
		}
		if e.hkt[v] {
			return true
		}
	}
	return false
}

func (env *tenv) rec(key string) *openRec {
	for e := env; e != nil; e = e.parent {
		if r, ok := e.recs[key]; ok {
			return r
		}
	}
	return nil
}

// typeParam returns the Go name of a type parameter for v.
func typeParam(v *types.Var) string { return "TP_" + core.LocalIdent(v.Name, v.ID) }

func isStar(k types.Kind) bool {
	k = types.ResolveKind(k)
	return k == types.KStar
}

func isEffectRow(k types.Kind) bool { return types.ResolveKind(k) == types.KEffectRow }
func isFieldRow(k types.Kind) bool  { return types.ResolveKind(k) == types.KFieldRow }

// bind declares the Go form of the variables of a declaration: kind *
// variables become the given Go types, higher-kinded ones are boxed, row
// variables have no Go form.
func (env *tenv) bindParams(vs []*types.Var) []string {
	var params []string
	for _, v := range vs {
		switch {
		case isStar(v.Kind):
			p := typeParam(v)
			env.vars[v] = p
			params = append(params, p)
		case isEffectRow(v.Kind), isFieldRow(v.Kind):
		default:
			env.hkt[v] = true
		}
	}
	return params
}

// typeParamDecl renders a type parameter list "[TP_a any, TP_b any]", or "".
func typeParamDecl(ps []string) string {
	if len(ps) == 0 {
		return ""
	}
	return "[" + strings.Join(ps, " any, ") + " any]"
}

func typeArgList(as []string) string {
	if len(as) == 0 {
		return ""
	}
	return "[" + strings.Join(as, ", ") + "]"
}

// recordKey identifies an open record type: its labels and field types
// and its tail variable.
func recordKey(r *types.Record) string {
	return types.TypeString(r)
}

// gt renders the Go type of a Kelp type in env.
func (e *temitter) gt(env *tenv, t types.Type) string {
	switch t := types.Resolve(t).(type) {
	case *types.Con:
		return e.conType(env, t.Name, nil)
	case *types.App:
		head, args := types.Spine(t)
		switch h := head.(type) {
		case *types.Con:
			return e.conType(env, h.Name, args)
		case *types.Var:
			if inst, ok := env.hktInstOf(h); ok {
				return e.gt(env, types.Apply(inst, args...))
			}
			if env.isHKT(h) {
				return "any"
			}
		}
		e.fail("cannot represent the type application %s", types.TypeString(t))
	case *types.Var:
		if g, ok := env.lookup(t); ok {
			return g
		}
		if env.isHKT(t) {
			return "any"
		}
		e.fail("type variable %s has no Go form here", t.Name)
	case *types.Func:
		return e.funcValueType(env, t)
	case *types.Tuple:
		fs := make([]string, len(t.Elems))
		for i, el := range t.Elems {
			fs[i] = "F" + itoa(i) + " " + e.gt(env, el)
		}
		return "struct{ " + strings.Join(fs, "; ") + " }"
	case *types.Record:
		fields, tail := flatRecord(t)
		if tail != nil {
			if r := env.rec(recordKey(t)); r != nil {
				return r.param
			}
			e.fail("open record type %s has no Go form here", types.TypeString(t))
		}
		if len(fields) == 0 {
			return "struct{}"
		}
		fs := make([]string, len(fields))
		for i, f := range fields {
			fs[i] = fieldName(f.Label) + " " + e.gt(env, f.Type)
		}
		return "struct{ " + strings.Join(fs, "; ") + " }"
	case *types.EffectRow:
		e.fail("an effect row is not a value type")
	case nil:
		e.fail("missing type")
	}
	e.fail("cannot represent the type %s", types.TypeString(t))
	return ""
}

// fieldName is the Go field of a record label.
func fieldName(label string) string { return "F_" + core.Escape(label) }

// flatRecord returns a record's fields sorted by label and its tail (nil
// when closed).
func flatRecord(r *types.Record) ([]types.Field, types.Type) {
	var fs []types.Field
	var tail types.Type
	for {
		fs = append(fs, r.Fields...)
		tail = r.Tail
		if tail == nil {
			break
		}
		next, ok := types.Resolve(tail).(*types.Record)
		if !ok {
			break
		}
		r = next
	}
	sort.SliceStable(fs, func(i, j int) bool { return fs[i].Label < fs[j].Label })
	return fs, tail
}

// funcValueType is the Go type of a function value: the context first,
// then the parameters (doc/typed-representation.md, "Calling
// conventions": function values take the dynamic context whatever their
// row, so that their Go type depends only on their parameter and result
// types).
func (e *temitter) funcValueType(env *tenv, f *types.Func) string {
	ps := []string{"*" + e.rt("Ctx")}
	for _, p := range f.Params {
		ps = append(ps, e.gt(env, p))
	}
	return "func(" + strings.Join(ps, ", ") + ") " + e.gt(env, f.Result)
}

// conType renders a type constructor applied to args.
func (e *temitter) conType(env *tenv, q types.QName, args []types.Type) string {
	if pkg, ok := q.GoPackage(); ok {
		return e.goPkg(pkg) + "." + q.Name
	}
	switch q {
	case types.Int.Name:
		return "int32"
	case types.Int64.Name:
		return "int64"
	case types.Float.Name:
		return "float64"
	case types.String.Name:
		return "string"
	case types.Bool.Name:
		return "bool"
	case types.Unit.Name:
		return "struct{}"
	case types.Array.Name:
		return "[]" + e.gt(env, e.arg(q, args, 0))
	case types.GoError.Name:
		return "error"
	case types.GoAny.Name:
		return "any"
	case types.GoInt.Name:
		return "int"
	case types.GoBytes.Name:
		return "[]byte"
	case types.GoPtr.Name:
		return "*" + e.gt(env, e.arg(q, args, 0))
	case types.GoSlice.Name:
		return "[]" + e.gt(env, e.arg(q, args, 0))
	case types.GoMap.Name:
		return "map[" + e.gt(env, e.arg(q, args, 0)) + "]" + e.gt(env, e.arg(q, args, 1))
	}
	d := e.data[q]
	if d == nil {
		e.fail("no descriptor for type %s", q)
	}
	l := e.layoutOf(q)
	var targs []string
	for i, p := range d.Params {
		if isStar(p.Kind) {
			targs = append(targs, e.gt(env, e.arg(q, args, i)))
		}
	}
	name := e.qual(q.Module) + core.DataIdent(q.Name) + typeArgList(targs)
	if l.kind == layoutPtr {
		return "*" + name
	}
	return name
}

func (e *temitter) arg(q types.QName, args []types.Type, i int) types.Type {
	if i >= len(args) {
		e.fail("type %s applied to %d arguments, needs more", q, len(args))
	}
	return args[i]
}

// ---------------------------------------------------------------------------
// Variant layouts (doc/typed-representation.md, section 3)

const (
	layoutEnum  = iota // L1: every variant without fields; a small integer
	layoutValue        // L3: a tagged struct by value
	layoutPtr          // L4: a pointer to a tagged struct
)

type layout struct {
	kind int
	// tagged: the struct has a Tag field (more than one variant with
	// fields, or more than one variant without fields).
	tagged bool
	// nilCtor is the tag of the variant represented by nil (layoutPtr with
	// exactly one variant without fields), or -1.
	nilCtor int
	// generic: the type has kind * parameters (static values impossible).
	generic bool
}

// maxValueSize is the largest struct, in bytes, passed by value (measured,
// doc/typed-representation.md section 3).
const maxValueSize = 64

func (e *temitter) layoutOf(q types.QName) *layout {
	if l, ok := e.layouts[q]; ok {
		return l
	}
	e.computeLayouts()
	l, ok := e.layouts[q]
	if !ok {
		e.fail("no layout for type %s", q)
	}
	return l
}

// computeLayouts decides the layout of every known variant type. A type is
// a pointer (L4) when it contains itself by value, directly or through
// other types held by value, or when its struct exceeds maxValueSize. A
// type parameter field counts 16 bytes, so the layout of a declaration
// never depends on its instantiation and every module computes the same.
func (e *temitter) computeLayouts() {
	names := make([]types.QName, 0, len(e.data))
	for q := range e.data {
		names = append(names, q)
	}
	sort.Slice(names, func(i, j int) bool { return names[i].Less(names[j]) })
	// By-value containment edges between variant types.
	edges := map[types.QName][]types.QName{}
	for _, q := range names {
		d := e.data[q]
		seen := map[types.QName]bool{}
		for _, c := range d.Ctors {
			for _, f := range c.Fields {
				for _, r := range byValueRefs(f) {
					if _, ok := e.data[r]; ok && !seen[r] {
						seen[r] = true
						edges[q] = append(edges[q], r)
					}
				}
			}
		}
	}
	recursive := sccMembers(names, edges)
	// Sizes, with recursive types already pointers; iterate since sizes of
	// by-value fields depend on other types' layouts.
	for _, q := range names {
		d := e.data[q]
		l := &layout{nilCtor: -1}
		for _, p := range d.Params {
			if isStar(p.Kind) {
				l.generic = true
			}
		}
		withFields, without := 0, 0
		for _, c := range d.Ctors {
			if len(c.Fields) > 0 {
				withFields++
			} else {
				without++
			}
		}
		switch {
		case withFields == 0:
			l.kind = layoutEnum
		case recursive[q]:
			l.kind = layoutPtr
		default:
			l.kind = layoutValue
		}
		if l.kind != layoutEnum {
			l.tagged = withFields > 1 || without > 1 || withFields == 1 && without == 1 && l.kind == layoutValue
			if l.kind == layoutPtr && without == 1 {
				for _, c := range d.Ctors {
					if len(c.Fields) == 0 {
						l.nilCtor = c.Tag
					}
				}
				l.tagged = withFields > 1
			}
		}
		e.layouts[q] = l
	}
	for changed := true; changed; {
		changed = false
		for _, q := range names {
			l := e.layouts[q]
			if l.kind == layoutValue && e.dataSize(q, map[types.QName]bool{}) > maxValueSize {
				l.kind = layoutPtr
				l.nilCtor = -1
				without, withFields := 0, 0
				for _, c := range e.data[q].Ctors {
					if len(c.Fields) == 0 {
						without++
						l.nilCtor = c.Tag
					} else {
						withFields++
					}
				}
				if without != 1 {
					l.nilCtor = -1
				}
				l.tagged = withFields > 1 || without > 1
				changed = true
			}
		}
	}
}

// byValueRefs lists the variant types a field of type t contains by value
// (through tuples, records and type arguments of variant types, but not
// through arrays, functions, maps or pointers).
func byValueRefs(t types.Type) []types.QName {
	var out []types.QName
	var walk func(t types.Type)
	walk = func(t types.Type) {
		switch t := types.Resolve(t).(type) {
		case *types.Con:
			if _, ok := t.Name.GoPackage(); !ok && !builtinName(t.Name) {
				out = append(out, t.Name)
			}
		case *types.App:
			head, args := types.Spine(t)
			if c, ok := head.(*types.Con); ok {
				if builtinName(c.Name) {
					return
				}
				if _, ok := c.Name.GoPackage(); ok {
					return
				}
				out = append(out, c.Name)
				for _, a := range args {
					walk(a)
				}
			}
		case *types.Tuple:
			for _, x := range t.Elems {
				walk(x)
			}
		case *types.Record:
			for _, f := range t.Fields {
				walk(f.Type)
			}
		}
	}
	walk(t)
	return out
}

func builtinName(q types.QName) bool {
	for _, ds := range types.Builtins {
		for _, d := range ds {
			if d.Name == q {
				return true
			}
		}
	}
	return false
}

// sccMembers reports the nodes that lie on a cycle (Tarjan).
func sccMembers(nodes []types.QName, edges map[types.QName][]types.QName) map[types.QName]bool {
	index := map[types.QName]int{}
	low := map[types.QName]int{}
	on := map[types.QName]bool{}
	var stack []types.QName
	out := map[types.QName]bool{}
	n := 0
	var visit func(v types.QName)
	visit = func(v types.QName) {
		index[v], low[v] = n, n
		n++
		stack = append(stack, v)
		on[v] = true
		for _, w := range edges[v] {
			if _, ok := index[w]; !ok {
				visit(w)
				if low[w] < low[v] {
					low[v] = low[w]
				}
			} else if on[w] && index[w] < low[v] {
				low[v] = index[w]
			}
		}
		if low[v] == index[v] {
			var comp []types.QName
			for {
				w := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				on[w] = false
				comp = append(comp, w)
				if w == v {
					break
				}
			}
			self := false
			for _, w := range edges[v] {
				if w == v {
					self = true
				}
			}
			if len(comp) > 1 || self {
				for _, w := range comp {
					out[w] = true
				}
			}
		}
	}
	for _, v := range nodes {
		if _, ok := index[v]; !ok {
			visit(v)
		}
	}
	return out
}

// dataSize estimates unsafe.Sizeof of a variant type's struct.
func (e *temitter) dataSize(q types.QName, visiting map[types.QName]bool) int {
	l := e.layouts[q]
	if l.kind == layoutEnum {
		return 1
	}
	if visiting[q] {
		return 8
	}
	visiting[q] = true
	defer delete(visiting, q)
	var sizes []int
	if l.tagged {
		sizes = append(sizes, 1)
	}
	for _, c := range e.data[q].Ctors {
		for _, f := range c.Fields {
			sizes = append(sizes, e.typeSize(f, visiting))
		}
	}
	return structSize(sizes)
}

// structSize lays fields out with Go's alignment (the alignment of a field
// is min(size, 8) rounded to a power of two).
func structSize(sizes []int) int {
	off, maxAlign := 0, 1
	for _, s := range sizes {
		a := 8
		switch {
		case s >= 8:
		case s >= 4:
			a = 4
		case s >= 2:
			a = 2
		default:
			a = 1
		}
		if s == 0 {
			a = 1
		}
		if a > maxAlign {
			maxAlign = a
		}
		off = (off + a - 1) / a * a
		off += s
	}
	return (off + maxAlign - 1) / maxAlign * maxAlign
}

func (e *temitter) typeSize(t types.Type, visiting map[types.QName]bool) int {
	switch t := types.Resolve(t).(type) {
	case *types.Con:
		switch t.Name {
		case types.Int.Name:
			return 4
		case types.Int64.Name, types.Float.Name, types.GoInt.Name:
			return 8
		case types.String.Name, types.GoError.Name, types.GoAny.Name:
			return 16
		case types.Bool.Name:
			return 1
		case types.Unit.Name:
			return 0
		case types.GoBytes.Name:
			return 24
		}
		if _, ok := t.Name.GoPackage(); ok {
			return 16
		}
		if _, ok := e.data[t.Name]; ok {
			if e.layouts[t.Name].kind == layoutPtr {
				return 8
			}
			return e.dataSize(t.Name, visiting)
		}
		return 16
	case *types.App:
		head, _ := types.Spine(t)
		if c, ok := head.(*types.Con); ok {
			switch c.Name {
			case types.Array.Name, types.GoSlice.Name:
				return 24
			case types.GoPtr.Name, types.GoMap.Name:
				return 8
			}
			if _, ok := e.data[c.Name]; ok {
				if e.layouts[c.Name].kind == layoutPtr {
					return 8
				}
				return e.dataSize(c.Name, visiting)
			}
		}
		return 16
	case *types.Func:
		return 8
	case *types.Tuple:
		var s []int
		for _, x := range t.Elems {
			s = append(s, e.typeSize(x, visiting))
		}
		return structSize(s)
	case *types.Record:
		var s []int
		for _, f := range t.Fields {
			s = append(s, e.typeSize(f.Type, visiting))
		}
		return structSize(s)
	}
	return 16
}

// ctorField is the Go field of a variant's i-th field.
func ctorField(ctor string, i int) string { return core.Escape(ctor) + "_" + itoa(i) }

// tagType is the Go type of a tag.
func tagType(d *types.DataInfo) string {
	if len(d.Ctors) > 256 {
		return "uint16"
	}
	return "uint8"
}
