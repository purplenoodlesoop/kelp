package opt

import (
	"slices"

	"kelp/internal/core"
	"kelp/internal/types"
)

// changing finds the functions that can return what they are given in a changed
// form: a map with one more entry, a record with another field. Where the old value
// is not used any more, updateInPlace changes it instead of making a new one, in a
// version of the function for that. So a module makes its own copy of such a
// function of another module, however long it is.
type changing struct {
	data map[types.QName]*types.DataInfo
	kept map[types.QName]bool // whether values of a type hold storage of their own
	of   map[*core.Def]bool
}

func newChanging(all ...[]*types.DataInfo) *changing {
	c := &changing{data: map[types.QName]*types.DataInfo{}, kept: map[types.QName]bool{types.Array.Name: true}, of: map[*core.Def]bool{}}
	for _, ds := range all {
		for _, d := range ds {
			c.data[d.Name] = d
		}
	}
	return c
}

// manyFields is from how many fields on a record may lie behind a pointer.
const manyFields = 4

// storage reports whether a declared type is a large record or holds arrays.
func (c *changing) storage(q types.QName) bool {
	is, known := c.kept[q]
	if known {
		return is
	}
	c.kept[q] = false
	d := c.data[q]
	if d == nil {
		return false
	}
	is = len(d.Ctors) == 1 && len(d.Ctors[0].Fields) >= manyFields
	for _, ctor := range d.Ctors {
		for _, f := range ctor.Fields {
			is = is || len(c.within(f)) > 0
		}
	}
	c.kept[q] = is
	return is
}

// within lists the types with storage that a value of type t has as itself or as
// a part, by the names in t.
func (c *changing) within(t types.Type) []types.QName {
	var out []types.QName
	var see func(t types.Type)
	see = func(t types.Type) {
		switch t := types.Resolve(t).(type) {
		case *types.Con:
			if c.storage(t.Name) {
				out = append(out, t.Name)
			}
		case *types.App:
			see(t.Fun)
			see(t.Arg)
		case *types.Tuple:
			for _, e := range t.Elems {
				see(e)
			}
		case *types.Record:
			for _, f := range t.Fields {
				see(f.Type)
			}
		}
	}
	see(t)
	return out
}

func (c *changing) function(d *core.Def) bool {
	is, known := c.of[d]
	if known {
		return is
	}
	if fn, ok := types.Resolve(d.Scheme.Type).(*types.Func); ok && d.Body != nil {
		back := c.within(fn.Result)
		for _, p := range fn.Params {
			is = is || slices.ContainsFunc(c.within(p), func(q types.QName) bool { return slices.Contains(back, q) })
		}
	}
	c.of[d] = is
	return is
}
