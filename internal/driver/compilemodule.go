package driver

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/emit"
	"kelp/internal/iface"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// kelp compile-module compiles one module for a build system that keeps the
// result of each step (nix/program.nix, doc/decisions-driver.md, "Per-module
// builds"). Every step reads and writes directories given by path:
//
//	go-packages  the Go packages a program imports: archives, and what the
//	             checker asks about them
//	go-checked   the same Go packages, if nothing is wrong with them (goerrors.go)
//	runtime      Kelp's runtime
//	godebug      the GODEBUG setting that a program gets for its go.mod
//	api          a module's interface and api package, from its reduced source
//	generic      the bodies of a module's generic functions, which importers
//	             that mention one compile in
//	publish      what the modules above a module take of its code: the bodies of
//	             its small functions, its generic ones and those that take
//	             functions or handlers
//	impl         the other bodies of a module, from its whole source, optimized
//	             with what the modules below publish
//	link         a program
//	test         links the tests of one module in memory and runs them all
//	link-tests   the test binary of one module, to run somewhere else
//	run-tests    some of its tests
//	known        what checking the modules of the compiler found out, for the
//	             check step
//	check        the errors of all modules of a project, without building any
//	doc          what its modules and the shipped ones offer
//	release      a program as a release build, from its project
//	library      the Go package of a library
//	release-tests a binary with the tests of one module, as a release build, for
//	             run-tests
//	bench        a binary with the benchmarks of one module
//	run-bench    runs them
//
// Go's standard library, which every step needs, is made by nix/go-std.nix.
// Modules go through the phases of a session (session.go).

const compileModuleUsage = `usage: kelp compile-module <step> --out dir [flags]
  go-packages --std dir --project dir [--package-mod go.mod]... <Go package>...
  go-checked  --go-packages dir --project dir
  runtime     --std dir
  godebug     --go-mod file
  api         --archive dir --runtime dir --module name [--package name] [--foreign] [--without function]... [--dep dir]... [--generic dir]... [--go-packages dir --project dir | --no-go-packages]
  generic     --archive dir --api dir [--dep dir]... [--generic dir]... [--go-packages dir --project dir | --no-go-packages]
  publish     --api dir [--dep dir]... [--go-packages dir --project dir | --no-go-packages]
  impl        --api dir [--own-generic dir] [--dep dir]... [--generic dir]... [--published dir]... [--go-packages dir --project dir | --no-go-packages] [--entry]
  link        --name name --main module --runtime dir --godebug dir [--go-packages dir]
  test        --name name --main module --runtime dir --godebug dir [--go-packages dir] [--expect name]... [--project dir] [--path dirs] [--timeout d] [--seed n] [--report] [<test>...]
  link-tests  --name name --main module --runtime dir --godebug dir [--go-packages dir] [--expect name]...
  run-tests   --tests dir [--project dir] [--except] [--timeout d] [--seed n] <test>...
  known       --project dir [--go-packages dir] <module of the compiler>...
  check       --source file --project dir [--go-packages dir] [--known dir] [--report]
  doc         --source file
  release     --source file --project dir --main module --name name
  library     --source file --project dir --main module --name name [--go-path path] [--c prefix] [--release]
  release-tests --source file --main module [--project dir]
  bench       --source file --main module [--project dir]
  run-bench   --tests dir [--json] [--filter name] [--benchtime t]

With --report, the check and test steps succeed whatever they find, and leave it
in errors.jsonl and results.jsonl.

--source is one file with the project's modules (sources.go).

The api, generic, publish and impl steps read the module from the file that $sourcePath
names, and the link steps the program's modules from $modulesPath: lines "api
<module> <archive>", "generic <module> <archive>" and "impl <module> <dir>".
`

// moduleGen is the import path of the packages of a per-module build. It is
// not in the project's Go module, so that programs share the library's.
const moduleGen = "kelp/gen"

// Paths in archives start at buildRoot instead of the build directory.
const buildRoot = "/kelp"

type moduleStep struct {
	step                       string
	out, std, project, runtime string
	goPackages, archive        string
	module, source, api        string
	deps, generics, without    []string
	published                  []string
	ownGeneric                 string
	entry, foreign             bool
	noGoPackages               bool // the program has none
	name, main, goMod, modules string
	godebug                    string
	known                      string
	expect                     []string
	pkg                        string
	packageMods                []string
	tests                      string
	path                       string
	except                     bool
	timeout                    time.Duration
	seed                       *int64
	sources                    string
	report, json               bool
	filter, benchTime          string
	goPath, c                  string
	release                    bool
	args                       []string
}

type listFlag []string

func (l *listFlag) String() string     { return strings.Join(*l, " ") }
func (l *listFlag) Set(s string) error { *l = append(*l, s); return nil }

