package driver

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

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
// archives of go-std and go-packages therefore hold.
var pie = runtime.GOOS == "darwin"

// stepEnv is the go command's environment inside a build step.
func (b *moduleBuild) stepEnv(cgo bool) []string {
	var env []string
	if cgo {
		env = withC(os.Environ())
	} else {
		env = cleanGoEnv(os.Environ())
	}
	env = slices.DeleteFunc(env, func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		return k == "HOME" || k == "GOCACHE" || k == "GOPROXY"
	})
	return append(env, "HOME="+b.tmp, "GOPROXY=off")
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
		env = withC(os.Environ())
	}
	env = slices.DeleteFunc(env, func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		return k == "HOME" || k == "GOCACHE" || k == "GOPROXY" || k == "GOPATH" || k == "GOMODCACHE"
	})
	return append(env, "HOME="+b.tmp, "GOPROXY=off")
}

// withC is the go command's environment for packages that use cgo: the C
// compiler and libraries of a Nix build arrive in NIX_* variables.
func withC(environ []string) []string {
	env := slices.DeleteFunc(cleanGoEnv(environ), func(kv string) bool { return strings.HasPrefix(kv, "CGO_ENABLED=") })
	for _, kv := range environ {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "NIX_") || strings.HasPrefix(k, "CGO_") && k != "CGO_ENABLED" || strings.HasPrefix(k, "PKG_CONFIG") ||
			slices.Contains([]string{"CC", "CXX", "AR", "SDKROOT", "DEVELOPER_DIR", "MACOSX_DEPLOYMENT_TARGET"}, k) {
			env = append(env, kv)
		}
	}
	return append(env, "CGO_ENABLED=1")
}

func (b *moduleBuild) goCommand(dir string, env []string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(b.ctx, "go", args...)
	cmd.Dir, cmd.Env = dir, append(env, "PWD="+dir)
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	if err := cmd.Run(); err != nil {
		what := args[0]
		if len(args) > 1 && args[0] == "tool" {
			what += " " + args[1]
		}
		return nil, fmt.Errorf("go %s: %v\n%s%s", what, err, errs.String(), out.String())
	}
	return out.Bytes(), nil
}

// goPackage is what "go list -export" says of a package.
type goPackage struct {
	ImportPath string
	Export     string
	Standard   bool
	CgoFiles   []string
}

