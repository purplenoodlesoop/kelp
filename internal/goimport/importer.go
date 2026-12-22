package goimport

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"golang.org/x/tools/go/packages"

	"kelp/internal/diag"
	"kelp/internal/types"
)

// Real is the Importer backed by go/packages (New returns one). Besides the
// Importer methods it lists packages and selectors for debugging
// (Describe) and reports load statistics.
type Real struct {
	cfg        Config
	dir        string   // absolute project directory
	env        []string // environment of the go command
	mainModule string   // module path from dir/go.mod, "" if none
	cacheDir   string   // "" when the on-disk cache is off

	loadMu sync.Mutex // serializes loads

	// Purity list of the project (kelp.pure) and its syntax errors;
	// listHash identifies its contents for the purity cache.
	projectPure []PureEntry
	pureSyntax  []diag.Diagnostic
	listHash    string

	mu      sync.Mutex // guards everything below
	pkgs    map[string]*pkgState
	index   map[string]*typeDesc // every named type known, by "pkg.Name"
	root    map[string]string    // named type key -> root package whose description holds it
	pure    map[string]*purityTable
	sels    map[string]*types.GoObject
	planner Planner

	stats struct {
		goRuns, hits, misses, stores               atomic.Int64
		pureRuns, pureHits, pureMisses, pureStores atomic.Int64
	}
}

type pkgState struct {
	pkg     Package
	err     error
	desc    *pkgDesc
	members map[string]*types.GoObject // built on first use, with purity
	list    []*types.GoObject
}

// Stats counts what Load did since the importer was created.
type Stats struct {
	// GoRuns is the number of go/packages loads, each one go command
	// invocation (go list).
	GoRuns int64
	// CacheHits and CacheMisses count packages found or not found in the
	// on-disk cache; CacheStores counts entries written.
	CacheHits, CacheMisses, CacheStores int64
	// PurityRuns counts go/packages loads with function bodies for the
	// purity analysis; PurityHits, PurityMisses and PurityStores are the
	// purity cache's counters.
	PurityRuns, PurityHits, PurityMisses, PurityStores int64
}

var _ Importer = (*Real)(nil)

// NewReal returns the go/packages importer with its concrete type.
func NewReal(cfg Config) *Real {
	r := &Real{cfg: cfg, pkgs: map[string]*pkgState{}, index: map[string]*typeDesc{}, root: map[string]string{}, pure: map[string]*purityTable{}, sels: map[string]*types.GoObject{}}
	r.planner.Named = r.underlying
	dir := cfg.Dir
	if dir == "" {
		dir = "."
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	r.dir = dir
	r.env = goEnv(cfg.Env)
	r.mainModule = moduleLine(filepath.Join(dir, "go.mod"))
	r.cacheDir = cacheDir(cfg, r.env)
	r.loadProjectPure()
	return r
}

// Stats returns the load statistics.
func (r *Real) Stats() Stats {
	return Stats{GoRuns: r.stats.goRuns.Load(), CacheHits: r.stats.hits.Load(), CacheMisses: r.stats.misses.Load(), CacheStores: r.stats.stores.Load(),
		PurityRuns: r.stats.pureRuns.Load(), PurityHits: r.stats.pureHits.Load(), PurityMisses: r.stats.pureMisses.Load(), PurityStores: r.stats.pureStores.Load()}
}

// goEnv is the go command's environment: the configured one (or the
// process's) plus GOPROXY=off and GOTOOLCHAIN=local where the environment
// does not choose, so that the importer never downloads modules or
// toolchains on its own initiative.
func goEnv(env []string) []string {
	if env == nil {
		env = os.Environ()
	}
	out := append([]string(nil), env...)
	for _, def := range []string{"GOPROXY=off", "GOTOOLCHAIN=local"} {
		k := def[:strings.IndexByte(def, '=')]
		if _, ok := lookupEnv(out, k); !ok {
			out = append(out, def)
		}
	}
	return out
}

func lookupEnv(env []string, key string) (string, bool) {
	for i := len(env) - 1; i >= 0; i-- {
		if k, v, ok := strings.Cut(env[i], "="); ok && k == key {
			return v, true
		}
	}
	return "", false
}

// moduleLine reads the module path from a go.mod file.
func moduleLine(gomod string) string {
	data, err := os.ReadFile(gomod)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if rest, ok := strings.CutPrefix(line, "module"); ok && (rest == "" || rest[0] == ' ' || rest[0] == '\t') {
			rest = strings.TrimSpace(rest)
			if i := strings.Index(rest, "//"); i >= 0 {
				rest = strings.TrimSpace(rest[:i])
			}
			return strings.Trim(rest, `"`)
		}
	}
	return ""
}

