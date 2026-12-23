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

// decideTestMain forces the test modules to be checked when the cached
// test runner cannot be reused: emit.TestMain needs their core, which the
// cache does not keep.
func (s *session) decideTestMain() {
	known := !s.noCache
	for _, r := range s.roots {
		u := s.units[r]
		if u == nil || !u.ifaceOK {
			return
		}
		known = known && u.hit
	}
	if t := *s.runnerRecord(); known && t != nil && t.Key == s.testMainKey() &&
		fileHasHash(filepath.Join(s.genDir(), filepath.FromSlash(t.File.Path)), t.File.Hash) {
		s.testRec = t
		return
	}
	s.testRec = &testMainRecord{}
	for _, r := range s.roots {
		s.units[r].hit = false
	}
}

// emitPhase generates the Go code of every module checked in this run
// without errors (also when other modules failed, so that the cache is
// complete for the next run), and the entry package when the whole
// program is free of errors.
func (s *session) emitPhase() {
	if s.opt.Release {
		s.releasePhase()
		return
	}
	s.tm.start("emit")
	defer s.tm.stop()
	var todo []*unit
	for _, name := range s.g.order {
		if u := s.units[name]; u.checked && !u.failed && !u.wrongBelow {
			todo = append(todo, u)
		}
	}
	out := make([][]emit.File, len(todo))
	parallel(len(todo), s.par, func(i int) {
		u := todo[i]
		var files []emit.File
		var err error
		m := s.expanded(u)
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
		u.files = nil
		for _, f := range out[i] {
			u.files = append(u.files, genFile{Path: f.Path, Hash: hashBytes(f.Content)})
			s.genFiles = append(s.genFiles, f)
		}
	}
	if !s.ok() {
		return
	}
	if d := guard("emit", "", "", func() { s.genFiles = append(s.genFiles, s.asLibrary(s.fe.Runtime())...) }); d != nil {
		s.bug(*d)
		return
	}
	s.runtimeOK = true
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
	case s.runner() && s.testRec != nil && s.testRec.File.Path == "":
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
		s.testRec.File = genFile{Path: f.Path, Hash: hashBytes(f.Content)}
		s.genFiles = append(s.genFiles, f)
	}
}

