package emit

// Layouts of declared types (doc/typed-representation.md, section 3). A
// layout is a pure function of the descriptors, never of an instantiation, so
// that every module computes the same one.

import (
	"sort"
	"strings"

	"kelp/internal/core"
	"kelp/internal/scc"
	"kelp/internal/types"
)

const (
	layoutEnum  = iota // L1: every variant without fields; a small integer
	layoutValue        // L3: a struct by value, tagged when it has several variants
	layoutPtr          // L4: a pointer to such a struct
)

type layout struct {
	kind int
	// tagged: the struct has a Tag field.
	tagged bool
	// nilCtor is the tag of the variant represented by nil (layoutPtr with
	// exactly one variant without fields), or -1.
	nilCtor int
	// erased marks the parameters of kind * that have no Go type parameter:
	// values of them are boxed. Go rejects a type whose instantiations grow
	// without end, as in "Nested<a> = Flat(a) | Deeper(Nested<(a, a)>)".
	erased []bool
	// generic: the Go type has type parameters, so it can have no static
	// values.
	generic bool
}

// maxValueSize is the largest struct, in bytes, passed by value (measured,
// doc/typed-representation.md section 3).
const maxValueSize = 64

func (e *emitter) layoutOf(q types.QName) *layout {
	if len(e.layouts) == 0 {
		e.computeLayouts()
	}
	l, ok := e.layouts[q]
	if !ok {
		e.fail("no layout for type %s", q)
	}
	return l
}

// computeLayouts decides the layout of every known type. A type is a pointer
// when it contains itself by value, directly or through other types held by
// value, or when its struct exceeds maxValueSize. A field of a type
// parameter's type counts 16 bytes.
func (e *emitter) computeLayouts() {
	names := make([]types.QName, 0, len(e.data))
	for q := range e.data {
		names = append(names, q)
	}
	sort.Slice(names, func(i, j int) bool { return names[i].Less(names[j]) })
	contains := scc.New(len(names))
	index := map[types.QName]int{}
	for i, q := range names {
		index[q] = i
	}
	for i, q := range names {
		for _, c := range e.data[q].Ctors {
			for _, f := range c.Fields {
				for _, r := range byValueRefs(f) {
					if j, ok := index[r]; ok {
						contains.Add(i, j, 0)
					}
				}
			}
		}
	}
	comp := contains.Components()
	erased := e.erasedData(names)
	// Contained types first: whether a type is too large depends on the
	// layouts of what it holds.
	var decide func(i int)
	decide = func(i int) {
		q := names[i]
		if e.layouts[q] != nil {
			return
		}
		d := e.data[q]
		l := &layout{nilCtor: -1, kind: layoutValue, erased: erased[q]}
		e.layouts[q] = l
		for j, p := range d.Params {
			if isStar(p.Kind) && !l.erased[j] {
				l.generic = true
			}
		}
		if contains.Cyclic(i, comp) {
			l.kind = layoutPtr
		}
		l.shape(d)
		for _, x := range contains.Out[i] {
			decide(x.To)
		}
		if l.kind == layoutValue && e.dataSize(q) > maxValueSize {
			l.kind = layoutPtr
			l.shape(d)
		}
	}
	for i := range names {
		decide(i)
	}
}

// shape sets the tag and the nil variant that follow from the kind.
func (l *layout) shape(d *types.DataInfo) {
	with, without, bare := 0, 0, -1
	for _, c := range d.Ctors {
		if len(c.Fields) > 0 {
			with++
		} else {
			without++
			bare = c.Tag
		}
	}
	if with == 0 {
		l.kind = layoutEnum
		return
	}
	l.tagged = with+without > 1
	if l.kind == layoutPtr && without == 1 {
		l.nilCtor = bare
		l.tagged = with > 1
	}
}

