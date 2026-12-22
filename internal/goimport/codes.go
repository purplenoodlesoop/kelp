package goimport

import "kelp/internal/diag"

// Diagnostic codes for Go import: range E0500-E0599. The importer returns
// them in *Error; the checker reports them with spans.
const (
	// CodePackageNotFound: an "import go" path that go/packages cannot load.
	CodePackageNotFound diag.Code = "E0500"
	// CodeUnknownMember: Name.Member where the package has no such exported
	// member.
	CodeUnknownMember diag.Code = "E0501"
	// CodeUnsupportedMember: the member exists but uses a Go type v0 cannot
	// map (the diagnostic names the type).
	CodeUnsupportedMember diag.Code = "E0502"
	// CodeUnknownSelector: x.name on a Go value whose type has no such field
	// or method.
	CodeUnknownSelector diag.Code = "E0503"
	// CodeUnsupportedType: a Go type with no Kelp counterpart.
	CodeUnsupportedType diag.Code = "E0504"
	// CodeNotAssignable: a Go value passed where Go's assignability rules
	// reject it.
	CodeNotAssignable diag.Code = "E0505"
	// CodePackageErrors: the Go package loaded with errors.
	CodePackageErrors diag.Code = "E0506"
	// CodeNotAFunction: a Go variable, constant or type called like a
	// function.
	CodeNotAFunction diag.Code = "E0507"
	// CodeFactSyntax: a malformed line in kelp.facts.
	CodeFactSyntax diag.Code = "E0508"
	// CodeFactUnknown: an entry of kelp.facts names a package or member that
	// does not exist.
	CodeFactUnknown diag.Code = "E0509"
	// CodeFactSignature: an entry's signature differs from the Go
	// declaration.
	CodeFactSignature diag.Code = "E0510"
	// CodeCannotBuild: a Go value that Kelp cannot make: an interface with
	// methods private to its package, a copy of a struct that holds a lock.
	CodeCannotBuild diag.Code = "E0511"
	// CodeBadNil: Go.nil or Go.optional where nothing can be nil.
	CodeBadNil diag.Code = "E0512"
	// CodeTypeArgument: a type argument that does not satisfy its constraint.
	CodeTypeArgument diag.Code = "E0513"
	// CodeWritesArray: a Kelp array given to a Go function that may write to
	// the slice.
	CodeWritesArray diag.Code = "E0514"
	// CodeBadPure: a use of Go.pure or Go.erasing that its rules do not
	// allow.
	CodeBadPure diag.Code = "E0517"
	// CodeWritesValue: a Go method that may change its receiver, called on a
	// struct held by value.
	CodeWritesValue diag.Code = "E0515"
	// CodeWritesCopy: a Go slice, map or pointer that would be copied where
	// the program could write to it.
	CodeWritesCopy diag.Code = "E0516"
)