// LoadMode is the go/packages mode of the importer. Types come from
// source, because golang.org/x/tools v0.36.0 (the newest release that
// supports Go 1.23, decisions.md) cannot read the export data of newer
// toolchains, and source loading measured no slower once function bodies
// are skipped (decisions-goimport.md). NeedDeps makes go/packages
// type-check dependencies from source too; Files, CompiledGoFiles and
// Module give the cache its keys.
const LoadMode = packages.NeedName | packages.NeedTypes | packages.NeedImports | packages.NeedDeps |
	packages.NeedFiles | packages.NeedCompiledGoFiles | packages.NeedModule

// parseNoBodies parses a Go file and replaces every function body by
// "for {}" (a terminating statement, so no "missing return"): only
// declarations matter for the Kelp-facing API, and type-checking without
// bodies is about a third faster.
func parseNoBodies(fset *token.FileSet, filename string, src []byte) (*ast.File, error) {
	f, err := parser.ParseFile(fset, filename, src, parser.SkipObjectResolution)
	if f == nil {
		return f, err
	}
	for _, d := range f.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || fd.Body == nil {
			continue
		}
		b := fd.Body
		fd.Body = &ast.BlockStmt{Lbrace: b.Lbrace, Rbrace: b.Rbrace, List: []ast.Stmt{
			&ast.ForStmt{For: b.Lbrace, Body: &ast.BlockStmt{Lbrace: b.Lbrace, Rbrace: b.Rbrace}},
		}}
	}
	return f, err
}

// validPath rejects what go/packages would treat as a pattern or a file.
func validPath(p string) string {
	switch {
	case p == "":
		return "empty Go import path"
	case strings.Contains(p, "..."), p == "all", p == "std", p == "cmd", p == "C":
		return fmt.Sprintf("%q is not an importable Go package path", p)
	case strings.HasPrefix(p, ".") || strings.HasPrefix(p, "/") || filepath.IsAbs(p):
		return fmt.Sprintf("Go import path %q must not be relative or absolute", p)
	case strings.ContainsAny(p, " \t\n\\:"):
		return fmt.Sprintf("malformed Go import path %q", p)
	}
	return ""
}

// Load implements Importer.
func (r *Real) Load(paths []string) map[string]error {
	r.loadMu.Lock()
	defer r.loadMu.Unlock()

	set := map[string]bool{}
	for _, p := range paths {
		set[p] = true
	}
	var todo []string
	r.mu.Lock()
	for p := range set {
		if r.pkgs[p] != nil {
			continue
		}
		if why := validPath(p); why != "" {
			r.pkgs[p] = &pkgState{err: &Error{Code: CodePackageNotFound, Message: why}}
			continue
		}
		todo = append(todo, p)
	}
	r.mu.Unlock()
	sort.Strings(todo)

	if len(todo) > 0 {
		fp := r.fingerprint()
		var miss []string
		for _, p := range todo {
			if fp != "" {
				if d := r.cacheGet(fp, p); d != nil {
					r.stats.hits.Add(1)
					r.install(p, d, nil)
					continue
				}
				r.stats.misses.Add(1)
			}
			miss = append(miss, p)
		}
		if len(miss) > 0 {
			r.loadGo(fp, miss)
		}
	}

	errs := map[string]error{}
	r.mu.Lock()
	for p := range set {
		if st := r.pkgs[p]; st != nil && st.err != nil {
			errs[p] = st.err
		}
	}
	r.mu.Unlock()
	return errs
}