// byValueRefs lists the declared types a field of type t contains by value:
// through tuples, records and type arguments of declared types, but not
// through arrays, functions, maps or pointers.
func byValueRefs(t types.Type) []types.QName {
	var out []types.QName
	var walk func(t types.Type)
	walk = func(t types.Type) {
		switch t := types.Resolve(t).(type) {
		case *types.Con, *types.App:
			head, args := types.Spine(t)
			c, ok := head.(*types.Con)
			if !ok || builtinName(c.Name) {
				return
			}
			if _, ok := c.Name.GoPackage(); ok {
				return
			}
			out = append(out, c.Name)
			for _, a := range args {
				walk(a)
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

var builtinNames = func() map[types.QName]*types.DataInfo {
	m := map[types.QName]*types.DataInfo{}
	for _, ds := range types.Builtins {
		for _, d := range ds {
			m[d.Name] = d
		}
	}
	return m
}()

func builtinName(q types.QName) bool { return builtinNames[q] != nil }

// dataSize is unsafe.Sizeof of a type's struct. Types held by value do not
// form cycles.
func (e *emitter) dataSize(q types.QName) int {
	l := e.layouts[q]
	switch l.kind {
	case layoutEnum:
		if len(e.data[q].Ctors) > 256 {
			return 2
		}
		return 1
	}
	var sizes []int
	if l.tagged {
		sizes = append(sizes, 1)
	}
	for _, c := range e.data[q].Ctors {
		for _, f := range c.Fields {
			sizes = append(sizes, e.typeSize(f))
		}
	}
	return structSize(sizes)
}

// structSize lays fields out with Go's alignment, taking the alignment of a
// field to be its size rounded down to a power of two, at most 8.
func structSize(sizes []int) int {
	off, maxAlign := 0, 1
	for _, s := range sizes {
		a := 1
		switch {
		case s >= 8:
			a = 8
		case s >= 4:
			a = 4
		case s >= 2:
			a = 2
		}
		maxAlign = max(maxAlign, a)
		off = (off+a-1)/a*a + s
	}
	return (off + maxAlign - 1) / maxAlign * maxAlign
}

func (e *emitter) typeSize(t types.Type) int {
	fields := func(ts []types.Type) int {
		s := make([]int, len(ts))
		for i, t := range ts {
			s[i] = e.typeSize(t)
		}
		return structSize(s)
	}
	switch t := types.Resolve(t).(type) {
	case *types.Con, *types.App:
		head, _ := types.Spine(t)
		c, ok := head.(*types.Con)
		if !ok {
			return 16
		}
		if n := types.Numbers[c.Name]; n != nil {
			return n.Bits / 8
		}
		switch c.Name {
		case types.GoPtr.Name, types.GoMap.Name, types.Cells.Name, types.Cell.Name,
			types.Task.Name, types.Chan.Name, types.ChanReceive.Name, types.ChanSend.Name, types.ChanCase.Name:
			return 8
		case types.Char.Name:
			return 4
		case types.Bool.Name:
			return 1
		case types.Unit.Name, types.Never.Name:
			return 0
		case types.GoBytes.Name, types.Array.Name, types.GoSlice.Name:
			return 24
		}
		if l, ok := e.layouts[c.Name]; ok {
			if l.kind == layoutPtr {
				return 8
			}
			return e.dataSize(c.Name)
		}
		// String, Go.Error, Go.Any, and Go named types, whose size is not
		// known here.
		return 16
	case *types.Func:
		return 8
	case *types.Tuple:
		return fields(t.Elems)
	case *types.Record:
		var ts []types.Type
		for _, f := range sortedFields(t) {
			ts = append(ts, f.Type)
		}
		return fields(ts)
	}
	return 16
}

// ctorField is the Go field of a constructor's i-th field: F_name in a type
// with one variant, <Variant>_name in others, and the position instead of
// the name of an unnamed field. It starts with a capital letter also when the
// variant is private: in per-module builds (nix/program.nix) the bodies of a
// module are in a Go package apart from its types.
func ctorField(d *types.DataInfo, tag, i int) string {
	c := d.Ctors[tag]
	prefix := core.Escape(c.Name)
	switch {
	case len(d.Ctors) == 1:
		prefix = "F"
	case strings.HasPrefix(c.Name, "_"):
		prefix = "P" + core.Sep + prefix
	}
	if c.Named() {
		return prefix + "_" + core.Escape(c.FieldNames[i])
	}
	return prefix + "_" + itoa(i)
}

// tagType is the Go type of a tag.
func tagType(d *types.DataInfo) string {
	if len(d.Ctors) > 256 {
		return "uint16"
	}
	return "uint8"
}

// LargeTypes returns the types of a program with one variant whose values are
// pointers, for the optimizer: updating one of them allocates.
func LargeTypes(mods []*core.Module) map[types.QName]bool {
	e := &emitter{data: map[types.QName]*types.DataInfo{}, layouts: map[types.QName]*layout{}}
	for _, m := range mods {
		for _, ds := range [][]*types.DataInfo{m.ForeignData, m.Data} {
			for _, d := range ds {
				e.data[d.Name] = d
			}
		}
	}
	e.computeLayouts()
	large := map[types.QName]bool{}
	for q, l := range e.layouts {
		if l.kind == layoutPtr && len(e.data[q].Ctors) == 1 {
			large[q] = true
		}
	}
	return large
}