func parseModuleStep(args []string) (*moduleStep, error) {
	if len(args) == 0 {
		return nil, &usageError{"compile-module needs a step"}
	}
	st := &moduleStep{step: args[0]}
	fs := flag.NewFlagSet("compile-module", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&st.out, "out", "", "")
	fs.StringVar(&st.std, "std", "", "")
	fs.StringVar(&st.project, "project", "", "")
	fs.StringVar(&st.runtime, "runtime", "", "")
	fs.StringVar(&st.goPackages, "go-packages", "", "")
	fs.StringVar(&st.pkg, "package", "", "")
	fs.Var((*listFlag)(&st.packageMods), "package-mod", "")
	fs.StringVar(&st.archive, "archive", "", "")
	fs.StringVar(&st.module, "module", "", "")
	fs.StringVar(&st.api, "api", "", "")
	fs.Var((*listFlag)(&st.deps), "dep", "")
	fs.Var((*listFlag)(&st.generics), "generic", "")
	fs.Var((*listFlag)(&st.without), "without", "")
	fs.Var((*listFlag)(&st.published), "published", "")
	fs.StringVar(&st.ownGeneric, "own-generic", "", "")
	fs.BoolVar(&st.entry, "entry", false, "")
	fs.BoolVar(&st.noGoPackages, "no-go-packages", false, "")
	fs.BoolVar(&st.foreign, "foreign", false, "")
	fs.StringVar(&st.name, "name", "", "")
	fs.StringVar(&st.main, "main", "", "")
	fs.StringVar(&st.goMod, "go-mod", "", "")
	fs.StringVar(&st.known, "known", "", "")
	fs.StringVar(&st.godebug, "godebug", "", "")
	fs.Var((*listFlag)(&st.expect), "expect", "")
	fs.StringVar(&st.tests, "tests", "", "")
	fs.BoolVar(&st.except, "except", false, "")
	fs.StringVar(&st.path, "path", "", "")
	fs.DurationVar(&st.timeout, "timeout", DefaultTimeout, "")
	fs.StringVar(&st.sources, "source", "", "")
	fs.BoolVar(&st.report, "report", false, "")
	fs.BoolVar(&st.json, "json", false, "")
	fs.StringVar(&st.goPath, "go-path", "", "")
	fs.StringVar(&st.c, "c", "", "")
	fs.BoolVar(&st.release, "release", false, "")
	fs.StringVar(&st.filter, "filter", "", "")
	fs.StringVar(&st.benchTime, "benchtime", "", "")
	fs.Func("seed", "", func(v string) error {
		n, err := strconv.ParseInt(v, 10, 64)
		st.seed = &n
		return err
	})
	if err := fs.Parse(args[1:]); err != nil {
		return nil, &usageError{err.Error()}
	}
	st.args = fs.Args()
	// Nix's passAsFile puts long values in files and names them so.
	st.source, st.modules = os.Getenv("sourcePath"), os.Getenv("modulesPath")
	required := map[string][]string{
		"go-packages": {"out", "std", "project"}, "go-checked": {"out", "go-packages", "project"}, "godebug": {"out", "go-mod"}, "runtime": {"out", "std"},
		"api": {"out", "archive", "runtime", "module"}, "generic": {"out", "archive", "api"}, "publish": {"out", "api"}, "impl": {"out", "api"},
		"link": {"out", "name", "main", "runtime", "godebug"}, "link-tests": {"out", "name", "main", "runtime", "godebug"},
		"run-tests": {"out", "tests"}, "run-bench": {"tests"},
		"check": {"out", "source", "project"}, "known": {"out", "project"}, "doc": {"out", "source"}, "bench": {"out", "source", "main"}, "release-tests": {"out", "source", "main"},
		"release": {"out", "source", "project", "main", "name"},
		"library": {"out", "source", "project", "main", "name"}, "test": {"out", "name", "main", "runtime", "godebug"},
	}[st.step]
	if required == nil {
		return nil, &usageError{fmt.Sprintf("compile-module has no step %q", st.step)}
	}
	for _, r := range required {
		if fs.Lookup(r).Value.String() == "" {
			return nil, &usageError{fmt.Sprintf("compile-module %s needs --%s", st.step, r)}
		}
	}
	return st, nil
}

func compileModule(ctx context.Context, args []string, opt *Options) int {
	st, err := parseModuleStep(args)
	if err != nil {
		fmt.Fprintf(opt.Stderr, "kelp: %v\n\n%s", err, compileModuleUsage)
		return 2
	}
	return st.run(ctx, opt)
}

func (st *moduleStep) run(ctx context.Context, opt *Options) int {
	base := scratchBase()
	switch st.step {
	case "go-packages", "release", "library", "bench", "release-tests":
		// These compile Go packages that may use C. The C compiler of Nix leaves out
		// directories of headers that are neither in its store nor in the
		// directory of the build, and the place in memory is in none.
		base = ""
	}
	tmp, err := os.MkdirTemp(base, "kelp-module-")
	if err == nil {
		tmp, err = filepath.EvalSymlinks(tmp)
	}
	if err != nil {
		fmt.Fprintf(opt.Stderr, "kelp: %v\n", err)
		return 2
	}
	defer os.RemoveAll(tmp)
	b := &moduleBuild{ctx: ctx, opt: opt, moduleStep: st, tmp: tmp}
	if st.out != "" {
		err = os.MkdirAll(st.out, 0o755)
	}
	if err == nil {
		switch st.step {
		case "go-packages":
			err = b.goPackagesStep()
		case "go-checked":
			err = b.goCheckedStep()
		case "runtime":
			err = b.runtimeStep()
		case "godebug":
			err = b.godebugStep()
		case "api":
			err = b.apiStep()
		case "generic":
			err = b.genericStep()
		case "publish":
			err = b.publishStep()
		case "impl":
			err = b.implStep()
		case "link":
			err = b.linkStep()
		case "link-tests":
			err = b.linkTestsStep()
		case "run-tests":
			err = b.runTestsStep()
		case "test":
			err = b.testStep()
		case "known":
			err = b.knownStep()
		case "check":
			err = b.checkStep()
		case "doc":
			err = b.docStep()
		case "release":
			err = b.releaseStep()
		case "library":
			err = b.libraryStep()
		case "release-tests":
			err = b.runnerStep(modeTest, testDir, testsBinary, testsFile)
		case "bench":
			err = b.runnerStep(modeBench, benchDir, "bench", benchFile)
		case "run-bench":
			err = b.runBenchStep()
		}
	}
	var failed *moduleFailed
	switch {
	case errors.As(err, &failed):
		if werr := diag.WriteHuman(opt.Stderr, failed.diags, diag.HumanOptions{Source: failed.source}); werr != nil {
			return 2
		}
		if failed.internal {
			return 2
		}
		return 1
	case err != nil:
		fmt.Fprintf(opt.Stderr, "kelp: %v\n", err)
		return 2
	}
	return 0
}