// loadGo loads paths with one go/packages call.
func (r *Real) loadGo(fp string, paths []string) {
	cfg := &packages.Config{
		Mode:       LoadMode,
		Dir:        r.dir,
		Env:        r.env,
		BuildFlags: r.cfg.BuildFlags,
		ParseFile:  parseNoBodies,
	}
	r.stats.goRuns.Add(1)
	roots, err := packages.Load(cfg, paths...)
	if err != nil {
		msg := strings.TrimSpace(r.rel(err.Error()))
		for _, p := range paths {
			r.install(p, nil, &Error{Code: CodePackageNotFound, Message: fmt.Sprintf("cannot load Go package %q: %s", p, msg)})
		}
		return
	}
	byPath := map[string]*packages.Package{}
	for _, lp := range roots {
		byPath[lp.PkgPath] = lp
		if _, ok := byPath[lp.ID]; !ok {
			byPath[lp.ID] = lp
		}
	}
	for _, p := range paths {
		lp := byPath[p]
		if lp == nil {
			r.install(p, nil, &Error{Code: CodePackageNotFound, Message: fmt.Sprintf("cannot find Go package %q", p)})
			continue
		}
		if err := r.check(p, lp); err != nil {
			r.install(p, nil, err)
			continue
		}
		d := translate(lp.Types, r.mainModule)
		r.install(p, d, nil)
		if fp != "" {
			if vs, ok := r.validators(lp); ok {
				if r.cachePut(fp, p, vs, d) == nil {
					r.stats.stores.Add(1)
				}
			}
		}
	}
}

// rel shortens absolute paths under the project directory in go's
// messages.
func (r *Real) rel(msg string) string {
	return strings.ReplaceAll(msg, r.dir+string(filepath.Separator), "")
}

// check turns load errors into an *Error.
func (r *Real) check(path string, lp *packages.Package) error {
	listErrs, hard := r.hardErrors(lp)
	if lp.Name == "" || (len(lp.GoFiles) == 0 && len(lp.CompiledGoFiles) == 0 && len(listErrs) > 0) {
		msg := fmt.Sprintf("cannot find Go package %q", path)
		if len(listErrs) > 0 {
			msg += ": " + listErrs[0]
		}
		return &Error{Code: CodePackageNotFound, Message: msg}
	}
	if lp.Name == "main" {
		return &Error{Code: CodePackageErrors, Message: fmt.Sprintf("Go package %q is a program (package main), not an importable package", path)}
	}
	if why := importable(path, r.mainModule); why != "" {
		return &Error{Code: CodePackageErrors, Message: fmt.Sprintf("Go %s", why)}
	}
	errs := append(listErrs, hard...)
	// Errors in dependencies leave holes in the package's types.
	seen := map[*packages.Package]bool{lp: true}
	var deps []string
	var visit func(q *packages.Package)
	visit = func(q *packages.Package) {
		ids := make([]string, 0, len(q.Imports))
		for id := range q.Imports {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			d := q.Imports[id]
			if seen[d] {
				continue
			}
			seen[d] = true
			l, h := r.hardErrors(d)
			for _, e := range append(l, h...) {
				deps = append(deps, "dependency "+d.PkgPath+": "+e)
			}
			visit(d)
		}
	}
	visit(lp)
	errs = append(errs, deps...)
	if lp.Types == nil && len(errs) == 0 {
		errs = append(errs, "no type information")
	}
	if len(errs) == 0 {
		return nil
	}
	msg := fmt.Sprintf("Go package %q has errors: %s", path, errs[0])
	if len(errs) > 1 {
		msg += fmt.Sprintf(" (and %d more)", len(errs)-1)
	}
	return &Error{Code: CodePackageErrors, Message: msg}
}

// hardErrors returns a package's list and parse errors, and its type
// errors except soft ones (unused imports and variables, which skipping
// function bodies produces and which do not affect types).
func (r *Real) hardErrors(lp *packages.Package) (list, hard []string) {
	for _, e := range lp.Errors {
		switch e.Kind {
		case packages.TypeError:
			// reported through TypeErrors, which know softness
		case packages.ListError:
			list = append(list, r.rel(e.Error()))
		default:
			hard = append(hard, r.rel(e.Error()))
		}
	}
	for _, e := range lp.TypeErrors {
		if !e.Soft {
			hard = append(hard, r.rel(e.Error()))
		}
	}
	return list, hard
}

