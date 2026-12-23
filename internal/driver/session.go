package driver

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"

	"kelp"
	"kelp/internal/check"
	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/emit"
	"kelp/internal/goimport"
	"kelp/internal/iface"
	"kelp/internal/syntax"
)

type mode int

const (
	modeCheck mode = iota
	modeEmit
	modeBuild
	modeTest
	modeBench
)

// session is one command's run of the pipeline.
type session struct {
	ctx  context.Context
	opt  *Options
	mode mode
	fe   frontend
	dir  string
	par  int

	proj  *project
	g     *graph
	units map[string]*unit
	roots []string // modules named on the command line, sorted

	diags    diag.List
	internal atomic.Bool // a compiler bug was reported
	tm       timings

	compiler string
	stamp    exeStamp
	noCache  bool
	cache    *cacheIndex
	goEnv    []string
	goKey    string
	goPaths  []string // the Go packages of the whole program
	// goLearned: the cache index has something new about the Go side.
	goLearned bool
	goHeld    atomic.Bool // the same, of records whose answers were asked for again

	// goImportCache is the importer's cache directory that a build system
	// states; importCache has the one of the edit loop.
	goImportCache string
	importerOnce  sync.Once
	importer      goimport.Importer

	emitOpt    emit.Options
	emitKey    string
	mainModule string
	library    *libraryOut // kelp build --library
	genFiles   []emit.File
	testRec    *testMainRecord
	runtimeOK  bool
}

// unit is the per-command state of one module.
type unit struct {
	*module
	srcHash      string
	rec          *cacheRecord // the record from the previous run, if any
	definiteMiss bool         // the cache cannot answer, whatever the dependencies
	key          string
	hit          bool
	done         chan struct{}

	parsed     bool
	ast        *syntax.Module
	parseDiags []diag.Diagnostic

	ifaceRan    bool
	ifaceOK     bool
	ifc         *iface.Interface
	fingerprint string
	ifaceDiags  []diag.Diagnostic

	checked    bool
	result     *check.Result
	checkDiags []diag.Diagnostic
	failed     bool // errors or an internal error: never cached, never emitted

	emitted bool
	files   []genFile
	// usedViews are the modules whose bodies went into files; views is what
	// other modules take from this one (viewsOf).
	usedViews []string
	asked     *goimport.Asked // what the module asked about Go
	askedOnce sync.Once
	viewsOnce sync.Once
	views     *core.Module
	tests     []testInfo
	benches   []testInfo
}

func newSession(ctx context.Context, opt *Options, m mode) (*session, error) {
	s := &session{ctx: ctx, opt: opt, mode: m, fe: opt.fe, par: runtime.GOMAXPROCS(0)}
	if s.fe == nil {
		s.fe = realFrontend{}
	}
	if opt.Stdout == nil {
		opt.Stdout = io.Discard
	}
	if opt.Stderr == nil {
		opt.Stderr = io.Discard
	}
	s.dir = opt.Dir
	if s.dir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return nil, err
		}
		s.dir = wd
	}
	s.dir, _ = filepath.Abs(s.dir)
	s.goEnv = cleanGoEnv(os.Environ())
	return s, nil
}

func (s *session) emitting() bool { return s.mode != modeCheck }
func (s *session) program() bool  { return s.mode == modeEmit || s.mode == modeBuild }

// ok reports whether no error has been reported so far.
// ok reports whether the build can go on: no error was reported and no
// module failed (a module's own diagnostics reach s.diags only when they
// are collected at the end, so a failed check must stop emission and
// go build by itself).
func (s *session) ok() bool { return !s.diags.HasErrors() && !s.anyFailed() }

func (s *session) bug(d diag.Diagnostic) {
	s.internal.Store(true)
	s.diags.Add(d)
}

func (s *session) stdFS() fs.FS {
	if s.opt.stdFS != nil {
		return s.opt.stdFS
	}
	sub, err := fs.Sub(kelp.StdFS, "std")
	if err != nil {
		panic(err) // the embedded tree always has std/
	}
	return sub
}

func (s *session) libFS() fs.FS {
	if s.opt.libFS != nil {
		return s.opt.libFS
	}
	sub, err := fs.Sub(kelp.LibFS, "lib")
	if err != nil {
		panic(err) // the embedded tree always has lib/
	}
	return sub
}

// resolve and parseImports implement graphSource.
func (s *session) resolve(module string) (*source, bool, error) { return s.proj.resolve(module) }