// moduleFailed carries the diagnostics of a module that did not compile.
type moduleFailed struct {
	diags    []diag.Diagnostic
	internal bool
	source   func(string) []byte
}

func (*moduleFailed) Error() string { return "the module has errors" }

type moduleBuild struct {
	*moduleStep
	ctx    context.Context
	opt    *Options
	tmp    string
	needed map[string]bool // see session
}

// artifact is the output directory of the api step, described by its
// module.json. It names the directories it was made from, so that a module is
// given its direct imports only and finds the rest from there.
//
// The archive is a directory of its own, which names no other: the link step
// needs every archive of a program, and Nix looks through all that each input
// refers to.
type artifact struct {
	dir        string
	Archive    string   `json:"archive"`
	Module     string   `json:"module"`
	File       string   `json:"file"` // its name in spans
	Deps       []string `json:"deps"`
	Runtime    string   `json:"runtime"`
	GoPackages string   `json:"goPackages,omitempty"`
	Project    string   `json:"project,omitempty"`
	// Without are the generic functions whose bodies the step was not given, and
	// Generics what the generic package has for them. GenericParts are those of
	// other modules that this one was made with.
	Without      []string `json:"without,omitempty"`
	Generics     []string `json:"generics,omitempty"`
	GenericParts []string `json:"genericParts,omitempty"`
	imports      []string // the modules of Deps
	source       []byte   // the reduced source
	ifc          *iface.Interface
	fp           string
}

const (
	artifactFile  = "module.json"
	interfaceFile = "interface.json"
	reducedFile   = "reduced.kelp"
	goFileName    = "module.go"
	archiveName   = "module.a"
	importcfgName = "importcfg"
	cgoMark       = "cgo"
	goImportDir   = "import"
	goPathsFile   = "paths"
)

func readArtifact(dir string) (*artifact, error) {
	data, err := os.ReadFile(filepath.Join(dir, artifactFile))
	if err != nil {
		return nil, err
	}
	a := &artifact{dir: dir}
	if err := json.Unmarshal(data, a); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Join(dir, artifactFile), err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, interfaceFile))
	if err != nil {
		return nil, err
	}
	if a.source, err = os.ReadFile(filepath.Join(dir, reducedFile)); err != nil {
		return nil, err
	}
	if a.ifc, err = iface.Decode(bytes.NewReader(raw)); err != nil {
		return nil, err
	}
	// As iface.Fingerprint: the file is what iface.Marshal wrote.
	sum := sha256.Sum256(raw)
	a.fp = hex.EncodeToString(sum[:])
	return a, nil
}

// genericPart is the output of the generic step, described by its generic.json.
type genericPart struct {
	Module       string   `json:"module"`
	Archive      string   `json:"archive"`
	Functions    []string `json:"functions"`
	GenericParts []string `json:"genericParts,omitempty"`
}

const genericFile = "generic.json"

func readGeneric(dir string) (*genericPart, error) {
	data, err := os.ReadFile(filepath.Join(dir, genericFile))
	if err != nil {
		return nil, err
	}
	p := &genericPart{}
	if err := json.Unmarshal(data, p); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Join(dir, genericFile), err)
	}
	return p, nil
}

// genericsOf reads the generic parts that a step was given and those that they
// and deps were made with, by module.
func (b *moduleBuild) genericsOf(deps []*artifact) (map[string]*genericPart, error) {
	out, seen := map[string]*genericPart{}, map[string]bool{}
	todo := slices.Clone(b.generics)
	for _, d := range deps {
		todo = append(todo, d.GenericParts...)
	}
	for len(todo) > 0 {
		dir := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if seen[dir] {
			continue
		}
		seen[dir] = true
		p, err := readGeneric(dir)
		if err != nil {
			return nil, err
		}
		out[p.Module] = p
		todo = append(todo, p.GenericParts...)
	}
	return out, nil
}

// useGenerics makes Go code import what its module takes from generic parts.
func (b *moduleBuild) useGenerics(file string, src []byte, deps []*artifact, parts map[string]*genericPart) ([]byte, error) {
	without, given := map[string][]string{}, map[string]bool{}
	for _, d := range deps {
		if len(d.Generics) > 0 {
			without[core.PackagePath(moduleGen, d.Module)] = d.Generics
		}
	}
	for m := range parts {
		given[core.PackagePath(moduleGen, m)] = true
	}
	out, missing, err := withGenerics(src, without, func(pkg string) bool { return given[pkg] })
	if err == nil && missing != "" {
		err = lacks(file, "the module uses %s, whose body it was not given", missing)
	}
	return out, err
}

// closure reads the artifacts of deps and of everything they import, sorted by
// module.
func closure(deps []string) ([]*artifact, error) {
	seen := map[string]*artifact{}
	todo := slices.Clone(deps)
	for len(todo) > 0 {
		dir := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if seen[dir] != nil {
			continue
		}
		a, err := readArtifact(dir)
		if err != nil {
			return nil, err
		}
		seen[dir] = a
		todo = append(todo, a.Deps...)
	}
	out := make([]*artifact, 0, len(seen))
	for _, a := range seen {
		for _, d := range a.Deps {
			a.imports = append(a.imports, seen[d].Module)
		}
		out = append(out, a)
	}
	slices.SortFunc(out, func(a, b *artifact) int { return strings.Compare(a.Module, b.Module) })
	for i := 1; i < len(out); i++ {
		if out[i].Module == out[i-1].Module {
			return nil, fmt.Errorf("two builds of module %s: %s and %s", out[i].Module, out[i-1].dir, out[i].dir)
		}
	}
	return out, nil
}

// compiled is a module after the phases of its session.
type compiled struct {
	s     *session
	u     *unit
	ds    []diag.Diagnostic
	goSrc []byte
}

