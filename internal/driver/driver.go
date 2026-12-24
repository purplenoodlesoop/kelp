// Package driver is the module graph, orchestration and build cache, plus
// the command line of cmd/kelp (SPEC.md "CLI").
//
// Pipeline for one command (doc/architecture.md, "Pipeline"):
//
//  1. discover: find the project root (nearest ancestor with go.mod) and
//     the source roots (the project directory and the embedded standard
//     library), read every needed file and build the module graph from
//     syntax.ParseImports alone, reporting missing modules, import cycles
//     and files whose path is not a module name;
//  2. parse: syntax.Parse, in parallel, for every module the cache cannot
//     answer;
//  3. go import: one goimport.Importer.Load call with every "import go"
//     path of the modules that may need checking;
//  4. interface: check.Interface in dependency order (independent modules in
//     parallel), or the cached interface when the module's source and its
//     dependencies' interface fingerprints are unchanged;
//  5. check: check.Check on every module that missed the cache, in
//     parallel, each with its transitive dependencies' interfaces;
//  6. emit and write: emit.Module per checked module, emit.Runtime,
//     emit.Main or emit.TestMain; each file is kept under the hash of its
//     content, so runs beside this one do not disturb it;
//  7. go build in the project root, then run the program or the tests.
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
	"path/filepath"
	"time"

	"kelp/internal/diag"
)

// Version is the compiler's version, printed by "kelp version". The cache
// key additionally includes a hash of the compiler executable, so a
// rebuilt compiler never reuses results of another build.
const Version = "0.1.0"

// Options are shared by all commands.
type Options struct {
	// Dir is the directory the command runs in; paths on the command line
	// are relative to it. The project root is the nearest ancestor of Dir
	// (or Dir itself) that holds a go.mod. Empty means the process's
	// working directory.
	Dir string
	// Out is the output directory; empty means <project>/_kelp. It must be
	// inside the project, because the generated packages are part of the
	// project's Go module. shared.go tells what lies in it.
	Out string
	// JSON selects the --json output format.
	JSON bool
	// Timings prints the wall time of every phase to Stderr.
	Timings bool
	// Release makes a release build: the whole program goes through the
	// optimizer (internal/opt). It has a directory of its own, <Out>/release.
	Release bool
	// NoCache ignores the incremental cache (it is still rewritten).
	NoCache bool
	// Filter selects the tests whose "Module.name" contains it; empty
	// selects all.
	Filter string
	// Timeout is the longest one test may take: 0 is DefaultTimeout, a
	// negative value no limit.
	Timeout time.Duration
	// BenchTime is how long or how often a benchmark runs its action, as "go
	// test -benchtime" takes it: "2s" or "100x". Empty is one second.
	BenchTime string
	// Seed is the seed of the properties of a test run; nil is a random one.
	Seed *int64
	// Stdin, Stdout and Stderr are the standard streams. Diagnostics go to
	// Stdout with --json and to Stderr otherwise; a program started by Run
	// is connected to all three.
	Stdin          io.Reader
	Stdout, Stderr io.Writer

	// Stats, if non-nil, receives what the last command did: phase times
	// and which modules were checked or taken from the cache.
	Stats *Stats

	// LibFS is the source root of the wrapper libraries, holding Lib/..., in
	// place of the one shipped with the compiler. It exists for tests of the
	// wrapper library mechanism.
	LibFS fs.FS

	// Test hooks; zero values select the real implementations.
	fe       frontend // the compiler phases of the other packages
	stdFS    fs.FS    // the standard library source root (holding Std/...)
	packages []string // the packages' directories, in place of $KELP_PACKAGES
	exeFP    string   // the compiler fingerprint
}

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

// Emit checks the program rooted at mainFile and writes its Go code under
// <Out>/gen without building it.
func Emit(ctx context.Context, opt *Options, mainFile string) ([]diag.Diagnostic, error) {
	s, err := newSession(ctx, opt, modeEmit)
	if err != nil {
		return nil, err
	}
	if err = s.compile([]string{mainFile}); err == nil && s.ok() && s.runtimeOK {
		err = s.writeGen()
	}
	return s.finish(), err
}

// Build emits the program rooted at mainFile and runs "go build" in the
// project root, writing the binary to output (empty means the main
// module's last path component, lower-cased, in Dir). A failing go build
// is reported as a diagnostic: CodeGoBuild when the generated code is at
// fault (a compiler bug), CodeGoCommand otherwise.
func Build(ctx context.Context, opt *Options, mainFile, output string) ([]diag.Diagnostic, error) {
	s, err := newSession(ctx, opt, modeBuild)
	if err != nil {
		return nil, err
	}
	if err = s.compile([]string{mainFile}); err == nil && s.ok() {
		if output == "" {
			output = defaultBinaryName(s.mainModule)
		}
		_, err = s.goBuild(entryDir, filepath.Base(output), absIn(s.dir, output))
	}
	return s.finish(), err
}

// Run builds the program and runs it with args, connecting the standard streams.
// The binary is kept, so that an unchanged program is not linked again.
// It returns the program's exit status; -1 when it did not run.
func Run(ctx context.Context, opt *Options, mainFile string, args []string) (int, []diag.Diagnostic, error) {
	s, err := newSession(ctx, opt, modeBuild)
	if err != nil {
		return -1, nil, err
	}
	status := -1
	if err = s.compile([]string{mainFile}); err == nil && s.ok() {
		name, bin := defaultBinaryName(s.mainModule), ""
		if bin, err = s.goBuild(entryDir, name, s.keptBinary(name)); err == nil && s.ok() {
			s.leave() // the program may run for days
			status, err = s.runProgram(bin, args)
		}
	}
	return status, s.finish(), err
}

// TestResult is the outcome of one test block. Its JSON encoding is the
// line the test binary prints and the line "kelp test --json" prints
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

// Bench checks the modules named by paths, compiles their benchmarks and runs
// those the filter selects, one at a time, in module then source order.
func Bench(ctx context.Context, opt *Options, paths []string) ([]BenchResult, []diag.Diagnostic, error) {
	s, err := newSession(ctx, opt, modeBench)
	if err != nil {
		return nil, nil, err
	}
	var results []BenchResult
	if err = s.compile(paths); err == nil && s.ok() && len(s.testModules()) > 0 {
		results, err = s.bench()
	}
	return results, s.finish(), err
}

// DefaultTimeout is the timeout of a test when none is given.
const DefaultTimeout = 30 * time.Second

// Test checks the modules named by paths, compiles their tests and runs
// the selected ones, returning one result per test in module then source
// order. A pure test whose result is cached is not run again.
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
