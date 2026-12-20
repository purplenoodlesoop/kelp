package goimport

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	gotypes "go/types"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/tools/go/packages"

	"kelp/internal/diag"
	"kelp/internal/types"
)

// verdict is the Kelp-facing purity of one function or method selection.
type verdict struct {
	Pure bool `json:"pure,omitempty"`
	// Listed: pure because of the purity list, not proved.
	Listed bool `json:"listed,omitempty"`
	// Why is the reason when not pure.
	Why string `json:"why,omitempty"`
	// BodyPure: the body is free of effects and only the signature (a
	// pointer, slice, interface or error parameter or result) keeps the
	// function from being pure. For coverage reports.
	BodyPure bool `json:"bodyPure,omitempty"`
}

// purityTable holds the verdicts for one loaded root package: its
// exported functions, and the methods of every named type in its
// description, selected on a value of that type.
type purityTable struct {
	Funcs   map[string]verdict `json:"funcs"`
	Methods map[string]verdict `json:"methods"` // "pkg.Type.Method"
	// Failed is set when the analysis could not run; every function is
	// then not pure, with this reason.
	Failed string `json:"failed,omitempty"`
}

func (t *purityTable) fn(name string) verdict {
	if t.Failed != "" {
		return verdict{Why: t.Failed}
	}
	if v, ok := t.Funcs[name]; ok {
		return v
	}
	return verdict{Why: "was not analysed"}
}

func (t *purityTable) method(typeKey, name string) verdict {
	if t.Failed != "" {
		return verdict{Why: t.Failed}
	}
	if v, ok := t.Methods[typeKey+"."+name]; ok {
		return v
	}
	return verdict{Why: "was not analysed"}
}

// PurityMode is the go/packages mode of the purity load: LoadMode plus
// syntax with function bodies and full type information for every package
// of the closure.
const PurityMode = LoadMode | packages.NeedSyntax | packages.NeedTypesInfo

func parseWithBodies(fset *token.FileSet, filename string, src []byte) (*ast.File, error) {
	return parser.ParseFile(fset, filename, src, parser.SkipObjectResolution)
}

// kindWord names what makes a type not immutable.
func kindWord(t gotypes.Type) string {
	switch u := gotypes.Unalias(t).Underlying().(type) {
	case *gotypes.Pointer:
		return "a pointer"
	case *gotypes.Slice:
		return "a slice"
	case *gotypes.Map:
		return "a map"
	case *gotypes.Chan:
		return "a channel"
	case *gotypes.Signature:
		return "a function"
	case *gotypes.Interface:
		if _, ok := gotypes.Unalias(t).(*gotypes.TypeParam); ok {
			return "a type parameter"
		}
		return "an interface"
	case *gotypes.Basic:
		return "unsafe.Pointer"
	case *gotypes.Struct:
		return "a struct holding mutable data"
	case *gotypes.Array:
		return "an array of mutable data"
	default:
		_ = u
		return "not an immutable value"
	}
}

// signatureReason says why a signature is not made of immutable values.
// A variadic ...T counts as T: Kelp passes a fresh slice per call.
func signatureReason(f *gotypes.Func) string {
	sig := f.Type().(*gotypes.Signature)
	if sig.TypeParams().Len() > 0 || sig.RecvTypeParams().Len() > 0 {
		return "is generic"
	}
	if r := sig.Recv(); r != nil && !immutable(r.Type()) {
		return fmt.Sprintf("the receiver has type %s (%s)", typeString(r.Type()), kindWord(r.Type()))
	}
	for i := 0; i < sig.Params().Len(); i++ {
		t := sig.Params().At(i).Type()
		if sig.Variadic() && i == sig.Params().Len()-1 {
			t = t.(*gotypes.Slice).Elem()
		}
		if !immutable(t) {
			return fmt.Sprintf("parameter %d has type %s (%s)", i+1, typeString(t), kindWord(t))
		}
	}
	for i := 0; i < sig.Results().Len(); i++ {
		if t := sig.Results().At(i).Type(); !immutable(t) {
			return fmt.Sprintf("result %d has type %s (%s)", i+1, typeString(t), kindWord(t))
		}
	}
	return ""
}

// verdict computes the Kelp-facing purity of a declared function.
func (a *analyzer) verdict(f *gotypes.Func) verdict {
	f = f.Origin()
	if isInterfaceMethod(f) {
		return verdict{Why: "is an interface method (dynamic dispatch)"}
	}
	sigWhy := signatureReason(f)
	listed := a.list.function(f) != nil
	body := ""
	bodyOK := listed
	if !listed {
		s := a.summaryOf(f)
		body = s.effect
		bodyOK = s.effect == "" && len(s.callsParam) == 0
		sig := f.Type().(*gotypes.Signature)
		for pos, w := range s.writes {
			variadicPos := sig.Variadic() && pos == len(s.writes)-1
			if w && !variadicPos {
				bodyOK = false
			}
		}
	}
	// An effect in the body is the more fundamental reason, so it is
	// reported before a signature that is not made of immutable values.
	switch {
	case body != "":
		return verdict{Why: body}
	case sigWhy != "":
		return verdict{Why: sigWhy, BodyPure: bodyOK}
	case listed:
		return verdict{Pure: true, Listed: true}
	case !bodyOK:
		return verdict{Why: "writes memory it is given"}
	}
	return verdict{Pure: true}
}