func (c *compiled) fail() error {
	return &moduleFailed{diags: c.ds, internal: c.s.internal.Load(), source: func(file string) []byte {
		if file == c.u.file {
			return c.u.src
		}
		return nil
	}}
}

// making is what comes of a module in front.
type making int

const (
	optimizedGo making = iota // its Go code, made with what the modules below publish
	plainGo                   // its Go code as it was checked: of a module without its bodies
	coreAlone                 // no Go code
)

// front parses and checks src against the interfaces of deps, and makes of it what
// is asked for, with the phases of a session whose other modules are all known
// already.
func (b *moduleBuild) front(src *source, deps []*artifact, projectDir, goPkgs string, entry, reduced bool, how making) (*compiled, error) {
	s, err := newSession(b.ctx, b.opt, modeCheck)
	if err != nil {
		return nil, err
	}
	// Code that a module takes from another (viewsOf) may mention Go packages
	// though its own source does not.
	for _, d := range deps {
		if goPkgs == "" {
			projectDir, goPkgs = d.Project, d.GoPackages
		}
	}
	s.proj = &project{root: projectDir, lib: s.libFS()}
	if projectDir != "" {
		if s.proj.goMod, err = os.ReadFile(filepath.Join(projectDir, "go.mod")); err != nil {
			return nil, err
		}
	}
	s.reduced, s.plain = reduced, how == plainGo
	if how == optimizedGo {
		if s.published, err = b.publishedBelow(deps); err != nil {
			return nil, err
		}
		s.needed = b.needed
	}
	s.emitOpt = emit.Options{GenImportPath: moduleGen, ProjectFromGen: "../.."}
	if goPkgs != "" {
		s.goEnv = b.moduleGoEnv(goPkgs)
		s.goImportCache = filepath.Join(goPkgs, goImportDir)
		// The checker looks at the Go packages of the program together, and the
		// go-packages step has checked the facts about them.
		paths, err := os.ReadFile(filepath.Join(goPkgs, goPathsFile))
		if err != nil {
			return nil, err
		}
		s.goPaths = strings.Fields(string(paths))
		s.factsChecked = true
	}
	if entry {
		s.mainModule = src.module
	}
	m := &module{source: src, root: true}
	m.imports, m.importDiags = s.parseImports(src)
	s.g = &graph{mods: map[string]*module{src.module: m}}
	s.units = map[string]*unit{}
	var foreign []string // of all of deps, which need not be in order
	for _, d := range deps {
		done := make(chan struct{})
		close(done)
		// The reduced source has the bodies of instances, from which derived
		// instances of other modules are made.
		dep := &module{source: &source{module: d.Module, file: d.File, std: isStdModule(d.Module), lib: isLibModule(d.Module), src: d.source}}
		dep.imports, _ = s.parseImports(dep.source)
		for _, im := range dep.imports {
			if im.Kind == syntax.ImportGo {
				dep.goPaths = append(dep.goPaths, im.Path)
			}
		}
		s.g.mods[d.Module] = dep
		s.g.order = append(s.g.order, d.Module)
		s.units[d.Module] = &unit{module: s.g.mods[d.Module], done: done, given: true,
			ifaceOK: true, ifc: d.ifc, fingerprint: d.fp}
		if slices.ContainsFunc(d.ifc.Instances, iface.IsForeign) {
			foreign = append(foreign, d.Module)
		}
	}
	s.g.order = append(s.g.order, src.module)
	known := func(name string) bool { return s.units[name] != nil }
	need := func(im *syntax.Import) {
		if known(im.Path) {
			m.deps = append(m.deps, im.Path)
		} else {
			s.diags.Add(notFound(im))
		}
	}
	for i := range m.imports {
		switch im := &m.imports[i]; im.Kind {
		case syntax.ImportGo:
			m.goPaths = append(m.goPaths, im.Path)
		case syntax.ImportJS:
		default:
			need(im)
		}
	}
	m.deps = append(m.deps, implicitDeps(src.module, len(m.goPaths) > 0)...)
	slices.Sort(m.deps)
	m.deps = slices.Compact(m.deps)
	slices.Sort(m.goPaths)
	m.goPaths = slices.Compact(m.goPaths)
	m.seesGo = len(m.goPaths) > 0
	for _, d := range deps {
		dep := s.g.mods[d.Module]
		m.seesGo = m.seesGo || len(dep.goPaths) > 0 && !dep.std
	}

	u := &unit{module: m, order: len(deps), done: make(chan struct{})}
	for i, name := range inOrder(deps) {
		s.units[name].order, s.units[name].foreign = i, foreign
	}
	s.units[src.module] = u
	// The build system gives the modules that this one depends on and no others,
	// and does not say how they depend on each other.
	for _, u := range s.units {
		u.reachOnce.Do(func() { u.reach = slices.Repeat([]uint64{^uint64(0)}, len(deps)/64+1) })
	}
	c := &compiled{s: s, u: u}
	s.checkWrapperDeps()
	if s.diags.HasErrors() {
		c.ds = s.finish()
		return c, c.fail()
	}
	s.parse(u)
	if m.seesGo {
		s.goImportPhase()
	}
	s.interfaceOf(u)
	if entry {
		s.checkMainExported()
	}
	s.checkPhase()
	if how != coreAlone {
		s.emitPhase()
	}
	c.ds = s.finish()
	if d := c.lacking(goPkgs != "" || b.noGoPackages); d != nil {
		// A wrong program may ask what no right one would, and is told its own
		// errors first. What was missing may also have caused them.
		wrong := diag.HasErrors(c.ds)
		c.ds = append(c.ds, *d)
		err := c.fail().(*moduleFailed)
		err.internal = err.internal || !wrong
		return c, err
	}
	if diag.HasErrors(c.ds) || how != coreAlone && !u.emitted {
		return c, c.fail()
	}
	if how == coreAlone {
		return c, nil
	}
	want := core.PackageDir(src.module) + "/" + goFileName
	for _, f := range s.genFiles {
		if f.Path == want {
			c.goSrc = f.Content
		}
	}
	if c.goSrc == nil {
		return c, fmt.Errorf("the emitter wrote no %s", want)
	}
	return c, nil
}