// install records the outcome of loading path. Callers hold loadMu.
func (r *Real) install(path string, d *pkgDesc, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err != nil {
		r.pkgs[path] = &pkgState{err: err}
		return
	}
	for i := range d.Types {
		td := &d.Types[i]
		if _, ok := r.index[td.key()]; !ok {
			r.index[td.key()] = td
			r.root[td.key()] = path
		}
	}
	r.pkgs[path] = &pkgState{pkg: Package{Path: d.Path, Name: d.Name}, desc: d}
}

// objects builds a package's member objects on first use, after its
// purity table is available.
func (r *Real) objects(path string, st *pkgState) {
	r.mu.Lock()
	built := st.members != nil
	r.mu.Unlock()
	if built {
		return
	}
	r.ensurePurity(path)
	r.mu.Lock()
	defer r.mu.Unlock()
	if st.members != nil {
		return
	}
	t := r.pure[path]
	members := map[string]*types.GoObject{}
	var list []*types.GoObject
	for _, m := range st.desc.Members {
		o := r.memberObject(st.desc.Path, m)
		if o.Kind == types.GoObjFunc && t != nil {
			applyVerdict(o, t.fn(m.Name))
		}
		members[m.Name] = o
		list = append(list, o)
	}
	st.list = list
	st.members = members
}

func (r *Real) memberObject(pkg string, m memberDesc) *types.GoObject {
	if m.Unsupported != "" {
		return Unsupported(m.Kind, pkg, m.Name, m.Unsupported)
	}
	switch m.Kind {
	case types.GoObjFunc:
		return r.planner.Func(pkg, m.Name, *m.Sig)
	case types.GoObjVar:
		return r.planner.Var(pkg, m.Name, *m.Type)
	case types.GoObjConst:
		if m.Untyped {
			return r.planner.UntypedConst(pkg, m.Name, *m.Type, m.Const)
		}
		return r.planner.Const(pkg, m.Name, *m.Type, m.Const)
	default:
		return r.planner.Type(pkg, m.Name, *m.Type)
	}
}

// underlying answers the planner; callers hold mu.
func (r *Real) underlying(pkg, name string) Underlying {
	if d := r.index[pkg+"."+name]; d != nil {
		return Underlying{Kind: d.Under, Sig: d.UnderSig, Number: d.Number}
	}
	return Underlying{}
}

// state returns the package state, loading it on first use.
func (r *Real) state(path string) *pkgState {
	r.mu.Lock()
	st := r.pkgs[path]
	r.mu.Unlock()
	if st == nil {
		r.Load([]string{path})
		r.mu.Lock()
		st = r.pkgs[path]
		r.mu.Unlock()
	}
	return st
}

// Package implements Importer.
func (r *Real) Package(path string) (*Package, error) {
	st := r.state(path)
	if st.err != nil {
		return nil, st.err
	}
	p := st.pkg
	return &p, nil
}

// Member implements Importer.
func (r *Real) Member(pkgPath, name string) (*types.GoObject, error) {
	st := r.state(pkgPath)
	if st.err != nil {
		return nil, st.err
	}
	r.objects(pkgPath, st)
	if o := st.members[name]; o != nil {
		return o, nil
	}
	return nil, &Error{Code: CodeUnknownMember, Message: fmt.Sprintf("Go package %q has no exported member %s", pkgPath, name)}
}

// ListMembers lists the exported members of a package, sorted by name.
func (r *Real) ListMembers(pkgPath string) ([]*types.GoObject, error) {
	st := r.state(pkgPath)
	if st.err != nil {
		return nil, st.err
	}
	r.objects(pkgPath, st)
	return append([]*types.GoObject(nil), st.list...), nil
}