// exportPackages compiles packages and all they import, and lists them.
func (b *moduleBuild) exportPackages(dir string, env []string, patterns ...string) ([]goPackage, error) {
	args := append([]string{"list", "-export", "-deps", "-trimpath", "-buildvcs=false", "-json=ImportPath,Export,Standard,CgoFiles", "--"}, patterns...)
	out, err := b.goCommand(dir, env, args...)
	if err != nil {
		return nil, err
	}
	var ps []goPackage
	for dec := json.NewDecoder(bytes.NewReader(out)); ; {
		var p goPackage
		if err := dec.Decode(&p); err == io.EOF {
			return ps, nil
		} else if err != nil {
			return nil, err
		}
		ps = append(ps, p)
	}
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

func (b *moduleBuild) goStd() error {
	ps, err := b.exportPackages(b.tmp, b.stepEnv(false), "std")
	if err != nil {
		return err
	}
	return b.installPackages(ps)
}

// goPackagesStep compiles the Go packages a program imports that are not in
// go-std, and asks the importer everything the checker may ask about them, so
// that its cache answers in every module's step.
func (b *moduleBuild) goPackagesStep() error {
	needs := func(p goPackage) bool { return !p.Standard && len(p.CgoFiles) > 0 }
	list, err := b.goCommand(b.project, b.stepEnv(true), append([]string{"list", "-e", "-deps", "-json=ImportPath,Standard,CgoFiles", "--"}, b.args...)...)
	if err != nil {
		return err
	}
	cgo, foreign := false, false
	for dec := json.NewDecoder(bytes.NewReader(list)); dec.More(); {
		var p goPackage
		if err := dec.Decode(&p); err != nil {
			return err
		}
		cgo, foreign = cgo || needs(p), foreign || !p.Standard
	}
	var own []goPackage
	if foreign {
		ps, err := b.exportPackages(b.project, b.stepEnv(cgo), b.args...)
		if err != nil {
			return err
		}
		for _, p := range ps {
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
		if err := os.WriteFile(filepath.Join(b.out, cgoMark), nil, 0o644); err != nil {
			return err
		}
	}
	imp := goimport.New(goimport.Config{Dir: b.project, Env: b.importerEnv(cgo), CacheDir: filepath.Join(b.out, goImportDir), CacheCgo: true})
	errs := imp.Load(b.args)
	for _, p := range b.args {
		if errs[p] != nil {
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
	return nil
}

func (b *moduleBuild) runtimeStep() error {
	cfg, err := readImportcfg(filepath.Join(b.std, importcfgName))
	if err != nil {
		return err
	}
	var files []emit.File
	for _, f := range emit.Runtime() {
		files = append(files, f)
	}
	if err := writeImportcfg(filepath.Join(b.out, importcfgName), cfg); err != nil {
		return err
	}
	return b.compileFiles(core.RuntimePath(moduleGen), files, cfg, filepath.Join(b.out, archiveName))
}

// importcfg maps the import paths a module's Go code may use to archives:
// the standard library, the runtime, the Go packages of the program, and the
// api packages of arts.
func (b *moduleBuild) importcfg(arts []*artifact) (map[string]string, error) {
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
	for _, a := range arts {
		if err := add(a.GoPackages); err != nil {
			return nil, err
		}
		if a.dir != "" {
			cfg[core.PackagePath(moduleGen, a.Module)] = filepath.Join(a.dir, archiveName)
		}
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
func (b *moduleBuild) compileGo(pkg, name string, src []byte, cfg map[string]string) error {
	if err := os.WriteFile(filepath.Join(b.out, goFileName), src, 0o644); err != nil {
		return err
	}
	return b.compileFiles(pkg, []emit.File{{Path: name, Content: src}}, cfg, filepath.Join(b.out, archiveName))
}

// compileFiles compiles files, laid out as kelp build lays them out, so that
// a program reports the same positions.
func (b *moduleBuild) compileFiles(pkg string, files []emit.File, cfg map[string]string, to string) error {
	args := []string{"tool", "compile", "-p", pkg, "-trimpath", b.tmp + "=>" + buildRoot, "-importcfg", filepath.Join(b.tmp, importcfgName), "-pack", "-o", to}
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
		args = append(args, name)
	}
	if _, err := b.goCommand(b.tmp, b.stepEnv(false), args...); err != nil {
		return &moduleFailed{internal: true, source: func(string) []byte { return nil }, diags: []diag.Diagnostic{
			diag.Errorf(CodeGoBuild, diag.Span{}, "Go's compiler rejected the code generated for %s: %v", pkg, err).
				WithNote("this is a bug in the compiler, not in your program; please report it with this message")}}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Programs

// readImpls reads the list of the program's implementation directories.
func (b *moduleBuild) readImpls() (impls []*implFile, dirs, apis []string, err error) {
	list, err := os.ReadFile(b.impls)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, dir := range strings.Fields(string(list)) {
		data, err := os.ReadFile(filepath.Join(dir, implName))
		if err != nil {
			return nil, nil, nil, err
		}
		var f implFile
		if err := json.Unmarshal(data, &f); err != nil {
			return nil, nil, nil, err
		}
		impls, dirs, apis = append(impls, &f), append(dirs, dir), append(apis, f.API)
	}
	return impls, dirs, apis, nil
}

func (b *moduleBuild) linkStep() error {
	f, err := emit.Main(b.main, emit.Options{GenImportPath: moduleGen, ProjectFromGen: "../.."})
	if err != nil {
		return err
	}
	f.Path = relocate(f.Path, "main/", entryDir)
	return b.linkProgram(f, filepath.Join(b.out, "bin", b.name))
}

const (
	testsBinary = "tests"
	testsFile   = "tests.json"
)

// linkTestsStep links the tests of one module, with a list of them.
func (b *moduleBuild) linkTestsStep() error {
	impls, _, _, err := b.readImpls()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(impls, func(f *implFile) bool { return f.Module == b.main })
	if i < 0 {
		return fmt.Errorf("no implementation of module %s", b.main)
	}
	for _, name := range b.expect {
		if !slices.ContainsFunc(impls[i].Tests, func(t testInfo) bool { return t.Pure && t.Name == name }) {
			return fmt.Errorf("module %s has no pure test %s, though the scan of its source found one", b.main, name)
		}
	}
	list, err := json.MarshalIndent(impls[i], "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(b.out, testsFile), list, 0o644); err != nil {
		return err
	}
	groups := ""
	if len(impls[i].Tests) > 0 {
		groups = ", tests." + implPrefix + testsVar
	}
	src := "// Code generated by kelp. DO NOT EDIT.\n\npackage main\n\nimport (\n"
	if groups != "" {
		src += "\ttests " + strconv.Quote(implPath(b.main)) + "\n"
	}
	src += "\trt " + strconv.Quote(core.RuntimePath(moduleGen)) + "\n)\n\nfunc main() { rt.RunTests(\"../..\"" + groups + ") }\n"
	return b.linkProgram(emit.File{Path: testDir + "/main.go", Content: []byte(src)}, filepath.Join(b.out, testsBinary))
}

// runTestsStep runs the tests named by the arguments, or with --except all
// others, as "kelp test" does, and writes their results to the output.
func (b *moduleBuild) runTestsStep() error {
	data, err := os.ReadFile(filepath.Join(b.tests, testsFile))
	if err != nil {
		return err
	}
	var list implFile
	if err := json.Unmarshal(data, &list); err != nil {
		return err
	}
	var todo [][2]string
	for _, t := range list.Tests {
		if slices.Contains(b.args, t.Name) != b.except {
			todo = append(todo, [2]string{list.Module, t.Name})
		}
	}
	s, err := newSession(b.ctx, b.opt, modeTest)
	if err != nil {
		return err
	}
	s.opt.Timeout, s.opt.Seed = b.timeout, b.seed
	s.dir = b.tmp
	s.units = map[string]*unit{list.Module: {module: &module{source: &source{module: list.Module, file: core.PackageDir(list.Module) + ".kelp"}}}}
	// The driver keeps its files next to the binary.
	bin := filepath.Join(b.tmp, testsBinary)
	if err := os.Symlink(filepath.Join(b.tests, testsBinary), bin); err != nil {
		return err
	}
	done := map[[2]string]TestResult{}
	if err := s.runTests(bin, todo, done, &testCache{}); err != nil {
		return err
	}
	var results []TestResult
	failed := false
	var lines bytes.Buffer
	for _, t := range todo {
		r, ok := done[t]
		if !ok {
			continue
		}
		results = append(results, r)
		failed = failed || r.Status != "pass"
		line, err := json.Marshal(r)
		if err != nil {
			return err
		}
		lines.Write(append(line, '\n'))
	}
	if err := os.WriteFile(filepath.Join(b.out, "results.jsonl"), lines.Bytes(), 0o644); err != nil {
		return err
	}
	writeTestResults(b.opt.Stderr, results)
	if ds := s.diags.Sorted(); failed || len(ds) > 0 {
		return &moduleFailed{diags: ds, source: func(string) []byte { return nil }}
	}
	return nil
}

// linkProgram compiles package main and links it with every implementation.
func (b *moduleBuild) linkProgram(mainFile emit.File, to string) error {
	impls, dirs, apiDirs, err := b.readImpls()
	if err != nil {
		return err
	}
	arts, err := closure(apiDirs)
	if err != nil {
		return err
	}
	cfg, err := b.importcfg(arts)
	if err != nil {
		return err
	}
	// Nothing in the program imports the implementations, so main does.
	var load strings.Builder
	load.WriteString("package main\n\nimport (\n")
	for i, f := range impls {
		cfg[implPath(f.Module)] = filepath.Join(dirs[i], archiveName)
		load.WriteString("\t_ " + strconv.Quote(implPath(f.Module)) + "\n")
	}
	load.WriteString(")\n")
	files := []emit.File{mainFile, {Path: filepath.ToSlash(filepath.Dir(mainFile.Path)) + "/modules.go", Content: []byte(load.String())}}
	mainArchive := filepath.Join(b.tmp, "main.a")
	if err := b.compileFiles("main", files, cfg, mainArchive); err != nil {
		return err
	}
	cgo := false
	if b.goPackages != "" {
		_, err := os.Stat(filepath.Join(b.goPackages, cgoMark))
		cgo = err == nil
	}
	godebug, err := b.defaultGodebug()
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
	for _, d := range dirs {
		id.Write([]byte(d))
	}
	args := []string{"tool", "link", "-importcfg", filepath.Join(b.tmp, importcfgName), "-buildid", hex.EncodeToString(id.Sum(nil)), "-o", to}
	if pie {
		args = append(args, "-buildmode=pie")
	}
	if godebug != "" {
		args = append(args, "-X=runtime.godebugDefault="+godebug)
	}
	if cgo {
		if cc := os.Getenv("CC"); cc != "" {
			args = append(args, "-extld", cc)
		}
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	_, err = b.goCommand(b.tmp, b.stepEnv(cgo), append(args, mainArchive)...)
	return err
}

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
