package driver

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"golang.org/x/mod/modfile"

	"kelp/internal/diag"
)

// stdPrefix starts the span file name of every standard-library file
// (doc/architecture.md, "Spans and file names").
const stdPrefix = "$std/"

// libPrefix starts the span file name of every wrapper-library file.
const libPrefix = "$lib/"

// project is a project root with its go.mod and output directory.
type project struct {
	root string // absolute directory holding go.mod
	// files are the modules, where they do not lie below root.
	files   sourceFiles
	modPath string // the module path declared by go.mod
	goMod   []byte
	// localReplace is set when go.mod replaces a module with a local
	// directory, whose contents the cache cannot track.
	localReplace bool
	out          string                  // absolute output directory, inside root
	outRel       string                  // out relative to root, slash-separated
	std          fs.FS                   // standard library source root, holding Std/...
	lib          fs.FS                   // wrapper library source root, holding Lib/...
	packages     map[string]*kelpPackage // by module
	library      string                  // the directory a library is written to, or ""

	dirMu   sync.Mutex
	dirList map[string][]string // directory -> entry names, for exact-case lookups
}

// findProject locates the project of dir: the nearest ancestor (or dir
// itself) holding go.mod.
func findProject(dir, out string, std fs.FS) (*project, *diag.Diagnostic) {
	for d := dir; ; {
		if st, err := os.Stat(filepath.Join(d, "go.mod")); err == nil && !st.IsDir() {
			return openProject(d, out, std)
		}
		parent := filepath.Dir(d)
		if parent == d {
			e := diag.Errorf(CodeNoProject, diag.Span{}, "no go.mod found in %s or any parent directory; a Kelp project is a Go module (create one with \"go mod init <module path>\")", filepath.Base(dir))
			return nil, &e
		}
		d = parent
	}
}

func openProject(root, out string, std fs.FS) (*project, *diag.Diagnostic) {
	p := &project{root: root, std: std, dirList: map[string][]string{}}
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		e := diag.Errorf(CodeNoProject, diag.Span{File: "go.mod"}, "cannot read go.mod: %v", err)
		return nil, &e
	}
	p.goMod = data
	f, err := modfile.ParseLax("go.mod", data, nil)
	if err != nil || f.Module == nil || f.Module.Mod.Path == "" {
		msg := "go.mod declares no module path"
		if err != nil {
			msg = "cannot parse go.mod: " + err.Error()
		}
		e := diag.Errorf(CodeNoProject, diag.Span{File: "go.mod"}, "%s", msg)
		return nil, &e
	}
	p.modPath = f.Module.Mod.Path
	p.localReplace = replacesByDirectory(data)
	if out == "" {
		out = filepath.Join(root, "_kelp")
	}
	rel, err := filepath.Rel(root, out)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		e := diag.Errorf(CodeOutsideProject, diag.Span{}, "output directory %s must be inside the project directory %s, because the generated packages belong to the project's Go module", out, root)
		return nil, &e
	}
	p.out = out
	p.outRel = filepath.ToSlash(rel)
	return p, nil
}

// replacesByDirectory reports whether a go.mod replaces a module by a directory.
// ParseLax passes over replace lines: it is for the go.mod of a dependency. A
// go.mod that only it can read may have one.
func replacesByDirectory(goMod []byte) bool {
	f, err := modfile.Parse("go.mod", goMod, nil)
	return err != nil || slices.ContainsFunc(f.Replace, func(r *modfile.Replace) bool { return modfile.IsDirectoryPath(r.New.Path) })
}

// genImportPath is the Go import path of <out>/gen.
func (p *project) genImportPath() string { return p.modPath + "/" + p.outRel + "/gen" }

// projectFromGen is the project root relative to <out>/gen.
func (p *project) projectFromGen() string {
	n := strings.Count(p.outRel, "/") + 2
	return strings.TrimSuffix(strings.Repeat("../", n), "/")
}

// source is one module's file.
type source struct {
	module string // "Users.Store"
	file   string // span name: "Users/Store.kelp" or "$std/Std/Prelude.kelp"
	std    bool
	lib    bool         // a wrapper library shipped with the compiler
	pkg    *kelpPackage // the package it is from; nil for the project's own
	src    []byte
}

