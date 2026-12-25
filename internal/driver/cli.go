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
	"strings"
	"syscall"

	"kelp/internal/diag"
)

const usage = `Kelp compiles Kelp programs to Go. A project is built, run and tested by Nix:

  nix run . -- a b                   run the program with arguments
  nix build                          build it; .#release builds it for speed
  nix build -L .#check               show the errors of all modules
  nix build -L .#test.Shop           run the tests of the module Shop;
                                     .#test.Shop.sellsTea runs one of them,
                                     and .#test those of all modules
  nix run .#bench.Speed              run the benchmarks of the module Speed
  nix build .#doc                    write down what each module offers
  nix flake check                    run every check of the project
  nix run .#deps                     bring go.mod up to date with the imports

Usage:
  kelp <command> [flags] [arguments]

Commands:
  fmt [--check] <file-or-dir>...     rewrite files in the canonical layout;
                                     --check only lists files that would change
  highlight <file>                   print a file coloured, as HTML; --json gives
                                     each piece of it with what it is
  compile-module <step> ...          one step of a build, for build systems
  version                            print the compiler version
  help                               print this help

Flags of fmt and highlight:
  -C dir        run as if started in dir
  --json        machine-readable output on stdout, one JSON object per line

fmt defaults to the working directory. Exit status: 0 on success, 1 when errors were
reported or fmt --check found files to change, 2 on usage errors and internal
compiler errors.
`

// gone are the commands that Nix took the place of, with what to use now.
var gone = map[string]string{
	"check": `kelp check is gone: "nix build -L .#check" shows the errors of all modules`,
	"build": `kelp build is gone: "nix build" builds the program, "nix build .#release" one for speed, and "nix build .#<name>" a library of the project`,
	"run":   `kelp run is gone: "nix run . -- <arguments>" runs the program`,
	"test":  `kelp test is gone: "nix build -L .#test.<Module>" runs the tests of a module, and "nix build -L .#test" those of all`,
	"bench": `kelp bench is gone: "nix run .#bench.<Module>" runs the benchmarks of a module`,
	"emit":  `kelp emit is gone: "nix build" builds the program, and keeps no Go code of it as a whole`,
	"doc":   `kelp doc is gone: "nix build .#doc" writes down what each module offers, in result/<Module>.txt`,
}

// Main runs the command line (args without the program name) and returns
// the process exit status: 0 on success, 1 when diagnostics with severity
// error were reported, 2 on usage errors and internal compiler errors.
func Main(args []string, stdout, stderr io.Writer) int {
	return run(args, &Options{Stdout: stdout, Stderr: stderr})
}

// MainLib is Main with lib as the source root of the Lib.* modules in place
// of the libraries shipped with the compiler. It exists for tests of the
// wrapper library mechanism.
func MainLib(lib fs.FS, args []string, stdout, stderr io.Writer) int {
	return run(args, &Options{Stdout: stdout, Stderr: stderr, LibFS: lib})
}

func run(args []string, opt *Options) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return mainWith(ctx, args, opt)
}

// command is a parsed command line.
type command struct {
	name  string
	paths []string // files or directories
	check bool     // fmt --check
	opt   Options
}

type usageError struct{ msg string }

func (e *usageError) Error() string { return e.msg }

type goneError struct{ command string }

func (e *goneError) Error() string { return gone[e.command] }

// parseArgs parses a command line into a command. Flags may appear
// anywhere before "--"; -C and --json also before the command.
func parseArgs(args []string, base Options) (*command, error) {
	c := &command{opt: base}
	flags := func(name string) *flag.FlagSet {
		fs := flag.NewFlagSet(name, flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		fs.BoolVar(&c.opt.JSON, "json", c.opt.JSON, "")
		fs.Func("C", "", func(d string) error {
			c.opt.Dir = absIn(c.opt.Dir, d)
			return nil
		})
		return fs
	}
	if len(args) > 0 {
		switch args[0] {
		case "-h", "-help", "--help":
			args = []string{"help"}
		case "-version", "--version":
			args = []string{"version"}
		}
	}
	before := flags("kelp")
	if err := before.Parse(args); err != nil {
		return nil, &usageError{err.Error()}
	}
	if args = before.Args(); len(args) == 0 {
		return nil, &usageError{"no command given"}
	}
	c.name, args = args[0], args[1:]
	fs := flags(c.name)
	switch c.name {
	case "help", "version":
		return c, nil
	case "fmt":
		fs.BoolVar(&c.check, "check", false, "")
	case "highlight":
	default:
		if gone[c.name] != "" {
			return nil, &goneError{c.name}
		}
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
		if args = fs.Args(); len(args) > 0 {
			c.paths, args = append(c.paths, args[0]), args[1:]
		}
	}
	c.paths = append(c.paths, after...)
	switch {
	case c.name == "highlight" && len(c.paths) != 1:
		return nil, &usageError{"highlight needs exactly one file: kelp highlight <File.kelp>"}
	case len(c.paths) == 0:
		c.paths = []string{"."}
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
		if g := (*goneError)(nil); errors.As(err, &g) {
			fmt.Fprintln(base.Stderr, gone[g.command])
			return 2
		}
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
	opt.Stats = &Stats{}
	var ds []diag.Diagnostic
	var changed []string
	if c.name == "fmt" {
		changed, ds, err = Fmt(ctx, opt, c.paths, c.check)
		writeChanged(opt, changed)
	} else {
		ds, err = Highlight(ctx, opt, c.paths[0])
	}
	if werr := writeDiags(opt, ds); werr != nil && err == nil {
		err = werr
	}
	switch {
	case err != nil:
		fmt.Fprintf(opt.Stderr, "kelp: %v\n", err)
		return 2
	case opt.Stats.Internal:
		return 2
	case diag.HasErrors(ds), c.check && len(changed) > 0:
		return 1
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
	return diag.WriteHuman(opt.Stderr, ds, diag.HumanOptions{Source: SourceLoader(opt)})
}

// SourceLoader returns the contents of span files for quoting: project
// files from the project root, "$std/..." from the standard library.
func SourceLoader(opt *Options) func(string) []byte {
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
	if p, d := findProject(dirOr(opt.Dir), std); d == nil {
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