func (s *session) parseImports(src *source) (ims []syntax.Import, ds []diag.Diagnostic) {
	if d := guard("import scan", src.module, src.file, func() { ims, ds = s.fe.ParseImports(src.file, src.src) }); d != nil {
		s.bug(*d)
		return nil, nil
	}
	return ims, ds
}

// compile runs discovery, parsing, interfaces, checking and, for the
// emitting commands, emission and writing.
func (s *session) compile(paths []string) error {
	s.tm.start("discover")
	proj, d := findProject(s.dir, absOut(s.dir, s.opt.Out), s.stdFS())
	if d != nil {
		s.diags.Add(*d)
		s.tm.stop()
		return nil
	}
	s.openRoots(proj)
	if s.opt.Release {
		proj.out, proj.outRel = filepath.Join(proj.out, "release"), proj.outRel+"/release"
	}
	if s.library != nil {
		// Only the caches are kept here.
		proj.out, proj.outRel = filepath.Join(proj.out, "library"), proj.outRel+"/library"
		proj.library = s.library.dir
	}
	s.proj = proj
	srcs, ds := proj.rootFiles(s.dir, paths)
	s.diags.Add(ds...)
	if len(srcs) == 0 {
		s.tm.stop()
		return nil
	}
	if s.program() {
		s.mainModule = srcs[0].module
	}
	s.g, ds = buildGraph(s, srcs, s.par)
	s.diags.Add(ds...)
	s.checkWrapperDeps()
	for _, src := range srcs {
		s.roots = append(s.roots, src.module)
	}
	slices.Sort(s.roots)
	s.roots = slices.Compact(s.roots)

	s.compiler, s.stamp = s.opt.exeFP, exeStamp{}
	if s.compiler == "" {
		s.compiler, s.stamp = compilerFingerprint(proj.out)
	}
	s.noCache = s.opt.NoCache || s.compiler == ""
	s.cache = loadCache(proj.out, s.compiler)
	s.goProgram()
	s.emitOpt = emit.Options{GenImportPath: proj.genImportPath(), ProjectFromGen: proj.projectFromGen()}
	if s.library != nil {
		fromGen, err := filepath.Rel(s.library.genDir(), proj.root)
		if err != nil {
			return err
		}
		s.emitOpt = emit.Options{GenImportPath: s.library.path + "/internal", ProjectFromGen: filepath.ToSlash(fromGen)}
	}
	{
		h, sum := newHasher()
		h.add("emit", s.emitOpt.GenImportPath, s.emitOpt.ProjectFromGen)
		s.emitKey = sum()
	}
	s.units = map[string]*unit{}
	for _, name := range s.g.order {
		m := s.g.mods[name]
		u := &unit{module: m, srcHash: hashBytes(m.src), done: make(chan struct{})}
		// A release build needs the core of every module, which the cache does
		// not keep.
		if !s.noCache && !s.opt.Release {
			u.rec = s.cache.Modules[name]
		}
		u.definiteMiss = u.rec == nil || u.rec.SrcHash != u.srcHash || diag.HasErrors(m.importDiags)
		s.units[name] = u
	}
	s.tm.stop()
	if err := s.ctx.Err(); err != nil {
		return err
	}

	s.parsePhase()
	s.goImportPhase()
	s.interfacePhase()
	if err := s.ctx.Err(); err != nil {
		return err
	}
	if s.program() {
		s.checkMainExported()
	}
	if s.runner() && !s.opt.Release {
		s.decideTestMain()
	}
	s.checkPhase()
	if err := s.ctx.Err(); err != nil {
		return err
	}
	if s.emitting() {
		s.emitPhase()
		if err := s.writePhase(); err != nil {
			return err
		}
	}
	return s.saveCache()
}

func absOut(dir, out string) string {
	if out == "" {
		return ""
	}
	return absIn(dir, out)
}

func (s *session) parse(u *unit) {
	if u.parsed {
		return
	}
	u.parsed = true
	if d := guard("parse", u.module.module, u.file, func() { u.ast, u.parseDiags = s.fe.Parse(u.file, u.src) }); d != nil {
		s.bug(*d)
		u.ast = nil
		u.failed = true
	}
	if diag.HasErrors(u.parseDiags) {
		u.failed = true
	}
}

// parsePhase parses, in parallel, every module the cache certainly cannot
// answer, and every broken module (to report its syntax errors).
func (s *session) parsePhase() {
	s.tm.start("parse")
	var todo []*unit
	for _, name := range s.g.order {
		if u := s.units[name]; u.definiteMiss || u.broken {
			todo = append(todo, u)
		}
	}
	parallel(len(todo), s.par, func(i int) { s.parse(todo[i]) })
	s.tm.stop()
}

