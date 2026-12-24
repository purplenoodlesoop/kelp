package driver

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"

	"kelp/internal/core"
	"kelp/internal/diag"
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
	if err := files.write(dir); err != nil {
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
	opt.Dir, opt.NoCache = dir, true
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
	opt := *b.opt
	opt.Dir = b.project
	s, err := newSession(b.ctx, &opt, modeCheck)
	if err != nil {
		return err
	}
	s.modules = files
	if b.goPackages != "" {
		s.goEnv = b.moduleGoEnv(b.goPackages)
		s.goImportCache = filepath.Join(b.goPackages, goImportDir)
		if s.factsErrors, err = readFactsErrors(b.goPackages); err != nil {
			return err
		}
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

// docStep writes the documentation of every module of the project and of those
// that the compiler ships: <Module>.txt to read, and <Module>.jsonl.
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
			return &moduleFailed{diags: ds, source: sourceLoader(opt)}
		}
		if err := write(name, func(asJSON bool, to *bytes.Buffer) { writeDoc(to, items, asJSON) }); err != nil {
			return err
		}
	}
	uses, _, err := Trusted(b.ctx, opt, "")
	if err != nil {
		return err
	}
	return write("trusted", func(asJSON bool, to *bytes.Buffer) { writeTrusted(to, uses, asJSON) })
}

// benchStep builds the benchmarks of a module as a release build, which is what
// a program is measured as.
func (b *moduleBuild) benchStep() error {
	opt, err := b.projectOptions()
	if err != nil {
		return err
	}
	opt.Release = true
	s, err := newSession(b.ctx, opt, modeBench)
	if err != nil {
		return err
	}
	if err := s.compile([]string{core.PackageDir(b.main) + ".kelp"}); err != nil {
		return err
	}
	var todo []selected
	if s.ok() {
		if todo = s.selectTests(); len(todo) == 0 {
			return fmt.Errorf("module %s has no benchmarks", b.main)
		}
		if _, err := s.goBuild(benchDir, "bench", filepath.Join(b.out, "bench")); err != nil {
			return err
		}
	}
	if ds := s.finish(); len(ds) > 0 {
		return &moduleFailed{diags: ds, internal: s.internal.Load(), source: s.source}
	}
	list := implFile{Module: b.main}
	for _, t := range todo {
		list.Tests = append(list.Tests, t.testInfo)
	}
	data, err := json.Marshal(list)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(b.out, benchFile), data, 0o644)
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
