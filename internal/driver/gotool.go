package driver

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"go/build"
	"go/version"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/mod/modfile"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/emit"
	"kelp/internal/goimport"
	"kelp/internal/types"
)

// The Go side of compile-module: it runs Go's compiler and linker itself,
// since "go build" cannot be given packages that are compiled already.

// position-independent code is what "go build" makes on macOS, and what the
// archives of the standard library and go-packages therefore hold.
var pie = func() bool { goos, _ := target(os.Environ()); return goos == "darwin" }()

// experimentVar names the Go experiment a program is compiled with, which
// nix/program.nix sets for one that uses Go.erasing.
const experimentVar = "KELP_GOEXPERIMENT"

// stepEnv is the go command's environment inside a build step.
func (b *moduleBuild) stepEnv(cgo bool) []string {
	var env []string
	if cgo {
		env = withCgo(cleanGoEnv(os.Environ()), os.Environ())
	} else {
		env = cleanGoEnv(os.Environ())
	}
	env = slices.DeleteFunc(env, func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		return k == "HOME" || k == "TMPDIR" || k == "GOCACHE" || k == "GOPROXY"
	})
	if e := os.Getenv(experimentVar); e != "" {
		env = append(env, "GOEXPERIMENT="+e)
	}
	return append(env, "HOME="+b.tmp, "TMPDIR="+b.tmp, "GOPROXY=off")
}

// moduleGoEnv is the importer's environment. The importer's cache is keyed on
// it, so it is the same in the go-packages step and in the modules' steps;
// where the go command puts its own cache is not part of that key.
func (b *moduleBuild) moduleGoEnv(goPkgs string) []string {
	_, err := os.Stat(filepath.Join(goPkgs, cgoMark))
	return b.importerEnv(err == nil)
}

func (b *moduleBuild) importerEnv(cgo bool) []string {
	env := cleanGoEnv(os.Environ())
	if cgo {
		env = withCgo(cleanGoEnv(os.Environ()), os.Environ())
	}
	env = slices.DeleteFunc(env, func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		return k == "HOME" || k == "GOCACHE" || k == "GOPROXY" || k == "GOPATH" || k == "GOMODCACHE"
	})
	return append(env, "HOME="+b.tmp, "GOPROXY=off")
}

func (b *moduleBuild) goCommand(dir string, env []string, args ...string) ([]byte, error) {
	return b.command(dir, env, "go", args...)
}

func (b *moduleBuild) command(dir string, env []string, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(b.ctx, name, args...)
	cmd.Dir, cmd.Env = dir, append(env, "PWD="+dir)
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	if err := cmd.Run(); err != nil {
		what := filepath.Base(name)
		if name == "go" {
			what += " " + args[0]
		}
		return nil, fmt.Errorf("%s: %v\n%s%s", what, err, errs.String(), out.String())
	}
	return out.Bytes(), nil
}

// goPackage is what "go list" says of a package.
type goPackage struct {
	ImportPath string
	Export     string
	Standard   bool
	CgoFiles   []string
	Deps       []string
	Error      *struct{ Err string }
}

// exportPackages compiles packages and all they import, and lists them. What is
// wrong with one of them is in its Error.
func (b *moduleBuild) exportPackages(dir string, env []string, patterns ...string) ([]goPackage, error) {
	args := append([]string{"list", "-e", "-export", "-deps", "-trimpath", "-buildvcs=false", "-json=ImportPath,Export,Standard,CgoFiles,Deps,Error", "--"}, patterns...)
	out, err := b.goCommand(dir, env, args...)
	if err != nil {
		return nil, err
	}
	return listErrors(out)
}

// installPackages copies archives to the output and writes its importcfg.
func (b *moduleBuild) installPackages(ps []goPackage) error {
	cfg := map[string]string{}
	for _, p := range ps {
		if p.Export == "" {
			continue // unsafe
		}
		to := filepath.Join(b.out, "pkg", filepath.FromSlash(p.ImportPath)+".a")
		data, err := os.ReadFile(p.Export)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(to, data, 0o644); err != nil {
			return err
		}
		cfg[p.ImportPath] = to
	}
	return writeImportcfg(filepath.Join(b.out, importcfgName), cfg)
}