// mayMiss returns the modules that may need checking: definite misses and
// everything that depends on one.
func (s *session) mayMiss() map[string]bool {
	r := map[string]bool{}
	deps := s.g.dependents()
	var mark func(n string)
	mark = func(n string) {
		if r[n] {
			return
		}
		r[n] = true
		for _, d := range deps[n] {
			mark(d)
		}
	}
	for _, name := range s.g.order {
		if u := s.units[name]; u.definiteMiss && !u.broken {
			mark(name)
		}
	}
	if s.runner() {
		for _, r := range s.roots {
			mark(r)
		}
	}
	return r
}

// goImportPhase loads, in one batch, the Go packages of the whole program,
// when a module that imports one may be checked. Modules answered by the cache need no Go information.
func (s *session) goImportPhase() {
	s.tm.start("go import")
	defer s.tm.stop()
	s.checkFacts()
	needed := false
	for n := range s.mayMiss() {
		if u := s.units[n]; !u.broken {
			needed = needed || u.seesGo
		}
	}
	if !needed {
		return
	}
	imp := s.goImporter()
	if imp == nil {
		return
	}
	// Failures are reported by the checker, with the span of the import.
	if d := guard("go import", "", "", func() { imp.Load(s.goPaths) }); d != nil {
		s.bug(*d)
	}
}

// importCacheEnv names the directory in place of the one below: the tests, which
// make a new project for every case, share one.
const importCacheEnv = "KELP_IMPORT_CACHE"

// importCache is where the importer keeps what it found out about Go packages.
// The directory belongs to one build of the compiler, and those of others go,
// so nothing has to look for old entries.
func (s *session) importCache() string {
	if s.goImportCache != "" || s.compiler == "" {
		return s.goImportCache
	}
	if dir := os.Getenv(importCacheEnv); dir != "" {
		return dir
	}
	all := filepath.Join(s.proj.out, "imports")
	dir := filepath.Join(all, hashBytes([]byte(s.compiler))[:16])
	if _, err := os.Stat(dir); err != nil {
		os.RemoveAll(all)
	}
	return dir
}

func (s *session) goImporter() goimport.Importer {
	s.importerOnce.Do(func() {
		if d := guard("go import", "", "", func() {
			s.importer = s.fe.NewImporter(goimport.Config{Dir: s.proj.root, Env: s.goEnv, Program: s.goPaths, CacheDir: s.importCache(), CacheCgo: s.goImportCache != ""})
		}); d != nil {
			s.bug(*d)
			s.importer = nil
		}
	})
	return s.importer
}

// config builds the check configuration of u from its dependencies'
// interfaces; ok is false when one of them is unavailable.
func (s *session) config(u *unit) (*check.Config, bool) {
	cfg := &check.Config{Module: u.module.module, Std: u.std, Deps: map[string]*iface.Interface{}}
	if s.mainModule != "" && u.module.module == s.mainModule {
		cfg.Entry, cfg.Library = s.library == nil, s.library != nil
	}
	for _, d := range s.g.closureOf(u.module.module) {
		du := s.units[d]
		if !du.ifaceOK || du.ifc == nil {
			return nil, false
		}
		cfg.Deps[d] = du.ifc
	}
	u.askedOnce.Do(func() {
		u.asked = goimport.NewAsked(func() goimport.Importer {
			if imp := s.goImporter(); imp != nil {
				return imp
			}
			return &goimport.Fake{} // the failure is reported
		})
	})
	cfg.Go = u.asked
	return cfg, true
}

// interfacePhase computes or loads every interface in dependency order,
// running independent modules in parallel.
func (s *session) interfacePhase() {
	s.tm.start("interface")
	defer s.tm.stop()
	sem := make(chan struct{}, s.par)
	var wg sync.WaitGroup
	for _, name := range s.g.order {
		u := s.units[name]
		if u.broken {
			close(u.done)
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer close(u.done)
			for _, d := range u.deps {
				<-s.units[d].done
			}
			sem <- struct{}{}
			defer func() { <-sem }()
			s.interfaceOf(u)
		}()
	}
	wg.Wait()
}

