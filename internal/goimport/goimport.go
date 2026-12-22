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
	// CacheDir is the directory of the on-disk cache of translated
	// packages. Empty means $KELP_GOIMPORT_CACHE, else
	// <user cache dir>/kelp/goimport; "off" disables the cache.
	CacheDir string
	// CacheCgo also caches packages that use cgo. Their types can depend on
	// C headers, so the caller must know that those do not change.
	CacheCgo bool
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

	// AssignableTo reports whether a value of Go type value may be passed
	// where Go type target is expected, by Go's assignability rules.
	AssignableTo(value, target types.GoType) bool

	// Number returns the underlying basic type of a Go named number type,
	// "int64" for time.Duration, and "" for every other type.
	Number(t types.GoType) string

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

// KelpType maps a Go type to its Kelp type by the table of SPEC.md section
// 9: string and bool to String and Bool; rune to Char; the numbers by width,
// int64 and int to Int, uint64 and uint to UInt64, float64 to Float; error to Go.Error; a named type P.T to the opaque
// *types.Con with QName go:P.T; *T to Go.Ptr<T>; []byte to Go.Bytes; []T
// and map[K]V to Go.Slice<T> and Go.Map<K, V>; func(A) R to
// R fn[Go](A); any to Go.Any. Anything else is an *Error with
// CodeUnsupportedType.
//
// Named types are treated as opaque values here; the result does not
// depend on what the named type is. int inside a pointer, slice or map is
// Go.Int, and uint Go.UInt ([]int is Go.Slice<Go.Int>), because Kelp's Int is
// Go's int64 and a []int is not a []int64; func types there are refused.
// A func type maps with callback rules: an error result stays a Go.Error
// value.
func KelpType(t types.GoType) (types.Type, error) {
	return zeroPlanner.KelpType(t)
}

// GoTypeOf maps a Kelp type back to the Go type of its values, for
// assignability questions and for the emitter's type assertions. It
// reports false for Kelp types with no Go counterpart (data types,
// records, tuples, Array, functions with effects other than Go).
//
// Every number type is the Go type of its width, Int int64 (never int:
// KelpType merges the two, so the inverse picks the Kelp type's own
// representation), Char int32 marked as a rune, String
// string, Bool bool, Go.Error error, Go.Any any, Go.Bytes []byte, Go.Int
// int, Go.UInt uint, Go.Ptr,
// Go.Slice and Go.Map their Go counterparts, a go: constructor its named
// type. A function type maps to a func type when its row has only Go
// labels (or none) and no tail other than an unsolved meta; () as result
// means no result and a tuple several.
func GoTypeOf(t types.Type) (types.GoType, bool) {
	return goTypeOf(t)
}

// ValuePlan returns the plan by which a Go value of type t, found by a type
// test, becomes a Kelp value.
func ValuePlan(t types.GoType) (*types.GoValue, error) {
	v, err := zeroPlanner.value(t, fromGo, false)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// Error is an importer error with a stable diagnostic code.
type Error struct {
	Code    diag.Code
	Message string
}

func (e *Error) Error() string { return e.Message }
