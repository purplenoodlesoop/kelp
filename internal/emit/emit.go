// Package emit turns core IR into Go source (SPEC.md "Emitted Go (v0
// representation)"). It also provides the runtime sources and the
// generated main packages. Together with rt/ it is the only place that
// knows the v0 representation, so that it can be replaced later.
//
// The emitter engineer owns this package and rt/. Generated identifiers
// and package paths come from internal/core's mangle.go.
package emit

import (
	"line/internal/core"
)

// Options configures emission.
type Options struct {
	// GenImportPath is the Go import path of the gen directory, for example
	// "example.org/app/_line/gen" when the project's go.mod declares module
	// "example.org/app" and the output directory is <project>/_line. Module
	// packages live at core.PackagePath(GenImportPath, module).
	GenImportPath string

	// ProjectFromGen is the project root relative to the gen directory,
	// slash-separated ("../.." for the default <project>/_line/gen). A
	// //line directive in a file under gen/<dir>/ names
	// "<../ per element of dir>" + ProjectFromGen + "/" + Span.File, which
	// resolves from the generated file's directory. Standard library spans
	// ("$std/...") are written unchanged.
	ProjectFromGen string

	// NoLineDirectives disables //line directives (for readable golden
	// files).
	NoLineDirectives bool
}

// File is one generated file.
type File struct {
	// Path is slash-separated and relative to the gen directory:
	// "Std/Prelude/module.go", "rt/ctx.go", "main/main.go".
	Path    string
	Content []byte
}

// Module emits the Go package of one module: one or more files under
// core.PackageDir(m.Name). Output is gofmt-formatted and deterministic.
// m must come from a check without errors. The error is an internal
// compiler error, reported by the driver with emit.CodeInternal.
func Module(m *core.Module, opt Options) ([]File, error) {
	panic("not implemented: emit.Module")
}

// Runtime returns the runtime package sources (the non-test .go files of
// rt/, embedded in the compiler), with paths under "rt/".
func Runtime() []File {
	panic("not implemented: emit.Runtime")
}

// Main returns "main/main.go": package main, calling the entry module's
// main value through rt.Main, which installs the top-level context and
// turns an uncaught failure into a message and exit status 1.
func Main(entryModule string, opt Options) (File, error) {
	panic("not implemented: emit.Main")
}

// TestMain returns "test/main.go": package main that runs every test of
// the given modules through rt.RunTests, in module then source order, and
// prints one JSON result object per test (doc/architecture.md, "Tests").
// Selection by module happens here; the binary takes no flags in v0.
func TestMain(modules []*core.Module, opt Options) (File, error) {
	panic("not implemented: emit.TestMain")
}
