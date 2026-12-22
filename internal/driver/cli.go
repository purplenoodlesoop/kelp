package driver

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"kelp/internal/diag"
)

const usage = `Kelp compiles Kelp programs to Go.

Usage:
  kelp <command> [flags] [arguments]

Commands:
  check [--json] <file-or-dir>...    type-check modules and their imports
  build [-o binary] [--release] <Main.kelp>
                                     emit Go and run "go build"; --release
                                     optimizes the whole program
  build --library -o <dir> [--c prefix] <Module.kelp>
                                     write a Go package with the functions that
                                     the module's library returns; --c exports
                                     those on text, numbers and Bool to C too
  run <Main.kelp> [-- args]          build and run a program
  test [--filter name] [--timeout d] [--seed n] <file-or-dir>...
                                     run the tests of modules: those whose
                                     Module.name contains --filter, each for
                                     at most --timeout (default 30s, 0 none);
                                     pure results are cached. --seed replays
                                     the properties of an earlier run and
                                     runs every test
  bench [--filter name] [--benchtime t] <file-or-dir>...
                                     run the benchmarks of modules, one at a
                                     time; each measures for --benchtime
                                     (default 1s; "100x" is 100 runs)
  emit [--out dir] <Main.kelp>       emit Go without building
  fmt [--check] <file-or-dir>...     rewrite files in the canonical layout;
                                     --check only lists files that would change
  doc <Module>                       print a module's visible API and its
                                     documentation comments
  doc --trusted [<Module>]           list the uses of Go.pure, with their
                                     reasons: in one module, or in all of Std
                                     and Lib
  deps                               add the Go modules the project's imports
                                     and wrapper libraries need to go.mod;
                                     downloads nothing
  compile-module <step> ...          compile one module, for build systems
  version                            print the compiler version
  help [command]                     print this help

Flags of every command:
  -C dir        run as if started in dir
  --json        machine-readable output on stdout: one JSON object per
                diagnostic (and per result for "test" and "bench"), nothing else
  --out dir     output directory, inside the project (default <project>/_kelp)
  --timings     print the wall time of every phase to stderr
  --no-cache    ignore the caches under <out>/cache
  --release     for build, run, test, bench and emit: a release build, which behaves
                the same, runs faster and takes longer to make; its output
                directory is <out>/release

The project is the nearest directory at or above the working directory
holding a go.mod; check, test and bench default to the whole project. Exit status:
0 on success, 1 when errors were reported or a test or benchmark failed, 2 on usage
errors and internal compiler errors.
`

// Main runs the command line (args without the program name) and returns
// the process exit status: 0 on success, 1 when diagnostics with severity
// error were reported or a test failed, 2 on usage errors and internal
// compiler errors. For "run" it is the program's own exit status.
func Main(args []string, stdout, stderr io.Writer) int {
	return run(args, &Options{Stdin: os.Stdin, Stdout: stdout, Stderr: stderr})
}

// MainLib is Main with lib as the source root of the Lib.* modules in place
// of the libraries shipped with the compiler. It exists for tests of the
// wrapper library mechanism.
func MainLib(lib fs.FS, args []string, stdout, stderr io.Writer) int {
	return run(args, &Options{Stdin: os.Stdin, Stdout: stdout, Stderr: stderr, libFS: lib})
}

func run(args []string, opt *Options) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return mainWith(ctx, args, opt)
}

// command is a parsed command line.
type command struct {
	name    string
	paths   []string // check, test: files or directories; others: the main file
	output  string   // build -o
	library bool     // build --library
	c       string   // build --library --c
	check   bool     // fmt --check
	trusted bool     // doc --trusted
	runArgs []string // run: the program's arguments
	opt     Options
}

type usageError struct{ msg string }

func (e *usageError) Error() string { return e.msg }

