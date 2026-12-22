package goimport

import "kelp/internal/types"

// The package description is the Kelp-facing summary of a Go package that
// the importer extracts from go/types once and then serves every question
// from (and stores in the on-disk cache). It holds only Go types
// (types.GoType); Kelp types and conversion plans are recomputed from it by
// the Planner, so the cache never has to encode Kelp types and cannot drift
// from the planning rules.

// pkgDesc describes one loaded package.
type pkgDesc struct {
	Path    string       `json:"path"`
	Name    string       `json:"name"`
	Members []memberDesc `json:"members"` // exported members, sorted by name
	// Types describes every named type reachable from the package's
	// exported API (its own and other packages'), sorted by key, so that
	// selectors and assignability can be answered for any Go value a Kelp
	// program can obtain through this package.
	Types []typeDesc `json:"types"`
}

// memberDesc describes one exported package member.
type memberDesc struct {
	Name string             `json:"name"`
	Kind types.GoObjectKind `json:"kind"`
	// Sig is the signature of a function.
	Sig *types.GoSignature `json:"sig,omitempty"`
	// Type is the type of a variable or constant (its default type when
	// untyped), or the type a type member denotes.
	Type *types.GoType `json:"type,omitempty"`
	// Const is the exact constant value. Untyped is set when the constant is
	// an untyped number.
	Const   string `json:"const,omitempty"`
	Untyped bool   `json:"untyped,omitempty"`
	// Unsupported is a reason found while extracting (generic function,
	// builtin, unrepresentable constant). Reasons that follow from the Go
	// types alone are found again by the Planner.
	Unsupported string `json:"unsupported,omitempty"`
}

// typeDesc describes a Go named type.
type typeDesc struct {
	Pkg  string `json:"pkg"`
	Name string `json:"name"`
	// Under classifies the underlying type; UnderSig is the signature of a
	// named func type.
	Under    UnderKind          `json:"under,omitempty"`
	UnderSig *types.GoSignature `json:"underSig,omitempty"`
	// UnderKey is the exact identity of the underlying type (types.GoType
	// String syntax; see key in translate.go), for Go's rule that values of
	// identical underlying types are assignable when one side is unnamed.
	UnderKey string `json:"underKey"`
	// Number is the underlying basic type of a named number type.
	Number string `json:"number,omitempty"`
	// ValueSet and PtrSet are the method sets of T and *T (for an
	// interface: its methods, and PtrSet is empty), exported and
	// unexported, by qualified name and exact signature, for
	// implementation checks.
	ValueSet []methodKey `json:"valueSet,omitempty"`
	PtrSet   []methodKey `json:"ptrSet,omitempty"`
	// Selectors are the exported fields and methods selectable on an
	// addressable value of type T (promoted ones included, ambiguous ones
	// excluded), sorted by name.
	Selectors []selDesc `json:"selectors,omitempty"`
}

func (d *typeDesc) key() string { return d.Pkg + "." + d.Name }

// methodKey is a method in a method set: Name is qualified by its package
// path when unexported ("io/fs.private"), Sig is its exact signature.
type methodKey struct {
	Name string `json:"name"`
	Sig  string `json:"sig"`
}

// selDesc is a selectable field or method.
type selDesc struct {
	Name  string             `json:"name"`
	Field bool               `json:"field,omitempty"`
	Pkg   string             `json:"pkg"`            // declaring package
	Type  *types.GoType      `json:"type,omitempty"` // field type
	Sig   *types.GoSignature `json:"sig,omitempty"`  // method signature
}