// lacking reports what the module was checked without though it asked for it.
// The Nix library works out from the sources what a step needs; were it wrong,
// the module would be checked against less than it depends on.
func (c *compiled) lacking(hasGo bool) *diag.Diagnostic {
	name := c.u.module.module
	// A type that Go declares may be of a standard module that no module below
	// imports, and then no build has it. Names such as
	// "go:net/http" are of no module.
	for _, m := range c.s.reader(c.u).Asked() {
		imported := slices.ContainsFunc(c.u.module.imports, func(im syntax.Import) bool { return im.Path == m })
		if modulePath.MatchString(m) && m != name && !(hasGo && isStdModule(m)) && c.s.units[m] == nil && !imported {
			return lacked(c.u.file, "%s is compiled without the module %s, which its types lead to", name, m)
		}
	}
	if !hasGo && !c.u.std && c.u.asked.Any() {
		return lacked(c.u.file, "%s is compiled without the program's Go packages, which its types lead to", name)
	}
	return nil
}

var modulePath = regexp.MustCompile(`^[A-Z][A-Za-z0-9_]*(\.[A-Z][A-Za-z0-9_]*)*$`)

func lacks(file, format string, args ...any) error {
	return &moduleFailed{internal: true, source: func(string) []byte { return nil }, diags: []diag.Diagnostic{*lacked(file, format, args...)}}
}

func lacked(file, format string, args ...any) *diag.Diagnostic {
	d := diag.Errorf(CodeReduced, diag.Span{File: file}, format, args...).
		WithNote("this is a bug in Kelp's Nix library, not in your program")
	return &d
}

// lostImport returns an import that red, with the source reduced, has no more
// though it mentions a name that the import gives it, or "". Another import or
// the prelude may have the same name, and red would then mean something else.
func (c *compiled) lostImport(red *syntax.Module, reduced []byte) string {
	if len(red.Decls) == 0 {
		return ""
	}
	used := map[string]bool{}
	for _, w := range nameWords.FindAll(reduced[red.Decls[0].Span().Start.Offset:], -1) {
		used[string(w)] = true
	}
	for i := range c.u.ast.Imports {
		im := &c.u.ast.Imports[i]
		if slices.ContainsFunc(red.Imports, func(r syntax.Import) bool {
			return sameTree(reflect.ValueOf(r), reflect.ValueOf(*im))
		}) {
			continue
		}
		gives := []string{im.Alias}
		if im.Kind != syntax.ImportGo {
			gives[0] = im.Qualifier()
		}
		for _, n := range im.Names {
			gives = append(gives, n.Text)
			t, _ := c.s.reader(c.u).Visible(im.Path, n.Text)
			if t != nil && t.Data != nil {
				for _, v := range t.Data.Ctors {
					gives = append(gives, v.Name)
				}
			}
			if t != nil && t.Class != nil {
				for _, m := range t.Class.Methods {
					gives = append(gives, m.Name) // x.f(y) names no class
				}
			}
		}
		if im.Export || slices.ContainsFunc(gives, func(n string) bool { return used[n] }) {
			return im.Path
		}
	}
	return ""
}

var nameWords = regexp.MustCompile(`[A-Za-z0-9_]+`)

// named are the instances of the module that the bodies which other modules take
// (viewsOf) name.
func (c *compiled) named() map[types.InstanceID]bool {
	if views := c.s.fe.Views(c.s.config(c.u, c.s.reader(c.u)), c.u.ast); views != nil {
		return views.Named
	}
	return nil
}

// lostViews names a body that red lacks though other modules take it
// (viewsOf), or "".
func (c *compiled) lostViews(red *syntax.Module) string {
	reduced, methods := reducedNames(red), c.absentMethods(red)
	if len(reduced)+len(methods) == 0 {
		return ""
	}
	cfg := c.s.config(c.u, c.s.reader(c.u))
	views := c.s.fe.Views(cfg, c.u.ast)
	if views == nil {
		return ""
	}
	for _, d := range views.Defs {
		if slices.Contains(reduced, core.ValueIdent(d.Name.Name)) {
			return "the function " + d.Name.Name
		}
	}
	for _, in := range views.Instances {
		for _, m := range methods {
			if m.id == in.Info.ID {
				return "the instance " + in.Info.ID.String()
			}
		}
	}
	return ""
}

// lostMethod names an instance's method that has no body in red but one in the
// api package, whose bodiless functions are names, or "". Its class gives it
// type variables of its own then.
func (c *compiled) lostMethod(red *syntax.Module, bodiless []string) string {
	for _, m := range c.absentMethods(red) {
		if !slices.Contains(bodiless, core.InstanceMethodIdent(m.id, m.name)) {
			return "the method " + m.name + " of the instance " + m.id.String()
		}
	}
	return ""
}

type instanceMethod struct {
	id   types.InstanceID
	name string
}

// absentMethods lists the methods of instances that have a body in the module
// and none in red, a reduction of it.
func (c *compiled) absentMethods(red *syntax.Module) []instanceMethod {
	var out []instanceMethod
	for i, d := range red.Decls {
		r, ok := d.(*syntax.InstanceDecl)
		if !ok {
			continue
		}
		at := c.u.ast.Decls[i].Span()
		for _, in := range c.u.result.Core.Instances {
			if in.Derived != nil || in.Span != at {
				continue
			}
			for _, m := range r.Methods {
				if absentBlock(m.Body) {
					out = append(out, instanceMethod{in.Info.ID, m.Name.Text})
				}
			}
		}
	}
	return out
}

