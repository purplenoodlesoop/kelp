// Package goimport answers the checker's questions about Go packages
// (SPEC.md section 9): what a package member is, what a field or method on
// a Go type is, and whether one Go type is assignable to another. Answers
// are expressed with the Go descriptors of internal/types (GoType,
// GoObject, GoFunc, GoValue), which core carries to the emitter, so that
// neither the checker nor the emitter depends on go/types.
//
// The importer engineer owns this package's behaviour: New, LineType and
// GoTypeOf are stubs to be implemented with golang.org/x/tools/go/packages
// and go/types. Fake is a ready, map-backed Importer for tests of other
// packages.
package goimport

import (
	"golang.org/x/tools/go/packages"

	"line/internal/diag"
	"line/internal/types"
)

// LoadMode is the go/packages load mode the importer starts from: names and
// type information of the requested packages, read from export data.
const LoadMode = packages.NeedName | packages.NeedTypes

// Config configures a real importer.
type Config struct {
	// Dir is the project root, the directory holding the project's go.mod.
	// go/packages runs there, so the project's go.mod supplies third-party
	// packages (github.com/google/uuid in the http example).
	Dir string
	// Env is the environment for the go command; nil means the process
	// environment.
	Env []string
	// BuildFlags are passed to the go command.
	BuildFlags []string
}

// Package identifies a loaded Go package.
type Package struct {
	// Path is the import path.
	Path string
	// Name is the package name from its package clause.
	Name string
}

// Importer is what the checker asks about Go. Implementations must be safe
// for concurrent use: modules are checked in parallel and share one
// Importer.
//
// Errors returned by the methods are *Error values; the checker attaches
// the span of the offending import, name or selector and reports them as
// diagnostics with Error.Code.
type Importer interface {
	// Load loads the given import paths in as few go command invocations as
	// possible. The driver calls it once with every Go import of the module
	// graph before checking starts. The result maps each path that failed to
	// its error; it is empty when all loaded. Paths not loaded beforehand
	// are loaded on first use by the other methods.
	Load(paths []string) map[string]error

	// Package returns the package with the given import path.
	Package(path string) (*Package, error)

	// Member resolves pkgPath.name: a function, variable, constant or named
	// type exported by the package. A member that exists but cannot be used
	// in v0 is returned with GoObject.Unsupported set, not as an error, so
	// that the diagnostic appears only where it is used.
	Member(pkgPath, name string) (*types.GoObject, error)

	// Selector resolves x.name where x has Go type recv: a field (through
	// embedded structs) or a method in the method set of an addressable
	// value of type recv (so pointer methods are found on T; the emitter
	// binds the receiver to a local variable before calling).
	Selector(recv types.GoType, name string) (*types.GoObject, error)

	// AssignableTo reports whether a value of Go type value may be passed
	// where Go type target is expected, by Go's assignability rules.
	AssignableTo(value, target types.GoType) bool
}

// New returns an importer that reads package information with go/packages.
func New(cfg Config) Importer {
	panic("not implemented: goimport.New")
}

// LineType maps a Go type to its Line type by the table of SPEC.md section
// 9: string, bool, float64 to String, Bool, Float; int32 (rune) to Int;
// int, int64 to Int64; error to Go.Error; a named type P.T to the opaque
// *types.Con with QName go:P.T; *T to Go.Ptr<T>; []byte to Go.Bytes; []T
// and map[K]V to Go.Slice<T> and Go.Map<K, V>; func(A) R to
// (A) -> R ! {Go}; any to Go.Any. Anything else is an *Error with
// CodeUnsupportedType.
func LineType(t types.GoType) (types.Type, error) {
	panic("not implemented: goimport.LineType")
}

// GoTypeOf maps a Line type back to the Go type of its values, for
// assignability questions and for the emitter's type assertions. It
// reports false for Line types with no Go counterpart (data types,
// records, tuples, Array, functions with effects other than Go).
func GoTypeOf(t types.Type) (types.GoType, bool) {
	panic("not implemented: goimport.GoTypeOf")
}

// Error is an importer error with a stable diagnostic code.
type Error struct {
	Code    diag.Code
	Message string
}

func (e *Error) Error() string { return e.Message }
