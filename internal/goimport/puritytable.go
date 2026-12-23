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
	// Copied: the function is pure when each of its slice parameters is given
	// a Kelp array, which is copied for the call, and its type arguments are
	// types of immutable values. Pure implies nothing more is needed.
	Copied bool `json:"copied,omitempty"`
	// Fresh: as Copied, except that a result is a slice of immutable values
	// that nothing else holds, so that a call whose result is read at once,
	// and only then, is pure.
	Fresh bool `json:"fresh,omitempty"`
	// Slices lists the slice parameters, receiver not counted, that Copied
	// and Fresh are about.
	Slices []int `json:"slices,omitempty"`
	// ReadOnly lists the slice parameters, receiver not counted, that the
	// function does not write to.
	ReadOnly []int `json:"readOnly,omitempty"`
	// Keeps: a method that leaves its receiver as it is.
	Keeps bool `json:"keeps,omitempty"`
}

// purityTable holds the verdicts for one loaded root package: its
// exported functions, and the methods of every named type in its
// description, selected on a value of that type.
type purityTable struct {
	Funcs   map[string]verdict `json:"funcs"`
	Methods map[string]verdict `json:"methods"` // "pkg.Type.Method"
	// Constant holds the exported variables whose value never changes: they
	// are never written, and what they hold cannot be changed either.
	Constant map[string]bool `json:"constant,omitempty"`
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
// A variadic ...T counts as T: Kelp passes a fresh slice per call. A trailing
// error is no reason, because Kelp turns it into a failure. With copied, slice
// parameters of immutable values and type parameters are none either (see
// verdict.Copied), and with fresh neither are slice results (verdict.Fresh).
func (l *factList) signatureReason(f *gotypes.Func, copied, fresh bool) string {
	sig := f.Type().(*gotypes.Signature)
	if !copied && (sig.TypeParams().Len() > 0 || sig.RecvTypeParams().Len() > 0) {
		return "is generic"
	}
	fine := func(t gotypes.Type) bool {
		if _, ok := gotypes.Unalias(t).(*gotypes.TypeParam); ok && copied {
			return coreSlice(t) == nil
		}
		return l.immutable(t)
	}
	if r := sig.Recv(); r != nil && !l.immutable(r.Type()) {
		return fmt.Sprintf("the receiver has type %s (%s)", typeString(r.Type()), kindWord(r.Type()))
	}
	for i := 0; i < sig.Params().Len(); i++ {
		t := sig.Params().At(i).Type()
		if sig.Variadic() && i == sig.Params().Len()-1 {
			t = t.(*gotypes.Slice).Elem()
		}
		if e := coreSlice(t); copied && e != nil && fine(e) {
			continue
		}
		if !fine(t) {
			return fmt.Sprintf("parameter %d has type %s (%s)", i+1, typeString(t), kindWord(t))
		}
	}
	for i := 0; i < sig.Results().Len(); i++ {
		t := sig.Results().At(i).Type()
		if i == sig.Results().Len()-1 && isErrorType(t) {
			continue
		}
		if e := coreSlice(t); fresh && e != nil && fine(e) {
			continue
		}
		if !fine(t) {
			return fmt.Sprintf("result %d has type %s (%s)", i+1, typeString(t), kindWord(t))
		}
	}
	return ""
}

// coreSlice returns the element type of a slice type, or of a type parameter
// that stands for slices, S ~[]E; nil for any other type.
func coreSlice(t gotypes.Type) gotypes.Type {
	if tp, ok := gotypes.Unalias(t).(*gotypes.TypeParam); ok {
		it := tp.Constraint().Underlying().(*gotypes.Interface)
		if it.NumEmbeddeds() != 1 {
			return nil
		}
		t = it.EmbeddedType(0)
		if u, ok := t.(*gotypes.Union); ok {
			if u.Len() != 1 {
				return nil
			}
			t = u.Term(0).Type()
		}
	}
	if s, ok := t.Underlying().(*gotypes.Slice); ok {
		return s.Elem()
	}
	return nil
}

// verdict computes the Kelp-facing purity of a declared function.
func (a *analyzer) verdict(f *gotypes.Func) verdict {
	f = f.Origin()
	sig := f.Type().(*gotypes.Signature)
	s := a.summaryOf(f)
	var v verdict
	first := 0
	if sig.Recv() != nil {
		first = 1
		v.Keeps = s.readOnly(0)
	}
	for i := 0; i < sig.Params().Len(); i++ {
		variadic := sig.Variadic() && i == sig.Params().Len()-1
		if variadic || coreSlice(sig.Params().At(i).Type()) == nil {
			continue
		}
		v.Slices = append(v.Slices, i)
		if s.readOnly(first + i) {
			v.ReadOnly = append(v.ReadOnly, i)
		}
	}
	if isInterfaceMethod(f) {
		v.Why = "is an interface method (dynamic dispatch)"
		return v
	}
	listed := a.list.function(f) != nil
	// Writing a slice that was copied for the call is invisible, and so is
	// writing the one that holds variadic arguments.
	hidden := func(pos int) bool {
		return pos >= first && coreSlice(sig.Params().At(pos-first).Type()) != nil
	}
	quiet, invisible := s.effect == "" && len(s.callsParam) == 0, true
	for pos, w := range s.writes {
		if w && !listed && !(sig.Variadic() && pos == len(s.writes)-1) {
			quiet = false
			invisible = invisible && hidden(pos)
		}
	}
	bodyOK := quiet || listed
	if bodyOK || s.effect == "" && len(s.callsParam) == 0 && invisible {
		v.Copied = a.list.signatureReason(f, true, false) == ""
		v.Fresh = !v.Copied && a.list.signatureReason(f, true, true) == "" && !s.resultsShared(hidden)
	}
	why := a.list.signatureReason(f, false, false)
	// An effect in the body is the more fundamental reason, so it is
	// reported before a signature that is not made of immutable values.
	switch {
	case s.effect != "" && !listed:
		v.Why = s.effect
	case why != "":
		v.Why, v.BodyPure = why, bodyOK
	case listed:
		v.Pure, v.Listed = true, true
	case !bodyOK:
		v.Why = "writes memory it is given"
	default:
		v.Pure = true
	}
	return v
}

// buildTable computes the verdicts for one root package.
func buildTable(a *analyzer, lp *packages.Package, d *pkgDesc) *purityTable {
	t := &purityTable{Funcs: map[string]verdict{}, Methods: map[string]verdict{}, Constant: map[string]bool{}}
	for _, m := range d.Members {
		if v, ok := lp.Types.Scope().Lookup(m.Name).(*gotypes.Var); ok && a.constant(v) {
			t.Constant[m.Name] = true
		}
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
		imm := a.list.immutable(T)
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
			v.Copied, v.Fresh = v.Copied && imm, v.Fresh && imm
			if v.Pure && !imm {
				v = verdict{Why: fmt.Sprintf("the receiver type %s is not an immutable value (%s)", typeString(T), kindWord(T)), BodyPure: true, ReadOnly: v.ReadOnly, Keeps: v.Keeps}
			}
			t.Methods[td.key()+"."+s.Name] = v
		}
	}
	return t
}

