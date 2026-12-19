// Package iface defines module interfaces: everything a module exports, in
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

	"kelp/internal/types"
)

// Version is the serialization format version. Decode rejects other
// versions; bump it on any incompatible change.
const Version = 1

// Interface is the exported surface of one module.
//
// Every list is sorted by name (instances by InstanceID string) in the
// canonical form that Encode writes and Decode returns; Sort puts an
// interface into that form. Order inside descriptors (constructors,
// operations, methods) is declaration order and significant.
//
// Instances are always exported. Variant types (Data) are exported with
// their variants. Record type declarations are Aliases with Record set.
// Exported constants and functions are Values. Std.Prelude and Std.Go also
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
}

// Value is an exported function or constant with its declared scheme.
// Effect operations and class methods are not listed here; they are
// reached through Effects and Classes.
type Value struct {
	Name   string
	Scheme *types.Scheme
}

// Sort puts the interface into canonical order, in place.
func (i *Interface) Sort() {
	slices.SortFunc(i.Aliases, func(a, b *types.AliasInfo) int { return cmp.Compare(a.Name.Name, b.Name.Name) })
	slices.SortFunc(i.Data, func(a, b *types.DataInfo) int { return cmp.Compare(a.Name.Name, b.Name.Name) })
	slices.SortFunc(i.Effects, func(a, b *types.EffectInfo) int { return cmp.Compare(a.Name.Name, b.Name.Name) })
	slices.SortFunc(i.Classes, func(a, b *types.ClassInfo) int { return cmp.Compare(a.Name.Name, b.Name.Name) })
	slices.SortFunc(i.Instances, func(a, b *types.InstanceInfo) int { return cmp.Compare(a.ID.String(), b.ID.String()) })
	slices.SortFunc(i.Values, func(a, b *Value) int { return cmp.Compare(a.Name, b.Name) })
}

// Alias returns the exported alias with the given name, or nil.
func (i *Interface) Alias(name string) *types.AliasInfo {
	return find(i.Aliases, func(a *types.AliasInfo) bool { return a.Name.Name == name })
}

// DataType returns the exported data type with the given name, or nil.
func (i *Interface) DataType(name string) *types.DataInfo {
	return find(i.Data, func(d *types.DataInfo) bool { return d.Name.Name == name })
}

// Ctor returns the exported constructor with the given name and its data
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

// Effect returns the exported effect with the given name, or nil.
func (i *Interface) Effect(name string) *types.EffectInfo {
	return find(i.Effects, func(e *types.EffectInfo) bool { return e.Name.Name == name })
}

// Op returns the exported effect operation with the given name and its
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

// Class returns the exported class with the given name, or nil.
func (i *Interface) Class(name string) *types.ClassInfo {
	return find(i.Classes, func(c *types.ClassInfo) bool { return c.Name.Name == name })
}

// MethodOf returns the exported class method with the given name and its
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

// Value returns the exported value with the given name, or nil.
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