// goPackagesStep compiles the Go packages a program imports that are not in
// the standard library, and asks the importer everything the checker may ask about them, so
// that its cache answers in every module's step.
func (b *moduleBuild) goPackagesStep() error {
	wrong := &goErrors{}
	var err error
	if wrong.diags, err = b.checkPackageMods(); err != nil {
		return err
	}
	needs := func(p goPackage) bool { return !p.Standard && len(p.CgoFiles) > 0 }
	var loaded []goPackage
	list, err := b.goCommand(b.project, b.stepEnv(true), append([]string{"list", "-e", "-deps", "-json=ImportPath,Standard,CgoFiles,Error", "--"}, b.args...)...)
	switch {
	case err == nil:
		if loaded, err = listErrors(list); err != nil {
			return err
		}
	case projectFault.MatchString(err.Error()) && !machineFault.MatchString(err.Error()):
		wrong.add(err.Error())
	default:
		return err
	}
	cgo, foreign := false, false
	notLoaded := map[string]bool{}
	for _, p := range loaded {
		cgo, foreign = cgo || needs(p), foreign || !p.Standard
		notLoaded[p.ImportPath] = p.Error != nil
	}
	cgo = cgo && mayUseC(os.Environ())
	var compiled, own []goPackage
	if foreign {
		if compiled, err = b.exportPackages(b.project, b.stepEnv(cgo), b.args...); err != nil {
			return err
		}
		for _, p := range compiled {
			if p.Error != nil && !notLoaded[p.ImportPath] && !compilerSaid.MatchString(p.Error.Err) {
				return fmt.Errorf("go list: %s: %s", p.ImportPath, p.Error.Err)
			}
			// With cgo some packages of the standard library differ too.
			if !p.Standard || cgo {
				own = append(own, p)
			}
		}
	}
	if err := b.installPackages(own); err != nil {
		return err
	}
	if cgo {
		// The link needs the same compiler and libraries, and runs without
		// Nix's environment for C, which takes longer to set up than most links
		// and few programs need.
		var c []string
		own := regexp.MustCompile(`-(rpath |L)` + regexp.QuoteMeta(b.out) + `\S*`)
		for _, kv := range os.Environ() {
			if k, _, _ := strings.Cut(kv, "="); k == "PATH" || slices.Contains(cgoEnvPass, k) || strings.HasPrefix(k, "NIX_") {
				// Nix lets a program look for libraries in its own output, which
				// here is that of this step and not of the program.
				c = append(c, own.ReplaceAllString(kv, ""))
			}
		}
		data, err := json.Marshal(c)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(b.out, cgoMark), data, 0o644); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(b.out, goPathsFile), []byte(strings.Join(b.args, "\n")), 0o644); err != nil {
		return err
	}
	imp := goimport.New(goimport.Config{Dir: b.project, Env: b.importerEnv(cgo), CacheDir: filepath.Join(b.out, goImportDir), Fixed: true})
	errs := imp.Load(b.args)
	for _, p := range b.args {
		if errs[p] != nil {
			if machineFault.MatchString(errs[p].Error()) {
				return errs[p]
			}
			continue // reported where the package is imported
		}
		if l, ok := imp.(interface {
			ListMembers(string) ([]*types.GoObject, error)
		}); ok {
			if _, err := l.ListMembers(p); err != nil {
				return err
			}
		}
	}
	wrong.addPackages(compiled, b.args, errs)
	var facts []diag.Diagnostic
	if f, ok := imp.(interface{ CheckFacts() []diag.Diagnostic }); ok {
		facts = f.CheckFacts()
	}
	return wrong.write(b.out, facts)
}

