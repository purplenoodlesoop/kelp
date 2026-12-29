package driver

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"kelp/internal/core"
	"kelp/internal/derive"
	"kelp/internal/diag"
	"kelp/internal/emit"
	"kelp/internal/iface"
	"kelp/internal/opt"
	"kelp/internal/types"
)

// emitPhase generates the Go code of every module checked in this run
// without errors, and the entry package when the whole program is free of them.
func (s *session) emitPhase() {
	if s.opt.Release {
		s.releasePhase()
		return
	}
	var todo []*unit
	for _, name := range s.g.order {
		if u := s.units[name]; u.checked && !u.failed && !u.wrongBelow {
			todo = append(todo, u)
		}
	}
	out := make([][]emit.File, len(todo))
	optimized := s.optimizer(todo)
	parallel(len(todo), s.par, func(i int) {
		u := todo[i]
		if s.ctx.Err() != nil {
			return
		}
		var files []emit.File
		var err error
		m := optimized(u)
		if m == nil {
			return
		}
		if d := guard("emit", u.module.module, u.file, func() { files, err = s.fe.EmitModule(m, s.emitOpt) }); d != nil {
			s.bug(*d)
			u.failed = true
			return
		}
		var user emit.UserError
		if errors.As(err, &user) {
			s.diags.Add(user.Diag)
			u.failed = true
			return
		}
		if err != nil {
			s.bug(diag.Errorf(emit.CodeInternal, diag.Span{File: u.file}, "internal compiler error in emit of module %s: %v", u.module.module, err).
				WithNote("this is a bug in the compiler, not in your program"))
			u.failed = true
			return
		}
		want := core.PackageDir(u.module.module) + "/"
		for _, f := range files {
			if !strings.HasPrefix(f.Path, want) || strings.Contains(strings.TrimPrefix(f.Path, want), "/") {
				s.bug(internalError("emit", u.module.module, u.file, fmt.Sprintf("emit.Module produced %q outside the module's directory %s", f.Path, want)))
				u.failed = true
				return
			}
		}
		out[i] = s.asLibrary(files)
	})
	s.genFiles = nil
	for i, u := range todo {
		if u.failed || out[i] == nil {
			continue
		}
		u.emitted = true
		s.genFiles = append(s.genFiles, out[i]...)
	}
	if !s.ok() {
		return
	}
	if d := guard("emit", "", "", func() { s.genFiles = append(s.genFiles, s.asLibrary(s.fe.Runtime())...) }); d != nil {
		s.bug(*d)
		return
	}
	switch {
	case s.library != nil:
		if err := s.libraryFiles(s.units[s.mainModule].result.Core); err != nil {
			s.bug(diag.Errorf(emit.CodeInternal, diag.Span{}, "internal compiler error in emit of the library: %v", err))
		}
	case s.program():
		var f emit.File
		var err error
		if d := guard("emit", s.mainModule, s.units[s.mainModule].file, func() { f, err = s.fe.Main(s.mainModule, s.emitOpt) }); d != nil {
			s.bug(*d)
			return
		}
		if err != nil {
			s.bug(diag.Errorf(emit.CodeInternal, diag.Span{}, "internal compiler error in emit of the program entry: %v", err))
			return
		}
		f.Path = relocate(f.Path, "main/", entryDir)
		s.genFiles = append(s.genFiles, f)
	case s.runner():
		var mods []*core.Module
		for _, r := range s.roots {
			if u := s.units[r]; len(s.runnable(u)) > 0 {
				mods = append(mods, u.result.Core)
			}
		}
		if len(mods) == 0 {
			return
		}
		var f emit.File
		var err error
		emitMain, from, to := s.fe.TestMain, "test/", testDir
		if s.mode == modeBench {
			emitMain, from, to = s.fe.BenchMain, "bench/", benchDir
		}
		if d := guard("emit", "", "", func() { f, err = emitMain(mods, s.emitOpt) }); d != nil {
			s.bug(*d)
			return
		}
		if err != nil {
			s.bug(diag.Errorf(emit.CodeInternal, diag.Span{}, "internal compiler error in emit of the runner: %v", err))
			return
		}
		f.Path = relocate(f.Path, from, to)
		s.genFiles = append(s.genFiles, f)
	}
}

// expanded returns the core of a checked module with its derived instances
// written out, or nil when that fails, which is reported.
func (s *session) expanded(u *unit) *core.Module {
	u.coreOnce.Do(func() { u.core = s.expand(u) })
	return u.core
}

