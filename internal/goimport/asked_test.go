package goimport

import (
	"testing"

	"kelp/internal/types"
)

// TestAskedOfForm: what the form of a type tells is no question to Go.
func TestAskedOfForm(t *testing.T) {
	recorder := func() *Asked { return NewAsked(func() Importer { return &Fake{} }) }
	asked := recorder()
	channel := types.GoType{Kind: types.GoChanType, Elem: &types.GoType{Kind: types.GoKelpType, Kelp: types.Int}}
	asked.IsInterface(channel)
	asked.Underlying(channel)
	asked.Number(channel)
	asked.ListSelectors(channel)
	if asked.Any() {
		t.Error("a channel of Kelp's counts as a question to Go")
	}
	for what, ask := range map[string]func(*Asked){
		"whether a type of a package is an interface": func(a *Asked) { a.IsInterface(Named("net/http", "Handler")) },
		"a type of Kelp in one of Go": func(a *Asked) {
			a.Plan(types.GoType{Kind: types.GoSliceType, Elem: &types.GoType{Kind: types.GoKelpType, Kelp: types.Int}}, true)
		},
		"a member": func(a *Asked) { a.Member("slices", "Sort") },
	} {
		asked := recorder()
		if ask(asked); !asked.Any() {
			t.Errorf("%s does not count", what)
		}
	}
}