// isModuleComponent reports whether s is an upper-case identifier, the
// form of every component of a module path (SPEC.md section 2).
func isModuleComponent(s string) bool {
	if s == "" || s[0] < 'A' || s[0] > 'Z' {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_') {
			return false
		}
	}
	return true
}

// moduleOfFile returns the module name of a project file given by its
// slash-separated path relative to the project root, or an explanation of
// why the path is not a module name.
func moduleOfFile(rel string) (string, string) {
	if !strings.HasSuffix(rel, ".kelp") {
		return "", "a Kelp source file must have the .kelp extension"
	}
	parts := strings.Split(strings.TrimSuffix(rel, ".kelp"), "/")
	for _, c := range parts {
		if !isModuleComponent(c) {
			return "", "every directory and file name on a module's path must be an upper-case identifier ([A-Z][A-Za-z0-9_]*), but " + quote(c) + " is not"
		}
	}
	if strings.EqualFold(parts[0], "rt") {
		return "", "its generated package would share the directory gen/rt with the runtime on case-insensitive file systems; rename the top-level directory or file"
	}
	if parts[0] == "Std" {
		return "", "Std.* modules always come from the standard library; a project cannot define modules under Std/"
	}
	if parts[0] == "Lib" && len(parts) > 1 {
		return "", "Lib.* modules are the wrapper libraries shipped with the compiler; a project cannot define modules under Lib/"
	}
	return strings.Join(parts, "."), ""
}

func quote(s string) string { return "\"" + s + "\"" }

// isStdModule reports whether a module path belongs to the embedded
// standard library.
func isStdModule(m string) bool { return m == "Std" || strings.HasPrefix(m, "Std.") }

// isLibModule reports whether a module path belongs to the wrapper
// libraries. A project module may be called "Lib"; only Lib.* is reserved.
func isLibModule(m string) bool { return strings.HasPrefix(m, "Lib.") }

// isInternalModule reports whether m is shared by the wrapper libraries and not
// theirs to offer: only they import it, and it may show Go types.
func isInternalModule(m string) bool { return strings.HasPrefix(m, "Lib.Internal.") }

// isShipped reports whether a module ships with the compiler.
func isShipped(m string) bool { return isStdModule(m) || isLibModule(m) }

// validModulePath reports whether every component of a dotted module path
// is an upper-case identifier.
func validModulePath(m string) bool {
	for _, c := range strings.Split(m, ".") {
		if !isModuleComponent(c) {
			return false
		}
	}
	return true
}

// resolve finds the file of a module: "Std.*" in the standard library,
// "Lib.*" in the wrapper libraries, anything else under the project root. found is false when no such file
// exists (with exactly this spelling: case-insensitive file systems must
// not make "Users.store" open Users/Store.kelp).
func (p *project) resolve(module string) (s *source, found bool, err error) {
	if !validModulePath(module) {
		return nil, false, nil
	}
	rel := strings.ReplaceAll(module, ".", "/") + ".kelp"
	if isStdModule(module) {
		data, err := fs.ReadFile(p.std, rel)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		return &source{module: module, file: stdPrefix + rel, std: true, src: data}, true, nil
	}
	if isLibModule(module) {
		if p.lib == nil {
			return nil, false, nil
		}
		data, err := fs.ReadFile(p.lib, rel)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		return &source{module: module, file: libPrefix + rel, lib: true, src: data}, true, nil
	}
	if pkg := p.packages[module]; pkg != nil {
		data, err := os.ReadFile(filepath.Join(pkg.root, filepath.FromSlash(rel)))
		if err != nil {
			return nil, false, err
		}
		return &source{module: module, file: pkg.spanFile(module), pkg: pkg, src: data}, true, nil
	}
	if !p.existsExact(rel) {
		return nil, false, nil
	}
	data, err := p.read(rel)
	if err != nil {
		return nil, false, err
	}
	return &source{module: module, file: rel, src: data}, true, nil
}

// read returns the text of a file by its slash-separated path.
func (p *project) read(rel string) ([]byte, error) {
	if data, ok := p.files[rel]; ok {
		return data, nil
	}
	return os.ReadFile(filepath.Join(p.root, filepath.FromSlash(rel)))
}