func (s *session) expand(u *unit) *core.Module {
	m, broken := u.result.Core, false
	if d := guard("deriving", u.module.module, u.file, func() {
		m, _ = derive.Expand(m, func(name string) *core.Module {
			v := s.viewsOf(name)
			broken = broken || v == nil
			return v
		})
	}); d != nil {
		s.bug(*d)
		u.failed = true
		return nil
	}
	if broken {
		return nil // the other module has errors, which are reported there
	}
	return m
}

// releasePhase optimizes the whole program and generates its one package, the
// entry package or test runner, and the runtime.
func (s *session) releasePhase() {
	if !s.ok() {
		return
	}
	for _, name := range s.g.order {
		if !s.units[name].checked {
			return
		}
	}
	mods := make([]*core.Module, len(s.g.order))
	parallel(len(mods), s.par, func(i int) { mods[i] = s.expanded(s.units[s.g.order[i]]) })
	if slices.Contains(mods, nil) {
		return
	}
	// KELP_VERIFY makes the optimizer check its own work; the tests set it.
	cfg := opt.Config{Entry: s.mainModule, Large: emit.LargeTypes(mods), Verify: os.Getenv("KELP_VERIFY") != ""}
	if s.runner() {
		var names []string
		for _, r := range s.roots {
			if len(s.runnable(s.units[r])) > 0 {
				names = append(names, r)
			}
		}
		if len(names) == 0 {
			return
		}
		if s.mode == modeBench {
			cfg.Benches = names
		} else {
			cfg.Tests = names
		}
	}
	var files []emit.File
	var err error
	if d := guard("release build", "", "", func() {
		if s.library != nil {
			cfg.Roots, cfg.Entry = []types.QName{{Module: cfg.Entry, Name: core.LibraryStart}}, ""
			files, err = s.releaseLibrary(mods, cfg)
		} else {
			files, err = s.fe.EmitProgram(mods, cfg, s.emitOpt)
		}
		if err == nil {
			files = append(files, s.fe.Runtime()...)
		}
	}); d != nil {
		s.bug(*d)
		return
	}
	var user emit.UserError
	if errors.As(err, &user) {
		s.diags.Add(user.Diag)
		return
	}
	if err != nil {
		s.bug(diag.Errorf(emit.CodeInternal, diag.Span{}, "internal compiler error in the release build: %v", err).
			WithNote("this is a bug in the compiler, not in your program; a development build does not use this part of it"))
		return
	}
	for _, f := range s.asLibrary(files) {
		f.Path = relocate(relocate(relocate(f.Path, "main/", entryDir), "test/", testDir), "bench/", benchDir)
		s.genFiles = append(s.genFiles, f)
	}
}

// viewsOf returns the core of a module with the instances that other modules
// need the bodies of: the whole core when the module was checked in this run,
// and otherwise check.Views. It is nil for a module with errors.
func (s *session) viewsOf(name string) *core.Module {
	u := s.units[name]
	if u == nil || u.failed {
		return nil
	}
	if u.checked {
		return u.result.Core
	}
	u.viewsOnce.Do(func() {
		s.parse(u)
		cfg := s.config(u, iface.NewReader(below{s, u}))
		if u.ast == nil {
			return
		}
		if d := guard("deriving", name, u.file, func() {
			u.views = s.fe.Views(cfg, u.ast)
		}); d != nil {
			s.bug(*d)
		}
	})
	return u.views
}

// The program entry and the test runner are written to gen/_main and
// gen/_test rather than the gen/main and gen/test that emit names: on a
// case-insensitive file system (macOS, Windows) gen/main is the same
// directory as gen/Main, the package of the usual entry module Main. A
// leading underscore cannot start a module directory.
const (
	entryDir = "_main"
	testDir  = "_test"
	benchDir = "_bench"
)

func relocate(p, from, to string) string {
	if rest, ok := strings.CutPrefix(p, from); ok {
		return to + "/" + rest
	}
	return p
}

// genDir is where the generated files are written.
func (s *session) genDir() string {
	if s.library != nil {
		return s.library.genDir()
	}
	return filepath.Join(s.proj.root, filepath.FromSlash(genRel))
}

// writePhase writes the generated files of a program without errors.
func (s *session) writePhase() error {
	if !s.ok() {
		return nil
	}
	gen := s.genDir()
	if err := os.RemoveAll(gen); err != nil {
		return err
	}
	for _, f := range s.genFiles {
		if err := writeAtomic(filepath.Join(gen, filepath.FromSlash(f.Path)), f.Content); err != nil {
			return fmt.Errorf("writing generated code: %w", err)
		}
	}
	return nil
}

// anyFailed reports whether a module of the build failed (its diagnostics
// reach s.diags only when they are collected at the end).
func (s *session) anyFailed() bool {
	for _, u := range s.units {
		if u.failed {
			return true
		}
	}
	return false
}