// leftOut is the error of a reduced source that lacks what others need of it.
func leftOut(file, format string, args ...any) error {
	return &moduleFailed{internal: true, source: func(string) []byte { return nil }, diags: []diag.Diagnostic{
		diag.Errorf(CodeReduced, diag.Span{File: file}, format, args...).
			WithNote("this is a bug in Kelp's Nix library, not in your program")}}
}

// inOrder lists the modules of arts, each after those it imports.
func inOrder(arts []*artifact) []string {
	imports, seen := map[string][]string{}, map[string]bool{}
	for _, a := range arts {
		imports[a.Module] = a.imports
	}
	var out []string
	var visit func(m string)
	visit = func(m string) {
		if !seen[m] {
			seen[m] = true
			for _, d := range imports[m] {
				visit(d)
			}
			out = append(out, m)
		}
	}
	for _, a := range arts {
		visit(a.Module)
	}
	return out
}

func (b *moduleBuild) apiStep() error {
	src := &source{module: b.module, file: core.PackageDir(b.module) + ".kelp"}
	if isShipped(b.module) {
		s := &session{opt: b.opt}
		shipped, found, err := (&project{std: s.stdFS(), lib: s.libFS()}).resolve(b.module)
		if err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("the compiler ships no module %s", b.module)
		}
		src = shipped
	} else {
		var err error
		if src.src, err = os.ReadFile(b.source); err != nil {
			return err
		}
		if b.pkg != "" {
			src.file = (&kelpPackage{name: b.pkg}).spanFile(b.module)
		}
	}
	deps, err := closure(b.deps)
	if err != nil {
		return err
	}
	// A module of a project is made in parts (nix/steps.nix), and only the impl step
	// has all of it to optimize.
	how := plainGo
	if isShipped(b.module) {
		how = optimizedGo
	}
	c, err := b.front(src, deps, b.project, b.goPackages, false, true, how)
	if err != nil {
		var f *moduleFailed
		if errors.As(err, &f) && !isShipped(b.module) {
			for i := range f.diags {
				f.diags[i] = f.diags[i].WithNote("found in the module's declarations, compiled without the bodies of its functions; the line may differ from the file's, and \"nix build .#check\" gives the exact one; if it finds nothing wrong, run \"kelp fmt\", since the bodies are found by the canonical layout")
			}
		}
		return err
	}
	if !b.foreign && slices.ContainsFunc(c.u.ifc.Instances, iface.IsForeign) {
		return lacks(src.file, "%s has an instance for a Go type, and the modules above it are not given it", b.module)
	}
	// The compiler's own modules have no implementation step.
	var names []string
	if !isShipped(b.module) {
		if names, err = declared(c.goSrc); err != nil {
			return err
		}
	}
	parts, err := b.genericsOf(deps)
	if err != nil {
		return err
	}
	if c.goSrc, err = b.useGenerics(src.file, c.goSrc, deps, parts); err != nil {
		return err
	}
	generics, err := genericIdents(c.goSrc, b.without)
	if err != nil {
		return err
	}
	goSrc, err := splitAPI(c.goSrc, core.PackagePath(moduleGen, b.module), names, generics, hidden(c.u.ifc, c.named()))
	if err != nil {
		return leftOut(src.file, "the module's interface: %v", err)
	}
	ifc, err := iface.Marshal(c.u.ifc)
	if err != nil {
		return err
	}
	a := &artifact{Archive: filepath.Join(b.archive, archiveName), Module: b.module, File: src.file, Deps: b.deps, Runtime: b.runtime, GoPackages: b.goPackages, Project: b.project,
		Without: b.without, Generics: generics, GenericParts: b.generics}
	if a.Deps == nil {
		a.Deps = []string{}
	}
	meta, err := json.MarshalIndent(a, "", "  ")
	if err != nil {
		return err
	}
	files := map[string][]byte{artifactFile: meta, interfaceFile: ifc, reducedFile: src.src}
	if isShipped(b.module) {
		if files[publishedFile], err = c.publish(); err != nil {
			return err
		}
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(b.out, name), data, 0o644); err != nil {
			return err
		}
	}
	cfg, err := b.importcfg(append(deps, a), parts)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(b.archive, 0o755); err != nil {
		return err
	}
	return b.compileGo(core.PackagePath(moduleGen, b.module), core.PackageDir(b.module)+"/"+goFileName, goSrc, cfg, a.Archive)
}

func (b *moduleBuild) implStep() error {
	a, err := readArtifact(b.api)
	if err != nil {
		return err
	}
	b.runtime = a.Runtime
	src := &source{module: a.Module, file: a.File}
	if src.src, err = os.ReadFile(b.source); err != nil {
		return err
	}
	// Bodies use more modules than the interface, whose step was given only
	// those that it mentions.
	dirs := append(slices.Clone(b.deps), a.Deps...)
	// And the code that is taken from others, more than those.
	for _, dir := range b.published {
		p, err := readPublished(dir)
		if err != nil {
			return err
		}
		dirs = append(dirs, p.Deps...)
		if b.goPackages == "" {
			b.goPackages, b.project = p.GoPackages, p.Project
		}
	}
	deps, err := closure(dirs)
	if err != nil {
		return err
	}
	apiGo, err := os.ReadFile(filepath.Join(b.api, goFileName))
	if err != nil {
		return err
	}
	if b.needed, err = b.calledElsewhere(apiGo); err != nil {
		return err
	}
	c, err := b.front(src, deps, b.project, b.goPackages, b.entry, false, optimizedGo)
	if err != nil {
		return err
	}
	reduced, err := os.ReadFile(filepath.Join(b.api, reducedFile))
	if err != nil {
		return err
	}
	red, _ := syntax.Parse(src.file, reduced)
	if red == nil || !reductionOf(red, c.u.ast, a.Without) || c.u.fingerprint != a.fp {
		return notOfFile(src.file)
	}
	if lost := c.lostImport(red, reduced); lost != "" {
		return lacks(src.file, "the interface of %s was compiled without its import of %s, which it mentions", a.Module, lost)
	}
	if lost := c.lostViews(red); lost != "" {
		return leftOut(src.file, "the instances of other modules are derived with %s, whose body was left out", lost)
	}
	parts, err := b.genericsOf(deps)
	if err != nil {
		return err
	}
	if c.goSrc, err = b.useGenerics(src.file, c.goSrc, others(deps, a), parts); err != nil {
		return err
	}
	if err := b.checkGeneric(c, a, parts); err != nil {
		return err
	}
	names, err := bodiless(apiGo)
	if err != nil {
		return err
	}
	if lost := c.lostMethod(red, names); lost != "" {
		return leftOut(src.file, "the body of %s was left out, and importers compile it in", lost)
	}
	goSrc, err := splitImpl(c.goSrc, apiGo, core.PackagePath(moduleGen, a.Module), a.Module, names, a.Generics)
	if err != nil {
		return fmt.Errorf("internal error: the implementation of %s: %w", a.Module, err)
	}
	cfg, err := b.importcfg(append(deps, a), parts)
	if err != nil {
		return err
	}
	meta, err := json.MarshalIndent(&implFile{Module: a.Module, Tests: append([]testInfo{}, c.u.tests...)}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(b.out, implName), meta, 0o644); err != nil {
		return err
	}
	return b.compileGo(implPath(a.Module), core.PackageDir(a.Module)+"/"+goFileName, goSrc, cfg, filepath.Join(b.out, archiveName))
}