// parseArgs parses a command line into a command. Flags may appear
// anywhere before "--" (for run: before the main file).
func parseArgs(args []string, base Options) (*command, error) {
	c := &command{opt: base}
	// The flags of every command may also come before it.
before:
	for len(args) > 0 {
		switch {
		case args[0] == "--timings":
			c.opt.Timings, args = true, args[1:]
		case args[0] == "--no-cache":
			c.opt.NoCache, args = true, args[1:]
		case args[0] == "--json":
			c.opt.JSON, args = true, args[1:]
		case args[0] == "-C":
			if len(args) < 2 {
				return nil, &usageError{"-C needs a directory"}
			}
			c.opt.Dir = absIn(c.opt.Dir, args[1])
			args = args[2:]
		case strings.HasPrefix(args[0], "-C=") || strings.HasPrefix(args[0], "--C="):
			_, d, _ := strings.Cut(args[0], "=")
			c.opt.Dir = absIn(c.opt.Dir, d)
			args = args[1:]
		default:
			break before
		}
	}
	if len(args) == 0 {
		return nil, &usageError{"no command given"}
	}
	c.name, args = args[0], args[1:]
	switch c.name {
	case "-h", "-help", "--help":
		c.name = "help"
	case "-version", "--version":
		c.name = "version"
	}
	if c.name == "help" || c.name == "version" {
		return c, nil
	}
	fs := flag.NewFlagSet(c.name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.BoolVar(&c.opt.JSON, "json", c.opt.JSON, "")
	fs.BoolVar(&c.opt.Timings, "timings", c.opt.Timings, "")
	fs.BoolVar(&c.opt.NoCache, "no-cache", c.opt.NoCache, "")
	fs.StringVar(&c.opt.Out, "out", "", "")
	fs.Func("C", "", func(d string) error {
		c.opt.Dir = absIn(c.opt.Dir, d)
		return nil
	})
	switch c.name {
	case "build", "run", "test", "emit", "bench":
		fs.BoolVar(&c.opt.Release, "release", false, "")
	}
	switch c.name {
	case "build":
		fs.StringVar(&c.output, "o", "", "")
		fs.BoolVar(&c.library, "library", false, "")
		fs.StringVar(&c.c, "c", "", "")
	case "fmt":
		fs.BoolVar(&c.check, "check", false, "")
	case "test":
		fs.StringVar(&c.opt.Filter, "filter", "", "")
		fs.DurationVar(&c.opt.Timeout, "timeout", DefaultTimeout, "")
		fs.Func("seed", "", func(v string) error {
			n, err := strconv.ParseInt(v, 10, 64)
			c.opt.Seed = &n
			return err
		})
	case "bench":
		fs.StringVar(&c.opt.Filter, "filter", "", "")
		fs.Func("benchtime", "", func(v string) error {
			c.opt.BenchTime = v
			if n, ok := strings.CutSuffix(v, "x"); ok {
				if i, err := strconv.Atoi(n); err != nil || i <= 0 {
					return errors.New("want a positive count before x")
				}
				return nil
			}
			if d, err := time.ParseDuration(v); err != nil || d <= 0 {
				return errors.New(`want a duration such as 2s, or a count such as 100x`)
			}
			return nil
		})
	case "doc":
		fs.BoolVar(&c.trusted, "trusted", false, "")
	case "check", "run", "emit", "deps":
	default:
		return nil, &usageError{fmt.Sprintf("unknown command %q", c.name)}
	}
	var after []string
	if i := slices.Index(args, "--"); i >= 0 {
		args, after = args[:i], args[i+1:]
	}
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return nil, &usageError{fmt.Sprintf("%s: %v", c.name, err)}
		}
		args = fs.Args()
		if len(args) == 0 {
			break
		}
		c.paths = append(c.paths, args[0])
		args = args[1:]
		if c.name == "run" {
			c.runArgs = append(c.runArgs, args...)
			args = nil
		}
	}
	switch c.name {
	case "run":
		if len(c.paths) == 0 && len(after) > 0 {
			c.paths, after = after[:1], after[1:]
		}
		c.runArgs = append(c.runArgs, after...)
		if len(c.paths) != 1 {
			return nil, &usageError{"run needs exactly one main file: kelp run <Main.kelp> [-- args]"}
		}
	case "deps":
		if len(c.paths)+len(after) != 0 {
			return nil, &usageError{"deps takes no arguments: it covers the whole project"}
		}
	case "doc":
		c.paths = append(c.paths, after...)
		if len(c.paths) == 0 && c.trusted {
			c.paths = []string{""} // every module that can have one
		}
		if len(c.paths) != 1 {
			return nil, &usageError{"doc needs exactly one module: kelp doc <Module>, for example kelp doc Std.Prelude"}
		}
	case "build", "emit":
		c.paths = append(c.paths, after...)
		if len(c.paths) != 1 {
			return nil, &usageError{fmt.Sprintf("%s needs exactly one main file: kelp %s <Main.kelp>", c.name, c.name)}
		}
	default:
		c.paths = append(c.paths, after...)
		if len(c.paths) == 0 {
			c.paths = []string{"."}
		}
	}
	switch {
	case c.library && c.output == "":
		return nil, &usageError{"build --library needs -o <dir>, the directory of the Go package"}
	case c.c != "" && !c.library:
		return nil, &usageError{"build --c needs --library"}
	case c.c != "" && !cIdentifier.MatchString(c.c):
		return nil, &usageError{fmt.Sprintf("build --c: no name in C begins with %q", c.c)}
	}
	if c.name == "test" {
		switch {
		case c.opt.Timeout < 0:
			return nil, &usageError{"test: --timeout cannot be negative"}
		case c.opt.Timeout == 0:
			c.opt.Timeout = -1 // no limit
		}
	}
	if c.opt.Out != "" {
		c.opt.Out = absIn(dirOr(c.opt.Dir), c.opt.Out)
	}
	return c, nil
}