// ---------------------------------------------------------------------------
// Importer side: lazy computation, cache, application to objects.

// ensurePurity returns the purity table of path, or nil when the package did
// not load. It makes those of all loaded packages in the same go command run.
// Loading another package drops the tables (install), so a caller uses the one
// returned here.
func (r *Real) ensurePurity(path string) *purityTable {
	table := func() *purityTable {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.pure[path]
	}
	if t := table(); t != nil {
		return t
	}
	r.loadMu.Lock()
	defer r.loadMu.Unlock()
	r.makePurity()
	return table()
}

// makePurity makes the missing tables. Callers hold loadMu.
func (r *Real) makePurity() {
	// Every package of the program is analysed at once: whether a variable is
	// ever written depends on all of them.
	r.mu.Lock()
	var todo []string
	missing := false
	for p, st := range r.pkgs {
		if st.err == nil && st.desc != nil {
			todo = append(todo, p)
			missing = missing || r.pure[p] == nil
		}
	}
	r.mu.Unlock()
	if !missing {
		return
	}
	sort.Strings(todo)
	if r.cfg.NoPurity {
		for _, p := range todo {
			r.setPure(p, &purityTable{Failed: "the purity analysis is disabled (Config.NoPurity)"})
		}
		return
	}
	if r.shipped != nil && !r.ownStdFacts() {
		tables := map[string]*purityTable{}
		for _, p := range todo {
			if tables[p] = r.shipped.table(p); tables[p] == nil {
				tables = nil
				break
			}
		}
		for p, t := range tables {
			r.setPure(p, t)
		}
		if tables != nil {
			return // the program uses the standard library only
		}
	}
	fp := r.fingerprint()
	if fp != "" {
		fp += "\x00" + strings.Join(todo, "\x00")
	}
	// An entry knows of changes in its own package and those below it only. One
	// that does not hold can make the others wrong, so all are used or none, and
	// none is seen before that is known: other modules are checked meanwhile.
	hits := map[string]*purityTable{}
	for _, p := range todo {
		if fp != "" {
			if t := r.purityGet(fp, p); t != nil {
				r.stats.pureHits.Add(1)
				hits[p] = t
				continue
			}
			r.stats.pureMisses.Add(1)
		}
	}
	if len(hits) < len(todo) {
		r.loadPurity(fp, todo)
		return
	}
	for p, t := range hits {
		r.setPure(p, t)
	}
}

