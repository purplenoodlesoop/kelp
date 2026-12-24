// Package goimport answers the checker's questions about Go packages
// (SPEC.md section 9): what a package member is, what a field or method on
// a Go type is, and whether one Go type is assignable to another. Answers
// are expressed with the Go descriptors of internal/types (GoType,
// GoObject, GoFunc, GoValue), which core carries to the emitter, so that
// neither the checker nor the emitter depends on go/types.
//
// New returns the real importer (go/packages and go/types, with an on-disk
// cache of translated packages); Fake is a map-backed Importer for tests of
// other packages; Describe prints everything Kelp sees in a Go package.
// doc/decisions-goimport.md records the choices made here.
package goimport

import (
	"kelp/internal/diag"
	"kelp/internal/types"
)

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
	// Program lists the Go packages of the whole program. The first load, of
	// whichever package, loads them all: whether a function is pure can depend
	// on every package, so no verdict may be given before they are known.
	Program []string
	// CacheDir is the directory of the on-disk cache of translated
	// packages; without one nothing is kept.
	CacheDir string
	// Fixed says that nothing changes that the cache was made from, as among
	// the inputs of a build step. Then packages that use cgo are cached too,
	// whose types can depend on C headers, and no source is read to see
	// whether an entry still holds.
	Fixed bool
	// NoCache disables the on-disk cache.
	NoCache bool
	// NoPurity disables the purity analysis: no function is pure.
	NoPurity bool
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

	// ListSelectors lists the fields and methods selectable on a value of
	// Go type recv, sorted by name.
	ListSelectors(recv types.GoType) []*types.GoObject

	// AssignableTo reports whether a value of Go type value may be passed
	// where Go type target is expected, by Go's assignability rules.
	AssignableTo(value, target types.GoType) bool

	// Number returns the underlying basic type of a Go named number type,
	// "int64" for time.Duration, and "" for every other type.
	Number(t types.GoType) string

	// Underlying returns the underlying type of a named type, and whether
	// its values must not be copied (they hold a lock); any other type is
	// returned as it is.
	Underlying(t types.GoType) (under types.GoType, noCopy bool)

	// Plan plans the conversion of a value of a Go type to Kelp, or from
	// Kelp to Go: what a parameter or a result of that type would have.
	Plan(t types.GoType, toKelp bool) (types.GoValue, error)

	// IsInterface reports whether t is an interface type, whose values have
	// a dynamic type that a match can test.
	IsInterface(t types.GoType) bool
}

// New returns an importer that reads package information with go/packages.
// Environment: the go command runs with Env (or the process
// environment), plus GOPROXY=off and GOTOOLCHAIN=local when the
// environment does not set those variables, so the importer never
// downloads modules or toolchains by itself; packages must be in the
// module cache, vendored, or in the standard library. GOFLAGS, GOWORK,
// GOOS, GOARCH, CGO_ENABLED, GOPATH and GOMODCACHE are respected and are
// part of the cache key.
func New(cfg Config) Importer {
	return NewReal(cfg)
}

// KelpType maps a Go type to the Kelp type of its values by the table of
// SPEC.md section 9: what a result of that type is. Anything it cannot map is
// an *Error with CodeUnsupportedType.
//
// Named types are treated as opaque values here; the result does not depend
// on what the named type is.
func KelpType(t types.GoType) (types.Type, error) {
	return zeroPlanner.KelpType(t)
}

// ExactType maps a Go type to the Kelp type that stands for exactly it,
// which is what a container of it holds: int is Go.Int, and a func, array or
// unnamed struct has a constructor of its own (internal/types/goexact.go).
func ExactType(t types.GoType) (types.Type, error) { return exactType(&t) }

// GoTypeOf maps a Kelp type back to the Go type of its values, for
// assignability questions. It reports false for Kelp types with no Go
// counterpart (declared types, records, tuples, Array, functions), also
// inside a Go container.
//
// Every number type is the Go type of its width, Int int64 (never int:
// KelpType merges the two, so the inverse picks the Kelp type's own
// representation), Char int32 marked as a rune, String string, Bool bool, () struct{}, and the types of Std.Go and of Go packages
// their Go counterparts.
func GoTypeOf(t types.Type) (types.GoType, bool) {
	g := ExactGoType(t)
	ok := true
	g.Map(func(x types.GoType) (types.GoType, bool) {
		ok = ok && x.Kind != types.GoKelpType
		return x, false
	})
	return g, ok
}

// Exact replaces the Kelp types in a Go type by the Go types they stand for,
// as far as they stand for one.
func Exact(t types.GoType) types.GoType {
	return t.Map(func(x types.GoType) (types.GoType, bool) {
		if x.Kind != types.GoKelpType {
			return x, false
		}
		return ExactGoType(x.Kelp), true
	})
}

// ValuePlan returns the plan by which a Go value of type t, found by a type
// test for the Kelp type want, becomes a value of that type. A test for Int
// finds a Go int as well as an int64, and one for UInt64 a uint: Kelp makes no
// difference between them in parameters and results either.
func ValuePlan(t types.GoType, want types.Type) *types.GoValue {
	v := &types.GoValue{Go: t, Kelp: want}
	v.NilCheck = nilable(&t)
	switch {
	case t.Kind != types.GoBasicType:
	case t.Rune:
		v.Conv = types.ConvCharFromGo
	case t.Basic == "int64":
		v.Conv = types.ConvIntFromGo
	case t.Basic == "uint64":
		v.Conv = types.ConvUIntFromGo
	}
	return v
}

// Error is an importer error with a stable diagnostic code.
type Error struct {
	Code    diag.Code
	Message string
}

func (e *Error) Error() string { return e.Message }
