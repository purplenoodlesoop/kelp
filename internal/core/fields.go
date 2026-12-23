package core

import (
	"sync"

	"kelp/internal/types"
)

// KnowFields lets the Each types in the core of m find the fields of the types
// that mods declare and mention. A release build, which makes one program of all
// modules, gives them all; every other module has what it needs itself.
func (m *Module) KnowFields(mods ...*Module) {
	if m.Fields != nil {
		m.Fields.Set(fieldsOf(mods))
	}
}

// KnowAllFields is KnowFields for modules that become one program.
func KnowAllFields(mods []*Module) {
	look := fieldsOf(mods)
	for _, m := range mods {
		if m.Fields != nil {
			m.Fields.Set(look)
		}
	}
}

func fieldsOf(mods []*Module) func(types.QName) (*types.DataInfo, bool) {
	known := sync.OnceValue(func() map[types.QName]*types.DataInfo {
		out := map[types.QName]*types.DataInfo{}
		for _, m := range mods {
			for _, ds := range [2][]*types.DataInfo{m.ForeignData, m.Data} {
				for _, d := range ds {
					out[d.Name] = d
				}
			}
		}
		return out
	})
	return func(q types.QName) (*types.DataInfo, bool) { return known()[q], false }
}
