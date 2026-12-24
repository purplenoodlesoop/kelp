package goimport

import (
	"sync/atomic"

	"kelp/internal/types"
)

// Asked is the Importer that one module is checked with. It remembers whether the
// module depends on Go packages, which its imports do not tell: a verdict on a
// method, for one, is asked for without any.
type Asked struct {
	importer func() Importer
	any      atomic.Bool
}

// NewAsked returns a recorder in front of what importer returns, which is called
// at the first question.
func NewAsked(importer func() Importer) *Asked { return &Asked{importer: importer} }

// Any reports whether something was asked that a Go package has a say in.
func (a *Asked) Any() bool { return a != nil && a.any.Load() }

// about notes a question about a type, unless the answer lies in the form of the
// type. Kelp's own channels are Go types too, and a module that uses them does not
// depend on Go for that.
func (a *Asked) about(t types.GoType) {
	if t.Kind == types.GoNamedType && t.Pkg != "" {
		a.any.Store(true)
	}
}

// Load implements Importer. It is not a question: it says nothing about Go.
func (a *Asked) Load(paths []string) map[string]error { return a.importer().Load(paths) }

// Package implements Importer.
func (a *Asked) Package(path string) (*Package, error) {
	a.any.Store(true)
	return a.importer().Package(path)
}

// Member implements Importer.
func (a *Asked) Member(pkgPath, name string) (*types.GoObject, error) {
	a.any.Store(true)
	return a.importer().Member(pkgPath, name)
}

// Selector implements Importer.
func (a *Asked) Selector(recv types.GoType, name string) (*types.GoObject, error) {
	a.member(recv)
	return a.importer().Selector(recv, name)
}

// ListSelectors implements Importer.
func (a *Asked) ListSelectors(recv types.GoType) []*types.GoObject {
	a.member(recv)
	return a.importer().ListSelectors(recv)
}

// member notes a question about the members of a type, which a channel has none
// of.
func (a *Asked) member(recv types.GoType) {
	if recv.Kind != types.GoChanType {
		a.any.Store(true)
	}
}

// AssignableTo implements Importer.
func (a *Asked) AssignableTo(value, target types.GoType) bool {
	a.any.Store(true)
	return a.importer().AssignableTo(value, target)
}

// Number implements Importer.
func (a *Asked) Number(t types.GoType) string {
	a.about(t)
	return a.importer().Number(t)
}

// Underlying implements Importer.
func (a *Asked) Underlying(t types.GoType) (types.GoType, bool) {
	a.about(t)
	return a.importer().Underlying(t)
}

// Plan implements Importer.
func (a *Asked) Plan(t types.GoType, toKelp bool) (types.GoValue, error) {
	a.any.Store(true)
	return a.importer().Plan(t, toKelp)
}

// IsInterface implements Importer.
func (a *Asked) IsInterface(t types.GoType) bool {
	a.about(t)
	return a.importer().IsInterface(t)
}