func (s *session) interfaceOf(u *unit) {
	name := u.module.module
	var deps [][2]string
	for _, d := range s.g.closureOf(name) {
		du := s.units[d]
		if !du.ifaceOK {
			return // the dependency's problem is reported already
		}
		deps = append(deps, [2]string{d, du.fingerprint})
	}
	src := u.srcHash
	if s.mainModule != "" && name == s.mainModule {
		// The entry module is checked with check.Config.Entry, which can
		// change its diagnostics, so it has its own cache entry.
		src += "|entry"
		if s.library != nil {
			src += "|library"
		}
	}
	u.key = moduleKey(s.compiler, u.module, src, deps)
	if !u.definiteMiss && u.rec != nil && u.rec.Key == u.key && (!s.emitting() || s.emitValid(u.rec)) && s.goAnswers(u.rec) {
		if ifc, err := iface.Decode(bytes.NewReader(u.rec.Iface)); err == nil {
			u.hit, u.ifaceOK, u.ifc, u.fingerprint = true, true, ifc, u.rec.Fingerprint
			return
		}
		// A record that does not decode is treated as absent.
	}
	s.parse(u)
	if u.ast == nil {
		return
	}
	cfg, ok := s.config(u)
	if !ok {
		return
	}
	u.ifaceRan = true
	if d := guard("interface", name, u.file, func() { u.ifc, u.ifaceDiags = s.fe.Interface(cfg, u.ast) }); d != nil {
		s.bug(*d)
		u.failed = true
		return
	}
	if u.ifc == nil {
		s.bug(internalError("interface", name, u.file, "check.Interface returned no interface"))
		u.failed = true
		return
	}
	var fp string
	var err error
	if d := guard("interface fingerprint", name, u.file, func() { fp, err = iface.Fingerprint(u.ifc) }); d != nil {
		s.bug(*d)
		u.failed = true
		return
	}
	if err != nil {
		s.bug(internalError("interface fingerprint", name, u.file, err.Error()))
		u.failed = true
		return
	}
	u.ifaceOK, u.fingerprint = true, fp
}

// goAnswers reports whether what a record takes from Go still holds.
func (s *session) goAnswers(r *cacheRecord) bool {
	if r.Go.None() || r.GoKey != "" && r.GoKey == s.goKey {
		return true
	}
	holds := false
	if d := guard("go import", "", "", func() {
		if imp := s.goImporter(); imp != nil {
			holds = r.Go.Hold(imp)
		}
	}); d != nil {
		s.bug(*d)
	}
	if holds {
		r.GoKey = s.goKey
		s.goHeld.Store(true)
	}
	return holds
}

// emitValid reports whether a record's generated files can be reused: they
// were generated with the current emit options and are on disk unchanged.
func (s *session) emitValid(r *cacheRecord) bool {
	if r.EmitKey != s.emitKey || len(r.Files) == 0 {
		return false
	}
	for m, h := range r.Views {
		if u := s.units[m]; u == nil || u.srcHash != h {
			return false
		}
	}
	gen := s.genDir()
	for _, f := range r.Files {
		if !fileHasHash(filepath.Join(gen, filepath.FromSlash(f.Path)), f.Hash) {
			return false
		}
	}
	return true
}

func (s *session) genDir() string {
	if s.library != nil {
		return s.library.genDir()
	}
	return filepath.Join(s.proj.out, "gen")
}

func (s *session) binPath(name string) string { return filepath.Join(s.proj.out, "bin", name) }

func (s *session) checkMainExported() {
	u := s.units[s.mainModule]
	if u == nil || !u.ifaceOK || u.ifc == nil {
		return
	}
	if s.library != nil {
		if u.ifc.Value("library") == nil {
			s.diags.Add(diag.Errorf(CodeNoMain, diag.Span{File: u.file}, "module %s has no function library, which makes what Go can call", u.module.module))
		}
		// The list of the functions is not in the cache.
		u.hit = false
	} else if u.ifc.Value("main") == nil {
		s.diags.Add(diag.Errorf(CodeNoMain, diag.Span{File: u.file}, "module %s has no main, with which a program begins", u.module.module).
			WithNote("add `main[Go]() { ... }`"))
	}
}

// checkPhase checks every module that missed the cache, in parallel.
func (s *session) checkPhase() {
	s.tm.start("check")
	defer s.tm.stop()
	var todo []*unit
	for _, name := range s.g.order {
		if u := s.units[name]; u.ifaceOK && !u.hit {
			todo = append(todo, u)
		}
	}
	parallel(len(todo), s.par, func(i int) { s.checkOne(todo[i]) })
}

// brokenBelow reports whether a module that name imports, directly or not, has
// errors in what it declares. Such a module gives types that are not known, so
// no code is made from name, and the errors are reported there only.
func (s *session) brokenBelow(name string) bool {
	return slices.ContainsFunc(s.g.closure[name], func(dep string) bool {
		u := s.units[dep]
		return u != nil && (diag.HasErrors(u.ifaceDiags) || diag.HasErrors(u.parseDiags))
	})
}

