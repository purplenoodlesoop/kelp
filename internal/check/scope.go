package check

import (
	"sort"
	"strings"

	"kelp/internal/core"
	"kelp/internal/diag"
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
	supply types.Supply
	diags  []diag.Diagnostic

	// Namespaces.
	local     *scope                 // the module's own declarations
	prelude   *scope                 // the implicit Prelude, nil inside it
	imports   []*importInfo          // Kelp imports in source order
	quals     map[string]*importInfo // qualifier -> import
	goImports []*goImportInfo
	goQuals   map[string]*goImportInfo

	// Global tables by canonical name: local declarations and every
	// dependency, for exhaustiveness, instance resolution and supers.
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

	qualifyCache map[string]string

	// Literals whose final form depends on their solved type.
	litCalls map[*core.Call]litInfo
	litPats  map[*core.Lit]litInfo

	// replaced maps placeholders of deferred selections to their
	// resolution.
	replaced map[core.Expr]core.Expr
}

// scope is one set of namespaces: types (variant types, aliases, record
// types, effects, classes and built-in types share one namespace, so that
// a requirement can be classified by what its name resolves to) and values
// (functions, constants, variants, operations, methods).
type scope struct {
	types  map[string]*typeEnt
	values map[string]*valueEnt
}

func newScope() *scope {
	return &scope{types: map[string]*typeEnt{}, values: map[string]*valueEnt{}}
}

type typeEnt struct {
	q      types.QName
	con    *types.Con
	data   *types.DataInfo
	effect *types.EffectInfo
	alias  *types.AliasInfo
	lalias *localAlias // a local alias, expanded on demand
	class  *types.ClassInfo
	span   diag.Span
}

// what names the kind of entity for messages.
func (t *typeEnt) what() string {
	switch {
	case t.class != nil:
		return "class"
	case t.effect != nil:
		return "effect"
	}
	return "type"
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
	scope *scope
	names map[string]bool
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
		cfg:          cfg,
		mod:          m,
		name:         cfg.Module,
		file:         m.File,
		local:        newScope(),
		quals:        map[string]*importInfo{},
		goQuals:      map[string]*goImportInfo{},
		dataByQ:      map[types.QName]*types.DataInfo{},
		classByQ:     map[types.QName]*types.ClassInfo{},
		effectByQ:    map[types.QName]*types.EffectInfo{},
		instances:    map[types.InstanceID]*instEnt{},
		defByName:    map[string]*topDef{},
		qualifyCache: map[string]string{},
		litCalls:     map[*core.Call]litInfo{},
		litPats:      map[*core.Lit]litInfo{},
		replaced:     map[core.Expr]core.Expr{},
	}
	if c.file == "" {
		c.file = m.Span().File
	}
	// Every dependency's descriptors are reachable by canonical name, in
	// a deterministic order.
	paths := make([]string, 0, len(cfg.Deps))
	for p := range cfg.Deps {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		i := cfg.Deps[p]
		if i == nil {
			continue
		}
		for _, d := range i.Data {
			c.dataByQ[d.Name] = d
		}
		for _, cl := range i.Classes {
			c.classByQ[cl.Name] = cl
		}
		for _, e := range i.Effects {
			c.effectByQ[e.Name] = e
		}
		for _, in := range i.Instances {
			if _, dup := c.instances[in.ID]; !dup {
				c.instances[in.ID] = &instEnt{info: in}
			}
		}
	}
	return c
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

// scopeOf builds the namespaces of an imported module's exports.
func scopeOf(i *iface.Interface) *scope {
	s := newScope()
	for _, a := range i.Aliases {
		s.types[a.Name.Name] = &typeEnt{q: a.Name, alias: a}
	}
	for _, d := range i.Data {
		s.types[d.Name.Name] = &typeEnt{q: d.Name, con: d.Con(), data: d}
		for _, ct := range d.Ctors {
			if _, ok := s.values[ct.Name]; !ok {
				s.values[ct.Name] = &valueEnt{kind: valCtor, q: d.Name, data: d, ctor: ct}
			}
		}
	}
	for _, e := range i.Effects {
		s.types[e.Name.Name] = &typeEnt{q: e.Name, con: effectCon(e), effect: e}
		for _, op := range e.Ops {
			if _, ok := s.values[op.Name]; !ok {
				s.values[op.Name] = &valueEnt{kind: valOp, q: e.Name, effect: e, op: op}
			}
		}
	}
	for _, cl := range i.Classes {
		s.types[cl.Name.Name] = &typeEnt{q: cl.Name, class: cl}
		for _, m := range cl.Methods {
			if _, ok := s.values[m.Name]; !ok {
				s.values[m.Name] = &valueEnt{kind: valMethod, q: cl.Name, class: cl, method: m}
			}
		}
	}
	for _, v := range i.Values {
		s.values[v.Name] = &valueEnt{kind: valGlobal, q: types.QName{Module: i.Module, Name: v.Name}, scheme: v.Scheme}
	}
	return s
}

