package driver

import (
	"cmp"
	"errors"
	"io/fs"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"
	gomodule "golang.org/x/mod/module"
	"golang.org/x/mod/semver"

	"kelp/internal/diag"
	"kelp/internal/iface"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// The wrapper libraries (SPEC.md section 17): what each needs from the
// project's go.mod, and what their visible API may mention.

// fragment returns the Go modules a wrapper library module declares it
// needs: the require lines of the file beside it, Lib/X.go.mod for
// Lib/X.kelp. A module without the file needs none. (The file cannot be
// called go.mod: that would make its directory a Go module of its own,
// which the compiler could not embed.)
func (p *project) fragment(name string) ([]gomodule.Version, error) {
	file := strings.ReplaceAll(name, ".", "/") + ".go.mod"
	data, err := fs.ReadFile(p.lib, file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	f, err := modfile.Parse(libPrefix+file, data, nil)
	if err != nil {
		return nil, err
	}
	var vs []gomodule.Version
	for _, r := range f.Require {
		vs = append(vs, r.Mod)
	}
	slices.SortFunc(vs, func(a, b gomodule.Version) int { return cmp.Compare(a.Path, b.Path) })
	return vs, nil
}

// required maps the modules go.mod requires to their versions.
func (p *project) required() map[string]string {
	r := map[string]string{}
	if f, err := modfile.ParseLax("go.mod", p.goMod, nil); err == nil {
		for _, q := range f.Require {
			r[q.Mod.Path] = q.Mod.Version
		}
	}
	return r
}

// checkWrapperDeps checks go.mod against the fragments of the wrapper
// libraries in the graph. A library whose needs are not met, and what
// depends on it, is not checked: its Go imports could only fail.
func (s *session) checkWrapperDeps() {
	var required map[string]string
	reported := map[string]bool{}
	for _, name := range s.g.order {
		m := s.g.mods[name]
		for _, d := range m.deps {
			m.broken = m.broken || s.g.mods[d].broken
		}
		if p, ok := ownGoImport(m); ok {
			s.diags.Add(diag.Errorf(CodePackage, s.importerSpan(name), "the package %s imports %q, Go code of its own, which a program that uses the package does not have", m.pkg.name, p).
				WithNote("publish the Go code as a Go module and require it in the package's go.mod"))
			m.broken = true
			continue
		}
		if !m.lib && m.pkg == nil {
			continue
		}
		by, needs, err := s.proj.goNeeds(m)
		if err != nil {
			s.bug(internalError("wrapper library", name, m.file, err.Error()))
			m.broken = true
			continue
		}
		if required == nil {
			required = s.proj.required()
		}
		for _, need := range needs {
			have, ok := required[need.Path]
			if !ok && !slices.ContainsFunc(m.goPaths, func(pkg string) bool { return inModule(pkg, need.Path) }) {
				continue // go mod tidy keeps no module that nothing imports
			}
			if ok && semver.Compare(have, need.Version) >= 0 {
				continue
			}
			what := "does not require it"
			if ok {
				what = "requires the older " + have
			}
			m.broken = true
			if reported[by+" "+need.Path] {
				continue
			}
			reported[by+" "+need.Path] = true
			if isInternalModule(name) {
				by, _ = s.broughtBy(name) // the one that the project knows
			}
			s.diags.Add(diag.Errorf(CodeWrapperDeps, s.importerSpan(name), "%s needs the Go module %s %s, but go.mod %s", by, need.Path, need.Version, what).
				WithNote("run \"nix run .#deps\", which completes go.mod"))
		}
	}
}

// inModule reports whether a Go package can be one of the module at path.
func inModule(pkg, path string) bool {
	return pkg == path || strings.HasPrefix(pkg, path+"/")
}

// goNeeds returns the Go modules that m's wrapper library or package needs
// from the project's go.mod, and what to call the one that needs them.
func (p *project) goNeeds(m *module) (string, []gomodule.Version, error) {
	if m.pkg != nil {
		return "the package " + m.pkg.name, m.pkg.requires, nil
	}
	needs, err := p.fragment(m.module)
	return m.module, needs, err
}

// importerSpan is where a wrapper library was brought in: the first import
// of it in a module of the project, or else that of a library that needs it,
// or failing that the import in any module.
func (s *session) importerSpan(lib string) diag.Span {
	_, span := s.broughtBy(lib)
	return span
}

// broughtBy returns the library that a module of the project imports and that
// needs lib, which may be lib itself, and the place of that import.
func (s *session) broughtBy(lib string) (string, diag.Span) {
	other := diag.Span{File: s.g.mods[lib].file}
	seen := map[string]bool{lib: true}
	for todo := []string{lib}; len(todo) > 0; todo = todo[1:] {
		for _, name := range s.g.order {
			m := s.g.mods[name]
			if seen[name] || !slices.Contains(m.deps, todo[0]) {
				continue
			}
			seen[name] = true
			if !m.lib && !m.std && m.pkg == nil {
				return todo[0], s.g.importSpan(name, todo[0])
			}
			if todo[0] == lib {
				other = s.g.importSpan(name, lib)
			}
			todo = append(todo, name)
		}
	}
	return lib, other
}

// goTypeLeak is a name a wrapper library makes visible whose declaration
// mentions a Go type.
type goTypeLeak struct {
	name string // the declared name; an instance's is its class
	goTy string
}

// goTypeLeaks finds the Go types in the visible API of a wrapper library:
// those of Go packages and those of Std.Go. The fields of an opaque type
// are not visible. deps holds the interfaces of the modules it re-exports
// from.
func goTypeLeaks(i *iface.Interface, deps func(module string) *iface.Interface) []goTypeLeak {
	var leaks []goTypeLeak
	add := func(name string, ts ...types.Type) {
		for _, t := range ts {
			if g := goTypeIn(t); g != "" {
				leaks = append(leaks, goTypeLeak{name, g})
				return
			}
		}
	}
	constraints := func(cs []types.Constraint) []types.Type {
		var ts []types.Type
		for _, c := range cs {
			ts = append(ts, c.Type)
		}
		return ts
	}
	scheme := func(name string, s *types.Scheme) {
		add(name, append(constraints(s.Constraints), s.Type)...)
	}
	data := func(name string, d *types.DataInfo) {
		if d.Opaque || d.Builtin {
			return
		}
		for _, c := range d.Ctors {
			add(name, c.Fields...)
		}
	}
	effect := func(name string, e *types.EffectInfo) {
		for _, op := range e.Ops {
			add(name, append(slices.Clone(op.Params), op.Result)...)
		}
	}
	class := func(name string, c *types.ClassInfo) {
		for _, m := range c.Methods {
			scheme(name, m.Scheme)
		}
	}
	for _, v := range i.Values {
		scheme(v.Name, v.Scheme)
	}
	for _, a := range i.Aliases {
		if !iface.Hidden(a.Name.Name) {
			add(a.Name.Name, a.Type)
		}
	}
	for _, d := range i.Data {
		if !iface.Hidden(d.Name.Name) {
			data(d.Name.Name, d)
		}
	}
	for _, e := range i.Effects {
		if !iface.Hidden(e.Name.Name) {
			effect(e.Name.Name, e)
		}
	}
	for _, c := range i.Classes {
		if !iface.Hidden(c.Name.Name) {
			class(c.Name.Name, c)
		}
	}
	for _, in := range i.Instances {
		if !iface.Hidden(in.ID.Class.Name) && !iface.Hidden(in.ID.Head.Name) {
			add(in.ID.Class.Name, append(constraints(in.Context), in.Type)...)
		}
	}
	for _, r := range i.Reexports {
		from := deps(r.Module)
		if from == nil {
			continue
		}
		if r.Module == types.GoModule && from.DataType(r.Name) != nil {
			leaks = append(leaks, goTypeLeak{r.Name, "Go." + r.Name})
			continue
		}
		if v := from.Value(r.Name); v != nil {
			scheme(r.Name, v.Scheme)
		}
		if a := from.Alias(r.Name); a != nil {
			add(r.Name, a.Type)
		}
		if d := from.DataType(r.Name); d != nil {
			data(r.Name, d)
		}
		if e := from.Effect(r.Name); e != nil {
			effect(r.Name, e)
		}
		if c := from.Class(r.Name); c != nil {
			class(r.Name, c)
		}
	}
	return leaks
}

// goTypeIn returns the first Go type t mentions, as written, or "".
func goTypeIn(t types.Type) string {
	any := func(ts []types.Type) string {
		for _, t := range ts {
			if g := goTypeIn(t); g != "" {
				return g
			}
		}
		return ""
	}
	switch t := types.Resolve(t).(type) {
	case *types.Con:
		if t.Name.Module == types.GoModule || strings.HasPrefix(t.Name.Module, types.GoModulePrefix) {
			return types.TypeString(t)
		}
	case *types.App:
		// "Go.Ptr<net/http.Client>" says more than "Go.Ptr".
		head, _ := types.Spine(t)
		if c, ok := head.(*types.Con); ok && goTypeIn(c) != "" {
			return types.TypeString(t)
		}
		return any([]types.Type{t.Fun, t.Arg})
	case *types.Each:
		return any([]types.Type{t.Fun, t.Of})
	case *types.Func:
		if g := any(t.Params); g != "" {
			return g
		}
		return any([]types.Type{t.Result, t.Effects})
	case *types.Tuple:
		return any(t.Elems)
	case *types.Record:
		for _, f := range t.Fields {
			if g := goTypeIn(f.Type); g != "" {
				return g
			}
		}
	case *types.EffectRow:
		if t != nil {
			return any(t.Labels)
		}
	}
	return ""
}

// wrapperDiags reports the Go types a checked wrapper library exposes.
func wrapperDiags(u *unit, deps func(module string) *iface.Interface) []diag.Diagnostic {
	if isInternalModule(u.module.module) {
		return nil
	}
	var ds []diag.Diagnostic
	for _, l := range goTypeLeaks(u.ifc, deps) {
		ds = append(ds, diag.Errorf(CodeGoTypeExposed, declSpan(u, l.name), "%s is a wrapper library, and its visible %s exposes the Go type %s", u.module.module, l.name, l.goTy).
			WithNote("hold it in an opaque type, or make the declaration private"))
	}
	return ds
}

// declSpan is the span of the declaration or re-export of name.
func declSpan(u *unit, name string) diag.Span {
	for _, d := range u.ast.Decls {
		if in, ok := d.(*syntax.InstanceDecl); ok {
			if in.Class.Name == name {
				return in.Class.Span()
			}
		} else if declares(d, name, false) {
			return d.Span()
		}
	}
	for _, im := range u.ast.Imports {
		for _, n := range im.Names {
			if im.Export && n.Text == name {
				return n.Span()
			}
		}
	}
	return diag.Span{File: u.file}
}