// buildTable computes the verdicts for one root package.
func buildTable(a *analyzer, lp *packages.Package, d *pkgDesc) *purityTable {
	t := &purityTable{Funcs: map[string]verdict{}, Methods: map[string]verdict{}}
	for _, m := range d.Members {
		if m.Kind != types.GoObjFunc {
			continue
		}
		f, ok := lp.Types.Scope().Lookup(m.Name).(*gotypes.Func)
		if !ok {
			continue
		}
		t.Funcs[m.Name] = a.verdict(f)
	}
	pkgs := map[string]*gotypes.Package{}
	packages.Visit([]*packages.Package{lp}, nil, func(p *packages.Package) {
		if p.Types != nil {
			pkgs[p.PkgPath] = p.Types
		}
	})
	for _, td := range d.Types {
		tp := pkgs[td.Pkg]
		if tp == nil {
			continue
		}
		tn, ok := tp.Scope().Lookup(td.Name).(*gotypes.TypeName)
		if !ok {
			continue
		}
		T := tn.Type()
		imm := immutable(T)
		for _, s := range td.Selectors {
			if s.Field {
				continue
			}
			o, _, _ := gotypes.LookupFieldOrMethod(T, true, nil, s.Name)
			f, ok := o.(*gotypes.Func)
			if !ok {
				continue
			}
			v := a.verdict(f)
			if v.Pure && !imm {
				v = verdict{Why: fmt.Sprintf("the receiver type %s is not an immutable value (%s)", typeString(T), kindWord(T)), BodyPure: true}
			}
			t.Methods[td.key()+"."+s.Name] = v
		}
	}
	return t
}

// ---------------------------------------------------------------------------
// Importer side: lazy computation, cache, application to objects.

// ensurePurity makes the purity table of path (and of every other loaded
// package still lacking one, in the same go command run) available.
func (r *Real) ensurePurity(path string) {
	r.mu.Lock()
	_, ok := r.pure[path]
	r.mu.Unlock()
	if ok {
		return
	}
	r.loadMu.Lock()
	defer r.loadMu.Unlock()
	r.mu.Lock()
	var todo []string
	for p, st := range r.pkgs {
		if st.err == nil && st.desc != nil && r.pure[p] == nil {
			todo = append(todo, p)
		}
	}
	r.mu.Unlock()
	if len(todo) == 0 {
		return
	}
	sort.Strings(todo)
	if r.cfg.NoPurity {
		for _, p := range todo {
			r.setPure(p, &purityTable{Failed: "the purity analysis is disabled (Config.NoPurity)"})
		}
		return
	}
	fp := r.fingerprint()
	var miss []string
	for _, p := range todo {
		if fp != "" {
			if t := r.purityGet(fp, p); t != nil {
				r.stats.pureHits.Add(1)
				r.setPure(p, t)
				continue
			}
			r.stats.pureMisses.Add(1)
		}
		miss = append(miss, p)
	}
	if len(miss) > 0 {
		r.loadPurity(fp, miss)
	}
}

// applyVerdict records a verdict on a function or method object.
func applyVerdict(o *types.GoObject, v verdict) {
	if o == nil || o.Func == nil {
		return
	}
	o.Func.Pure = v.Pure
	o.Func.ImpureReason = ""
	if !v.Pure {
		o.Func.ImpureReason = v.Why
	}
}

func (r *Real) setPure(path string, t *purityTable) {
	r.mu.Lock()
	r.pure[path] = t
	r.mu.Unlock()
}

// loadPurity loads paths with function bodies in one go/packages call and
// analyses them.
func (r *Real) loadPurity(fp string, paths []string) {
	cfg := &packages.Config{Mode: PurityMode, Dir: r.dir, Env: r.env, BuildFlags: r.cfg.BuildFlags, ParseFile: parseWithBodies}
	r.stats.pureRuns.Add(1)
	roots, err := packages.Load(cfg, paths...)
	if err != nil {
		for _, p := range paths {
			r.setPure(p, &purityTable{Failed: "the purity analysis could not load the package: " + r.rel(err.Error())})
		}
		return
	}
	// Drop list entries that name an object of a loaded package with a
	// different signature: the claim was about something else.
	loaded := map[string]*gotypes.Package{}
	packages.Visit(roots, nil, func(p *packages.Package) {
		if p.Types != nil {
			loaded[p.PkgPath] = p.Types
		}
	})
	list := r.validList(loaded)
	a := newAnalyzer(list)
	a.analyze(roots)
	byPath := map[string]*packages.Package{}
	for _, lp := range roots {
		byPath[lp.PkgPath] = lp
	}
	for _, p := range paths {
		lp := byPath[p]
		r.mu.Lock()
		st := r.pkgs[p]
		r.mu.Unlock()
		if lp == nil || lp.Types == nil || st == nil || st.desc == nil {
			r.setPure(p, &purityTable{Failed: "the purity analysis could not load the package"})
			continue
		}
		t := buildTable(a, lp, st.desc)
		r.setPure(p, t)
		if fp != "" {
			if vs, ok := r.validators(lp); ok {
				if r.purityPut(fp, p, vs, t) == nil {
					r.stats.pureStores.Add(1)
				}
			}
		}
	}
}