// applyVerdict records a verdict on a function or method object.
func applyVerdict(o *types.GoObject, v verdict) {
	if o == nil || o.Func == nil {
		return
	}
	o.Func.Pure = v.Pure
	o.Func.PureCopied = v.Copied
	o.Func.PureFresh = v.Fresh
	o.Func.Slices = nil
	for _, i := range v.Slices {
		if o.Func.Context {
			i--
		}
		o.Func.Slices = append(o.Func.Slices, i)
	}
	o.MayWrite = o.PtrRecv && !v.Keeps
	for _, i := range v.ReadOnly {
		if o.Func.Context {
			i-- // the plan leaves the context out
		}
		if i >= 0 && i < len(o.Func.Params) {
			o.Func.Params[i].ReadOnly = true
		}
	}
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
	base := r.shipped
	if base != nil && r.ownStdFacts() {
		base = nil
	}
	if !r.analysePurity(fp, paths, base) {
		r.analysePurity(fp, paths, nil)
	}
}

// analysePurity is loadPurity with the summaries of the standard library
// that the compiler carries, base. It reports false when they do not hold
// for this program.
func (r *Real) analysePurity(fp string, paths []string, base *shippedStd) bool {
	parse := parseWithBodies
	if base != nil {
		std := filepath.Join(goroot(r.env), "src") + string(filepath.Separator)
		parse = func(fset *token.FileSet, filename string, src []byte) (*ast.File, error) {
			// Only a package whose summaries are there may lose its bodies: one
			// without either would look as if it did nothing.
			if rel, ok := strings.CutPrefix(filepath.Dir(filename)+string(filepath.Separator), std); ok {
				if base.summaries(filepath.ToSlash(strings.TrimSuffix(rel, string(filepath.Separator)))) != nil {
					return parseNoBodies(fset, filename, src)
				}
			}
			return parseWithBodies(fset, filename, src)
		}
	}
	cfg := &packages.Config{Mode: PurityMode, Dir: r.dir, Env: r.env, BuildFlags: r.cfg.BuildFlags, ParseFile: parse}
	r.stats.pureRuns.Add(1)
	roots, err := packages.Load(cfg, paths...)
	if err != nil {
		for _, p := range paths {
			r.setPure(p, &purityTable{Failed: "the purity analysis could not load the package: " + r.rel(err.Error())})
		}
		return true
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
	a.base = base
	if !a.analyze(roots) {
		return false
	}
	if r.analysed != nil {
		r.analysed(a)
	}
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
	return true
}

// validList is the purity list without entries that contradict a loaded
// package.
func (r *Real) validList(loaded map[string]*gotypes.Package) *factList {
	var keep []factEntry
	for _, es := range [][]factEntry{stdFactList(), r.projectFacts} {
		for _, e := range es {
			if _, ok := loaded[e.Pkg]; ok {
				if code, _ := validateEntry(loaded, &e); code != "" {
					continue
				}
			}
			keep = append(keep, e)
		}
	}
	return newFactList(keep)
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
	file := r.entryPath(r.purityKey(fp, path), "")
	data, err := os.ReadFile(file)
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

// loadProjectFacts reads kelp.facts from the project directory.
func (r *Real) loadProjectFacts() {
	src, err := os.ReadFile(filepath.Join(r.dir, FactsFileName))
	if err != nil {
		r.listHash = hashStrings("no kelp.facts")
	} else {
		r.projectFacts, r.factsSyntax = parseFacts(FactsFileName, src)
		r.listHash = hashStrings(string(src))
	}
	r.planner.Facts = newFactList(stdFactList(), r.projectFacts)
}

func hashStrings(s ...string) string {
	h := sha256.Sum256([]byte(strings.Join(s, "\x00")))
	return hex.EncodeToString(h[:])
}

// CheckFacts validates the project's kelp.facts: syntax errors, and entries
// whose package or member does not exist or whose signature differs, each
// with a span in the file. It loads the packages the entries name (types
// only).
func (r *Real) CheckFacts() []diag.Diagnostic {
	diags := append([]diag.Diagnostic(nil), r.factsSyntax...)
	diags = append(diags, r.validateEntries(r.projectFacts)...)
	diag.Sort(diags)
	return diags
}

// validateEntries checks entries against their packages.
func (r *Real) validateEntries(entries []factEntry) []diag.Diagnostic {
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