// checkPackageMods checks the project's go.mod against those of the Kelp
// packages the program uses, as checkWrapperDeps does in a session.
func (b *moduleBuild) checkPackageMods() ([]diag.Diagnostic, error) {
	goMod, err := os.ReadFile(filepath.Join(b.project, "go.mod"))
	if err != nil {
		return nil, err
	}
	p := &project{goMod: goMod}
	s := &session{proj: p, g: &graph{mods: map[string]*module{}}}
	for _, file := range b.packageMods {
		data, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		pkg := &kelpPackage{}
		if pkg.name, pkg.requires, err = packageGoMod(data); err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
		s.g.mods[pkg.name] = &module{source: &source{module: pkg.name, file: "go.mod", pkg: pkg}}
		s.g.order = append(s.g.order, pkg.name)
	}
	s.checkWrapperDeps()
	return s.diags.Sorted(), nil
}

// toolsFile, in the output of the runtime step, names the directory of Go's
// compiler and linker. Every other step starts them from there: the go command
// takes longer to find them than a small module to compile.
const toolsFile = "tools"

func (b *moduleBuild) tool(name string) (string, error) {
	dir, err := os.ReadFile(filepath.Join(b.runtime, toolsFile))
	return filepath.Join(string(dir), name), err
}

func (b *moduleBuild) runtimeStep() error {
	cfg, err := readImportcfg(filepath.Join(b.std, importcfgName))
	if err != nil {
		return err
	}
	if err := writeImportcfg(filepath.Join(b.out, importcfgName), cfg); err != nil {
		return err
	}
	tools, err := b.goCommand(b.tmp, b.stepEnv(false), "env", "GOTOOLDIR")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(b.out, toolsFile), bytes.TrimSpace(tools), 0o644); err != nil {
		return err
	}
	b.runtime = b.out
	return b.compileFiles(core.RuntimePath(moduleGen), emit.Runtime(), cfg, filepath.Join(b.out, archiveName))
}

// importcfg maps the import paths a module's Go code may use to archives:
// the standard library, the runtime, the Go packages of the program, and the
// api packages of arts.
func (b *moduleBuild) importcfg(arts []*artifact, parts map[string]*genericPart) (map[string]string, error) {
	cfg := map[string]string{}
	seen := map[string]bool{}
	add := func(dir string) error {
		if dir == "" || seen[dir] {
			return nil
		}
		seen[dir] = true
		more, err := readImportcfg(filepath.Join(dir, importcfgName))
		for p, f := range more {
			cfg[p] = f
		}
		return err
	}
	for _, a := range arts {
		if err := add(a.Runtime); err != nil {
			return nil, err
		}
		cfg[core.RuntimePath(moduleGen)] = filepath.Join(a.Runtime, archiveName)
	}
	// After the standard library, some of which cgo replaces.
	if err := add(b.goPackages); err != nil {
		return nil, err
	}
	for _, a := range arts {
		if err := add(a.GoPackages); err != nil {
			return nil, err
		}
		if a.Module != "" {
			cfg[core.PackagePath(moduleGen, a.Module)] = a.Archive
		}
	}
	for m, p := range parts {
		cfg[core.PackagePath(moduleGen, m)+genericDir] = p.Archive
	}
	return cfg, nil
}