func dirOr(d string) string {
	if d != "" {
		return d
	}
	wd, _ := os.Getwd()
	return wd
}

func mainWith(ctx context.Context, args []string, base *Options) int {
	if len(args) > 0 && args[0] == "compile-module" {
		return compileModule(ctx, args[1:], base)
	}
	c, err := parseArgs(args, *base)
	if err != nil {
		fmt.Fprintf(base.Stderr, "kelp: %v\n\n%s", err, usage)
		return 2
	}
	opt := &c.opt
	switch c.name {
	case "help":
		io.WriteString(opt.Stdout, usage)
		return 0
	case "version":
		fmt.Fprintf(opt.Stdout, "kelp %s (%s, %s/%s)\n", Version, runtime.Version(), runtime.GOOS, runtime.GOARCH)
		return 0
	}
	stats := &Stats{}
	opt.Stats = stats
	var ds []diag.Diagnostic
	var results []TestResult
	var benches []BenchResult
	status := -1
	switch c.name {
	case "deps":
		var actions []DepsAction
		actions, ds, err = Deps(ctx, opt)
		writeDeps(opt.Stdout, actions, opt.JSON, diag.HasErrors(ds) || err != nil)
	case "doc":
		if c.trusted {
			var uses []Trust
			uses, ds, err = Trusted(ctx, opt, c.paths[0])
			writeTrusted(opt.Stdout, uses, opt.JSON)
			break
		}
		var items []DocItem
		items, ds, err = Doc(ctx, opt, c.paths[0])
		writeDoc(opt.Stdout, items, opt.JSON)
	case "check":
		ds, err = Check(ctx, opt, c.paths)
	case "emit":
		ds, err = Emit(ctx, opt, c.paths[0])
	case "build":
		if c.library {
			ds, err = BuildLibrary(ctx, opt, c.paths[0], c.output, c.c)
			break
		}
		ds, err = Build(ctx, opt, c.paths[0], c.output)
	case "run":
		// Diagnostics are printed before the program's own output starts.
		status, ds, err = Run(ctx, opt, c.paths[0], c.runArgs)
	case "test":
		results, ds, err = Test(ctx, opt, c.paths)
	case "bench":
		benches, ds, err = Bench(ctx, opt, c.paths)
	case "fmt":
		var changed []string
		changed, ds, err = Fmt(ctx, opt, c.paths, c.check)
		writeChanged(opt, changed)
		if c.check && len(changed) > 0 {
			status = 1
		}
	}
	if werr := writeDiags(opt, ds); werr != nil && err == nil {
		err = werr
	}
	if c.name == "test" {
		writeResults(opt, results)
		if opt.Filter != "" && len(results) == 0 && err == nil && !diag.HasErrors(ds) {
			fmt.Fprintf(opt.Stderr, "kelp: no test matches %q\n", opt.Filter)
		}
	}
	if c.name == "bench" {
		writeBenches(opt, benches)
		if len(benches) == 0 && err == nil && !diag.HasErrors(ds) {
			fmt.Fprintln(opt.Stderr, "kelp: no benchmarks to run")
		}
	}
	if opt.Timings {
		writeTimings(opt.Stderr, stats)
	}
	switch {
	case err != nil:
		fmt.Fprintf(opt.Stderr, "kelp: %v\n", err)
		return 2
	case stats.Internal:
		return 2
	case diag.HasErrors(ds):
		return 1
	case status >= 0:
		return status
	}
	for _, r := range results {
		if r.Status != "pass" {
			return 1
		}
	}
	for _, r := range benches {
		if r.Status != "pass" {
			return 1
		}
	}
	return 0
}

