package driver

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"kelp/internal/diag"
	"kelp/internal/goimport"
	"kelp/internal/syntax"
)

// What the go-packages step finds wrong it writes down, and goes on. The check
// step reports it among the errors of the modules; every other step gets the Go
// packages from the go-checked step, which fails when something is wrong.
//
// Nix keeps the output of a step that succeeded, so only what follows from the
// project may be written down. Whatever else goes wrong fails the step.

const (
	// goErrorsFile has all of it, for the go-checked step.
	goErrorsFile = "errors.jsonl"
	// goBuildFile has the packages that the importer finds nothing wrong with, and
	// that do not compile: it does not look into functions.
	goBuildFile = "build.json"
	// factsErrorsFile has what is wrong in kelp.facts.
	factsErrorsFile = "facts.jsonl"
)

// goFailure is a Go package that a module can import, and why it cannot be
// compiled.
type goFailure struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

// machineFault finds what the go command and the tools it starts say when the
// machine is at fault or they are themselves, whatever package it is about.
var machineFault = regexp.MustCompile(`(?i)no space left on device|disk quota exceeded|cannot allocate memory|out of memory|too many open files|input/output error|resource temporarily unavailable|read-only file system|permission denied|operation not permitted|text file busy|stale file handle|signal: (?:killed|segmentation|abort|bus|illegal|terminated|interrupt|trace|hangup)|terminated (?:by|with) signal|fork/exec |internal compiler error|(?m:^panic: |^fatal error: (?:runtime|unexpected|all goroutines|fault|stack))`)

// These are messages of the go command about the project as a whole.
var projectFault = regexp.MustCompile(`errors parsing go\.mod|inconsistent vendoring|updates to go\.mod needed|missing go\.sum entry|go\.mod (?:file )?requires go|errors parsing .*modules\.txt`)

// compilerSaid finds a message about a place in a source file, and the ones of
// linkers and of pkg-config about a C library that is not there.
var compilerSaid = regexp.MustCompile(`(?m)^\S+\.(?:go|c|h|cc|cpp|cxx|hh|hpp|m|s|S|f|swig)\b\S*:\d+|^# pkg-config |^ld: |\bld: cannot find -l|library not found for -l|library '\S+' not found|undefined reference to|Undefined symbols`)

// listErrors is what "go list -e" says of packages, and those that it lists.
func listErrors(out []byte) ([]goPackage, error) {
	var ps []goPackage
	for dec := json.NewDecoder(bytes.NewReader(out)); ; {
		var p goPackage
		if err := dec.Decode(&p); err == io.EOF {
			return ps, nil
		} else if err != nil {
			return nil, err
		}
		if p.Error != nil && machineFault.MatchString(p.Error.Err) {
			return nil, errors.New("go list: " + p.ImportPath + ": " + p.Error.Err)
		}
		ps = append(ps, p)
	}
}

// goErrors are what the go-packages step has found wrong.
type goErrors struct {
	diags []diag.Diagnostic
	build []goFailure
}

func (e *goErrors) add(message string) {
	first, rest, _ := strings.Cut(strings.TrimSpace(message), "\n")
	d := diag.Errorf(goimport.CodePackageErrors, diag.Span{}, "%s", first)
	if rest != "" {
		d = d.WithNote("%s", rest)
	}
	if strings.Contains(message, "no required module provides") || strings.Contains(message, "cannot find module") {
		d = d.WithNote("run \"nix run .#deps\", which completes go.mod")
	}
	e.diags = append(e.diags, d)
}

// addPackages adds the errors of packages, and to build those of roots that the
// importer has none for.
func (e *goErrors) addPackages(ps []goPackage, roots []string, imported map[string]error) {
	of := map[string]*goPackage{}
	for i := range ps {
		p := &ps[i]
		of[p.ImportPath] = p
		if p.Error != nil {
			e.add("Go package " + p.ImportPath + ": " + goMessage(p))
		}
	}
	for _, root := range roots {
		if p := of[root]; p != nil && imported[root] == nil {
			for _, dep := range append([]string{root}, p.Deps...) {
				if d := of[dep]; d != nil && d.Error != nil {
					message := goMessage(d)
					if dep != root {
						message = "dependency " + dep + ": " + message
					}
					e.build = append(e.build, goFailure{root, message})
					break
				}
			}
		}
	}
}

// goMessage is an error of a package without the line that names it.
func goMessage(p *goPackage) string {
	return strings.TrimSpace(strings.TrimPrefix(p.Error.Err, "# "+p.ImportPath+"\n"))
}

func (e *goErrors) write(dir string, facts []diag.Diagnostic) error {
	put := func(name string, ds []diag.Diagnostic) error {
		if len(ds) == 0 {
			return nil
		}
		var lines bytes.Buffer
		if err := diag.WriteJSON(&lines, ds); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, name), lines.Bytes(), 0o644)
	}
	err := errors.Join(put(factsErrorsFile, facts), put(goErrorsFile, append(e.diags, facts...)))
	if err == nil && len(e.build) > 0 {
		var data []byte
		if data, err = json.Marshal(e.build); err == nil {
			err = os.WriteFile(filepath.Join(dir, goBuildFile), data, 0o644)
		}
	}
	return err
}

func readGoErrors(goPackages, name string) ([]diag.Diagnostic, error) {
	f, err := os.Open(filepath.Join(goPackages, name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	defer f.Close()
	return diag.ReadJSON(f)
}

// readGoFailures reads goBuildFile, by package.
func readGoFailures(goPackages string) (map[string]string, error) {
	data, err := os.ReadFile(filepath.Join(goPackages, goBuildFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	var list []goFailure
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, f := range list {
		out[f.Path] = f.Message
	}
	return out, nil
}

// goCheckedStep gives the Go packages on when nothing is wrong with them.
func (b *moduleBuild) goCheckedStep() error {
	ds, err := readGoErrors(b.goPackages, goErrorsFile)
	if err != nil {
		return err
	}
	if len(ds) > 0 {
		return &moduleFailed{diags: ds, source: func(file string) []byte {
			data, _ := os.ReadFile(filepath.Join(b.project, filepath.FromSlash(file)))
			return data
		}}
	}
	return errors.Join(os.Remove(b.out), os.Symlink(b.goPackages, b.out))
}

// reportGoFailures reports, where a module imports it, a Go package that does not
// compile though its declarations are right.
func (s *session) reportGoFailures() {
	for _, name := range s.g.order {
		for _, im := range s.g.mods[name].imports {
			message, wrong := s.goFailures[im.Path]
			if im.Kind != syntax.ImportGo || !wrong {
				continue
			}
			first, rest, _ := strings.Cut(message, "\n")
			d := diag.Errorf(goimport.CodePackageErrors, im.PathSpan, "Go package %q does not compile: %s", im.Path, first)
			if rest != "" {
				d = d.WithNote("%s", rest)
			}
			s.diags.Add(d)
		}
	}
}
