// Package driver is the module graph, orchestration and the steps of a build by
// Nix, plus the command line of cmd/kelp (SPEC.md "CLI").
//
// Nix runs a step for each module, and a few for a project (compilemodule.go,
// projectsteps.go). A step that takes a project as a whole, and Kelp's tests, make
// one session go through these phases (doc/architecture.md, "Pipeline"):
//
//  1. discover: find the project root (nearest ancestor with go.mod) and
//     the source roots (the project directory and the embedded standard
//     library), read every needed file and build the module graph from
//     syntax.ParseImports alone, reporting missing modules, import cycles
//     and files whose path is not a module name;
//  2. parse: syntax.Parse, in parallel;
//  3. go import: one goimport.Importer.Load call with every "import go"
//     path of the program;
//  4. interface: check.Interface in dependency order (independent modules in
//     parallel);
//  5. check: check.Check on every module, in parallel, each with its
//     transitive dependencies' interfaces;
//  6. emit and write: the optimizer and emit.Module per module, emit.Runtime,
//     emit.Main or emit.TestMain;
//  7. go build in the project root.
//
// Diagnostics of every phase are sorted with diag.Sort and printed once.
// A panic in another package is recovered per module and phase and becomes
// a CodeInternal diagnostic, so one bug does not hide other diagnostics.
//
// The driver engineer owns this package and cmd/kelp.
package driver

import (
	"context"
	"io"
	"io/fs"
	"time"

	"kelp/internal/diag"
)

// Version is the compiler's version, printed by "kelp version".
const Version = "0.3.0"

// Options are shared by all commands and by what makes a program as a whole.
type Options struct {
	// Dir is the directory the command runs in; paths are relative to it. The
	// project root is the nearest ancestor of Dir (or Dir itself) that holds a
	// go.mod. Empty means the process's working directory.
	Dir string
	// JSON selects the --json output format.
	JSON bool
	// Plain leaves the optimizer out. It is for the tests of this repository, where
	// what programs do must not depend on it.
	Plain bool
	// Timeout is the longest one test may take: 0 is DefaultTimeout, a
	// negative value no limit.
	Timeout time.Duration
	// BenchTime is how long or how often a benchmark runs its action, as "go
	// test -benchtime" takes it: "2s" or "100x". Empty is one second.
	BenchTime string
	// Seed is the seed of the properties of a test run; nil is a random one.
	Seed *int64
	// Diagnostics go to Stdout with --json and to Stderr otherwise.
	Stdout, Stderr io.Writer

	// Stats, if non-nil, receives what the last session did.
	Stats *Stats

	// LibFS is the source root of the wrapper libraries, holding Lib/..., in
	// place of the one shipped with the compiler. It exists for tests of the
	// wrapper library mechanism.
	LibFS fs.FS

	// Test hooks; zero values select the real implementations.
	fe       frontend // the compiler phases of the other packages
	stdFS    fs.FS    // the standard library source root (holding Std/...)
	packages []string // the packages' directories, in place of $KELP_PACKAGES
}

// Stats describes what a session did, for tests.
type Stats struct {
	// Checked lists the modules that were checked, sorted: all but those that an
	// error below them made it impossible for.
	Checked []string
	// Internal is set when a compiler bug was reported.
	Internal bool
}

// The functions below make a program as a whole and from nothing: every module in
// one session, and each a Go package that the go command builds. Nix makes programs
// for other systems, libraries and benchmarks like that. They are what Kelp's tests hold
// its steps to, and share with them only the phases of a session.

// Check type-checks the modules named by paths (files, or directories
// searched recursively for .kelp files) and their dependencies. It returns
// all diagnostics, sorted. The error is for failures that are not
// diagnostics (I/O on the output, a cancelled context).
func Check(ctx context.Context, opt *Options, paths []string) ([]diag.Diagnostic, error) {
	s, err := newSession(ctx, opt, modeCheck)
	if err != nil {
		return nil, err
	}
	err = s.compile(paths)
	return s.finish(), err
}

// Emit checks the program rooted at mainFile and writes its Go code to the
// directory _kelp/gen of the project without building it.
func Emit(ctx context.Context, opt *Options, mainFile string) ([]diag.Diagnostic, error) {
	s, err := newSession(ctx, opt, modeBuild)
	if err != nil {
		return nil, err
	}
	err = s.compile([]string{mainFile})
	return s.finish(), err
}

// Build emits the program rooted at mainFile and runs "go build" in the
// project root, writing the binary to output. A failing go build
// is reported as a diagnostic: CodeGoBuild when the generated code is at
// fault (a compiler bug), CodeGoCommand otherwise.
func Build(ctx context.Context, opt *Options, mainFile, output string) ([]diag.Diagnostic, error) {
	s, err := newSession(ctx, opt, modeBuild)
	if err != nil {
		return nil, err
	}
	if err = s.compile([]string{mainFile}); err == nil && s.ok() {
		err = s.goBuild(entryDir, absIn(s.dir, output))
	}
	return s.finish(), err
}

// TestResult is the outcome of one test block. Its JSON encoding is the
// line the test binary prints and a line of results.jsonl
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
	// Property describes the failure of a property.
	Property *PropertyFailure `json:"property,omitempty"`
}

// PropertyFailure is rt.PropertyFailure.
type PropertyFailure struct {
	// Input is the smallest failing input found.
	Input string `json:"input"`
	Seed  int64  `json:"seed"`
	// Cases is how many inputs were tried, the failing one included.
	Cases   int64 `json:"cases"`
	Shrinks int64 `json:"shrinks"`
}

// BenchResult is one measurement of a benchmark, rt.BenchResult.
type BenchResult struct {
	Module string `json:"module"`
	// Bench is the function's name, with " #2" and so on for its later calls
	// of Bench.measure.
	Bench string `json:"bench"`
	// Status is "pass" or "fail".
	Status       string    `json:"status"`
	Runs         int64     `json:"runs"`
	NsPerRun     float64   `json:"nsPerRun"`
	BytesPerRun  int64     `json:"bytesPerRun"`
	AllocsPerRun int64     `json:"allocsPerRun"`
	Message      string    `json:"message,omitempty"`
	Span         diag.Span `json:"span"`
}

// DefaultTimeout is the timeout of a test when none is given.
const DefaultTimeout = 30 * time.Second

// Test checks the modules named by paths, compiles their tests and runs
// them, returning one result per test in module then source order.
func Test(ctx context.Context, opt *Options, paths []string) ([]TestResult, []diag.Diagnostic, error) {
	s, err := newSession(ctx, opt, modeTest)
	if err != nil {
		return nil, nil, err
	}
	var results []TestResult
	if err = s.compile(paths); err == nil && s.ok() && len(s.testModules()) > 0 {
		results, err = s.test()
	}
	return results, s.finish(), err
}