// writeChanged lists the files kelp fmt changed (or would change), one per
// line; with --json as {"file": ...} objects.
func writeChanged(opt *Options, files []string) {
	for _, f := range files {
		if opt.JSON {
			data, _ := json.Marshal(map[string]string{"file": f})
			fmt.Fprintf(opt.Stdout, "%s\n", data)
		} else {
			fmt.Fprintln(opt.Stdout, f)
		}
	}
}

func writeDiags(opt *Options, ds []diag.Diagnostic) error {
	if opt.JSON {
		return diag.WriteJSON(opt.Stdout, ds)
	}
	return diag.WriteHuman(opt.Stderr, ds, diag.HumanOptions{Source: sourceLoader(opt)})
}

func writeResults(opt *Options, results []TestResult) {
	if !opt.JSON {
		if len(results) > 0 {
			writeTestResults(opt.Stdout, results)
		}
		return
	}
	enc := json.NewEncoder(opt.Stdout)
	enc.SetEscapeHTML(false)
	for _, r := range results {
		enc.Encode(r)
	}
}

// sourceLoader returns the contents of span files for quoting: project
// files from the project root, "$std/..." from the standard library.
func sourceLoader(opt *Options) func(string) []byte {
	var std fs.FS
	if opt.stdFS != nil {
		std = opt.stdFS
	} else {
		std = (&session{opt: opt}).stdFS()
	}
	lib := (&session{opt: opt}).libFS()
	root := ""
	pkgs := &project{}
	(&session{opt: opt}).openRoots(pkgs)
	if p, d := findProject(dirOr(opt.Dir), "", std); d == nil {
		root = p.root
	}
	return func(file string) []byte {
		if rest, ok := strings.CutPrefix(file, stdPrefix); ok {
			data, _ := fs.ReadFile(std, rest)
			return data
		}
		if rest, ok := strings.CutPrefix(file, libPrefix); ok {
			data, _ := fs.ReadFile(lib, rest)
			return data
		}
		if strings.HasPrefix(file, pkgPrefix) {
			return pkgs.packageSource(file)
		}
		if root == "" || file == "" || filepath.IsAbs(file) || strings.HasPrefix(file, "..") {
			return nil
		}
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file)))
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return data
	}
}