func writeImportcfg(file string, cfg map[string]string) error {
	var paths []string
	for p := range cfg {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	var out strings.Builder
	for _, p := range paths {
		out.WriteString("packagefile " + p + "=" + cfg[p] + "\n")
	}
	return os.WriteFile(file, []byte(out.String()), 0o644)
}

func readImportcfg(file string) (map[string]string, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	cfg := map[string]string{}
	for _, l := range strings.Split(string(data), "\n") {
		if l, ok := strings.CutPrefix(l, "packagefile "); ok {
			p, f, _ := strings.Cut(l, "=")
			cfg[p] = f
		}
	}
	return cfg, nil
}

// compileGo compiles the one Go file of a module's package to the output,
// where its source is kept too.
func (b *moduleBuild) compileGo(pkg, name string, src []byte, cfg map[string]string, to string) error {
	if err := os.WriteFile(filepath.Join(b.out, goFileName), src, 0o644); err != nil {
		return err
	}
	return b.compileFiles(pkg, []emit.File{{Path: name, Content: src}}, cfg, to)
}

// goBuildSelects reports whether "go build" would compile a file: of files such as
// chan_race.go and chan_norace.go, only the one whose build constraint holds.
func goBuildSelects(name string) (bool, error) {
	ctxt := build.Default
	if e := os.Getenv(experimentVar); e != "" {
		ctxt.BuildTags = append(slices.Clone(ctxt.BuildTags), "goexperiment."+e)
	}
	return ctxt.MatchFile(filepath.Dir(name), filepath.Base(name))
}

// compileFiles compiles files, laid out as a session lays them out, so that
// a program reports the same positions.
func (b *moduleBuild) compileFiles(pkg string, files []emit.File, cfg map[string]string, to string) error {
	compiler, err := b.tool("compile")
	if err != nil {
		return err
	}
	args := []string{"-dwarf=false", "-p", pkg, "-trimpath", b.tmp + "=>" + buildRoot, "-importcfg", filepath.Join(b.tmp, importcfgName), "-pack", "-o", to}
	if pie {
		args = append(args, "-shared")
	}
	if err := writeImportcfg(filepath.Join(b.tmp, importcfgName), cfg); err != nil {
		return err
	}
	for _, f := range files {
		name := filepath.Join(b.tmp, "_kelp", "gen", filepath.FromSlash(f.Path))
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(name, f.Content, 0o644); err != nil {
			return err
		}
		if ok, err := goBuildSelects(name); err != nil {
			return err
		} else if ok {
			args = append(args, name)
		}
	}
	if _, err := b.command(b.tmp, b.stepEnv(false), compiler, args...); err != nil {
		return &moduleFailed{internal: true, source: func(string) []byte { return nil }, diags: []diag.Diagnostic{
			diag.Errorf(CodeGoBuild, diag.Span{}, "Go's compiler rejected the code generated for %s: %v", pkg, err).
				WithNote("this is a bug in the compiler, not in your program; please report it with this message")}}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Programs

// linked is a program as the link steps are given it.
type linked struct {
	impls []*implFile
	cfg   map[string]string
	dirs  []string // of the implementations
}

func (b *moduleBuild) readModules() (*linked, error) {
	list, err := os.ReadFile(b.modules)
	if err != nil {
		return nil, err
	}
	// Later archives replace earlier ones: with cgo, the program's packages
	// include some of the standard library.
	l := &linked{}
	if l.cfg, err = b.importcfg([]*artifact{{Runtime: b.runtime}}, nil); err != nil {
		return nil, err
	}
	for _, line := range strings.Split(strings.TrimSpace(string(list)), "\n") {
		f := strings.Fields(line)
		if len(f) != 3 {
			return nil, fmt.Errorf("bad line in the list of modules: %q", line)
		}
		kind, module, dir := f[0], f[1], f[2]
		if kind == "api" {
			l.cfg[core.PackagePath(moduleGen, module)] = filepath.Join(dir, archiveName)
			continue
		}
		if kind == "generic" {
			l.cfg[core.PackagePath(moduleGen, module)+genericDir] = filepath.Join(dir, archiveName)
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, implName))
		if err != nil {
			return nil, err
		}
		var im implFile
		if err := json.Unmarshal(data, &im); err != nil {
			return nil, err
		}
		l.cfg[implPath(module)] = filepath.Join(dir, archiveName)
		l.impls, l.dirs = append(l.impls, &im), append(l.dirs, dir)
	}
	return l, nil
}

func (b *moduleBuild) linkStep() error {
	l, err := b.readModules()
	if err != nil {
		return err
	}
	f, err := emit.Main(b.main, emit.Options{GenImportPath: moduleGen, ProjectFromGen: "../.."})
	if err != nil {
		return err
	}
	f.Path = relocate(f.Path, "main/", entryDir)
	return b.linkProgram(l, f, filepath.Join(b.out, "bin", b.name))
}

const (
	testsBinary = "tests"
	testsFile   = "tests.json"
)

// linkTestsStep links the tests of one module, with a list of them.
func (b *moduleBuild) linkTestsStep() error {
	l, err := b.readModules()
	if err != nil {
		return err
	}
	impls := l.impls
	i := slices.IndexFunc(impls, func(f *implFile) bool { return f.Module == b.main })
	if i < 0 {
		return fmt.Errorf("no implementation of module %s", b.main)
	}
	for _, name := range b.expect {
		if !slices.ContainsFunc(impls[i].Tests, func(t testInfo) bool { return t.Pure && t.Name == name }) {
			return fmt.Errorf("module %s has no pure test %s, though the scan of its source found one", b.main, name)
		}
	}
	list, err := json.MarshalIndent([]*implFile{impls[i]}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(b.out, testsFile), list, 0o644); err != nil {
		return err
	}
	groups := ""
	if len(impls[i].Tests) > 0 {
		groups = ", tests." + implPrefix(b.main) + testsVar
	}
	src := "// Code generated by kelp. DO NOT EDIT.\n\npackage main\n\nimport (\n"
	if groups != "" {
		src += "\ttests " + strconv.Quote(implPath(b.main)) + "\n"
	}
	src += "\trt " + strconv.Quote(core.RuntimePath(moduleGen)) + "\n)\n\nfunc main() { rt.RunTests(\"../..\"" + groups + ") }\n"
	return b.linkProgram(l, emit.File{Path: testDir + "/main.go", Content: []byte(src)}, filepath.Join(b.out, testsBinary))
}

// testStep is link-tests and run-tests with the binary in the step's temporary
// directory, which is in memory where it can be.
func (b *moduleBuild) testStep() error {
	results := b.out
	b.out = filepath.Join(b.tmp, "linked")
	if err := os.Mkdir(b.out, 0o755); err != nil {
		return err
	}
	if err := b.linkTestsStep(); err != nil {
		return err
	}
	b.tests, b.out, b.except = b.out, results, len(b.args) == 0
	return b.runTestsStep()
}

// runTestsStep runs the tests named by the arguments, or with --except all
// others, and writes their results to the output.
//
// The binary may have the tests of several modules. Each module gets a process
// and a directory of its own, as it has when its tests are a step of their own, so
// that a crash takes no results of another along. As inside of one module, what
// has effects runs one after another, and beside it what is pure.
func (b *moduleBuild) runTestsStep() error {
	data, err := os.ReadFile(filepath.Join(b.tests, testsFile))
	if err != nil {
		return err
	}
	var list []implFile
	if err := json.Unmarshal(data, &list); err != nil {
		return err
	}
	runs := make([]*testsRun, len(list))
	var pure, other []*testsRun
	for i, m := range list {
		r := &testsRun{module: m.Module, dir: filepath.Join(b.tmp, strconv.Itoa(i))}
		runs[i] = r
		for _, t := range m.Tests {
			if slices.Contains(b.args, t.Name) != b.except {
				r.todo = append(r.todo, t)
				r.effects = r.effects || !t.Pure
			}
		}
		if r.effects {
			other = append(other, r)
		} else {
			pure = append(pure, r)
		}
	}
	var lane sync.WaitGroup
	lane.Add(1)
	go func() {
		defer lane.Done()
		for _, r := range other {
			r.err = b.runModuleTests(r)
		}
	}()
	parallel(len(pure), runtime.GOMAXPROCS(0), func(i int) { pure[i].err = b.runModuleTests(pure[i]) })
	lane.Wait()

	var results []TestResult
	var ds []diag.Diagnostic
	var lines bytes.Buffer
	for _, r := range runs {
		if r.err != nil {
			return r.err
		}
		b.opt.Stderr.Write(r.said.Bytes())
		ds = append(ds, r.ds...)
		for _, t := range r.results {
			if t.Status != "pass" && b.project != "" && missesSource(t.Message) {
				t.Message += "\nnote: under Nix the sources of the project's modules are not among the files of a test, so that a change of one runs no test that does not use it. A test that reads one gets it through testFiles of kelp.lib.project, from the directory that KELP_TEST_FILES names"
			}
			results = append(results, t)
			line, err := json.Marshal(t)
			if err != nil {
				return err
			}
			lines.Write(append(line, '\n'))
		}
	}
	if err := os.WriteFile(filepath.Join(b.out, "results.jsonl"), lines.Bytes(), 0o644); err != nil {
		return err
	}
	// Of a step that fails Nix shows the end of what it said.
	failed := func(t TestResult) bool { return t.Status != "pass" }
	wrong := slices.ContainsFunc(results, failed)
	slices.SortStableFunc(results, func(x, y TestResult) int {
		if failed(x) == failed(y) {
			return 0
		} else if failed(x) {
			return 1
		}
		return -1
	})
	WriteTestResults(b.opt.Stderr, results)
	if len(results) == 0 && len(ds) == 0 && len(b.args) > 0 {
		return fmt.Errorf("no test is called %s", strings.Join(b.args, ", "))
	}
	if (wrong || len(ds) > 0) && !b.report {
		return &moduleFailed{diags: ds, source: func(string) []byte { return nil }}
	}
	return nil
}

// shortDir makes a directory in base with the shortest name that is free there. The
// temporary directory of tests is one: macOS takes 103 bytes for the path of a
// socket, and the directory of a build by Nix is 40 of them already.
func shortDir(base string) (string, error) {
	for i := int64(0); ; i++ {
		dir := filepath.Join(base, "t"+strings.TrimPrefix(strconv.FormatInt(i, 36), "0"))
		if err := os.Mkdir(dir, 0o700); !errors.Is(err, fs.ErrExist) {
			return dir, err
		}
	}
}

// testsRun is one run of the tests of a module.
type testsRun struct {
	module  string
	dir     string
	todo    []testInfo
	effects bool

	results []TestResult
	ds      []diag.Diagnostic
	said    bytes.Buffer
	err     error
}

func (b *moduleBuild) runModuleTests(r *testsRun) error {
	if len(r.todo) == 0 {
		return nil
	}
	opt := *b.opt
	opt.Stderr, opt.Timeout, opt.Seed = &r.said, b.timeout, b.seed
	if b.timeout == 0 {
		opt.Timeout = -1 // no limit
	}
	s, err := newSession(b.ctx, &opt, modeTest)
	if err != nil {
		return err
	}
	// Tests with effects may use the project's files, and write next to them.
	s.dir = filepath.Join(r.dir, "project")
	s.testPath = b.path
	if err := os.Mkdir(r.dir, 0o755); err != nil {
		return err
	}
	if s.scratch, err = shortDir(filepath.Dir(b.tmp)); err != nil {
		return err
	}
	defer os.RemoveAll(s.scratch)
	if r.effects && b.project != "" {
		err = os.CopyFS(s.dir, os.DirFS(b.project))
	} else {
		err = os.Mkdir(s.dir, 0o755)
	}
	if err != nil {
		return err
	}
	s.units = map[string]*unit{r.module: {module: &module{source: &source{module: r.module, file: core.PackageDir(r.module) + ".kelp"}}}}
	// The driver keeps its files next to the binary.
	bin := filepath.Join(r.dir, testsBinary)
	if err := os.Symlink(filepath.Join(b.tests, testsBinary), bin); err != nil {
		return err
	}
	todo, done := make([][2]string, len(r.todo)), map[[2]string]TestResult{}
	for i, t := range r.todo {
		todo[i] = [2]string{r.module, t.Name}
	}
	if err := s.runTests(bin, todo, done); err != nil {
		return err
	}
	for i, t := range r.todo {
		result, ok := done[todo[i]]
		if !ok {
			// Whoever reads the results alone has to learn of it too.
			result = TestResult{Module: r.module, Test: t.Name, Pure: t.Pure, Status: "fail", Message: "the test binary ended before this test did", Span: t.Span}
		}
		r.results = append(r.results, result)
	}
	r.ds = s.diags.Sorted()
	return os.RemoveAll(r.dir)
}

// missesSource reports whether a test says that a Kelp file was not there.
func missesSource(message string) bool {
	return strings.Contains(message, ".kelp") &&
		(strings.Contains(message, "FileNotFound") || strings.Contains(message, "not found") || strings.Contains(message, "no such file"))
}

// linkProgram compiles package main and links it with every implementation.
func (b *moduleBuild) linkProgram(l *linked, mainFile emit.File, to string) error {
	// Nothing in the program imports the implementations, so main does.
	var load strings.Builder
	load.WriteString("package main\n\nimport (\n")
	for _, f := range l.impls {
		load.WriteString("\t_ " + strconv.Quote(implPath(f.Module)) + "\n")
	}
	load.WriteString(")\n")
	files := []emit.File{mainFile, {Path: filepath.ToSlash(filepath.Dir(mainFile.Path)) + "/modules.go", Content: []byte(load.String())}}
	mainArchive := filepath.Join(b.tmp, "main.a")
	if err := b.compileFiles("main", files, l.cfg, mainArchive); err != nil {
		return err
	}
	var c []string // the environment for C, when a package needs it
	if b.goPackages != "" {
		data, err := os.ReadFile(filepath.Join(b.goPackages, cgoMark))
		if err == nil {
			err = json.Unmarshal(data, &c)
		} else if errors.Is(err, fs.ErrNotExist) {
			err = nil
		}
		if err != nil {
			return err
		}
	}
	godebug, err := os.ReadFile(filepath.Join(b.godebug, godebugFile))
	if err != nil {
		return err
	}
	data, err := os.ReadFile(mainArchive)
	if err != nil {
		return err
	}
	// The main package imports every other, so its archive identifies them
	// all; macOS wants a build ID in each binary.
	id := sha256.New()
	id.Write(data)
	for _, d := range l.dirs {
		id.Write([]byte(d))
	}
	linker, err := b.tool("link")
	if err != nil {
		return err
	}
	args := []string{"-importcfg", filepath.Join(b.tmp, importcfgName), "-buildid", hex.EncodeToString(id.Sum(nil)), "-o", to}
	args = append(args, withoutSymbols...)
	if pie {
		args = append(args, "-buildmode=pie")
	}
	if len(godebug) > 0 {
		args = append(args, "-X=runtime.godebugDefault="+string(godebug))
	}
	if cc := envValue(c, "CC"); cc != "" {
		args = append(args, "-extld", cc)
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	env := slices.DeleteFunc(b.stepEnv(false), func(kv string) bool { return strings.HasPrefix(kv, "GOROOT=") })
	if c != nil {
		env = append(withCgo(env, c), "PATH="+envValue(c, "PATH"))
	}
	// The linker writes the toolchain's directory, as GOROOT names it, into every
	// program, which then drags the toolchain along wherever Nix installs it.
	_, err = b.command(b.tmp, append(env, "GOROOT="), linker, append(args, mainArchive)...)
	return err
}

// godebugStep writes what the link steps are told with --godebug. To ask the go
// command takes a third of the time of linking a small program, and the answer
// changes with go.mod alone.
func (b *moduleBuild) godebugStep() error {
	v, err := b.defaultGodebug()
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(b.out, godebugFile), []byte(v), 0o644)
}

const godebugFile = "godebug"

// defaultGodebug is the GODEBUG setting "go build" gives the project's
// programs, which follows from the go line of its go.mod.
func (b *moduleBuild) defaultGodebug() (string, error) {
	data, err := os.ReadFile(b.goMod)
	if err != nil {
		return "", err
	}
	full, err := modfile.ParseLax("go.mod", data, nil)
	if err != nil {
		return "", err
	}
	// Go keeps an old behaviour only for programs of an older Go.
	settings := slices.ContainsFunc(strings.Split(string(data), "\n"), func(l string) bool {
		return strings.HasPrefix(strings.TrimSpace(l), "godebug")
	})
	if full.Go != nil && !settings && version.Lang("go"+full.Go.Version) == version.Lang(runtime.Version()) {
		return "", nil
	}
	mod := "module kelpprogram\n"
	if full.Go != nil {
		mod += "go " + full.Go.Version + "\n"
	}
	for _, l := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "godebug ") {
			mod += strings.TrimSpace(l) + "\n"
		}
	}
	dir := filepath.Join(b.tmp, "godebug")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	for name, text := range map[string]string{"go.mod": mod, "main.go": "package main\n\nfunc main() {}\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			return "", err
		}
	}
	out, err := b.goCommand(dir, b.stepEnv(false), "list", "-f", "{{.DefaultGODEBUG}}", ".")
	return strings.TrimSpace(string(out)), err
}