// resolveImports sets up the import scopes and reports missing modules,
// clashing qualifiers and unknown listed names.
func (c *checker) resolveImports() {
	if c.name != types.PreludeModule {
		if p := c.cfg.Deps[types.PreludeModule]; p != nil {
			c.prelude = scopeOf(p)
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
		dep := c.cfg.Deps[im.Path]
		if dep == nil || im.Path == c.name {
			c.errorf(CodeUnknownImport, im.PathSpan, "module %s is not available", im.Path)
			continue
		}
		info := &importInfo{imp: im, path: im.Path, qual: im.Qualifier(), scope: scopeOf(dep)}
		c.imports = append(c.imports, info)
		qs := im.AliasSpan
		if !qs.IsValid() {
			qs = im.PathSpan
		}
		if prev, dup := seenQual[info.qual]; dup {
			c.add(diag.Errorf(CodeDuplicateDefinition, qs, "the qualifier %s is used by two imports", info.qual).
				WithRelated(prev, "first used here").
				WithNote("give one of them an alias with `as`"))
		} else {
			seenQual[info.qual] = qs
			c.quals[info.qual] = info
		}
		if len(im.Names) > 0 {
			info.names = map[string]bool{}
			for _, n := range im.Names {
				s := info.scope
				if s.types[n.Text] == nil && s.values[n.Text] == nil {
					c.errorf(CodeNotExported, n.Span(), "module %s does not export %s", im.Path, n.Text)
					continue
				}
				info.names[n.Text] = true
			}
		}
	}
}

// lookup finds an unqualified or qualified name in one namespace. get
// selects the namespace of a scope. It reports unknown, ambiguous and
// unexported names at the name's span and returns nil after reporting.
func lookupIn[T any](c *checker, q *syntax.QualName, what string, get func(*scope) T, isNil func(T) bool, key func(T) string, candidates func(*scope) []string) (T, bool) {
	var zero T
	if q.Qualifier != "" {
		info := c.quals[q.Qualifier]
		if info == nil && q.Qualifier == preludeQualifier && c.prelude != nil {
			// A prelude name hidden by a local one stays reachable as
			// Prelude.name (SPEC.md section 6, "Further rules").
			if v := get(c.prelude); !isNil(v) {
				return v, true
			}
			d := diag.Errorf(CodeNotExported, q.NameSpan, "the prelude does not export a %s named %s", what, q.Name)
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
			d := diag.Errorf(CodeNotExported, q.NameSpan, "module %s does not export a %s named %s", info.path, what, q.Name)
			d = c.suggest(d, q.NameSpan, q.Name, candidates(info.scope))
			c.add(d)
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
		if info.names == nil || !info.names[q.Name] {
			continue
		}
		v := get(info.scope)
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
	var cands []string
	cands = append(cands, candidates(c.local)...)
	if c.prelude != nil {
		cands = append(cands, candidates(c.prelude)...)
	}
	for _, info := range c.imports {
		for n := range info.names {
			cands = append(cands, n)
		}
	}
	d := diag.Errorf(CodeUnknownName, q.Span(), "unknown %s %s", what, q.Name)
	d = c.suggest(d, q.Span(), q.Name, cands)
	c.add(d)
	return zero, false
}

func (c *checker) unknownQualifier(q *syntax.QualName) diag.Diagnostic {
	d := diag.Errorf(CodeUnknownName, q.QualSpan, "unknown module qualifier %s", q.Qualifier)
	var cands []string
	for k := range c.quals {
		cands = append(cands, k)
	}
	for k := range c.goQuals {
		cands = append(cands, k)
	}
	d = c.suggest(d, q.QualSpan, q.Qualifier, cands)
	if len(cands) == 0 || d.Fix == nil {
		d = d.WithNote("import the module first, for example `import Std.%s`", q.Qualifier)
	}
	return d
}

func keysOf[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (c *checker) lookupValue(q *syntax.QualName) (*valueEnt, bool) {
	return lookupIn(c, q, "value", func(s *scope) *valueEnt { return s.values[q.Name] },
		func(v *valueEnt) bool { return v == nil }, (*valueEnt).key,
		func(s *scope) []string { return keysOf(s.values) })
}

func (c *checker) lookupType(q *syntax.QualName) (*typeEnt, bool) {
	return lookupIn(c, q, "type", func(s *scope) *typeEnt { return s.types[q.Name] },
		func(v *typeEnt) bool { return v == nil }, func(t *typeEnt) string { return t.q.String() },
		func(s *scope) []string { return keysOf(s.types) })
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
		if t := c.local.types[q.Name]; t != nil && t.q != q {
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
			if info.names[q.Name] {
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

// valueExists reports, without diagnostics, whether a value name resolves.
func (c *checker) valueExists(q *syntax.QualName) bool {
	if q.Qualifier != "" {
		if c.quals[q.Qualifier] == nil && q.Qualifier == preludeQualifier {
			return c.prelude != nil && c.prelude.values[q.Name] != nil
		}
		info := c.quals[q.Qualifier]
		return info != nil && info.scope.values[q.Name] != nil
	}
	if c.local.values[q.Name] != nil {
		return true
	}
	for _, info := range c.imports {
		if info.names[q.Name] && info.scope.values[q.Name] != nil {
			return true
		}
	}
	return c.prelude != nil && c.prelude.values[q.Name] != nil
}
