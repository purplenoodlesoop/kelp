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
)
