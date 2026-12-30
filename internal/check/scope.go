package check

import (
	"fmt"
	"io/fs"
	"slices"
	"sort"
	"strings"

	"kelp"
	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/goimport"
	"kelp/internal/iface"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// checker is the state of one module check. It is used by one goroutine.
type checker struct {
	cfg    *Config
	mod    *syntax.Module
	name   string
	file   string
	deps   *iface.Reader // cfg.Deps, never nil
	supply types.Supply
	diags  []diag.Diagnostic

	// Namespaces.
	local     *scope                 // the module's own declarations
	prelude   *scope                 // the implicit Prelude, nil inside it
	imports   []*importInfo          // Kelp imports in source order
	quals     map[string]*importInfo // qualifier -> import
	goImports []*goImportInfo
	goQuals   map[string]*goImportInfo

	// Global tables by canonical name: local declarations and what was looked
	// up in other modules (dataOf, classByName, effectOf, instance), for exhaustiveness, instance resolution and supers.
	dataByQ   map[types.QName]*types.DataInfo
	classByQ  map[types.QName]*types.ClassInfo
	effectByQ map[types.QName]*types.EffectInfo
	instances map[types.InstanceID]*instEnt

	// Declarations of this module.
	aliases   []*localAlias
	datas     []*localData
	effDecls  []*localEffect
	classes   []*localClass
	insts     []*localInstance
	defs      []*topDef
	defByName map[string]*topDef

	iface *iface.Interface

	// IDs unique within the module for core locals, dictionary
	// parameters and handles.
	nextVar    int
	nextHandle int

	// Literals whose final form depends on their solved type.
	litCalls  map[*core.Call]litInfo
	litPats   map[*core.Lit]litInfo
	operators []*syntax.Binary // for messages
	// needs are what the functions checked so far need of their effects (unneeded.go).
	needs needs

	// replaced maps placeholders of deferred selections to their
	// resolution.
	replaced map[core.Expr]core.Expr

	// defaulted are the types that number literals decided.
	defaulted map[*types.Meta]bool
	// refused says more about the errors that are about an effect.
	refused []refusal
	// fitted is the expression whose type is being compared with the expected
	// one, for messages.
	fitted syntax.Expr
	lacked map[string]bool // parts of types without an instance, by place
	noted  map[string]bool // type variables explained as another language's type

	// hint is the type expected of the call that is checked next (hinted).
	hint types.Type

	// ready holds what was checked before its place in a call written out from
	// one with a dot, and homeScopes the names of the modules of types (dot.go).
	ready      map[syntax.Expr]inferred
	homeScopes map[string]*scope
	pipes      map[*syntax.Pipe]*pipeName // pipe.go

	// around is the call whose function is being looked up, for messages.
	around *syntax.Call

	// updates holds the record of a Go.update that is not written in place.
	updates map[*core.GoBuild]*core.Let
	// goRefs are the Go functions that wrappers were made of, and goVars the
	// wrappers that local names stand for (gofuncs.go).
	goRefs map[*core.Lambda]goRef
	goVars map[*core.Var]core.Expr
	// slices tells which Go slices only one call sees.
	slices goSlices

	// recVars are the variables of bound lambdas while their own bodies are
	// checked; the value says whether the lambda mentions itself.
	recVars map[*core.Var]bool

	reexports []iface.Reexport
	// leaned are the modules of the types of values whose functions were looked
	// for (unused.go).
	leaned map[string]bool

	// The body being checked, and where the last types were unified, for
	// the inclusions of rows that Unify hands over (types.Supply.Bound).
	body *body
	// unreported is a body that has a type nobody could work out. That comes
	// with an error, or the checker has a bug (Check).
	unreported *body
	// rounds is how often a loop that solves a body may look again, and gaveUp
	// is set when one did so more often.
	rounds int
	gaveUp bool
	// gaveNothing holds the "_ = e" that end a block where a value is expected.
	gaveNothing map[*syntax.BindStmt]bool
	at          diag.Span

	// Derived instances by class and type, the finished ones in order, and the
	// group being derived (derive.go).
	derived      map[string]*derivedInst
	derivedInsts []*core.Instance
	shapes       map[string]*viewShape          // by head
	finished     map[*core.Lambda]*core.Derived // view functions, by the unfinished one
	deriving     *derivation

	// neverIn caches mentionsNever by type constructor.
	neverIn map[types.QName]bool

	// For Each (each.go): whether the module has any, what tells them the fields
	// of types, the declarations of other modules that have one, by the original,
	// takesFields by type, and written types to check once all types are declared.
	hasEach    bool
	datasDone  bool
	fields     *types.Fields
	told       map[any]*iface.Decl
	recordArgs map[types.QName][]bool
	eachPlaces []eachUse
	badEach    map[string]bool // reported where they are written
}

// scope is one set of namespaces: types (declared types, aliases, effects,
// classes and built-in types share one namespace, so that a requirement can
// be classified by what its name resolves to) and values (functions,
// constants and variants). Operations and methods are reached through their
// effect or class only.
type scope struct {
	types  map[string]*typeEnt
	values map[string]*valueEnt

	// For what an imported module makes visible: names are looked up in it when
	// they are first asked for, so that deps knows which this module depends on.
	deps   *iface.Reader
	here   func(*iface.Decl) *iface.Decl // checker.here
	module string
	loaded map[string]bool
}

func newScope() *scope {
	return &scope{types: map[string]*typeEnt{}, values: map[string]*valueEnt{}}
}

// typ returns the type, effect or class of a name, or nil.
func (s *scope) typ(name string) *typeEnt {
	s.load(name)
	return s.types[name]
}

// value returns the function, constant or variant of a name, or nil.
func (s *scope) value(name string) *valueEnt {
	s.load(name)
	return s.values[name]
}

func (s *scope) typeNames() []string {
	s.loadAll()
	return keysOf(s.types)
}

func (s *scope) valueNames() []string {
	s.loadAll()
	return keysOf(s.values)
}

type typeEnt struct {
	q      types.QName
	con    *types.Con
	data   *types.DataInfo
	effect *types.EffectInfo
	alias  *types.AliasInfo
	lalias *localAlias // a local alias, expanded on demand
	class  *types.ClassInfo
	each   bool // the type operator Each (each.go)
	span   diag.Span
}

// what names the kind of entity for messages.
func (t *typeEnt) what() string {
	switch {
	case t.class != nil:
		return "class"
	case t.effect != nil:
		return "effect"
	case t.lalias != nil && t.lalias.decl.Kind == syntax.TypeRequirements:
		return "requirement alias"
	case t.alias != nil && types.KindOf(t.alias.Type) == types.Kind(types.KEffectRow):
		return "requirement alias"
	}
	return "type"
}

// member returns the operation or method of an effect or class, or nil.
func (t *typeEnt) member(name string) *valueEnt {
	switch {
	case t.effect != nil:
		for _, op := range t.effect.Ops {
			if op.Name == name {
				return &valueEnt{kind: valOp, q: t.effect.Name, effect: t.effect, op: op}
			}
		}
	case t.class != nil:
		for _, m := range t.class.Methods {
			if m.Name == name {
				return &valueEnt{kind: valMethod, q: t.class.Name, class: t.class, method: m}
			}
		}
	}
	return nil
}

func (t *typeEnt) memberNames() []string {
	var out []string
	if t.effect != nil {
		for _, op := range t.effect.Ops {
			out = append(out, op.Name)
		}
	}
	if t.class != nil {
		for _, m := range t.class.Methods {
			out = append(out, m.Name)
		}
	}
	return out
}

type valueKind uint8

const (
	valGlobal valueKind = iota
	valCtor
	valOp
	valMethod
)

type valueEnt struct {
	kind   valueKind
	q      types.QName
	scheme *types.Scheme // imported global
	def    *topDef       // local global
	data   *types.DataInfo
	ctor   *types.CtorInfo
	effect *types.EffectInfo
	op     *types.OpInfo
	class  *types.ClassInfo
	method *types.MethodInfo
	span   diag.Span
}

// key identifies the entity, so that the same entity reached through two
// imports is not ambiguous.
func (v *valueEnt) key() string {
	switch v.kind {
	case valCtor:
		return "c:" + v.data.Name.String() + "." + v.ctor.Name
	case valOp:
		return "o:" + v.effect.Name.String() + "." + v.op.Name
	case valMethod:
		return "m:" + v.class.Name.String() + "." + v.method.Name
	}
	return "g:" + v.q.String()
}

type importInfo struct {
	imp   *syntax.Import
	path  string
	qual  string
	scope *scope // everything the module makes visible
	open  *scope // the listed names, in scope unqualified
}

type goImportInfo struct {
	imp  *syntax.Import
	path string
	ok   bool
}

type instEnt struct {
	info  *types.InstanceInfo
	local *localInstance
}

func newChecker(cfg *Config, m *syntax.Module) *checker {
	c := &checker{
		cfg:         cfg,
		deps:        cfg.Deps,
		mod:         m,
		name:        cfg.Module,
		file:        m.File,
		rounds:      maxRounds,
		local:       newScope(),
		quals:       map[string]*importInfo{},
		goQuals:     map[string]*goImportInfo{},
		dataByQ:     map[types.QName]*types.DataInfo{},
		classByQ:    map[types.QName]*types.ClassInfo{},
		effectByQ:   map[types.QName]*types.EffectInfo{},
		instances:   map[types.InstanceID]*instEnt{},
		defByName:   map[string]*topDef{},
		litCalls:    map[*core.Call]litInfo{},
		litPats:     map[*core.Lit]litInfo{},
		updates:     map[*core.GoBuild]*core.Let{},
		replaced:    map[core.Expr]core.Expr{},
		recVars:     map[*core.Var]bool{},
		derived:     map[string]*derivedInst{},
		shapes:      map[string]*viewShape{},
		finished:    map[*core.Lambda]*core.Derived{},
		neverIn:     map[types.QName]bool{},
		fields:      &types.Fields{},
		told:        map[any]*iface.Decl{},
		recordArgs:  map[types.QName][]bool{},
		badEach:     map[string]bool{},
		leaned:      map[string]bool{},
		gaveNothing: map[*syntax.BindStmt]bool{},
	}
	if c.deps == nil {
		c.deps = iface.Of(nil)
	}
	c.supply.Bound = func(sub, sup *types.EffectRow, expected, actual types.Type) {
		if c.body == nil {
			return
		}
		span := c.at
		c.body.pending = append(c.body.pending, &pendingRow{row: sub, sup: sup, at: span,
			fail: func(err error) { c.mismatch(span, expected, actual, err) }})
	}
	c.supply.Later = func(expected, actual types.Type) func(error) {
		span := c.at
		return func(err error) { c.mismatch(span, expected, actual, err) }
	}
	c.supply.Excludes = c.notLiteral
	c.supply.Elsewhere = c.elsewhere
	if c.file == "" {
		c.file = m.Span().File
	}
	// Any module may declare an instance for a Go type, so two may.
	for _, in := range c.deps.Foreign() {
		prev := c.instances[in.ID]
		if prev == nil {
			c.instances[in.ID] = &instEnt{info: c.instanceHere(in)}
		} else {
			c.errorf(CodeDuplicateInstance, firstImport(m), "the modules %s and %s both declare an instance %s<%s>; a program may have only one",
				prev.info.Module, in.Module, in.ID.Class.Name, types.DefaultQualify(in.ID.Head))
		}
	}
	return c
}

// firstImport is where problems between imported modules are reported.
func firstImport(m *syntax.Module) diag.Span {
	if len(m.Imports) > 0 {
		return m.Imports[0].Span()
	}
	return m.Span()
}

// goInfo answers questions about Go types. A module without Go imports may
// have no importer; it can still name Go.Error, Go.Any and the basic types,
// which the empty table knows.
func (c *checker) goInfo() goimport.Importer {
	if c.cfg.Go == nil {
		return &goimport.Fake{}
	}
	return c.cfg.Go
}

func (c *checker) q(name string) types.QName { return types.QName{Module: c.name, Name: name} }

// effectCon returns the constructor of an effect's labels.
func effectCon(e *types.EffectInfo) *types.Con {
	ks := make([]types.Kind, len(e.Params))
	for i, p := range e.Params {
		ks[i] = p.Kind
	}
	return &types.Con{Name: e.Name, Kind: types.Arrow(types.KEffect, ks...)}
}

// scopeOf returns the namespaces of what a module makes visible. The
// constructors of opaque types are included, so that using one gives a
// message that says so.
func (c *checker) scopeOf(module string) *scope {
	s := newScope()
	s.deps, s.here, s.module, s.loaded = c.deps, c.here, module, map[string]bool{}
	return s
}

func (s *scope) load(name string) {
	if s.deps == nil || s.loaded[name] {
		return
	}
	s.loaded[name] = true
	t, v := s.deps.Visible(s.module, name)
	t, v = s.here(t), s.here(v)
	switch {
	case t == nil:
	case t.Alias != nil:
		s.types[name] = &typeEnt{q: t.Alias.Name, alias: t.Alias}
	case t.Data != nil:
		s.types[name] = &typeEnt{q: t.Data.Name, con: t.Data.Con(), data: t.Data}
	case t.Effect != nil:
		s.types[name] = &typeEnt{q: t.Effect.Name, con: effectCon(t.Effect), effect: t.Effect}
	case t.Class != nil:
		s.types[name] = &typeEnt{q: t.Class.Name, class: t.Class}
	}
	switch {
	case v == nil:
	case v.Ctor != nil:
		s.values[name] = &valueEnt{kind: valCtor, q: v.Data.Name, data: v.Data, ctor: v.Ctor}
	default:
		s.values[name] = &valueEnt{kind: valGlobal, q: types.QName{Module: v.Module, Name: v.Value.Name}, scheme: v.Value.Scheme}
	}
}

// loadAll loads every name, for what is said about a name that is unknown.
func (s *scope) loadAll() {
	if s.deps == nil {
		return
	}
	all := func(i *iface.Interface, only func(string) bool) {
		if i == nil {
			return
		}
		load := func(name string) {
			if only(name) {
				s.load(name)
			}
		}
		for _, a := range i.Aliases {
			load(a.Name.Name)
		}
		for _, d := range i.Data {
			for _, ct := range d.Ctors {
				if only(d.Name.Name) {
					s.load(ct.Name)
				}
			}
			load(d.Name.Name)
		}
		for _, e := range i.Effects {
			load(e.Name.Name)
		}
		for _, cl := range i.Classes {
			load(cl.Name.Name)
		}
		for _, v := range i.Values {
			load(v.Name)
		}
	}
	i := s.deps.Module(s.module)
	all(i, func(name string) bool { return !iface.Hidden(name) })
	if i != nil {
		for _, r := range i.Reexports {
			all(s.deps.Module(r.Module), func(name string) bool { return name == r.Name })
		}
	}
}

// dataOf returns the descriptor of a data type of this or any other module, or
// nil.
func (c *checker) dataOf(q types.QName) *types.DataInfo {
	d, ok := c.dataByQ[q]
	if !ok {
		if o := c.elsewhereDecl(q); o != nil {
			d = o.Data
		}
		c.dataByQ[q] = d
	}
	return d
}

func (c *checker) classByName(q types.QName) *types.ClassInfo {
	cl, ok := c.classByQ[q]
	if !ok {
		if o := c.elsewhereDecl(q); o != nil {
			cl = o.Class
		}
		c.classByQ[q] = cl
	}
	return cl
}

func (c *checker) effectOf(q types.QName) *types.EffectInfo {
	e, ok := c.effectByQ[q]
	if !ok {
		if o := c.elsewhereDecl(q); o != nil {
			e = o.Effect
		}
		c.effectByQ[q] = e
	}
	return e
}

func (c *checker) elsewhereDecl(q types.QName) *iface.Decl {
	if q.Module == "" || q.Module == c.name || strings.HasPrefix(q.Module, types.GoModulePrefix) {
		return nil
	}
	return c.here(c.deps.Type(q))
}

// instance returns an instance of this or any other module, or nil.
func (c *checker) instance(id types.InstanceID) *instEnt {
	in, ok := c.instances[id]
	if !ok {
		if info := c.deps.Instance(id); info != nil {
			in = &instEnt{info: c.instanceHere(info)}
		}
		c.instances[id] = in
	}
	return in
}

// add copies a name from another scope: a type with its variants, an
// effect, a class, or a function or constant.
func (s *scope) add(from *scope, name string) {
	t := from.typ(name)
	if t == nil {
		if v := from.value(name); v != nil && v.kind == valGlobal {
			s.values[name] = v
		}
		return
	}
	s.types[name] = t
	if t.data != nil {
		for _, ct := range t.data.Ctors {
			if v := from.value(ct.Name); v != nil && v.data == t.data {
				s.values[ct.Name] = v
			}
		}
	}
}

// resolveImports sets up the import scopes and reports missing modules,
// clashing qualifiers and unknown listed names.
func (c *checker) resolveImports() {
	if c.name != types.PreludeModule {
		if c.deps.Has(types.PreludeModule) {
			c.prelude = c.scopeOf(types.PreludeModule)
			c.prelude.loaded["Each"] = true
			c.prelude.types["Each"] = &typeEnt{q: types.QName{Module: types.PreludeModule, Name: "Each"}, each: true}
		} else {
			c.errorf(CodeUnknownImport, c.mod.Span(), "the standard prelude %s is not available", types.PreludeModule)
		}
	}
	seenQual := map[string]diag.Span{}
	for i := range c.mod.Imports {
		im := &c.mod.Imports[i]
		if im.Kind == syntax.ImportJS {
			c.add(diag.Errorf(CodeJSImport, im.Span(), "import js is reserved for the JavaScript backend, which does not exist yet").
				WithNote("Kelp modules and Go packages (import go) can be imported"))
			continue
		}
		if im.Kind == syntax.ImportGo {
			info := &goImportInfo{imp: im, path: im.Path}
			c.goImports = append(c.goImports, info)
			if prev, dup := seenQual[im.Alias]; dup {
				c.add(diag.Errorf(CodeDuplicateDefinition, im.AliasSpan, "the qualifier %s is used by two imports", im.Alias).
					WithRelated(prev, "first used here"))
				continue
			}
			seenQual[im.Alias] = im.AliasSpan
			c.goQuals[im.Alias] = info
			if c.cfg.Go == nil {
				c.errorf(CodeUnknownImport, im.PathSpan, "Go package %q cannot be loaded: no Go importer is configured", im.Path)
				continue
			}
			if _, err := c.cfg.Go.Package(im.Path); err != nil {
				c.goError(err, im.PathSpan)
				continue
			}
			info.ok = true
			continue
		}
		if im.Path == c.name || !c.deps.Has(im.Path) {
			d := diag.Errorf(CodeUnknownImport, im.PathSpan, "module %s is not available", im.Path)
			if hint := ModuleHint(im.Path); hint != "" {
				d = d.WithNote("%s", hint)
			}
			c.add(d)
			continue
		}
		info := &importInfo{imp: im, path: im.Path, qual: im.Qualifier(), scope: c.scopeOf(im.Path), open: newScope()}
		c.imports = append(c.imports, info)
		qs := im.AliasSpan
		if !qs.IsValid() {
			qs = im.PathSpan
		}
		if prev, dup := seenQual[info.qual]; dup {
			d := diag.Errorf(CodeDuplicateDefinition, qs, "the qualifier %s is used by two imports", info.qual).
				WithRelated(prev, "first used here").
				WithNote("%s", sameQualifierNote(c.quals[info.qual], info))
			c.add(c.oneImport(d, c.quals[info.qual], info))
		} else {
			seenQual[info.qual] = qs
			c.quals[info.qual] = info
		}
		for _, n := range im.Names {
			c.listName(info, n)
		}
	}
}

// listName brings one name of an import list into scope, and records it
// when the import is a re-export.
func (c *checker) listName(info *importInfo, n *syntax.Name) {
	t, v := info.scope.typ(n.Text), info.scope.value(n.Text)
	switch {
	case t != nil:
		info.open.add(info.scope, n.Text)
		if info.imp.Export {
			c.reexports = append(c.reexports, iface.Reexport{Name: n.Text, Module: t.q.Module})
		}
	case v != nil && v.kind == valGlobal && info.imp.Export:
		c.reexports = append(c.reexports, iface.Reexport{Name: n.Text, Module: v.q.Module})
	case v != nil && v.kind == valCtor:
		c.add(diag.Errorf(CodeNotExported, n.Span(), "%s is a variant of the type %s, and variants are not listed", n.Text, v.data.Name.Name).
			WithNote("a listed type brings its variants").
			WithFix("list the type", diag.TextEdit{Span: n.Span(), NewText: v.data.Name.Name}))
	default:
		d := c.notVisible(n.Span(), info.path, "name", n.Text)
		if h, ok := c.listedElsewhere(d, info, n); ok {
			c.add(h)
			return
		}
		c.add(c.suggest(d, n.Span(), n.Text, info.scope.typeNames()))
	}
}

// listedElsewhere explains a name in the list of the wrong import: a module uses
// the types of others and does not hand them on.
func (c *checker) listedElsewhere(d diag.Diagnostic, info *importInfo, n *syntax.Name) (diag.Diagnostic, bool) {
	for i := range c.mod.Imports {
		im := &c.mod.Imports[i]
		if im.Kind == syntax.ImportJS || im.Kind == syntax.ImportGo || im.Path == info.path || c.deps.Module(im.Path) == nil {
			continue
		}
		s := c.scopeOf(im.Path)
		if s == nil || s.typ(n.Text) == nil {
			continue
		}
		d = d.WithNote("%s is declared in %s, which is imported, too: list it there", n.Text, im.Path)
		names := info.imp.Names
		at := slices.Index(names, n)
		cut := diag.TextEdit{Span: diag.Span{File: n.Span().File}}
		switch {
		case at < 0:
			return d, true
		case at > 0:
			cut.Span.Start, cut.Span.End = names[at-1].Span().End, n.Span().End
		case len(names) > 1:
			cut.Span.Start, cut.Span.End = n.Span().Start, names[1].Span().Start
		default:
			cut.Span.Start, cut.Span.End = info.imp.PathSpan.End, info.imp.Span().End
			if info.imp.AliasSpan.IsValid() {
				cut.Span.Start = info.imp.AliasSpan.End
			}
		}
		edits := []diag.TextEdit{cut}
		if !slices.ContainsFunc(im.Names, func(o *syntax.Name) bool { return o.Text == n.Text }) {
			edits = append(edits, listEdit(im, n.Text))
		}
		return d.WithFix("list "+n.Text+" in the import of "+im.Path, edits...), true
	}
	return d, false
}

// listEdit adds a name to the list of an import.
func listEdit(im *syntax.Import, name string) diag.TextEdit {
	switch {
	case len(im.Names) > 0:
		at := im.Names[len(im.Names)-1].Span()
		return insertAt(at.File, at.End, ", "+name)
	case im.AliasSpan.IsValid():
		return insertAt(im.AliasSpan.File, im.AliasSpan.End, " ("+name+")")
	default:
		return insertAt(im.PathSpan.File, im.PathSpan.End, " ("+name+")")
	}
}

// notVisible reports a name that a module does not have or keeps private.
func (c *checker) notVisible(span diag.Span, module, what, name string) diag.Diagnostic {
	if syntax.IsPrivateName(name) {
		return diag.Errorf(CodeNotExported, span, "%s is private to the module %s", name, module).
			WithNote("a top-level name that begins with _ is visible only in the module that declares it")
	}
	if what == "name" {
		return diag.Errorf(CodeNotExported, span, "module %s does not declare %s", module, name)
	}
	return diag.Errorf(CodeNotExported, span, "module %s has no %s named %s", module, what, name)
}

// lookupIn finds an unqualified or qualified name in one namespace. get
// selects the entity of a scope. It reports unknown, ambiguous and
// invisible names at the name's span and returns false after reporting.
// hint, when set, may improve the report of an unknown unqualified name; it
// returns false to leave the default suggestion.
func lookupIn[T any](c *checker, q *syntax.QualName, what string, get func(*scope) T, isNil func(T) bool, key func(T) string,
	candidates func(*scope) []string, hint func(diag.Diagnostic) (diag.Diagnostic, bool)) (T, bool) {
	var zero T
	if q.Qualifier != "" {
		info := c.quals[q.Qualifier]
		if info == nil && q.Qualifier == preludeQualifier && c.prelude != nil {
			// A prelude name hidden by a local one stays reachable as
			// Prelude.name (SPEC.md section 3).
			if v := get(c.prelude); !isNil(v) {
				return v, true
			}
			d := diag.Errorf(CodeNotExported, q.NameSpan, "the prelude has no %s named %s", what, q.Name)
			c.add(c.suggest(d, q.NameSpan, q.Name, candidates(c.prelude)))
			return zero, false
		}
		if info == nil {
			if _, isGo := c.goQuals[q.Qualifier]; isGo {
				return zero, false // caller handles Go qualifiers
			}
			c.add(c.unknownQualifier(q))
			return zero, false
		}
		v := get(info.scope)
		if isNil(v) {
			d := c.notVisible(q.NameSpan, info.path, what, q.Name)
			c.add(c.suggest(d, q.NameSpan, q.Name, candidates(info.scope)))
			return zero, false
		}
		return v, true
	}
	if v := get(c.local); !isNil(v) {
		return v, true
	}
	var found []T
	var from []*importInfo
	for _, info := range c.imports {
		v := get(info.open)
		if isNil(v) {
			continue
		}
		dup := false
		for _, f := range found {
			if key(f) == key(v) {
				dup = true
			}
		}
		if !dup {
			found = append(found, v)
			from = append(from, info)
		}
	}
	if len(found) > 1 {
		d := diag.Errorf(CodeAmbiguousName, q.Span(), "the name %s is ambiguous: it is imported from %s and %s", q.Name, from[0].path, from[1].path)
		d = d.WithNote("qualify it, as %s.%s or %s.%s", from[0].qual, q.Name, from[1].qual, q.Name)
		c.add(d)
		return zero, false
	}
	if len(found) == 1 {
		return found[0], true
	}
	if c.prelude != nil {
		if v := get(c.prelude); !isNil(v) {
			return v, true
		}
	}
	d := diag.Errorf(CodeUnknownName, q.Span(), "unknown %s %s", what, q.Name)
	if hint != nil {
		if h, ok := hint(d); ok {
			c.add(h)
			return zero, false
		}
	}
	cands := candidates(c.local)
	if c.prelude != nil {
		cands = append(cands, candidates(c.prelude)...)
	}
	for _, info := range c.imports {
		cands = append(cands, candidates(info.open)...)
	}
	c.add(c.suggest(d, q.Span(), q.Name, cands))
	return zero, false
}

// findType resolves an unqualified type, effect or class name without
// reporting anything; nil when it is unknown or ambiguous.
func (c *checker) findType(name string) *typeEnt {
	if t := c.local.typ(name); t != nil {
		return t
	}
	var found *typeEnt
	for _, info := range c.imports {
		if t := info.open.typ(name); t != nil {
			if found != nil && found.q != t.q {
				return nil
			}
			found = t
		}
	}
	if found == nil && c.prelude != nil {
		found = c.prelude.typ(name)
	}
	return found
}

func (c *checker) unknownQualifier(q *syntax.QualName) diag.Diagnostic {
	d := diag.Errorf(CodeUnknownName, q.QualSpan, "unknown module qualifier %s", q.Qualifier)
	if !q.IsUpper() {
		d.Message = fmt.Sprintf("%s is not a module, an effect or a class in scope", q.Qualifier)
	}
	var cands []string
	for k := range c.quals {
		cands = append(cands, k)
	}
	for k := range c.goQuals {
		cands = append(cands, k)
	}
	if !q.IsUpper() {
		c.eachType(func(name string, t *typeEnt, _ string) {
			if t.effect != nil || t.class != nil {
				cands = append(cands, name)
			}
		})
	}
	if h, ok := c.qualifierNote(d, q); ok {
		return h
	}
	if !q.IsUpper() {
		if h, ok := c.foreignMember(d, q); ok {
			return h
		}
	}
	if v := c.valueNamed(q.Qualifier); !q.IsUpper() && v != nil && v.kind == valCtor && len(v.ctor.Fields) == 0 {
		return d.WithNote("%s is a value, and a name with a capital before a dot is a module, an effect or a class: a value of one word has parentheses there, (%s).%s", q.Qualifier, q.Qualifier, q.Name).
			WithFix("write ("+q.Qualifier+")", c.wrap(q.QualSpan, "(", ")")...)
	}
	d = c.suggest(d, q.QualSpan, q.Qualifier, cands)
	if d.Fix != nil {
		return d
	}
	if _, ok := stdIndex()[q.Qualifier]; ok {
		_, edits, ok := c.importStd(q.Qualifier)
		if d = d.WithNote("import the module first: import Std.%s", q.Qualifier); ok && !strings.Contains(d.Message, "no ") && c.stdHas(q) {
			d = d.WithFix("import Std."+q.Qualifier, edits...)
		}
		return d
	}
	if _, err := fs.Stat(kelp.LibFS, "lib/Lib/"+q.Qualifier+".kelp"); err == nil {
		return d.WithNote("import the module first: import Lib.%s", q.Qualifier).
			WithFix("import Lib."+q.Qualifier, c.addImport("import Lib."+q.Qualifier))
	}
	return d.WithNote("a module is imported before it is used: import Shop.%s, for the file Shop/%s.kelp, gives %s.name", q.Qualifier, q.Qualifier, q.Qualifier)
}

// sameQualifierNote says what to do about two imports with one qualifier.
// oneImport adds the fix that makes one line of two imports of a module.
func (c *checker) oneImport(d diag.Diagnostic, first, second *importInfo) diag.Diagnostic {
	if first == nil || first.path != second.path {
		return d
	}
	a, b := first.imp, second.imp
	one := c.mod.Text(a.Span())
	switch {
	case len(a.Names) == 0:
		one = c.mod.Text(b.Span())
	case len(b.Names) > 0:
		has := map[string]bool{}
		for _, n := range a.Names {
			has[n.Text] = true
		}
		for _, n := range b.Names {
			if !has[n.Text] {
				one = strings.TrimSuffix(one, ")") + ", " + n.Text + ")"
			}
		}
	}
	end := b.Span().End
	line := diag.Pos{Offset: end.Offset + 1, Line: end.Line + 1, Col: 1}
	if line.Offset > c.mod.Span().End.Offset || c.mod.Text(diag.Span{Start: end, End: line}) != "\n" {
		return d // a comment, or another statement of its line
	}
	return d.WithFix("write "+one+" once", c.replace(a.Span().Start, a.Span().End, one), c.replace(b.Span().Start, line, ""))
}

func sameQualifierNote(first, second *importInfo) string {
	if first != nil && first.path == second.path {
		return fmt.Sprintf("one line does both: `import %s (Name)` brings the listed names and the qualifier %s", second.path, second.qual)
	}
	return "give one of them an alias with `as`"
}

// qualifierNote explains a qualifier that is a name an import brings or could
// bring; ok is false when it is neither.
func (c *checker) qualifierNote(d diag.Diagnostic, q *syntax.QualName) (diag.Diagnostic, bool) {
	t := c.findType(q.Qualifier)
	if t != nil && t.data != nil {
		if h, ok := c.typeModuleNote(d, q, t.data); ok {
			return h, true
		}
	}
	// A type written as if it were the module of its variants.
	if t != nil && t.data != nil && slices.ContainsFunc(t.data.Ctors, func(ct *types.CtorInfo) bool { return ct.Name == q.Name }) {
		how := q.Name
		for _, info := range c.imports {
			if info.path == t.data.Name.Module {
				how = info.qual + "." + q.Name
				break
			}
		}
		return d.WithNote("%s is a type, not a module: write %s", q.Qualifier, how), true
	}
	// A type written as if it were the module that it is from.
	for _, info := range c.imports {
		if o := info.scope.typ(q.Qualifier); o != nil && o.data != nil && info.scope.value(q.Name) != nil {
			return d.WithNote("%s is a type; its module is %s", q.Qualifier, info.path).
				WithFix("write "+info.qual+"."+q.Name, diag.TextEdit{Span: q.QualSpan, NewText: info.qual}), true
		}
	}
	if t != nil && t.data != nil {
		if t.data.Name.Module == c.name && c.local.value(q.Name) != nil {
			return d.WithNote("%s is a type of this module, whose own functions are called by their name alone: %s", q.Qualifier, q.Name), true
		}
	}
	// A name of an imported module that the import does not list.
	return c.unlisted(d, q.Qualifier)
}

// typeModules are the built-in types of the prelude whose functions are in a
// module of the standard library with the type's name, Std.Array for Array.
var typeModules = map[string]bool{
	"Array": true, "Char": true, "String": true, "Float": true, "Float32": true,
	"Int": true, "Int8": true, "Int16": true, "Int32": true,
	"UInt8": true, "UInt16": true, "UInt32": true, "UInt64": true,
}

// typeModuleNote explains "Array.length" where Array is the built-in type:
// the module is not imported, or is imported under another name. ok is false
// when the module has no such function, as Array.map.
func (c *checker) typeModuleNote(d diag.Diagnostic, q *syntax.QualName, data *types.DataInfo) (diag.Diagnostic, bool) {
	name := data.Name.Name
	if q.IsUpper() || data.Name.Module != types.PreludeModule || !typeModules[name] || !c.stdHas(q) {
		return d, false
	}
	path := "Std." + name
	if path == c.name {
		return d, false
	}
	for _, info := range c.imports {
		if info.path == path {
			full := info.qual + "." + q.Name
			return d.WithNote("the module %s is imported as %s: write %s", path, info.qual, full).
				WithFix("write "+full, diag.TextEdit{Span: q.Span(), NewText: full}), true
		}
	}
	line := "import " + path
	return d.WithNote("%s is a type; the functions of the module %s need `%s`", name, path, line).
		WithFix("add "+line, c.addImport(line)), true
}

// addImport inserts an import line: after the last import, or else before
// the first declaration and the comment lines directly above it.
func (c *checker) addImport(line string) diag.TextEdit {
	if n := len(c.mod.Imports); n > 0 {
		at := c.mod.Imports[n-1].Span()
		// A comment at the end of that line stays on it.
		for _, cm := range c.mod.Comments {
			if s := cm.Span(); s.Start.Line == at.End.Line && s.Start.Offset >= at.End.Offset {
				at = s
			}
		}
		return insertAt(at.File, at.End, "\n"+line)
	}
	at := c.mod.Decls[0].Span()
	first := at.Start
	for i := len(c.mod.Comments) - 1; i >= 0; i-- {
		if s := c.mod.Comments[i].Span(); s.Start.Line == first.Line-1 {
			first = s.Start
		}
	}
	return insertAt(at.File, first, line+"\n\n")
}

func insertAt(file string, pos diag.Pos, text string) diag.TextEdit {
	return diag.TextEdit{Span: diag.Span{File: file, Start: pos, End: pos}, NewText: text}
}

// unlisted explains a type, effect or class written bare that an imported
// module has and its import does not list; ok is false when there is none.
func (c *checker) unlisted(d diag.Diagnostic, name string) (diag.Diagnostic, bool) {
	if syntax.IsPrivateName(name) {
		return d, false
	}
	var found []*importInfo
	seen := map[types.QName]bool{}
	for _, info := range c.imports {
		if t := info.scope.typ(name); t != nil && !seen[t.q] {
			seen[t.q] = true
			found = append(found, info)
		}
	}
	for _, info := range found {
		var names []string
		for _, n := range info.imp.Names {
			names = append(names, n.Text)
		}
		line := fmt.Sprintf("import %s (%s)", info.path, strings.Join(append(names, name), ", "))
		if info.imp.Alias != "" {
			line = fmt.Sprintf("import %s as %s (%s)", info.path, info.imp.Alias, strings.Join(append(names, name), ", "))
		}
		if info.imp.Export {
			line = "export " + line
		}
		d = d.WithNote("the module %s has %s: add it to the import's list, `%s`", info.path, name, line)
	}
	// With two modules to choose from there is no one fix.
	if len(found) == 1 {
		d = d.WithFix(fmt.Sprintf("add %s to the import of %s", name, found[0].path), listEdit(found[0].imp, name))
	}
	return d, len(found) > 0
}

// stdHas reports whether the standard module that q names has q's name.
func (c *checker) stdHas(q *syntax.QualName) bool {
	m := stdIndex()[q.Qualifier]
	return m.values[q.Name] || m.types[q.Name]
}

// keysOf lists the names of a namespace that source can spell, sorted.
func keysOf[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		if k != types.Unit.Name.Name {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// eachType visits every type, effect and class in scope unqualified, in a
// deterministic order: this module's, the imports' and the prelude's.
// module is "" for a name that is written bare.
func (c *checker) eachType(f func(name string, t *typeEnt, qual string)) {
	visit := func(s *scope, qual string) {
		for _, n := range s.typeNames() {
			f(n, s.typ(n), qual)
		}
	}
	visit(c.local, "")
	for _, info := range c.imports {
		visit(info.open, "")
	}
	if c.prelude != nil {
		visit(c.prelude, "")
	}
	for _, info := range c.imports {
		visit(info.scope, info.qual+".")
	}
}

// lookupValue resolves a function, constant, variant, operation or method.
// Operations are written with their effect, methods with their class and
// functions with their module, except this module's own and the prelude's.
func (c *checker) lookupValue(q *syntax.QualName) (*valueEnt, bool) {
	if q.Qualifier != "" && !q.IsUpper() {
		return c.lookupMember(q)
	}
	what := "function or constant"
	if q.IsUpper() {
		what = "variant"
	}
	if q.Qualifier == "" && what != "variant" {
		what = "name"
	}
	return lookupIn(c, q, what, func(s *scope) *valueEnt { return s.value(q.Name) },
		func(v *valueEnt) bool { return v == nil }, (*valueEnt).key,
		func(s *scope) []string { return namesLike(s.valueNames(), q.IsUpper()) },
		func(d diag.Diagnostic) (diag.Diagnostic, bool) { return c.bareNameHint(d, q) })
}

func namesLike(names []string, upper bool) []string {
	var out []string
	for _, n := range names {
		if syntax.IsUpperName(n) == upper {
			out = append(out, n)
		}
	}
	return out
}

// bareNameHint explains an unknown bare name that exists behind a
// qualifier: an operation without its effect, a method without its class, a
// function without its module, or a type used as a value.
func (c *checker) bareNameHint(d diag.Diagnostic, q *syntax.QualName) (diag.Diagnostic, bool) {
	if q.IsUpper() {
		if t := c.findType(q.Name); t != nil {
			d.Message = fmt.Sprintf("%s is a %s, not a value", q.Name, t.what())
			switch q.Name {
			case "String":
				return d.WithNote("value.show() is the text of a value; inside a string, \"n is ${n}\" does the same"), true
			case "Array":
				return d.WithNote("an array is written [first, second]; Array.repeat(x, n) and Array.range(0, n) make longer ones, with import Std.Array"), true
			case "Map", "Set":
				return d.WithNote("%s.fromArray(...) makes one, and Empty.empty() one without entries", q.Name), true
			case "Int", "Float":
				return d.WithNote("a conversion is a function: Float.fromInt(n), Float.truncate(x), Int.parse(text), each with its import"), true
			}
			if t.effect != nil || t.class != nil {
				d = d.WithNote("use one of its members, as in %s.name", q.Name)
			}
			return d, true
		}
		for _, info := range c.imports {
			if v := info.scope.value(q.Name); v != nil && v.kind == valCtor {
				full := info.qual + "." + q.Name
				return d.WithNote("%s is a variant of %s.%s; write %s, or list %s in the import", q.Name, info.qual, v.data.Name.Name, full, v.data.Name.Name).
					WithFix("write "+full, diag.TextEdit{Span: q.Span(), NewText: full}), true
			}
		}
		return c.foreignVariant(d, q.Name, q.Span())
	}
	full, what := "", ""
	c.eachType(func(name string, t *typeEnt, qual string) {
		if full != "" || t.member(q.Name) == nil {
			return
		}
		full = qual + name + "." + q.Name
		what = "an operation of the effect " + qual + name
		if t.class != nil {
			what = "a method of the class " + qual + name
		}
	})
	for _, info := range c.imports {
		if v := info.scope.value(q.Name); full == "" && v != nil && v.kind == valGlobal {
			full = info.qual + "." + q.Name
			what = "a name of the module " + info.path
		}
	}
	if full == "" || q.Name == "raise" {
		return c.foreignValue(d, q.Name, q.Span())
	}
	return d.WithNote("%s is %s, which is always written: %s", q.Name, what, full).
		WithFix("write "+full, diag.TextEdit{Span: q.Span(), NewText: full}), true
}

// lookupMember resolves "X.name", where X is an effect, a class or a
// module; a module and an effect may share the name X.
func (c *checker) lookupMember(q *syntax.QualName) (*valueEnt, bool) {
	t := c.findType(q.Qualifier)
	if t != nil && t.effect == nil && t.class == nil {
		t = nil
	}
	mod := c.quals[q.Qualifier]
	var scope *scope
	switch {
	case mod != nil:
		scope = mod.scope
	case q.Qualifier == preludeQualifier:
		scope = c.prelude
	}
	path := types.PreludeModule
	if mod != nil {
		path = mod.path
	}
	var a, b *valueEnt
	if t != nil {
		a = t.member(q.Name)
	}
	if scope != nil {
		b = scope.value(q.Name)
	}
	switch {
	case a != nil && b != nil:
		c.add(diag.Errorf(CodeAmbiguousName, q.Span(), "%s is ambiguous: the %s %s and the module %s both have %s", q.String(), t.what(), q.Qualifier, path, q.Name).
			WithNote("import the module under another name with `as`"))
		return nil, false
	case a != nil:
		return a, true
	case b != nil:
		return b, true
	case t != nil:
		what := "operation"
		if t.class != nil {
			what = "method"
		}
		d := diag.Errorf(CodeUnknownName, q.NameSpan, "the %s %s has no %s %s", t.what(), q.Qualifier, what, q.Name)
		cands := t.memberNames()
		if mod != nil {
			d.Message += fmt.Sprintf(", and the module %s has no function of that name", mod.path)
			cands = append(cands, namesLike(scope.valueNames(), false)...)
		}
		if mod == nil && stdIndex()[q.Qualifier].values[q.Name] {
			d = c.renamed(d, q.Name, q.String(), q.Span()) // Test.forAll, of Std.Test
		} else if note, fix := effectHabit(q); note != "" {
			if d = d.WithNote("%s", note); fix != "" {
				d = d.WithFix("write "+fix, diag.TextEdit{Span: q.Span(), NewText: fix})
			}
		} else if h, ok := c.foreignMember(d, q); ok && t.effect == nil {
			d = h
		} else {
			d = c.suggest(d, q.NameSpan, q.Name, cands)
		}
		c.add(d)
		return nil, false
	case scope == nil:
		c.add(c.unknownQualifier(q))
		return nil, false
	}
	d := c.notVisible(q.NameSpan, path, "function or constant", q.Name)
	// The operation of an effect that shares the module's name, or of any
	// other effect or class of the module.
	for _, n := range scope.typeNames() {
		if scope.typ(n).member(q.Name) == nil {
			continue
		}
		c.add(d.WithNote("%s is a member of the %s %s: write %s.%s.%s, or list %s in the import and write %s.%s",
			q.Name, scope.typ(n).what(), n, q.Qualifier, n, q.Name, n, n, q.Name).
			WithFix("write "+q.Qualifier+"."+n+"."+q.Name, diag.TextEdit{Span: q.QualSpan, NewText: q.Qualifier + "." + n}))
		return nil, false
	}
	if h, ok := c.foreignMember(d, q); ok {
		d = h
	} else {
		d = c.suggest(d, q.NameSpan, q.Name, namesLike(scope.valueNames(), false))
	}
	c.add(d)
	return nil, false
}

// lookupSelected resolves "Repo.Users.find", the operation or method of an
// effect or class named through its module; nil when sel is an ordinary
// selection. ok is false after an error.
func (c *checker) lookupSelected(sel *syntax.Select) (ent *valueEnt, ok bool) {
	id, isIdent := sel.X.(*syntax.Ident)
	if !isIdent || !id.Name.IsUpper() || id.Name.Qualifier == "" {
		return nil, true
	}
	var s *scope
	if info := c.quals[id.Name.Qualifier]; info != nil {
		s = info.scope
	} else if id.Name.Qualifier == preludeQualifier {
		s = c.prelude
	}
	if s == nil {
		return nil, true
	}
	t := s.typ(id.Name.Name)
	if t == nil || (t.effect == nil && t.class == nil) {
		return nil, true
	}
	if ent := t.member(sel.Name); ent != nil {
		return ent, true
	}
	d := diag.Errorf(CodeUnknownName, sel.NameSpan, "the %s %s has no member %s", t.what(), id.Name.String(), sel.Name)
	c.add(c.suggest(d, sel.NameSpan, sel.Name, t.memberNames()))
	return nil, false
}

func (c *checker) lookupType(q *syntax.QualName) (*typeEnt, bool) {
	return c.lookupTypeAs(q, "type")
}

// lookupTypeAs is lookupType for a place where only some kinds of name can
// stand, which what says.
func (c *checker) lookupTypeAs(q *syntax.QualName, what string) (*typeEnt, bool) {
	return lookupIn(c, q, what, func(s *scope) *typeEnt { return s.typ(q.Name) },
		func(v *typeEnt) bool { return v == nil }, func(t *typeEnt) string { return t.q.String() },
		func(s *scope) []string { return s.typeNames() },
		func(d diag.Diagnostic) (diag.Diagnostic, bool) {
			return c.foreignTypeName(d, q.Name, q.Span())
		})
}

// notBuilt is the diagnostic for a construct that is part of the language
// but not of this compiler yet.
func notBuilt(span diag.Span, what string) diag.Diagnostic {
	return diag.Errorf(CodeNotBuilt, span, "%s is part of the language but not built yet", what)
}

// lookupClass resolves a class name, reporting names that are not classes.
func (c *checker) lookupClass(q *syntax.QualName) (*types.ClassInfo, bool) {
	ent, ok := c.lookupType(q)
	if !ok {
		return nil, false
	}
	if ent.class == nil {
		c.errorf(CodeNotEffectOrClass, q.Span(), "%s is a %s, not a class", q.String(), ent.what())
		return nil, false
	}
	return ent.class, true
}

// qualify renders a canonical name the way the user can write it in this
// module.
func (c *checker) qualify(q types.QName) string {
	if q.Module == types.PreludeModule && c.name != types.PreludeModule {
		if t := c.local.typ(q.Name); t != nil && t.q != q {
			return preludeQualifier + "." + q.Name
		}
	}
	if q.Module == "" || q.Module == c.name || q.Module == types.PreludeModule {
		return q.Name
	}
	if pkg, ok := q.GoPackage(); ok {
		for _, g := range c.goImports {
			if g.path == pkg {
				return g.imp.Alias + "." + q.Name
			}
		}
		return pkg + "." + q.Name
	}
	for _, info := range c.imports {
		if info.path == q.Module {
			if info.open.typ(q.Name) != nil {
				return q.Name
			}
			return info.qual + "." + q.Name
		}
	}
	return types.DefaultQualify(q)
}

func (c *checker) printer() *types.Printer { return &types.Printer{Qualify: c.qualify} }

func (c *checker) freshVar(name string, t types.Type) *core.Var {
	c.nextVar++
	if name == "" {
		name = "x"
	}
	return &core.Var{Name: name, ID: c.nextVar, Type: t}
}

func (c *checker) freshDictVar(cn types.Constraint) *core.DictVar {
	c.nextVar++
	return &core.DictVar{Name: "d" + strings.ToLower(cn.Class.Name), ID: c.nextVar, Constraint: cn}
}

// preludeQualifier reaches the implicit prelude when no import uses it.
const preludeQualifier = "Prelude"
