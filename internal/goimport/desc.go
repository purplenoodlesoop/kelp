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
	// TypeParams are the parameters of a generic function or type; the other
	// types mention them by index.
	TypeParams []types.GoTypeParam `json:"typeParams,omitempty"`
	// Sig is the signature of a function.
	Sig *types.GoSignature `json:"sig,omitempty"`
	// Type is the type of a variable or constant (its default type when
	// untyped), or the type a type member denotes.
	Type *types.GoType `json:"type,omitempty"`
	// Const is the exact constant value. Untyped is set when the constant is
	// an untyped number.
	Const   string `json:"const,omitempty"`
	Untyped bool   `json:"untyped,omitempty"`
	// Builtin marks a function built into Go, which takes no written type
	// arguments.
	Builtin bool `json:"builtin,omitempty"`
	// Unsupported is a reason found while extracting (a constraint, an
	// unrepresentable constant). Reasons that follow from the Go types alone
	// are found again by the Planner.
	Unsupported string `json:"unsupported,omitempty"`
}

// typeDesc describes a Go named type. For a generic type everything mentions
// its type parameters by index.
type typeDesc struct {
	Pkg        string              `json:"pkg"`
	Name       string              `json:"name"`
	Hidden     bool                `json:"hidden,omitempty"`
	TypeParams []types.GoTypeParam `json:"typeParams,omitempty"`
	// Under is the exact underlying type.
	Under types.GoType `json:"under"`
	// NoCopy is set when values must not be copied (go vet's copylocks).
	NoCopy bool `json:"noCopy,omitempty"`
	// ValueSet and PtrSet are the method sets of T and *T, exported and
	// unexported, sorted by methodName, for implementation checks. An
	// interface has neither: Under has its methods.
	ValueSet []types.GoMethod `json:"valueSet,omitempty"`
	PtrSet   []types.GoMethod `json:"ptrSet,omitempty"`
	// Selectors are the exported fields and methods selectable on an
	// addressable value of type T (promoted ones included, ambiguous ones
	// excluded), sorted by name.
	Selectors []selDesc `json:"selectors,omitempty"`
}

func (d *typeDesc) key() string { return d.Pkg + "." + d.Name }

// selDesc is a selectable field or method.
type selDesc struct {
	Name  string             `json:"name"`
	Field bool               `json:"field,omitempty"`
	Pkg   string             `json:"pkg"`             // declaring package
	Owner string             `json:"owner,omitempty"` // the named type that declares it
	Type  *types.GoType      `json:"type,omitempty"`  // field type
	Sig   *types.GoSignature `json:"sig,omitempty"`   // method signature
	// TypeParams are the own type parameters of a generic method, which the
	// signature mentions after those of the type.
	TypeParams []types.GoTypeParam `json:"typeParams,omitempty"`
	// ViaPtr: the field is reached through an embedded pointer. PtrRecv: the
	// method is declared on the pointer.
	ViaPtr  bool `json:"viaPtr,omitempty"`
	PtrRecv bool `json:"ptrRecv,omitempty"`
}
