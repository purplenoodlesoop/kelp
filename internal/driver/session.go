package driver

import (
	"bytes"
	"cmp"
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
	"kelp/internal/types"
)

type mode int

const (
	modeCheck mode = iota
	modeBuild
	modeTest
	modeBench
)

// session is one run of the pipeline.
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
	roots []string // the modules it was asked for, sorted

	diags    diag.List
	internal atomic.Bool // a compiler bug was reported

	// modules are the project's modules when they do not lie in its directory.
	// known are those of the compiler that another step has checked, and only names
	// the modules to check, instead of all.
	modules sourceFiles
	known   map[string]knownModule
	only    []string

	goEnv   []string
	goPaths []string // the Go packages of the whole program
	// factsChecked: a step before this one has checked kelp.facts, and factsErrors
	// is what is wrong in it.
	factsChecked bool
	factsErrors  []diag.Diagnostic

	// goImportCache is the importer's cache directory that a build system
	// states.
	goImportCache string
	goFailures    map[string]string // see goBuildFile
	importerOnce  sync.Once
	importer      goimport.Importer

	emitOpt emit.Options
	reduced bool // the module is without some of its bodies (check.Config)
	plain   bool // the Go code is that of the modules as they are checked
	// published is what the modules below publish, when another step has made it, and
	// needed are functions that Go code of the module made elsewhere calls.
	published  []*core.Module
	needed     map[string]bool
	mainModule string
	library    *libraryOut // the session makes a library
	genFiles   []emit.File
	testPath   string // the PATH of tests, "" for the usual one
	scratch    string // the temporary directory of tests, "" for the usual one
}