// validList is the purity list without entries that contradict a loaded
// package.
func (r *Real) validList(loaded map[string]*gotypes.Package) *pureList {
	var keep []PureEntry
	for _, es := range [][]PureEntry{stdPureList(), r.projectPure} {
		for _, e := range es {
			if _, ok := loaded[e.Pkg]; ok {
				if code, _ := validateEntry(loaded, &e); code != "" {
					continue
				}
			}
			keep = append(keep, e)
		}
	}
	return newPureList(keep)
}

type purityEntry struct {
	Schema     string       `json:"schema"`
	Path       string       `json:"path"`
	Validators []validator  `json:"validators"`
	Table      *purityTable `json:"table"`
}

func (r *Real) purityKey(fp, path string) string {
	return fp + "\x00purity\x00" + r.listHash + "\x00" + path
}

func (r *Real) purityGet(fp, path string) *purityTable {
	data, err := os.ReadFile(r.entryPath(r.purityKey(fp, path), ""))
	if err != nil {
		return nil
	}
	var e purityEntry
	if json.Unmarshal(data, &e) != nil || e.Schema != cacheSchema || e.Path != path || e.Table == nil {
		return nil
	}
	for _, v := range e.Validators {
		if h, err := dirHash(v.Dir); err != nil || h != v.Hash {
			return nil
		}
	}
	return e.Table
}

func (r *Real) purityPut(fp, path string, vs []validator, t *purityTable) error {
	if vs == nil {
		vs = []validator{}
	}
	data, err := json.Marshal(&purityEntry{Schema: cacheSchema, Path: path, Validators: vs, Table: t})
	if err != nil {
		return err
	}
	return r.writeEntry(r.entryPath(r.purityKey(fp, path), ""), data)
}

// loadProjectPure reads kelp.pure from the project directory.
func (r *Real) loadProjectPure() {
	path := filepath.Join(r.dir, PureFileName)
	src, err := os.ReadFile(path)
	if err != nil {
		r.listHash = hashStrings("no kelp.pure")
		return
	}
	r.projectPure, r.pureSyntax = ParsePureFile(PureFileName, src)
	r.listHash = hashStrings(string(src))
}

// PureFileName is the project's purity list, in the project directory.
const PureFileName = "kelp.pure"

func hashStrings(s ...string) string {
	h := sha256.Sum256([]byte(strings.Join(s, "\x00")))
	return hex.EncodeToString(h[:])
}

// CheckPureFile validates the project's kelp.pure: syntax errors, and
// entries whose package, function, method or variable does not exist or
// whose signature differs, each with a span in the file. It loads the
// packages the entries name (types only).
func (r *Real) CheckPureFile() []diag.Diagnostic {
	diags := append([]diag.Diagnostic(nil), r.pureSyntax...)
	diags = append(diags, r.validateEntries(r.projectPure)...)
	diag.Sort(diags)
	return diags
}

// validateEntries checks entries against their packages.
func (r *Real) validateEntries(entries []PureEntry) []diag.Diagnostic {
	if len(entries) == 0 {
		return nil
	}
	set := map[string]bool{}
	for _, e := range entries {
		set[e.Pkg] = true
	}
	var paths []string
	for p := range set {
		if validPath(p) == "" {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	loaded := map[string]*gotypes.Package{}
	if len(paths) > 0 {
		cfg := &packages.Config{Mode: packages.NeedName | packages.NeedTypes | packages.NeedImports | packages.NeedDeps, Dir: r.dir, Env: r.env, BuildFlags: r.cfg.BuildFlags, ParseFile: parseNoBodies}
		r.stats.goRuns.Add(1)
		roots, err := packages.Load(cfg, paths...)
		if err == nil {
			for _, lp := range roots {
				if lp.Types != nil && lp.Name != "" {
					loaded[lp.PkgPath] = lp.Types
				}
			}
		}
	}
	var diags []diag.Diagnostic
	for i := range entries {
		e := &entries[i]
		if code, msg := validateEntry(loaded, e); code != "" {
			diags = append(diags, diag.Diagnostic{Code: code, Severity: diag.Error, Message: msg, Span: e.Span})
		}
	}
	return diags
}
