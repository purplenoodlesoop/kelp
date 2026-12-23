package driver

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"kelp/internal/check"
	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/emit"
	"kelp/internal/goimport"
	"kelp/internal/iface"
	"kelp/internal/opt"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// fakeFrontend stands in for the parser, checker and emitter. Its source
// language is line-based:
//
//	import A.B                 a module import (header only)
//	import go "path" as Name   a Go import
//	sig NAME                   an exported value of type Int (the interface)
//	test NAME                  a test block
//	error                      a type error on this line
//	syntax                     a syntax error on this line
//	ask MODULE                 the check asks whether it knows this module
//	panic PHASE                the phase panics for this module
//	anything else              a body line, not part of the interface
type fakeFrontend struct {
	mu       sync.Mutex
	calls    map[string][]string // phase -> modules, in call order
	srcs     map[string][]byte   // file -> source, seen by Parse
	goChange string              // changes what the importer answers
	seenGo   []string
}

func newFake() *fakeFrontend {
	return &fakeFrontend{calls: map[string][]string{}, srcs: map[string][]byte{}}
}

func (f *fakeFrontend) record(phase, module string) {
	f.mu.Lock()
	f.calls[phase] = append(f.calls[phase], module)
	f.mu.Unlock()
}

func (f *fakeFrontend) count(phase string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls[phase])
}

func lines(src []byte) []string {
	var ls []string
	sc := bufio.NewScanner(bytes.NewReader(src))
	for sc.Scan() {
		ls = append(ls, sc.Text())
	}
	return ls
}

func lineSpan(file string, n int, text string) diag.Span {
	return diag.Span{File: file, Start: diag.Pos{Line: n, Col: 1}, End: diag.Pos{Line: n, Col: len(text) + 1}}
}

func (f *fakeFrontend) ParseImports(file string, src []byte) ([]syntax.Import, []diag.Diagnostic) {
	var ims []syntax.Import
	for i, l := range lines(src) {
		switch {
		case strings.TrimSpace(l) == "" || strings.HasPrefix(l, "//"):
			continue
		case strings.HasPrefix(l, "import go "):
			var path, alias string
			fmt.Sscanf(l, "import go %q as %s", &path, &alias)
			sp := lineSpan(file, i+1, l)
			ims = append(ims, syntax.Import{Loc: syntax.Loc{Range: sp}, Kind: syntax.ImportGo, Path: path, PathSpan: sp, Alias: alias})
		case strings.HasPrefix(l, "import js "):
			var path, alias string
			fmt.Sscanf(l, "import js %q as %s", &path, &alias)
			sp := lineSpan(file, i+1, l)
			ims = append(ims, syntax.Import{Loc: syntax.Loc{Range: sp}, Kind: syntax.ImportJS, Path: path, PathSpan: sp, Alias: alias})
		case strings.HasPrefix(l, "import "):
			p := strings.TrimSpace(strings.TrimPrefix(l, "import "))
			sp := lineSpan(file, i+1, l)
			ims = append(ims, syntax.Import{Loc: syntax.Loc{Range: sp}, Kind: syntax.ImportModule, Path: p, PathSpan: sp})
		default:
			return ims, nil
		}
	}
	return ims, nil
}

func (f *fakeFrontend) panicIf(phase, file string, src []byte) {
	for _, l := range lines(src) {
		if l == "panic "+phase {
			panic("fake " + phase + " bug in " + file)
		}
	}
}

func (f *fakeFrontend) Parse(file string, src []byte) (*syntax.Module, []diag.Diagnostic) {
	f.record("parse", file)
	f.panicIf("parse", file, src)
	f.mu.Lock()
	f.srcs[file] = src
	f.mu.Unlock()
	ims, _ := f.ParseImports(file, src)
	var ds []diag.Diagnostic
	for i, l := range lines(src) {
		if l == "syntax" {
			ds = append(ds, diag.Errorf(syntax.CodeUnexpectedToken, lineSpan(file, i+1, l), "fake syntax error"))
		}
	}
	return &syntax.Module{File: file, Imports: ims}, ds
}