const implName = "impl.json"

// implFile describes the output of the impl step. It must name no other
// output, for the reason given at artifact.
type implFile struct {
	Module string     `json:"module"`
	Tests  []testInfo `json:"tests"`
}

// others are deps without the module itself.
func others(deps []*artifact, a *artifact) []*artifact {
	return slices.DeleteFunc(slices.Clone(deps), func(d *artifact) bool { return d.Module == a.Module })
}

// checkGeneric checks that the generic part of the module that c compiled was
// made from its source, and adds it to parts.
func (b *moduleBuild) checkGeneric(c *compiled, a *artifact, parts map[string]*genericPart) error {
	if b.ownGeneric == "" {
		if len(a.Generics) > 0 {
			return leftOut(c.u.file, "no step has the bodies of the generic functions %s", strings.Join(a.Without, ", "))
		}
		return nil
	}
	p, err := readGeneric(b.ownGeneric)
	if err != nil {
		return err
	}
	if p.Module != a.Module || !slices.Equal(p.Functions, a.Generics) {
		return fmt.Errorf("the generic functions of %s were given for those of %s", p.Module, a.Module)
	}
	src, err := os.ReadFile(filepath.Join(b.ownGeneric, reducedFile))
	if err != nil {
		return err
	}
	m, _ := syntax.Parse(c.u.file, src)
	if m == nil || !reductionOf(m, c.u.ast, nil) {
		return notOfFile(c.u.file)
	}
	if lost := c.lostImport(m, src); lost != "" {
		return lacks(c.u.file, "the generic functions of %s were compiled without its import of %s, which they mention", a.Module, lost)
	}
	parts[a.Module] = p
	return nil
}

