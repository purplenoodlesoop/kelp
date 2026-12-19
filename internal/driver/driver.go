// Package driver is the module graph, orchestration, and (after v0) the
// build cache, plus the command line of cmd/line (SPEC.md "CLI").
//
// Pipeline for one command (doc/architecture.md, "Pipeline"):
//
//  1. find the project root (nearest ancestor with go.mod) and the source
//     roots: the project directory and the embedded standard library
//     (line.StdFS);
//  2. read every needed file and call syntax.ParseImports to build the
//     module graph; report missing modules and import cycles;
//  3. load every "import go" path with one goimport.Importer.Load call;
//  4. parse modules with syntax.Parse;
//  5. in dependency order compute check.Interface for each module, then
//     run check.Check on all modules in parallel, each with the interfaces
//     of its transitive dependencies;
//  6. for build, run and emit: emit.Module per module, emit.Runtime,
//     emit.Main; write files under <out>/gen; run "go build" in the project
//     root; for test: emit.TestMain, build, run, read results;
//  7. sort diagnostics with diag.Sort and print them in the requested
//     format.
//
// The driver engineer owns this package and cmd/line.
package driver

import (
	"context"
	"io"

	"line/internal/diag"
)

// Options are shared by all commands.
type Options struct {
	// Dir is the directory the command runs in; paths on the command line
	// are relative to it. The project root is the nearest ancestor of Dir
	// (or Dir itself) that holds a go.mod.
	Dir string
	// Out is the output directory; empty means <project>/_line. Generated
	// Go goes to <Out>/gen.
	Out string
	// JSON selects the --json output format for check and test.
	JSON bool
	// Stdout and Stderr receive output. Diagnostics go to Stdout with
	// --json and to Stderr otherwise.
	Stdout, Stderr io.Writer
}

// Main runs the command line (args without the program name) and returns
// the process exit status: 0 on success, 1 when diagnostics with severity
// error were reported or a test failed, 2 on usage errors.
func Main(args []string, stdout, stderr io.Writer) int {
	panic("not implemented: driver.Main")
}

// Check type-checks the modules named by paths (files, or directories
// searched recursively for .ln files) and their dependencies. It returns
// all diagnostics, sorted. The error is for failures that are not
// diagnostics (I/O on the output, a cancelled context).
func Check(ctx context.Context, opt *Options, paths []string) ([]diag.Diagnostic, error) {
	panic("not implemented: driver.Check")
}

// Emit checks the program rooted at mainFile and writes its Go code under
// <Out>/gen without building it.
func Emit(ctx context.Context, opt *Options, mainFile string) ([]diag.Diagnostic, error) {
	panic("not implemented: driver.Emit")
}

// Build emits the program rooted at mainFile and runs "go build" in the
// project root, writing the binary to output (empty means the main
// module's last path component, lower-cased, in Dir). A failing go build
// is reported as a diagnostic with CodeGoBuild carrying go's output.
func Build(ctx context.Context, opt *Options, mainFile, output string) ([]diag.Diagnostic, error) {
	panic("not implemented: driver.Build")
}

// Run builds the program to a temporary binary and runs it with args,
// connecting the standard streams. It returns the program's exit status.
func Run(ctx context.Context, opt *Options, mainFile string, args []string) (int, []diag.Diagnostic, error) {
	panic("not implemented: driver.Run")
}

// TestResult is the outcome of one test block. Its JSON encoding is the
// line the test binary prints and the line "line test --json" prints
// (doc/architecture.md, "Tests").
type TestResult struct {
	Module string `json:"module"`
	Test   string `json:"test"`
	// Pure is the purity computed by the checker.
	Pure bool `json:"pure"`
	// Status is "pass" or "fail".
	Status string `json:"status"`
	// Message explains a failure: the assertion's source text and, for
	// "assert a == b" with Show, both values; or the panic message.
	Message string    `json:"message,omitempty"`
	Span    diag.Span `json:"span"`
}

// Test checks the modules named by paths, compiles their tests and runs
// them, returning one result per test in module then source order.
func Test(ctx context.Context, opt *Options, paths []string) ([]TestResult, []diag.Diagnostic, error) {
	panic("not implemented: driver.Test")
}
