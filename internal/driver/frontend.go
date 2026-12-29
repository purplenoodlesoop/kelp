package driver

import (
	"fmt"
	"io"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"

	"kelp/internal/check"
	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/emit"
	"kelp/internal/goimport"
	"kelp/internal/iface"
	"kelp/internal/opt"
	"kelp/internal/syntax"
)

// frontend is everything the driver calls in the other compiler packages.
// The real implementation forwards to them; unit tests substitute fakes.
type frontend interface {
	ParseImports(filename string, src []byte) ([]syntax.Import, []diag.Diagnostic)
	Parse(filename string, src []byte) (*syntax.Module, []diag.Diagnostic)
	Format(w io.Writer, m *syntax.Module) error
	Interface(cfg *check.Config, m *syntax.Module) (*iface.Interface, []diag.Diagnostic)
	Check(cfg *check.Config, m *syntax.Module) (*check.Result, []diag.Diagnostic)
	Views(cfg *check.Config, m *syntax.Module) *core.Module
	NewImporter(cfg goimport.Config) goimport.Importer
	// Optimize makes a module faster with what those below it publish.
	Optimize(m *core.Module, below []*core.Module, cfg opt.Config) (*core.Module, error)
	EmitModule(m *core.Module, opt emit.Options) ([]emit.File, error)
	Runtime() []emit.File
	Main(entryModule string, opt emit.Options) (emit.File, error)
	TestMain(modules []*core.Module, opt emit.Options) (emit.File, error)
	BenchMain(modules []*core.Module, opt emit.Options) (emit.File, error)
	// EmitProgram optimizes a whole program and returns its package and its
	// entry package or test runner.
	EmitProgram(mods []*core.Module, cfg opt.Config, o emit.Options) ([]emit.File, error)
}

type realFrontend struct{}

func (realFrontend) ParseImports(f string, src []byte) ([]syntax.Import, []diag.Diagnostic) {
	return syntax.ParseImports(f, src)
}
func (realFrontend) Parse(f string, src []byte) (*syntax.Module, []diag.Diagnostic) {
	return syntax.Parse(f, src)
}
func (realFrontend) Format(w io.Writer, m *syntax.Module) error { return syntax.Format(w, m) }
func (realFrontend) Interface(cfg *check.Config, m *syntax.Module) (*iface.Interface, []diag.Diagnostic) {
	return check.Interface(cfg, m)
}
func (realFrontend) Check(cfg *check.Config, m *syntax.Module) (*check.Result, []diag.Diagnostic) {
	return check.Check(cfg, m)
}
func (realFrontend) Views(cfg *check.Config, m *syntax.Module) *core.Module {
	return check.Views(cfg, m)
}
func (realFrontend) NewImporter(cfg goimport.Config) goimport.Importer { return goimport.New(cfg) }
func (realFrontend) Optimize(m *core.Module, below []*core.Module, cfg opt.Config) (*core.Module, error) {
	return opt.Module(m, below, cfg)
}
func (realFrontend) EmitModule(m *core.Module, opt emit.Options) ([]emit.File, error) {
	return emit.Module(m, opt)
}
func (realFrontend) Runtime() []emit.File { return emit.Runtime() }
func (realFrontend) Main(entry string, opt emit.Options) (emit.File, error) {
	return emit.Main(entry, opt)
}
func (realFrontend) TestMain(ms []*core.Module, opt emit.Options) (emit.File, error) {
	return emit.TestMain(ms, opt)
}
func (realFrontend) BenchMain(ms []*core.Module, opt emit.Options) (emit.File, error) {
	return emit.BenchMain(ms, opt)
}

func (realFrontend) EmitProgram(mods []*core.Module, cfg opt.Config, o emit.Options) ([]emit.File, error) {
	m, err := opt.Program(mods, cfg)
	if err != nil {
		return nil, err
	}
	files, err := emit.Module(m, o)
	if err != nil {
		return nil, err
	}
	var main emit.File
	if cfg.Entry != "" {
		main, err = emit.WholeMain(m, cfg.Entry, o)
	} else if len(cfg.Benches) > 0 {
		main, err = emit.BenchMain([]*core.Module{m}, o)
	} else {
		main, err = emit.TestMain([]*core.Module{m}, o)
	}
	if err != nil {
		return nil, err
	}
	return append(files, main), nil
}

// guard runs f and turns a panic into an internal-error diagnostic naming
// the phase and the module, so that one compiler bug does not hide the
// diagnostics of every other module.
func guard(phase, module, file string, f func()) (d *diag.Diagnostic) {
	defer func() {
		if r := recover(); r != nil {
			e := internalError(phase, module, file, fmt.Sprint(r))
			if where := panicSite(); where != "" {
				e = e.WithNote("panic in %s", where)
			}
			d = &e
		}
	}()
	f()
	return nil
}

func internalError(phase, module, file, msg string) diag.Diagnostic {
	what := phase
	if module != "" {
		what += " of module " + module
	}
	return diag.Errorf(CodeInternal, diag.Span{File: file}, "internal compiler error in %s: %s", what, msg).
		WithNote("this is a bug in the compiler, not in your program")
}

// panicSite returns the function that panicked, read from the stack of
// the recovering goroutine: the first frame after the runtime's panic.
func panicSite() string {
	lines := strings.Split(string(debug.Stack()), "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, "panic(") && i+2 < len(lines) {
			fn := lines[i+2]
			if j := strings.LastIndex(fn, "("); j > 0 {
				fn = fn[:j]
			}
			return fn
		}
	}
	return ""
}

// parallel calls f(0..n-1) on at most par goroutines and waits.
func parallel(n, par int, f func(i int)) {
	if par <= 0 {
		par = runtime.GOMAXPROCS(0)
	}
	if n <= 1 || par == 1 {
		for i := range n {
			f(i)
		}
		return
	}
	var wg sync.WaitGroup
	next := make(chan int)
	for range min(par, n) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				f(i)
			}
		}()
	}
	for i := range n {
		next <- i
	}
	close(next)
	wg.Wait()
}