// expanded returns the core of a checked module with its derived instances
// written out, or nil when that fails, which is reported.
func (s *session) expanded(u *unit) *core.Module {
	m, broken := u.result.Core, false
	if d := guard("deriving", u.module.module, u.file, func() {
		m, u.usedViews = derive.Expand(m, func(name string) *core.Module {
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
	s.tm.start("optimize")
	defer s.tm.stop()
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
			WithNote("this is a bug in the compiler, not in your program; a build without --release does not use this part of it"))
		return
	}
	for _, f := range s.asLibrary(files) {
		f.Path = relocate(relocate(relocate(f.Path, "main/", entryDir), "test/", testDir), "bench/", benchDir)
		s.genFiles = append(s.genFiles, f)
	}
	s.runtimeOK = true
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

// runnerRecord is where the cache keeps the record of this command's runner.
func (s *session) runnerRecord() **testMainRecord {
	if s.mode == modeBench {
		return &s.cache.BenchMain
	}
	return &s.cache.TestMain
}

func relocate(p, from, to string) string {
	if rest, ok := strings.CutPrefix(p, from); ok {
		return to + "/" + rest
	}
	return p
}

// writePhase writes the generated files that changed and deletes the
// files of modules that no longer exist.
func (s *session) writePhase() error {
	if s.library != nil && !s.ok() {
		return nil // the directory is the user's: nothing or a whole library
	}
	s.tm.start("write")
	defer s.tm.stop()
	gen := s.genDir()
	keep := map[string]bool{}
	for _, f := range s.genFiles {
		keep[f.Path] = true
		if _, err := writeIfChanged(filepath.Join(gen, filepath.FromSlash(f.Path)), f.Content); err != nil {
			return fmt.Errorf("writing generated code: %w", err)
		}
	}
	inRun := map[string]bool{}
	for _, name := range s.g.order {
		u := s.units[name]
		switch {
		case u.hit && u.rec.EmitKey == s.emitKey:
			inRun[name] = true
			for _, f := range u.rec.Files {
				keep[f.Path] = true
			}
		case u.emitted:
			inRun[name] = true
		}
	}
	if s.testRec != nil && s.testRec.File.Path != "" {
		keep[s.testRec.File.Path] = true
	}
	if !s.runtimeOK {
		// Without a complete program the runtime and entry packages were not
		// regenerated; leave them as they are.
		_ = filepathWalkKeep(gen, keep)
	}
	exists := s.moduleExists
	if s.library != nil {
		exists = func(string) bool { return false } // a library holds its own modules only
	}
	stale := staleFiles(gen, keep, func(m string) bool { return inRun[m] }, exists)
	if s.library != nil && s.library.c == "" {
		// An earlier build may have made C functions.
		for _, f := range []string{"../" + s.library.name() + "_c.go", "../" + s.library.name() + ".h"} {
			if _, err := os.Stat(filepath.Join(gen, filepath.FromSlash(f))); err == nil {
				stale = append(stale, f)
			}
		}
	}
	return removeFiles(gen, stale)
}

// filepathWalkKeep adds the existing rt/, main/ and test/ files to keep.
func filepathWalkKeep(gen string, keep map[string]bool) error {
	for _, dir := range []string{"rt", entryDir, testDir, benchDir} {
		ents, _ := filepath.Glob(filepath.Join(gen, dir, "*"))
		for _, e := range ents {
			if rel, err := filepath.Rel(gen, e); err == nil {
				keep[filepath.ToSlash(rel)] = true
			}
		}
	}
	return nil
}

func (s *session) moduleExists(module string) bool {
	if isShipped(module) || s.proj.packages[module] != nil {
		_, found, _ := s.proj.resolve(module)
		return found
	}
	if _, why := moduleOfFile(strings.ReplaceAll(module, ".", "/") + ".kelp"); why != "" {
		return false
	}
	return s.proj.existsExact(strings.ReplaceAll(module, ".", "/") + ".kelp")
}

// saveCache records every module checked without errors in this run.
func (s *session) saveCache() error {
	if s.compiler == "" || s.g == nil || s.opt.Release {
		return nil
	}
	c := s.cache
	dirty := c.Exe != s.stamp && s.stamp.Hash != "" || s.goLearned || s.goHeld.Load()
	if s.stamp.Hash != "" {
		c.Exe = s.stamp
	}
	for _, name := range s.g.order {
		u := s.units[name]
		switch {
		case u.hit:
			if u.rec.Below != u.beneath {
				u.rec.Below, dirty = u.beneath, true
			}
			continue
		case u.failed || !u.checked:
			if u.ifaceRan || u.checked {
				if _, ok := c.Modules[name]; ok {
					delete(c.Modules, name)
					dirty = true
				}
			}
			continue
		}
		data, err := iface.Marshal(u.ifc)
		if err != nil {
			continue
		}
		r := &cacheRecord{Base: u.base, Below: u.beneath, Reads: s.reader(u).Reads(), Key: u.key, SrcHash: u.srcHash, Fingerprint: u.fingerprint, Iface: data, Tests: u.tests, Benches: u.benches, Go: u.asked.Answers(), GoKey: s.goKey}
		for _, d := range s.moduleDiags(u) {
			if d.Severity != diag.Error {
				r.Diags = append(r.Diags, d)
			}
		}
		if u.emitted {
			r.EmitKey, r.Files = s.emitKey, u.files
			for _, m := range u.usedViews {
				if r.Views == nil {
					r.Views = map[string]string{}
				}
				r.Views[m] = s.units[m].key
				// No body that asks Go is copied today; if one is, this holds it.
				r.Go.Add(s.units[m].asked.Answers())
			}
			slices.SortFunc(r.Files, func(a, b genFile) int { return strings.Compare(a.Path, b.Path) })
		}
		c.Modules[name] = r
		dirty = true
	}
	if rec := s.runnerRecord(); s.testRec != nil && s.testRec.File.Path != "" && *rec != s.testRec {
		s.testRec.Key = s.testMainKey()
		*rec = s.testRec
		dirty = true
	}
	if !dirty {
		return nil
	}
	if err := c.save(s.proj.out); err != nil {
		return fmt.Errorf("writing the build cache: %w", err)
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