// Format trims trailing spaces; a line "unstable" makes it append a line
// on every run, so formatting is not idempotent.
func (f *fakeFrontend) Format(w io.Writer, m *syntax.Module) error {
	var b strings.Builder
	for _, l := range lines(f.src(m)) {
		b.WriteString(strings.TrimRight(l, " \t"))
		b.WriteByte('\n')
		if l == "unstable" {
			b.WriteString("unstable\n")
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func (f *fakeFrontend) src(m *syntax.Module) []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.srcs[m.File]
}

func (f *fakeFrontend) iface(cfg *check.Config, m *syntax.Module) *iface.Interface {
	i := &iface.Interface{Module: cfg.Module}
	for _, l := range lines(f.src(m)) {
		if name, ok := strings.CutPrefix(l, "sig "); ok {
			i.Values = append(i.Values, &iface.Value{Name: name, Scheme: types.Mono(types.Int)})
		}
	}
	i.Sort()
	return i
}

func (f *fakeFrontend) Interface(cfg *check.Config, m *syntax.Module) (*iface.Interface, []diag.Diagnostic) {
	f.record("interface", cfg.Module)
	f.panicIf("interface", m.File, f.src(m))
	return f.iface(cfg, m), nil
}

func (f *fakeFrontend) Check(cfg *check.Config, m *syntax.Module) (*check.Result, []diag.Diagnostic) {
	f.record("check", cfg.Module)
	src := f.src(m)
	f.panicIf("check", m.File, src)
	for _, im := range m.Imports {
		if im.Kind != syntax.ImportGo && im.Kind != syntax.ImportJS && cfg.Deps.Module(im.Path) == nil {
			panic("missing dependency interface " + im.Path)
		}
		if im.Kind == syntax.ImportGo {
			if cfg.Go == nil {
				panic("no importer")
			}
			cfg.Go.Package(im.Path)
			f.mu.Lock()
			f.seenGo = append(f.seenGo, im.Path)
			f.mu.Unlock()
		}
	}
	if cfg.Module != types.PreludeModule && cfg.Deps.Module(types.PreludeModule) == nil {
		panic("no prelude")
	}
	var ds []diag.Diagnostic
	c := &core.Module{Name: cfg.Module, File: m.File}
	for i, l := range lines(src) {
		if l == "error" {
			ds = append(ds, diag.Errorf(check.CodeTypeMismatch, lineSpan(m.File, i+1, l), "fake type error"))
		}
		if other, ok := strings.CutPrefix(l, "ask "); ok && cfg.Deps.Has(other) {
			f.record("known", cfg.Module+" "+other)
		}
		if name, ok := strings.CutPrefix(l, "test "); ok {
			c.Tests = append(c.Tests, &core.Test{Name: name, Pure: true, Span: lineSpan(m.File, i+1, l)})
		}
	}
	r := &check.Result{Interface: f.iface(cfg, m)}
	if !diag.HasErrors(ds) {
		r.Core = c
	}
	return r, ds
}

func (f *fakeFrontend) NewImporter(cfg goimport.Config) goimport.Importer {
	f.record("importer", cfg.Dir)
	return &goimport.Fake{Packages: map[string]string{"fmt": "fmt" + f.goChange}}
}

func (f *fakeFrontend) Views(cfg *check.Config, m *syntax.Module) *core.Module {
	f.record("views", cfg.Module)
	return &core.Module{Name: cfg.Module}
}

func (f *fakeFrontend) EmitModule(m *core.Module, opt emit.Options) ([]emit.File, error) {
	f.record("emit", m.Name)
	return []emit.File{{Path: core.PackageDir(m.Name) + "/module.go", Content: []byte("package " + core.PackageName(m.Name) + "\n// " + fmt.Sprint(len(m.Tests)) + "\n")}}, nil
}

func (f *fakeFrontend) Runtime() []emit.File {
	return []emit.File{{Path: "rt/rt.go", Content: []byte("package rt\n")}}
}

func (f *fakeFrontend) Main(entry string, opt emit.Options) (emit.File, error) {
	return emit.File{Path: "main/main.go", Content: []byte("package main // " + entry + "\n")}, nil
}

func (f *fakeFrontend) BenchMain(ms []*core.Module, opt emit.Options) (emit.File, error) {
	return emit.File{Path: "bench/main.go", Content: []byte("package main\n")}, nil
}

func (f *fakeFrontend) TestMain(ms []*core.Module, opt emit.Options) (emit.File, error) {
	var names []string
	for _, m := range ms {
		names = append(names, m.Name)
	}
	return emit.File{Path: "test/main.go", Content: []byte("package main // " + strings.Join(names, ",") + "\n")}, nil
}

func (f *fakeFrontend) EmitProgram(ms []*core.Module, cfg opt.Config, o emit.Options) ([]emit.File, error) {
	return []emit.File{{Path: "Program/module.go", Content: []byte("package LProgram\n")}, {Path: "main/main.go", Content: []byte("package main\n")}}, nil
}

var fakeStd = fstest.MapFS{
	"Std/Prelude.kelp": {Data: []byte("sig intAdd\n")},
	"Std/Go.kelp":      {Data: []byte("sig errorMessage\n")},
}

// fixture is a temporary project driven through the fake frontend.
type fixture struct {
	t   *testing.T
	dir string
	fe  *fakeFrontend
	fp  string
	// packages are the directories of the Kelp packages.
	packages []string
}

func newFixture(t *testing.T, files map[string]string) *fixture {
	t.Helper()
	fx := &fixture{t: t, dir: t.TempDir(), fe: newFake(), fp: "fake-compiler-1"}
	fx.write("go.mod", "module example.org/p\n\ngo 1.23\n")
	for name, content := range files {
		fx.write(name, content)
	}
	return fx
}

func (fx *fixture) write(name, content string) {
	fx.t.Helper()
	p := filepath.Join(fx.dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		fx.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		fx.t.Fatal(err)
	}
}

func (fx *fixture) options() *Options {
	return &Options{Dir: fx.dir, fe: fx.fe, stdFS: fakeStd, exeFP: fx.fp, packages: append([]string{}, fx.packages...), Stats: &Stats{}}
}

func (fx *fixture) check(paths ...string) ([]diag.Diagnostic, *Stats) {
	fx.t.Helper()
	opt := fx.options()
	ds, err := Check(context.Background(), opt, paths)
	if err != nil {
		fx.t.Fatal(err)
	}
	return ds, opt.Stats
}

func (fx *fixture) emit(mainFile string) ([]diag.Diagnostic, *Stats) {
	fx.t.Helper()
	opt := fx.options()
	ds, err := Emit(context.Background(), opt, mainFile)
	if err != nil {
		fx.t.Fatal(err)
	}
	return ds, opt.Stats
}

func codes(ds []diag.Diagnostic) []string {
	var cs []string
	for _, d := range ds {
		cs = append(cs, string(d.Code))
	}
	return cs
}
