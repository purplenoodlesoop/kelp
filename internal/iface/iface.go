// Package iface defines module interfaces: everything a module makes visible, in
// the form the checker needs to check modules that import it (SPEC.md,
// "Separate compilation"), and a deterministic serialization so that a
// later per-module build can pass interfaces between processes.
//
// An interface is derived from a module's parse tree and the interfaces of
// its imports alone (check.Interface); bodies are not needed, because every
// top-level function and constant states its types. The checker never sees another
// module's AST.
package iface

import (
	"cmp"
	"slices"
	"strings"

	"kelp/internal/types"
)

// Version is the serialization format version. Decode rejects other
// versions; bump it on any incompatible change.
const Version = 2

// Interface is the visible surface of one module.
//
// Every list is sorted by name (instances by InstanceID string) in the
// canonical form that Encode writes and Decode returns; Sort puts an
// interface into that form. Order inside descriptors (constructors,
// operations, methods) is declaration order and significant.
//
// Instances are always present. Declared types (Data) carry their variants
// and fields, also when they are opaque: an importer may not use those, but
// needs them for the type's layout. For the same reason Data holds the
// private types (names beginning with "_") that an opaque type's fields
// mention; Hidden reports them. Visible constants and functions are Values.
// Std.Prelude and Std.Go also
// list the built-in opaque types of types.Builtins among their Data.
type Interface struct {
	// Module is the module path, "Std.Map".
	Module    string
	Aliases   []*types.AliasInfo
	Data      []*types.DataInfo
	Effects   []*types.EffectInfo
	Classes   []*types.ClassInfo
	Instances []*types.InstanceInfo
	Values    []*Value
	// Reexports are the names of "export import M (names)".
	Reexports []Reexport
}

// Reexport makes a visible name of another module available through this
// one: a type with its variants, an effect, a class, a function or a
// constant. Module declares the name (never another re-export), so its
// interface holds the descriptor.
type Reexport struct {
	Name   string
	Module string
}

// Value is a visible function or constant with its declared scheme.
// Effect operations and class methods are not listed here; they are
// reached through Effects and Classes.
type Value struct {
	Name   string
	Scheme *types.Scheme
}

// Hidden reports whether a declaration in an interface is there for layouts
// only and cannot be named by an importer: its name is private.
func Hidden(name string) bool { return strings.HasPrefix(name, "_") }

// Sort puts the interface into canonical order, in place.
func (i *Interface) Sort() {
	slices.SortFunc(i.Aliases, func(a, b *types.AliasInfo) int { return cmp.Compare(a.Name.Name, b.Name.Name) })
	slices.SortFunc(i.Data, func(a, b *types.DataInfo) int { return cmp.Compare(a.Name.Name, b.Name.Name) })
	slices.SortFunc(i.Effects, func(a, b *types.EffectInfo) int { return cmp.Compare(a.Name.Name, b.Name.Name) })
	slices.SortFunc(i.Classes, func(a, b *types.ClassInfo) int { return cmp.Compare(a.Name.Name, b.Name.Name) })
	slices.SortFunc(i.Instances, func(a, b *types.InstanceInfo) int { return cmp.Compare(a.ID.String(), b.ID.String()) })
	slices.SortFunc(i.Values, func(a, b *Value) int { return cmp.Compare(a.Name, b.Name) })
	slices.SortFunc(i.Reexports, func(a, b Reexport) int { return cmp.Compare(a.Name, b.Name) })
}

// Alias returns the alias with the given name, or nil.
func (i *Interface) Alias(name string) *types.AliasInfo {
	return find(i.Aliases, func(a *types.AliasInfo) bool { return a.Name.Name == name })
}

// DataType returns the data type with the given name, or nil.
func (i *Interface) DataType(name string) *types.DataInfo {
	return find(i.Data, func(d *types.DataInfo) bool { return d.Name.Name == name })
}

// Ctor returns the constructor with the given name and its data
// type, or nils.
func (i *Interface) Ctor(name string) (*types.DataInfo, *types.CtorInfo) {
	for _, d := range i.Data {
		for _, c := range d.Ctors {
			if c.Name == name {
				return d, c
			}
		}
	}
	return nil, nil
}

// Effect returns the effect with the given name, or nil.
func (i *Interface) Effect(name string) *types.EffectInfo {
	return find(i.Effects, func(e *types.EffectInfo) bool { return e.Name.Name == name })
}

// Op returns the effect operation with the given name and its
// effect, or nils.
func (i *Interface) Op(name string) (*types.EffectInfo, *types.OpInfo) {
	for _, e := range i.Effects {
		for _, op := range e.Ops {
			if op.Name == name {
				return e, op
			}
		}
	}
	return nil, nil
}

// Class returns the class with the given name, or nil.
func (i *Interface) Class(name string) *types.ClassInfo {
	return find(i.Classes, func(c *types.ClassInfo) bool { return c.Name.Name == name })
}

// MethodOf returns the class method with the given name and its
// class, or nils.
func (i *Interface) MethodOf(name string) (*types.ClassInfo, *types.MethodInfo) {
	for _, c := range i.Classes {
		for _, m := range c.Methods {
			if m.Name == name {
				return c, m
			}
		}
	}
	return nil, nil
}

// Value returns the value with the given name, or nil.
func (i *Interface) Value(name string) *Value {
	return find(i.Values, func(v *Value) bool { return v.Name == name })
}

func find[T any](xs []T, ok func(T) bool) T {
	for _, x := range xs {
		if ok(x) {
			return x
		}
	}
	var zero T
	return zero
}
