package driver

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/mod/modfile"
	gomodule "golang.org/x/mod/module"

	"kelp/internal/diag"
)

// Kelp packages (SPEC.md section 17, "Projects"): other projects whose
// modules this one imports. Nix pins and fetches them; the driver is only told
// where they are.

// packagesEnv names the variable that lists the packages' directories, as PATH
// lists its. The project's development shell sets it.
const packagesEnv = "KELP_PACKAGES"

// pkgPrefix starts the span file name of every package file:
// "$pkg/<package>/<file>".
const pkgPrefix = "$pkg/"

// kelpPackage is a package. Its name is the module path of its go.mod.
type kelpPackage struct {
	name     string
	root     string
	modules  []string
	requires []gomodule.Version // the Go modules it uses directly
}

// openPackage reads the package in dir.
func openPackage(dir string) (*kelpPackage, error) {
	data, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		return nil, err
	}
	p := &kelpPackage{root: dir}
	if p.name, p.requires, err = packageGoMod(data); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Join(dir, "go.mod"), err)
	}
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != dir && skipDir(path, d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if module, why := moduleOfFile(filepath.ToSlash(rel)); why == "" {
			p.modules = append(p.modules, module)
		}
		return nil
	})
	return p, err
}

func packageGoMod(data []byte) (string, []gomodule.Version, error) {
	f, err := modfile.ParseLax("go.mod", data, nil)
	if err != nil {
		return "", nil, err
	}
	if f.Module == nil || f.Module.Mod.Path == "" {
		return "", nil, fmt.Errorf("go.mod declares no module path")
	}
	var requires []gomodule.Version
	for _, r := range f.Require {
		if !r.Indirect {
			requires = append(requires, r.Mod)
		}
	}
	return f.Module.Mod.Path, requires, nil
}

// openRoots gives the project the source roots besides its own.
func (s *session) openRoots(p *project) {
	p.lib = s.libFS()
	list := s.opt.packages
	if list == nil {
		list = filepath.SplitList(os.Getenv(packagesEnv))
	}
	p.packages = map[string]*kelpPackage{}
	for _, dir := range list {
		if dir == "" {
			continue
		}
		pkg, err := openPackage(dir)
		if err != nil {
			s.diags.Add(diag.Errorf(CodePackage, diag.Span{}, "cannot read the Kelp package in %s: %v", dir, err).
				WithNote("the directory comes from %s, which the project's development shell sets", packagesEnv))
			continue
		}
		for _, m := range pkg.modules {
			switch other := p.packages[m]; {
			case other != nil:
				s.diags.Add(clash(m, "the package "+other.name, "the package "+pkg.name))
			case p.root != "" && p.existsExact(moduleFile(m)):
				s.diags.Add(clash(m, "the project", "the package "+pkg.name))
			default:
				p.packages[m] = pkg
			}
		}
	}
}

func clash(module, a, b string) diag.Diagnostic {
	return diag.Errorf(CodePackage, diag.Span{}, "module %s is both in %s and in %s", module, a, b).
		WithNote("a program and its packages share one set of module names; rename one of the two")
}

func moduleFile(module string) string { return strings.ReplaceAll(module, ".", "/") + ".kelp" }

func (p *kelpPackage) spanFile(module string) string {
	return pkgPrefix + p.name + "/" + moduleFile(module)
}

// packageSource returns the text of a package's file named in a span.
func (p *project) packageSource(file string) []byte {
	for m, pkg := range p.packages {
		if file == pkg.spanFile(m) {
			data, _ := os.ReadFile(filepath.Join(pkg.root, filepath.FromSlash(moduleFile(m))))
			return data
		}
	}
	return nil
}

// sees reports whether a module may import another: what ships with the
// compiler sees only that, a package does not see the project, and what the
// wrapper libraries share among themselves is seen by them alone.
func (s *source) sees(other *source) bool {
	shipped := other.std || other.lib
	switch {
	case isInternalModule(other.module):
		return s.lib
	case s.std || s.lib:
		return shipped
	case s.pkg != nil:
		return shipped || other.pkg != nil
	}
	return true
}

// ownGoImport returns a package's import of its own Go code, if it has one:
// the program's go.mod does not provide that.
func ownGoImport(m *module) (string, bool) {
	if m.pkg != nil {
		for _, p := range m.goPaths {
			if p == m.pkg.name || strings.HasPrefix(p, m.pkg.name+"/") {
				return p, true
			}
		}
	}
	return "", false
}