// desc returns the description of named type pkg.name, loading pkg if no
// loaded package mentions the type.
func (r *Real) desc(pkg, name string) *typeDesc {
	r.mu.Lock()
	d := r.index[pkg+"."+name]
	r.mu.Unlock()
	if d != nil || pkg == "" || validPath(pkg) != "" {
		return d
	}
	if st := r.state(pkg); st.err != nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.index[pkg+"."+name]
}

// selectable returns the type whose selectors apply to a value of type
// recv: T for T and for *T (unless T is an interface or a pointer type).
func (r *Real) selectable(recv types.GoType) *typeDesc {
	switch recv.Kind {
	case types.GoNamedType:
		return r.desc(recv.Pkg, recv.Name)
	case types.GoPointerType:
		if recv.Elem.Kind != types.GoNamedType || IsError(*recv.Elem) {
			return nil
		}
		d := r.desc(recv.Elem.Pkg, recv.Elem.Name)
		if d == nil || d.Under == UnderInterface || d.Under == UnderPointer {
			return nil
		}
		return d
	}
	return nil
}

var errorSig = types.GoSignature{Params: []types.GoType{}, Results: []types.GoType{Basic("string")}}

// Selector implements Importer.
func (r *Real) Selector(recv types.GoType, name string) (*types.GoObject, error) {
	key := recv.String() + "." + name
	r.mu.Lock()
	o := r.sels[key]
	r.mu.Unlock()
	if o != nil {
		return o, nil
	}
	if IsError(recv) && name == "Error" {
		o = r.planner.Method(recv, "", "Error", errorSig)
		applyVerdict(o, verdict{Why: "is an interface method (dynamic dispatch)"})
	} else if d := r.selectable(recv); d != nil {
		i := sort.Search(len(d.Selectors), func(i int) bool { return d.Selectors[i].Name >= name })
		if i < len(d.Selectors) && d.Selectors[i].Name == name {
			s := d.Selectors[i]
			r.mu.Lock()
			root := r.root[d.key()]
			r.mu.Unlock()
			if !s.Field && root != "" {
				r.ensurePurity(root)
			}
			r.mu.Lock()
			if s.Field {
				o = r.planner.Field(recv, s.Pkg, name, *s.Type)
			} else {
				o = r.planner.Method(recv, s.Pkg, name, *s.Sig)
				v := verdict{Why: "was not analysed"}
				if t := r.pure[root]; t != nil {
					v = t.method(d.key(), name)
				}
				if recv.Kind == types.GoPointerType && v.Pure {
					v = verdict{Why: "the receiver is a pointer (" + recv.String() + "), not an immutable value", BodyPure: true}
				}
				applyVerdict(o, v)
			}
			r.mu.Unlock()
		}
	}
	if o == nil {
		return nil, &Error{Code: CodeUnknownSelector, Message: fmt.Sprintf("Go type %s has no field or method %s", recv.String(), name)}
	}
	r.mu.Lock()
	if prev := r.sels[key]; prev != nil {
		o = prev
	} else {
		r.sels[key] = o
	}
	r.mu.Unlock()
	return o, nil
}

// ListSelectors lists the fields and methods selectable on a value of type
// recv, sorted by name.
func (r *Real) ListSelectors(recv types.GoType) []*types.GoObject {
	var names []string
	if IsError(recv) {
		names = []string{"Error"}
	} else if d := r.selectable(recv); d != nil {
		for _, s := range d.Selectors {
			names = append(names, s.Name)
		}
	}
	var out []*types.GoObject
	for _, n := range names {
		if o, err := r.Selector(recv, n); err == nil {
			out = append(out, o)
		}
	}
	return out
}