// existsExact reports whether the slash-separated path rel names a regular
// file under the root with exactly this spelling.
func (p *project) existsExact(rel string) bool {
	if p.files != nil {
		_, ok := p.files[rel]
		return ok
	}
	dir := p.root
	parts := strings.Split(rel, "/")
	for i, name := range parts {
		if !slices.Contains(p.list(dir), name) {
			return false
		}
		dir = filepath.Join(dir, name)
		if i == len(parts)-1 {
			st, err := os.Stat(dir)
			return err == nil && st.Mode().IsRegular()
		}
	}
	return false
}

func (p *project) list(dir string) []string {
	p.dirMu.Lock()
	defer p.dirMu.Unlock()
	if names, ok := p.dirList[dir]; ok {
		return names
	}
	ents, _ := os.ReadDir(dir)
	names := make([]string, len(ents))
	for i, e := range ents {
		names[i] = e.Name()
	}
	p.dirList[dir] = names
	return names
}

// rootFiles turns command-line paths into the root modules of a command.
// A file names one module; a directory names every .kelp file below it,
// skipping directories Go also skips (names starting with "." or "_",
// testdata, vendor) and nested Go modules. Of a project given as files all are.
func (p *project) rootFiles(dir string, args []string) ([]*source, []diag.Diagnostic) {
	var srcs []*source
	var ds []diag.Diagnostic
	seen := map[string]bool{}
	addFile := func(rel string, explicit bool) {
		if seen[rel] {
			return
		}
		seen[rel] = true
		module, why := moduleOfFile(rel)
		if why == "" && !p.existsExact(rel) {
			why = "the path does not match the spelling of the file on disk"
		}
		if why != "" {
			if !explicit && !strings.HasSuffix(rel, ".kelp") {
				return
			}
			ds = append(ds, diag.Errorf(CodeBadModuleName, diag.Span{File: rel}, "%s is not a valid module path: %s", rel, why))
			return
		}
		data, err := p.read(rel)
		if err != nil {
			ds = append(ds, diag.Errorf(CodeFileNotFound, diag.Span{File: rel}, "cannot read %s: %v", rel, err))
			return
		}
		srcs = append(srcs, &source{module: module, file: rel, src: data})
	}
	if p.files != nil {
		for _, rel := range p.files.roots() {
			addFile(rel, false)
		}
		return srcs, ds
	}
	add := func(abs string, explicit bool) {
		rel, err := filepath.Rel(p.root, abs)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			ds = append(ds, diag.Errorf(CodeOutsideProject, diag.Span{}, "%s is outside the project directory %s (the nearest directory holding go.mod)", abs, p.root))
			return
		}
		addFile(filepath.ToSlash(rel), explicit)
	}
	for _, a := range args {
		abs := absIn(dir, a)
		st, err := os.Stat(abs)
		if err != nil {
			ds = append(ds, diag.Errorf(CodeFileNotFound, diag.Span{}, "%s: no such file or directory", a))
			continue
		}
		if !st.IsDir() {
			add(abs, true)
			continue
		}
		var files []string
		_ = filepath.WalkDir(abs, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if path != abs && skipDir(path, d.Name()) {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasSuffix(d.Name(), ".kelp") {
				files = append(files, path)
			}
			return nil
		})
		slices.Sort(files)
		for _, f := range files {
			add(f, false)
		}
	}
	return srcs, ds
}

// named gives the modules of these names as roots.
func (p *project) named(modules []string) ([]*source, []diag.Diagnostic) {
	var srcs []*source
	var ds []diag.Diagnostic
	for _, m := range modules {
		src, found, err := p.resolve(m)
		if err != nil || !found {
			ds = append(ds, diag.Errorf(CodeFileNotFound, diag.Span{}, "there is no module %s: %v", m, err))
			continue
		}
		srcs = append(srcs, src)
	}
	return srcs, ds
}

func skipDir(path, name string) bool {
	if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || name == "testdata" || name == "vendor" {
		return true
	}
	_, err := os.Stat(filepath.Join(path, "go.mod"))
	return err == nil
}

// absIn resolves p against dir unless it is absolute.
func absIn(dir, p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(dir, p)
}

// defaultBinaryName is the main module's last path component, lower-cased.
func defaultBinaryName(module string) string {
	return strings.ToLower(module[strings.LastIndex(module, ".")+1:])
}