// unit is the state of one module in a session.
type unit struct {
	*module
	// given: a build system has the interface, which was checked elsewhere, and the
	// session does not check the module.
	given bool
	order int // its place in graph.order: what it depends on comes before
	// reach has a bit for the order of every module that this one depends on
	// (session.reaches).
	reachOnce sync.Once
	reach     []uint64
	done      chan struct{}

	reads *iface.Reader // see reader
	// wrongBelow: a declaration is wrong in a module that this one depends on.
	// Its interface has types nobody knows, so this module cannot be compiled,
	// and what is odd in it is not its fault.
	wrongBelow bool

	parsed     bool
	ast        *syntax.Module
	parseDiags []diag.Diagnostic

	ifaceRan    bool
	ifaceOK     bool
	ifc         *iface.Interface
	indexOnce   sync.Once
	indexed     *iface.Index
	fingerprint string
	// foreign lists the modules, among this one and all it depends on, that
	// have foreign instances (iface.IsForeign), sorted.
	foreign    []string
	ifaceDiags []diag.Diagnostic

	checked    bool
	result     *check.Result
	checkDiags []diag.Diagnostic
	failed     bool // errors or an internal error: never emitted

	// core is what was checked, with its derived instances (expanded).
	coreOnce sync.Once
	core     *core.Module

	emitted   bool
	asked     *goimport.Asked // what the module asked about Go
	askedOnce sync.Once
	// views is what other modules take from this one (viewsOf).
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
func (s *session) program() bool  { return s.mode == modeBuild }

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
	if s.opt.LibFS != nil {
		return s.opt.LibFS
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
	proj, d := findProject(s.dir, s.stdFS())
	if d != nil {
		s.diags.Add(*d)
		return nil
	}
	proj.files = s.modules
	s.openRoots(proj)
	s.proj = proj
	srcs, ds := proj.rootFiles(s.dir, paths)
	if s.only != nil {
		srcs, ds = proj.named(s.only)
	}
	s.diags.Add(ds...)
	if len(srcs) == 0 {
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

	s.goProgram()
	s.emitOpt = emit.Options{GenImportPath: proj.modPath + "/" + genRel, ProjectFromGen: "../.."}
	if s.opt.Release {
		s.emitOpt.LineRoot = buildRoot
	}
	if s.library != nil {
		fromGen, err := filepath.Rel(s.library.genDir(), proj.root)
		if err != nil {
			return err
		}
		s.emitOpt = emit.Options{GenImportPath: s.library.path + "/internal", ProjectFromGen: filepath.ToSlash(fromGen)}
	}
	s.units = map[string]*unit{}
	for i, name := range s.g.order {
		_, given := s.known[name]
		s.units[name] = &unit{module: s.g.mods[name], order: i, done: make(chan struct{}), given: given}
	}
	if err := s.ctx.Err(); err != nil || s.needsItsSystem() {
		return err
	}

	loaded := s.loadAhead()
	s.parsePhase()
	loaded()
	s.goImportPhase()
	s.reportGoFailures()
	s.interfacePhase()
	if err := s.ctx.Err(); err != nil {
		return err
	}
	if s.program() {
		s.checkMainExported()
	}
	s.checkPhase()
	if err := s.ctx.Err(); err != nil {
		return err
	}
	if s.emitting() {
		s.emitPhase()
		return s.writePhase()
	}
	return nil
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

// parsePhase parses, in parallel, every module that is not given, broken ones
// too, whose syntax errors are reported.
func (s *session) parsePhase() {
	var todo []*unit
	for _, name := range s.g.order {
		if u := s.units[name]; !u.given {
			todo = append(todo, u)
		}
	}
	longestFirst(todo)
	parallel(len(todo), s.par, func(i int) { s.parse(todo[i]) })
}

// loadAhead begins to read what a build system's cache has of the Go packages,
// which can go on beside the parsing. Its result waits for the end.
func (s *session) loadAhead() func() {
	if s.goImportCache == "" || len(s.goPaths) == 0 {
		return func() {}
	}
	imp := s.goImporter()
	if imp == nil {
		return func() {}
	}
	var wrong *diag.Diagnostic
	done := make(chan struct{})
	go func() {
		defer close(done)
		wrong = guard("go import", "", "", func() { imp.Load(s.goPaths) })
	}()
	return func() {
		if <-done; wrong != nil {
			s.bug(*wrong)
		}
	}
}

// longestFirst puts the modules in an order in which the last to be finished is
// none that takes long.
func longestFirst(us []*unit) {
	slices.SortStableFunc(us, func(a, b *unit) int { return len(b.src) - len(a.src) })
}

// goImportPhase loads, in one batch, the Go packages of the whole program,
// when a module that imports one is checked.
func (s *session) goImportPhase() {
	s.checkFacts()
	if !slices.ContainsFunc(s.g.order, func(n string) bool { u := s.units[n]; return u.seesGo && !u.given && !u.broken }) {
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

// importCacheEnv names a directory where the importer keeps what it found out about
// Go packages. Kelp's tests, which make a new project for every case, share one.
const importCacheEnv = "KELP_IMPORT_CACHE"

func (s *session) goImporter() goimport.Importer {
	s.importerOnce.Do(func() {
		if d := guard("go import", "", "", func() {
			s.importer = s.fe.NewImporter(goimport.Config{Dir: s.proj.root, Env: s.goEnv, Program: s.goPaths, CacheDir: cmp.Or(s.goImportCache, os.Getenv(importCacheEnv)), Fixed: s.goImportCache != ""})
		}); d != nil {
			s.bug(*d)
			s.importer = nil
		}
	})
	return s.importer
}

// config builds the check configuration of u, which reads other modules
// through deps.
func (s *session) config(u *unit, deps *iface.Reader) *check.Config {
	cfg := &check.Config{Module: u.module.module, Std: u.std, Deps: deps, Reduced: s.reduced}
	if s.mainModule != "" && u.module.module == s.mainModule {
		cfg.Entry, cfg.Library = s.library == nil, s.library != nil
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
	return cfg
}

// below gives a module the interfaces of the modules that it depends on.
type below struct {
	s *session
	u *unit
}

// Index knows only those: whether another module of the program is finished by
// now is a matter of chance, and a build by Nix has no other modules at all.
func (b below) Index(module string) *iface.Index {
	d := b.s.units[module]
	if d == nil || !b.s.reaches(b.u, d) {
		return nil
	}
	return d.index()
}

// reaches reports whether u depends on d, directly or not.
func (s *session) reaches(u, d *unit) bool {
	u.reachOnce.Do(func() {
		u.reach = make([]uint64, u.order/64+1)
		for _, m := range u.module.deps {
			dep := s.units[m]
			if dep.order >= u.order { // a cycle, already reported
				continue
			}
			u.reach[dep.order/64] |= 1 << (dep.order % 64)
			s.reaches(dep, dep)
			for i, w := range dep.reach {
				u.reach[i] |= w
			}
		}
	})
	return d.order < u.order && u.reach[d.order/64]&(1<<(d.order%64)) != 0
}

func (b below) Foreign() []*types.InstanceInfo {
	var out []*types.InstanceInfo
	for _, m := range b.s.foreignBelow(b.u) {
		out = append(out, b.s.units[m].index().Foreign()...)
	}
	return out
}

// reader is what the module reads other modules through, the same for its
// interface and its bodies.
func (s *session) reader(u *unit) *iface.Reader {
	if u.reads == nil {
		u.reads = iface.NewReader(below{s, u})
	}
	return u.reads
}

func (u *unit) index() *iface.Index {
	if !u.ifaceOK || u.ifc == nil {
		return nil
	}
	u.indexOnce.Do(func() { u.indexed = iface.NewIndex(u.ifc) })
	return u.indexed
}

// foreignBelow lists the modules with foreign instances that u depends on.
func (s *session) foreignBelow(u *unit) []string {
	var out []string
	for _, d := range u.module.deps {
		out = append(out, s.units[d].foreign...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// setInterface records a module's interface.
func (s *session) setInterface(u *unit, ifc *iface.Interface, fingerprint string) {
	u.ifc, u.fingerprint, u.ifaceOK = ifc, fingerprint, true
	u.foreign = s.foreignBelow(u)
	if slices.ContainsFunc(ifc.Instances, iface.IsForeign) {
		u.foreign = append(u.foreign, u.module.module)
		slices.Sort(u.foreign)
	}
}

// interfacePhase computes every interface in dependency order,
// running independent modules in parallel.
func (s *session) interfacePhase() {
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
			if s.ctx.Err() == nil {
				s.interfaceOf(u)
			}
		}()
	}
	wg.Wait()
}

func (s *session) interfaceOf(u *unit) {
	name := u.module.module
	for _, d := range u.deps {
		du := s.units[d]
		if !du.ifaceOK {
			return // the dependency's problem is reported already
		}
		u.wrongBelow = u.wrongBelow || du.wrongBelow || diag.HasErrors(du.ifaceDiags) || diag.HasErrors(du.parseDiags)
	}
	if u.given {
		k := s.known[name]
		ifc, err := iface.Decode(bytes.NewReader(k.Interface))
		if err != nil {
			s.bug(internalError("interface", name, u.file, err.Error()))
			u.failed = true
			return
		}
		s.setInterface(u, ifc, k.Fingerprint)
		return
	}
	s.parse(u)
	if u.ast == nil {
		return
	}
	cfg := s.config(u, s.reader(u))
	u.ifaceRan = true
	var ifc *iface.Interface
	if d := guard("interface", name, u.file, func() { ifc, u.ifaceDiags = s.fe.Interface(cfg, u.ast) }); d != nil {
		s.bug(*d)
		u.failed = true
		return
	}
	if ifc == nil {
		s.bug(internalError("interface", name, u.file, "check.Interface returned no interface"))
		u.failed = true
		return
	}
	var fp string
	var err error
	if d := guard("interface fingerprint", name, u.file, func() { fp, err = iface.Fingerprint(ifc) }); d != nil {
		s.bug(*d)
		u.failed = true
		return
	}
	if err != nil {
		s.bug(internalError("interface fingerprint", name, u.file, err.Error()))
		u.failed = true
		return
	}
	s.setInterface(u, ifc, fp)
}

func (s *session) checkMainExported() {
	u := s.units[s.mainModule]
	if u == nil || !u.ifaceOK || u.ifc == nil {
		return
	}
	if s.library != nil {
		if u.ifc.Value("library") == nil {
			s.diags.Add(diag.Errorf(CodeNoMain, diag.Span{File: u.file}, "module %s has no function library, which makes what Go can call", u.module.module))
		}
	} else if u.ifc.Value("main") == nil {
		s.diags.Add(diag.Errorf(CodeNoMain, diag.Span{File: u.file}, "module %s has no main, with which a program begins", u.module.module).
			WithNote("add `main[Go]() { ... }`"))
	}
}

// checkPhase checks every module, in parallel.
func (s *session) checkPhase() {
	var todo []*unit
	for _, name := range s.g.order {
		if u := s.units[name]; u.ifaceOK && !u.given {
			todo = append(todo, u)
		}
	}
	longestFirst(todo)
	parallel(len(todo), s.par, func(i int) { s.checkOne(todo[i]) })
}

func (s *session) checkOne(u *unit) {
	if s.ctx.Err() != nil {
		return
	}
	name := u.module.module
	s.parse(u)
	if u.ast == nil || diag.HasErrors(u.parseDiags) {
		// Bodies of a file with syntax errors are not checked: what the
		// parser dropped would only cause follow-up errors.
		u.ifaceDiags = nil
		u.failed = true
		return
	}
	if s.modules != nil {
		// The run ends with the errors, and what else was found out of a large
		// project fills hundreds of megabytes.
		defer func() { u.ast, u.result = nil, nil }()
	}
	cfg := s.config(u, s.reader(u))
	if d := guard("check", name, u.file, func() { u.result, u.checkDiags = s.fe.Check(cfg, u.ast) }); d != nil {
		s.bug(*d)
		u.failed = true
		return
	}
	u.checked = true
	if n := len(u.checkDiags); u.wrongBelow {
		u.checkDiags = slices.DeleteFunc(u.checkDiags, func(d diag.Diagnostic) bool { return d.Code == CodeInternal })
		u.failed = u.failed || len(u.checkDiags) < n
	}
	if u.lib && !diag.HasErrors(u.checkDiags) {
		u.checkDiags = append(u.checkDiags, wrapperDiags(u, cfg.Deps.Module)...)
	}
	if diag.HasErrors(u.checkDiags) {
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
	case u.given:
		return nil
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

// runner reports whether the session builds a binary that runs functions of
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
	if s.mode == modeBench {
		return u.benches
	}
	return u.tests
}

// testInfo is what the driver needs of a test to tell whether the test
// binary reported it.
type testInfo struct {
	Name string    `json:"name"`
	Pure bool      `json:"pure"`
	Span diag.Span `json:"span"`
}

// finish collects and sorts what the session found.
func (s *session) finish() []diag.Diagnostic {
	if s.g != nil {
		for _, name := range s.g.order {
			s.diags.Add(s.moduleDiags(s.units[name])...)
		}
	}
	ds := s.way(s.diags.Sorted())
	if st := s.opt.Stats; st != nil {
		*st = Stats{Internal: s.internal.Load()}
		if s.g != nil {
			for _, name := range s.g.order {
				if s.units[name].checked {
					st.Checked = append(st.Checked, name)
				}
			}
			slices.Sort(st.Checked)
		}
	}
	return ds
}

// way completes the errors about effects that functions lack, which can lead
// through several modules (check.Way).
func (s *session) way(ds []diag.Diagnostic) []diag.Diagnostic {
	if s.g == nil || !diag.HasErrors(ds) {
		return ds
	}
	var mods []*check.Module
	for _, name := range s.g.order {
		if u := s.units[name]; !u.std && (u.checked || u.given) {
			mods = append(mods, &check.Module{Name: name, File: u.file, Source: u.src, Fixed: u.lib || u.pkg != nil,
				Below: func(m string) bool { d := s.units[m]; return d != nil && s.reaches(u, d) },
				Config: func(over check.Changed) *check.Config {
					return s.config(u, iface.NewReader(over.On(below{s, u})))
				}})
		}
	}
	if d := guard("the messages", "", "", func() { ds = check.Way(ds, mods) }); d != nil {
		ds = append(ds, *d)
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
		data, _ := s.proj.read(file)
		return data
	}
	return nil
}
