package driver

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/iface"
)

// The steps of compile-module that take a project as a whole (nix/program.nix).

const (
	errorsFile = "errors.jsonl"
	benchFile  = "bench.json"
)

// projectOptions makes the project of the step in its temporary directory, for a
// session that writes next to the modules: those of --source, with what the go
// command needs of --project.
func (b *moduleBuild) projectOptions() (*Options, error) {
	files, err := readSources(b.sources)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(b.tmp, "project")
	if err := errors.Join(os.MkdirAll(dir, 0o755), files.write(dir)); err != nil {
		return nil, err
	}
	if b.project != "" {
		project, err := filepath.Abs(b.project)
		if err == nil {
			err = linkMissing(project, dir)
		}
		if err != nil {
			return nil, err
		}
	}
	opt := *b.opt
	opt.Dir = dir
	return &opt, nil
}

// linkMissing makes links in to for all that only from has.
func linkMissing(from, to string) error {
	have, err := os.ReadDir(from)
	if err != nil {
		return err
	}
	for _, e := range have {
		a, b := filepath.Join(from, e.Name()), filepath.Join(to, e.Name())
		st, err := os.Lstat(b)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			err = os.Symlink(a, b)
		case err == nil && st.IsDir() && e.IsDir():
			err = linkMissing(a, b)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// projectSession is a run that checks modules given as files and leaves nothing
// behind. What the go command needs lies in the directory --project.
func (b *moduleBuild) projectSession(files sourceFiles) (*session, error) {
	opt := *b.opt
	opt.Dir = b.project
	s, err := newSession(b.ctx, &opt, modeCheck)
	if err != nil {
		return nil, err
	}
	s.modules = files
	if b.goPackages != "" {
		s.goEnv = b.moduleGoEnv(b.goPackages)
		s.goImportCache = filepath.Join(b.goPackages, goImportDir)
		s.factsChecked = true
		if s.factsErrors, err = readGoErrors(b.goPackages, factsErrorsFile); err != nil {
			return nil, err
		}
		if s.goFailures, err = readGoFailures(b.goPackages); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// knownFile has the modules that the known step checked, by name.
const knownFile = "known.json"

// knownModule is what the check of others needs of a module that has no errors.
type knownModule struct {
	Interface   []byte `json:"interface"`
	Fingerprint string `json:"fingerprint"`
}

// knownStep checks modules that ship with the compiler, which are named by the
// arguments, once for all states of a project. What it finds out depends on the
// compiler and on the program's Go packages. Both are inputs of the check step
// too, so that takes it as it is.
func (b *moduleBuild) knownStep() error {
	s, err := b.projectSession(sourceFiles{})
	if err != nil {
		return err
	}
	s.only = b.args
	if err := s.compile(nil); err != nil {
		return err
	}
	known := map[string]knownModule{}
	for _, name := range b.args {
		if u := s.units[name]; u != nil && u.checked && !u.failed && !u.wrongBelow {
			data, err := iface.Marshal(u.ifc)
			if err != nil {
				return err
			}
			known[name] = knownModule{data, u.fingerprint}
		}
	}
	data, err := json.Marshal(known)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(b.out, knownFile), data, 0o644)
}

func (b *moduleBuild) readKnown() (map[string]knownModule, error) {
	if b.known == "" {
		return nil, nil
	}
	data, err := os.ReadFile(filepath.Join(b.known, knownFile))
	if err != nil {
		return nil, err
	}
	var known map[string]knownModule
	return known, json.Unmarshal(data, &known)
}

// checkStep finds the errors of all modules at once, as one run that sees the
// whole project: an effect that a function lacks can be missing on the way
// through several modules (check.Way).
func (b *moduleBuild) checkStep() error {
	// The step takes less than a second, a quarter of it for collecting garbage
	// that the end of the process frees anyway.
	defer debug.SetGCPercent(debug.SetGCPercent(400))
	files, err := readSources(b.sources)
	if err != nil {
		return err
	}
	s, err := b.projectSession(files)
	if err != nil {
		return err
	}
	if s.known, err = b.readKnown(); err != nil {
		return err
	}
	if err := s.compile([]string{"."}); err != nil {
		return err
	}
	ds := s.finish()
	noteUnknownToGit(ds)
	var lines bytes.Buffer
	if err := diag.WriteJSON(&lines, ds); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(b.out, errorsFile), lines.Bytes(), 0o644); err != nil {
		return err
	}
	if diag.HasErrors(ds) && !b.report {
		return &moduleFailed{diags: ds, internal: s.internal.Load(), source: s.source}
	}
	return nil
}

// noteUnknownToGit adds to the errors about modules that are not there what may be
// the reason under Nix.
func noteUnknownToGit(ds []diag.Diagnostic) {
	for i, d := range ds {
		if d.Code == CodeModuleNotFound && strings.HasSuffix(d.Message, " in the project") {
			ds[i] = d.WithNote("if the file exists, git does not know it, and Nix sees only what git knows: run \"git add\"")
		}
	}
}

// docStep writes the documentation of every module of the project, of its packages
// and of those that the compiler ships: <Module>.txt to read, and <Module>.jsonl.
func (b *moduleBuild) docStep() error {
	opt, err := b.projectOptions()
	if err != nil {
		return err
	}
	s, err := newSession(b.ctx, opt, modeCheck)
	if err != nil {
		return err
	}
	names, err := shippedModules(s.stdFS(), s.libFS())
	if err != nil {
		return err
	}
	err = fs.WalkDir(os.DirFS(opt.Dir), ".", func(path string, e fs.DirEntry, err error) error {
		if module, why := moduleOfFile(path); err == nil && !e.IsDir() && why == "" {
			names = append(names, module)
		}
		return err
	})
	if err != nil {
		return err
	}
	packages := &project{}
	s.openRoots(packages)
	names = append(names, slices.Sorted(maps.Keys(packages.packages))...)
	write := func(name string, print func(asJSON bool, to *bytes.Buffer)) error {
		var text, lines bytes.Buffer
		print(false, &text)
		print(true, &lines)
		return errors.Join(os.WriteFile(filepath.Join(b.out, name+".txt"), text.Bytes(), 0o644),
			os.WriteFile(filepath.Join(b.out, name+".jsonl"), lines.Bytes(), 0o644))
	}
	for _, name := range names {
		items, ds, err := Doc(b.ctx, opt, name)
		if err != nil {
			return err
		}
		if diag.HasErrors(ds) {
			return &moduleFailed{diags: ds, source: SourceLoader(opt)}
		}
		if err := write(name, func(asJSON bool, to *bytes.Buffer) { WriteDoc(to, items, asJSON) }); err != nil {
			return err
		}
	}
	uses, _, err := Trusted(b.ctx, opt, "")
	if err != nil {
		return err
	}
	return write("trusted", func(asJSON bool, to *bytes.Buffer) { WriteTrusted(to, uses, asJSON) })
}

// releaseStep builds a program through the optimizer, which takes all its modules
// at once.
func (b *moduleBuild) releaseStep() error {
	s, err := b.releaseSession(modeBuild, core.PackageDir(b.main)+".kelp")
	if err != nil {
		return err
	}
	if s.ok() {
		if err := s.goBuild(entryDir, filepath.Join(b.out, "bin", b.name)); err != nil {
			return err
		}
	}
	return b.finished(s)
}

// releaseSession compiles a file of the project, or all modules of ".", for a
// release build.
func (b *moduleBuild) releaseSession(m mode, root string) (*session, error) {
	opt, err := b.projectOptions()
	if err != nil {
		return nil, err
	}
	opt.Release = true
	s, err := newSession(b.ctx, opt, m)
	if err != nil {
		return nil, err
	}
	return s, s.compile([]string{root})
}

// finished ends a session, and is the error of one that found something wrong.
func (b *moduleBuild) finished(s *session) error {
	if ds := s.finish(); len(ds) > 0 {
		return &moduleFailed{diags: ds, internal: s.internal.Load(), source: s.source}
	}
	return nil
}

// libraryStep writes the Go package of a library, whose import path is --go-path,
// or --name in the project's own module. It is made and compiled in a copy of the
// project, where the Go packages that it uses are.
func (b *moduleBuild) libraryStep() error {
	goMod, err := os.ReadFile(filepath.Join(b.project, "go.mod"))
	if err != nil {
		return err
	}
	own := modfile.ModulePath(goMod)
	goPath := cmp.Or(b.goPath, own+"/"+b.name)
	inside, ok := strings.CutPrefix(goPath, own+"/")
	if !ok {
		inside = path.Base(goPath)
	}
	dir := filepath.Join(b.tmp, "project", filepath.FromSlash(inside))
	// Not a link to the project's, where nothing can be written.
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return err
	}
	opt, err := b.projectOptions()
	if err != nil {
		return err
	}
	lib, err := openLibrary(dir, own+"/"+inside, b.c)
	if err != nil {
		return err
	}
	opt.Release = b.release
	s, err := newSession(b.ctx, opt, modeBuild)
	if err != nil {
		return err
	}
	s.library = lib
	if err := s.compile([]string{core.PackageDir(b.main) + ".kelp"}); err != nil {
		return err
	}
	if s.ok() {
		if err := s.checkLibrary(); err != nil {
			return err
		}
	}
	if err := b.finished(s); err != nil {
		return err
	}
	if !ok {
		if err := moveLibrary(dir, own+"/"+inside, goPath); err != nil {
			return err
		}
	}
	return os.CopyFS(b.out, os.DirFS(dir))
}

// benchStep builds the benchmarks of a module as a release build, which is what a
// program is measured as, with a list of them.
func (b *moduleBuild) benchStep() error {
	s, err := b.releaseSession(modeBench, core.PackageDir(b.main)+".kelp")
	if err != nil {
		return err
	}
	list := s.implFiles()
	if s.ok() && len(list) == 0 {
		return fmt.Errorf("module %s has no benchmarks", b.main)
	}
	if err := b.releaseBinary(s, benchDir, "bench"); err != nil {
		return err
	}
	return writeJSON(filepath.Join(b.out, benchFile), list[0])
}

// releaseTestsStep builds the tests of a module, or of every module of the
// project, as one release build, with a list of them. Nix finds tests by the text
// of a module and may take another function for one, so there may be none.
func (b *moduleBuild) releaseTestsStep() error {
	root := "."
	if b.main != "" {
		root = core.PackageDir(b.main) + ".kelp"
	}
	s, err := b.releaseSession(modeTest, root)
	if err != nil {
		return err
	}
	list := s.implFiles()
	if len(list) > 0 {
		err = b.releaseBinary(s, testDir, testsBinary)
	} else {
		err = b.finished(s)
	}
	if err != nil {
		return err
	}
	return writeJSON(filepath.Join(b.out, testsFile), list)
}

// implFiles lists the tests or benchmarks by module.
func (s *session) implFiles() []implFile {
	list := []implFile{}
	for _, m := range s.testModules() {
		list = append(list, implFile{Module: m, Tests: s.runnable(s.units[m])})
	}
	return list
}

func (b *moduleBuild) releaseBinary(s *session, dir, binary string) error {
	if s.ok() {
		if err := s.goBuild(dir, filepath.Join(b.out, binary)); err != nil {
			return err
		}
	}
	return b.finished(s)
}

func writeJSON(name string, x any) error {
	data, err := json.Marshal(x)
	if err != nil {
		return err
	}
	return os.WriteFile(name, data, 0o644)
}

// runBenchStep runs benchmarks that benchStep built, in the directory that it
// is started in.
func (b *moduleBuild) runBenchStep() error {
	data, err := os.ReadFile(filepath.Join(b.tests, benchFile))
	if err != nil {
		return err
	}
	var list implFile
	if err := json.Unmarshal(data, &list); err != nil {
		return err
	}
	opt := *b.opt
	opt.BenchTime, opt.JSON = b.benchTime, b.json
	s, err := newSession(b.ctx, &opt, modeBench)
	if err != nil {
		return err
	}
	s.scratch = b.tmp
	var todo []selected
	for _, t := range list.Tests {
		if strings.Contains(list.Module+"."+t.Name, b.filter) {
			todo = append(todo, selected{list.Module, t})
		}
	}
	if len(todo) == 0 {
		return fmt.Errorf("no benchmark matches %q", b.filter)
	}
	results, err := s.runBenches(filepath.Join(b.tests, "bench"), todo)
	if err != nil {
		return err
	}
	writeBenches(&opt, results)
	ds := s.diags.Sorted()
	if len(ds) > 0 || slices.ContainsFunc(results, func(r BenchResult) bool { return r.Status != "pass" }) {
		return &moduleFailed{diags: ds, source: func(string) []byte { return nil }}
	}
	return nil
}