// genericStep compiles the generic functions that the api step left out.
func (b *moduleBuild) genericStep() error {
	a, err := readArtifact(b.api)
	if err != nil {
		return err
	}
	b.runtime = a.Runtime
	src := &source{module: a.Module, file: a.File}
	if src.src, err = os.ReadFile(b.source); err != nil {
		return err
	}
	deps, err := closure(append(slices.Clone(b.deps), a.Deps...))
	if err != nil {
		return err
	}
	c, err := b.front(src, deps, b.project, b.goPackages, false, true, plainGo)
	if err != nil {
		return err
	}
	if c.u.fingerprint != a.fp {
		return notOfFile(src.file)
	}
	parts, err := b.genericsOf(deps)
	if err != nil {
		return err
	}
	if c.goSrc, err = b.useGenerics(src.file, c.goSrc, deps, parts); err != nil {
		return err
	}
	apiGo, err := os.ReadFile(filepath.Join(b.api, goFileName))
	if err != nil {
		return err
	}
	pkg := core.PackagePath(moduleGen, a.Module)
	goSrc, err := splitGeneric(c.goSrc, apiGo, pkg, a.Generics)
	if err != nil {
		return fmt.Errorf("internal error: the generic functions of %s: %w", a.Module, err)
	}
	cfg, err := b.importcfg(append(deps, a), parts)
	if err != nil {
		return err
	}
	p := &genericPart{Module: a.Module, Archive: filepath.Join(b.archive, archiveName), Functions: a.Generics, GenericParts: b.generics}
	meta, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	for name, data := range map[string][]byte{genericFile: meta, reducedFile: src.src} {
		if err := os.WriteFile(filepath.Join(b.out, name), data, 0o644); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(b.archive, 0o755); err != nil {
		return err
	}
	return b.compileGo(pkg+genericDir, core.PackageDir(a.Module)+"/"+goFileName, goSrc, cfg, p.Archive)
}

// genericIdents are the Go names of functions, of those that have type
// parameters in Go too. The others are declared like any function.
func genericIdents(src []byte, functions []string) ([]string, error) {
	if len(functions) == 0 {
		return nil, nil
	}
	g, err := parseGo(src)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, f := range functions {
		v := core.ValueIdent(f)
		for _, name := range []string{v, core.ErasedIdent(v)} {
			if d := g.byName[name]; d != nil && d.fn != nil && d.fn.Type.TypeParams != nil {
				out = append(out, name)
			}
		}
	}
	return out, nil
}

func notOfFile(file string) error {
	return &moduleFailed{source: func(string) []byte { return nil }, diags: []diag.Diagnostic{
		diag.Errorf(CodeReduced, diag.Span{File: file}, "the declarations read from %s at evaluation time are not those of the file", file).
			WithNote("the Nix library finds declarations by the canonical layout; run \"kelp fmt\" on the file")}}
}

func implPath(module string) string { return core.PackagePath(moduleGen, module) + "/impl" }

// ---------------------------------------------------------------------------
// The reduced source

// absentBody is what nix/reduce.nix writes in place of a function's body or a
// constant's value: an expression of any type.
const absentBody = "f() {\n  Prelude.unreachable(\"\")\n}\n"

var absent = sync.OnceValue(func() reflect.Value {
	m, _ := syntax.Parse("", []byte(absentBody))
	return reflect.ValueOf(m.Decls[0].(*syntax.FuncDecl).Body.Result)
})

func isAbsent(e syntax.Expr) bool { return e != nil && sameTree(reflect.ValueOf(e), absent()) }

func absentBlock(b *syntax.Block) bool { return b != nil && len(b.Stmts) == 0 && isAbsent(b.Result) }

// reducedNames lists the Go names of the functions and constants of m that
// have no body.
func reducedNames(m *syntax.Module) []string {
	var out []string
	for _, d := range m.Decls {
		switch d := d.(type) {
		case *syntax.FuncDecl:
			if absentBlock(d.Body) {
				out = append(out, core.ValueIdent(d.Name.Text))
			}
		case *syntax.ConstDecl:
			if isAbsent(d.Value) {
				out = append(out, core.ValueIdent(d.Name.Text))
			}
		}
	}
	return out
}

// reductionOf reports whether red is full without some of its bodies, all of
// functions and instances that are not generic, since those are compiled into
// importers, and without some of its imports. One that red needs all the same is an unknown
// name there.
//
// without names generic functions that have no body all the same: they are in a
// part of their own.
func reductionOf(red, full *syntax.Module, without []string) bool {
	if len(red.Decls) != len(full.Decls) {
		return false
	}
	rest := full.Imports
	for i := range red.Imports {
		at := slices.IndexFunc(rest, func(im syntax.Import) bool {
			return sameTree(reflect.ValueOf(red.Imports[i]), reflect.ValueOf(im))
		})
		if at < 0 {
			return false
		}
		rest = rest[at+1:]
	}
	for i, r := range red.Decls {
		f := full.Decls[i]
		if sameTree(reflect.ValueOf(&r).Elem(), reflect.ValueOf(&f).Elem()) {
			continue
		}
		switch r := r.(type) {
		case *syntax.FuncDecl:
			f, ok := f.(*syntax.FuncDecl)
			if !ok || f.Body == nil || !absentBlock(r.Body) ||
				genericDecl(f.Result, f.Reqs, f.Params) && !slices.Contains(without, f.Name.Text) {
				return false
			}
			f2 := *f
			f2.Body = r.Body
			if !sameTree(reflect.ValueOf(r), reflect.ValueOf(&f2)) {
				return false
			}
		case *syntax.ConstDecl:
			f, ok := f.(*syntax.ConstDecl)
			if !ok || f.Value == nil || !isAbsent(r.Value) || genericDecl(f.Type, nil, nil) {
				return false
			}
			f2 := *f
			f2.Value = r.Value
			if !sameTree(reflect.ValueOf(r), reflect.ValueOf(&f2)) {
				return false
			}
		case *syntax.InstanceDecl:
			// Whether the class gives a method variables of its own, lostMethod says.
			f, ok := f.(*syntax.InstanceDecl)
			if !ok || len(r.Methods) != len(f.Methods) || genericDecl(f.Type, f.Reqs, nil) {
				return false
			}
			f2 := *f
			f2.Methods = slices.Clone(f.Methods)
			for i, m := range r.Methods {
				if absentBlock(m.Body) {
					m2 := *f.Methods[i]
					m2.Body = m.Body
					f2.Methods[i] = &m2
				}
			}
			if !sameTree(reflect.ValueOf(r), reflect.ValueOf(&f2)) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func genericDecl(result syntax.Type, reqs *syntax.Requirements, params []*syntax.Param) bool {
	return mentionsTypeVar(reflect.ValueOf(&result).Elem()) || mentionsTypeVar(reflect.ValueOf(reqs)) || mentionsTypeVar(reflect.ValueOf(params))
}

func mentionsTypeVar(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if v.IsNil() {
			return false
		}
		if _, ok := v.Interface().(*syntax.TypeVar); ok {
			return true
		}
		return mentionsTypeVar(v.Elem())
	case reflect.Slice:
		for i := range v.Len() {
			if mentionsTypeVar(v.Index(i)) {
				return true
			}
		}
	case reflect.Struct:
		for i := range v.NumField() {
			if mentionsTypeVar(v.Field(i)) {
				return true
			}
		}
	}
	return false
}

var spanType = reflect.TypeFor[diag.Span]()

// sameTree compares two syntax trees without positions and documentation.
func sameTree(a, b reflect.Value) bool {
	if a.IsValid() != b.IsValid() {
		return false
	}
	if !a.IsValid() {
		return true
	}
	if a.Type() != b.Type() {
		return false
	}
	switch a.Kind() {
	case reflect.Pointer, reflect.Interface:
		if a.IsNil() || b.IsNil() {
			return a.IsNil() == b.IsNil()
		}
		return sameTree(a.Elem(), b.Elem())
	case reflect.Slice:
		if a.Len() != b.Len() {
			return false
		}
		for i := range a.Len() {
			if !sameTree(a.Index(i), b.Index(i)) {
				return false
			}
		}
		return true
	case reflect.Struct:
		for i := range a.NumField() {
			f := a.Type().Field(i)
			if f.Type == spanType || f.Name == "Doc" {
				continue
			}
			if !sameTree(a.Field(i), b.Field(i)) {
				return false
			}
		}
		return true
	default:
		return a.Equal(b)
	}
}