func (s *session) checkOne(u *unit) {
	name := u.module.module
	s.parse(u)
	if u.ast == nil || diag.HasErrors(u.parseDiags) {
		// Bodies of a file with syntax errors are not checked: what the
		// parser dropped would only cause follow-up errors.
		u.ifaceDiags = nil
		u.failed = true
		return
	}
	cfg, ok := s.config(u)
	if !ok {
		u.failed = true
		return
	}
	cfg.Broken = s.brokenBelow(name)
	if d := guard("check", name, u.file, func() { u.result, u.checkDiags = s.fe.Check(cfg, u.ast) }); d != nil {
		s.bug(*d)
		u.failed = true
		return
	}
	u.checked = true
	if u.lib && !diag.HasErrors(u.checkDiags) {
		u.checkDiags = append(u.checkDiags, wrapperDiags(u, cfg.Deps)...)
	}
	if cfg.Broken || diag.HasErrors(u.checkDiags) {
		u.failed = true
	}
	if u.result == nil {
		s.bug(internalError("check", name, u.file, "check.Check returned no result"))
		u.failed = true
		return
	}
	if !u.failed {
		if u.result.Core == nil {
			s.bug(internalError("check", name, u.file, "check.Check reported no error but returned no core"))
			u.failed = true
			return
		}
		if u.result.Interface != nil {
			var fp string
			var err error
			if d := guard("interface fingerprint", name, u.file, func() { fp, err = iface.Fingerprint(u.result.Interface) }); d != nil || err != nil || fp != u.fingerprint {
				s.bug(internalError("check", name, u.file, "check.Check returned an interface different from check.Interface's"))
				u.failed = true
				return
			}
		}
		for _, t := range u.result.Core.Tests {
			u.tests = append(u.tests, testInfo{Name: t.Name, Pure: t.Pure, Span: t.Span})
		}
		for _, b := range u.result.Core.Benches {
			u.benches = append(u.benches, testInfo{Name: b.Name, Span: b.Span})
		}
	}
}

// moduleDiags returns the diagnostics to report for u.
func (s *session) moduleDiags(u *unit) []diag.Diagnostic {
	var ds []diag.Diagnostic
	switch {
	case u.hit:
		return u.rec.Diags
	case u.parsed:
		ds = append(ds, u.parseDiags...)
	default:
		ds = append(ds, u.importDiags...)
	}
	switch {
	case u.checked:
		ds = append(ds, u.checkDiags...)
	case u.ifaceRan:
		ds = append(ds, u.ifaceDiags...)
	}
	return ds
}

// runner reports whether the command builds a binary that runs functions of
// the modules it names: tests or benchmarks.
func (s *session) runner() bool { return s.mode == modeTest || s.mode == modeBench }

// testModules lists the root modules with something to run: tests, or in
// modeBench benchmarks.
func (s *session) testModules() []string {
	var ms []string
	for _, r := range s.roots {
		if u := s.units[r]; u != nil && len(s.runnable(u)) > 0 {
			ms = append(ms, r)
		}
	}
	return ms
}

func (s *session) runnable(u *unit) []testInfo {
	switch {
	case s.mode != modeBench:
		return u.testsInfo()
	case u.hit:
		return u.rec.Benches
	}
	return u.benches
}

func (u *unit) testsInfo() []testInfo {
	if u.hit {
		return u.rec.Tests
	}
	return u.tests
}

// finish collects, sorts and records the outcome of the command.
func (s *session) finish() []diag.Diagnostic {
	if s.g != nil {
		for _, name := range s.g.order {
			s.diags.Add(s.moduleDiags(s.units[name])...)
		}
	}
	ds := s.diags.Sorted()
	if st := s.opt.Stats; st != nil {
		*st = Stats{Phases: s.tm.phases, Internal: s.internal.Load()}
		if s.g != nil {
			for _, name := range s.g.order {
				u := s.units[name]
				st.Modules++
				switch {
				case u.hit:
					st.Cached = append(st.Cached, name)
				case u.checked:
					st.Checked = append(st.Checked, name)
				}
			}
			slices.Sort(st.Cached)
			slices.Sort(st.Checked)
		}
	}
	return ds
}

// source returns the text of a file named in a span, for quoting.
func (s *session) source(file string) []byte {
	if s.g == nil {
		return nil
	}
	for _, m := range s.g.mods {
		if m.file == file {
			return m.src
		}
	}
	if s.proj != nil && !filepath.IsAbs(file) && file != "" && file[0] != '$' {
		data, _ := os.ReadFile(filepath.Join(s.proj.root, filepath.FromSlash(file)))
		return data
	}
	return nil
}