// AssignableTo implements Importer with Go's assignability rules, over the
// exact identities and method sets recorded for named types. Two Kelp
// specifics: a Go func type value stands for a Kelp function (every Kelp
// value of function type is one), which is assignable to an unnamed or
// named func type exactly when it can be wrapped as one, that is when both
// have the same Kelp function type; and it is never assignable to an
// interface (any included), since a Kelp function has no Go type there.
func (r *Real) AssignableTo(value, target types.GoType) bool {
	if hasUnsupported(value) || hasUnsupported(target) {
		return false
	}
	if value.Kind == types.GoFuncType {
		var sig *types.GoSignature
		switch {
		case target.Kind == types.GoFuncType:
			sig = target.Sig
		case target.Kind == types.GoNamedType && !IsError(target):
			if d := r.desc(target.Pkg, target.Name); d != nil && d.Under == UnderFunc {
				sig = d.UnderSig
			}
		}
		if sig == nil {
			return false
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		vf, err1 := r.planner.funcPlan(*value.Sig, wrapKelp)
		tf, err2 := r.planner.funcPlan(*sig, wrapKelp)
		return err1 == nil && err2 == nil && types.TypeString(funcKelpType(vf)) == types.TypeString(funcKelpType(tf))
	}
	if target.Kind == types.GoAnyType {
		return true
	}
	if value.Kind == types.GoChanType && value.Dir == types.GoChanBoth && target.Kind == types.GoChanType {
		return value.Elem.String() == target.Elem.String()
	}
	if value.String() == target.String() {
		return true
	}
	if IsError(target) {
		return r.implements(value, []methodKey{{Name: "Error", Sig: "func() string"}})
	}
	var td *typeDesc
	if target.Kind == types.GoNamedType {
		td = r.desc(target.Pkg, target.Name)
		if td == nil {
			return false
		}
		if td.Under == UnderInterface {
			return r.implements(value, td.ValueSet)
		}
	}
	vNamed := value.Kind == types.GoNamedType || value.Kind == types.GoBasicType
	tNamed := target.Kind == types.GoNamedType || target.Kind == types.GoBasicType
	if vNamed && tNamed {
		return false
	}
	vu, tu := value.String(), target.String()
	if value.Kind == types.GoNamedType {
		if IsError(value) {
			return false // its underlying is an unnamed interface, never a target here
		}
		d := r.desc(value.Pkg, value.Name)
		if d == nil {
			return false
		}
		vu = d.UnderKey
	}
	if td != nil {
		tu = td.UnderKey
	}
	return vu == tu
}

// Number implements Importer.
func (r *Real) Number(t types.GoType) string {
	if t.Kind == types.GoNamedType {
		if d := r.desc(t.Pkg, t.Name); d != nil {
			return d.Number
		}
	}
	return ""
}

// IsInterface implements Importer.
func (r *Real) IsInterface(t types.GoType) bool {
	if t.Kind != types.GoNamedType {
		return t.Kind == types.GoAnyType
	}
	if IsError(t) {
		return true
	}
	d := r.desc(t.Pkg, t.Name)
	return d != nil && d.Under == UnderInterface
}

func (r *Real) implements(value types.GoType, want []methodKey) bool {
	var have []methodKey
	switch {
	case IsError(value):
		have = []methodKey{{Name: "Error", Sig: "func() string"}}
	case value.Kind == types.GoNamedType:
		if d := r.desc(value.Pkg, value.Name); d != nil {
			have = d.ValueSet
		}
	case value.Kind == types.GoPointerType && value.Elem.Kind == types.GoNamedType && !IsError(*value.Elem):
		if d := r.desc(value.Elem.Pkg, value.Elem.Name); d != nil {
			have = d.PtrSet
		}
	}
	for _, m := range want {
		i := sort.Search(len(have), func(i int) bool { return have[i].Name >= m.Name })
		if i == len(have) || have[i].Name != m.Name || have[i].Sig != m.Sig {
			return false
		}
	}
	return true
}

func hasUnsupported(t types.GoType) bool {
	switch t.Kind {
	case types.GoUnsupportedType:
		return true
	case types.GoPointerType, types.GoSliceType, types.GoChanType:
		return hasUnsupported(*t.Elem)
	case types.GoMapType:
		return hasUnsupported(*t.Key) || hasUnsupported(*t.Elem)
	case types.GoFuncType:
		for _, p := range t.Sig.Params {
			if hasUnsupported(p) {
				return true
			}
		}
		for _, p := range t.Sig.Results {
			if hasUnsupported(p) {
				return true
			}
		}
	}
	return false
}
