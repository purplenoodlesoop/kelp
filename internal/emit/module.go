package emit

import (
	"fmt"
	"sort"
	"strings"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/types"
)

// failure is the panic value of emitter errors; Module turns it into an
// error.
type failure struct{ msg string }

type emitter struct {
	m   *core.Module
	opt Options

	tmp int

	goNames   map[string]string // Go import path -> import name (from m.GoImports)
	goExtra   map[string]string // Go import path -> G_x<n> for packages not imported by the module
	labelVars map[string]string // sorted labels joined by "," -> package variable

	decls []string // extra package-level declarations (label tables, lazy cells)

	used   map[*core.Var]bool
	ctors  map[types.QName]int // number of constructors of this module's data types
	frames map[int]string      // Handle.ID -> frame variable
}

func newEmitter(m *core.Module, opt Options) *emitter {
	e := &emitter{
		m:         m,
		opt:       opt,
		goNames:   map[string]string{},
		goExtra:   map[string]string{},
		labelVars: map[string]string{},
		used:      map[*core.Var]bool{},
		ctors:     map[types.QName]int{},
		frames:    map[int]string{},
	}
	for _, g := range m.GoImports {
		if _, ok := e.goNames[g.Path]; !ok {
			e.goNames[g.Path] = core.GoImportName(g.Alias)
		}
	}
	for _, d := range m.Data {
		e.ctors[d.Name] = len(d.Ctors)
	}
	return e
}

func (e *emitter) fail(format string, args ...any) {
	panic(failure{fmt.Sprintf(format, args...)})
}

func (e *emitter) temp() string {
	e.tmp++
	return "T_" + itoa(e.tmp)
}

// Package qualifiers are emitted as markers, "\x00" kind key "\x00", and
// resolved when the file is assembled (resolveImports): a package is
// imported exactly when a marker for it survives into the emitted text.
// Rendering a type only to compare it (a static type that makes a type
// assertion unnecessary) therefore never leaves an unused import.
const (
	markRT   = 'R' // the runtime; empty key
	markKelp = 'L' // a Kelp module; key is the module path
	markGo   = 'G' // a Go package; key is the import path
)

func marker(kind byte, key string) string { return "\x00" + string(kind) + key + "\x00" }

// rt returns a qualified runtime identifier.
func (e *emitter) rt(name string) string { return marker(markRT, "") + "." + name }

// funcType is the Go type of a Kelp function value of arity n.
func (e *emitter) funcType(n int) string {
	return "func(*" + e.rt("Ctx") + strings.Repeat(", any", n) + ") any"
}

// qual returns the package qualifier for an identifier declared in
// module, or "" for the module being emitted.
func (e *emitter) qual(module string) string {
	if module == e.m.Name {
		return ""
	}
	if module == "" {
		e.fail("reference to an entity without a module")
	}
	return marker(markKelp, module) + "."
}

// goPkg returns the qualifier of a Go package (without the dot).
func (e *emitter) goPkg(path string) string { return marker(markGo, path) }

// resolveImports replaces the package markers in src with import names
// and returns the import specs for exactly the packages that appear. Go
// packages the module did not import itself are named G_x<n> in order of
// first appearance.
func (e *emitter) resolveImports(src string) (string, []string) {
	var b strings.Builder
	seen := map[string]bool{}
	var imports []string
	extra := 0
	for {
		i := strings.IndexByte(src, 0)
		if i < 0 {
			b.WriteString(src)
			break
		}
		j := strings.IndexByte(src[i+1:], 0)
		if j < 0 {
			e.fail("unterminated package marker")
		}
		kind, key := src[i+1], src[i+2:i+1+j]
		var name, path string
		switch kind {
		case markRT:
			name, path = "rt", core.RuntimePath(e.opt.GenImportPath)
		case markKelp:
			name, path = core.PackageName(key), core.PackagePath(e.opt.GenImportPath, key)
		case markGo:
			path = key
			if n, ok := e.goNames[key]; ok {
				name = n
			} else if n, ok := e.goExtra[key]; ok {
				name = n
			} else {
				extra++
				name = "G_x" + itoa(extra)
				e.goExtra[key] = name
			}
		default:
			e.fail("bad package marker kind %q", kind)
		}
		if !seen[path] {
			seen[path] = true
			imports = append(imports, name+" "+quote(path))
		}
		b.WriteString(src[:i])
		b.WriteString(name)
		src = src[i+2+j:]
	}
	sort.Strings(imports)
	return b.String(), imports
}

// local returns the Go identifier of a local variable.
func (e *emitter) local(v *core.Var) string {
	if v == nil {
		e.fail("nil variable")
	}
	return core.LocalIdent(v.Name, v.ID)
}

func dictParam(v *core.DictVar) string { return core.LocalIdent(v.Name, v.ID) }

// globalIdent returns the Go identifier of a top-level Def.
func globalIdent(q types.QName) string {
	if i := strings.Index(q.Name, "$default$"); i >= 0 {
		return core.DefaultMethodIdent(q.Name[:i], q.Name[i+len("$default$"):])
	}
	return core.ValueIdent(q.Name)
}

// dictType returns the Go type of dictionaries of class c, a pointer to
// its D_ struct.
func (e *emitter) dictType(c types.QName) string {
	return "*" + e.qual(c.Module) + core.DictTypeIdent(c.Name)
}

// labels returns the package variable holding a sorted label set.
func (e *emitter) labels(ls []string) string {
	key := strings.Join(ls, ",")
	if v, ok := e.labelVars[key]; ok {
		return v
	}
	v := e.temp()
	e.labelVars[key] = v
	qs := make([]string, len(ls))
	for i, l := range ls {
		qs[i] = quote(l)
	}
	e.decls = append(e.decls, "var "+v+" = []string{"+strings.Join(qs, ", ")+"}")
	return v
}

// directive returns a /*line*/ directive for a span, to prefix a
// statement, or "".
func (e *emitter) directive(s diag.Span) string {
	if e.opt.NoLineDirectives || !s.IsValid() || s.File == "" {
		return ""
	}
	return fmt.Sprintf("/*line %s:%d:%d*/ ", lineFile(e.opt, e.m.Name, s.File), s.Start.Line, s.Start.Col)
}

// topDirective returns a //line directive line for a top-level
// declaration, or "".
func (e *emitter) topDirective(s diag.Span) string {
	if e.opt.NoLineDirectives || !s.IsValid() || s.File == "" {
		return ""
	}
	return fmt.Sprintf("//line %s:%d:%d\n", lineFile(e.opt, e.m.Name, s.File), s.Start.Line, s.Start.Col)
}

// ---------------------------------------------------------------------------
// Module

func (e *emitter) module() []byte {
	m := e.m
	e.countUses()
	var body []string

	for _, d := range m.Data {
		if d.Builtin {
			continue
		}
		for _, c := range d.Ctors {
			body = append(body, e.ctorType(c))
		}
	}
	for _, c := range m.Classes {
		body = append(body, e.class(c)...)
	}
	var late []string
	for _, in := range m.Instances {
		decl, l := e.instance(in)
		body = append(body, decl)
		late = append(late, l...)
	}
	if len(late) > 0 {
		body = append(body, "func init() {\n"+strings.Join(late, "\n")+"\n}")
	}
	for _, d := range m.Defs {
		body = append(body, e.def(d, globalIdent(d.Name)))
	}
	if len(m.Tests) > 0 {
		body = append(body, e.tests())
	}

	var code strings.Builder
	for _, d := range e.decls {
		code.WriteString(d + "\n\n")
	}
	for _, d := range body {
		code.WriteString(d + "\n\n")
	}
	text, imports := e.resolveImports(code.String())
	var b strings.Builder
	b.WriteString(header)
	b.WriteString("package " + core.PackageName(m.Name) + "\n\n")
	if len(imports) > 0 {
		b.WriteString("import (\n" + strings.Join(imports, "\n") + "\n)\n\n")
	}
	b.WriteString(text)
	return []byte(b.String())
}

// ctorType declares a variant's struct type and its rt.Variant method.
func (e *emitter) ctorType(c *types.CtorInfo) string {
	id := core.CtorIdent(c.Name)
	if len(c.Fields) == 0 {
		return "type " + id + " struct{}\n\n" +
			"func (" + id + ") KelpVariant() (string, []any) { return " + quote(c.Name) + ", nil }"
	}
	fs := make([]string, len(c.Fields))
	vs := make([]string, len(c.Fields))
	for i := range c.Fields {
		fs[i] = "F" + itoa(i) + " any"
		vs[i] = "v.F" + itoa(i)
	}
	return "type " + id + " struct {\n" + strings.Join(fs, "\n") + "\n}\n\n" +
		"func (v *" + id + ") KelpVariant() (string, []any) { return " + quote(c.Name) + ", []any{" + strings.Join(vs, ", ") + "} }"
}

// ---------------------------------------------------------------------------
// Classes

func (e *emitter) class(c *core.Class) []string {
	info := c.Info
	if info == nil {
		e.fail("class without info")
	}
	id := core.DictTypeIdent(info.Name.Name)
	var fields []string
	for i := range info.Supers {
		fields = append(fields, "S"+itoa(i)+" any")
	}
	for i := range info.Methods {
		fields = append(fields, "M"+itoa(i)+" any")
	}
	out := []string{"type " + id + " struct {\n" + strings.Join(fields, "\n") + "\n}"}

	defaults := map[string]*core.Def{}
	for _, d := range c.Defaults {
		i := strings.Index(d.Name.Name, "$default$")
		if i < 0 {
			e.fail("default method %s has no $default$ name", d.Name)
		}
		defaults[d.Name.Name[i+len("$default$"):]] = d
	}
	for _, mi := range info.Methods {
		d := defaults[mi.Name]
		if d == nil {
			if mi.HasDefault {
				e.fail("class %s: method %s has a default but no default Def", info.Name, mi.Name)
			}
			continue
		}
		if len(d.Dicts) == 0 {
			e.fail("default method %s lacks the class dictionary parameter", d.Name)
		}
		ident := core.DefaultMethodIdent(info.Name.Name, mi.Name)
		own := len(d.Dicts) - 1
		var ps, args []string
		for i := 0; i < own; i++ {
			p := "T_d" + itoa(i)
			ps = append(ps, p+" any")
			args = append(args, p)
		}
		var ret string
		if d.IsFunc() {
			n := len(d.Scheme.Type.(*types.Func).Params)
			for i := 0; i < n; i++ {
				p := "T_a" + itoa(i)
				ps = append(ps, p+" any")
				args = append(args, p)
			}
			ret = "func(ctx *" + e.rt("Ctx") + joinPre(ps) + ") any {\nreturn " + ident + "(ctx, d" + joinPre(args) + ")\n}"
		} else if own > 0 {
			ret = "func(" + strings.Join(ps, ", ") + ") any {\nreturn " + ident + "(d" + joinPre(args) + ")\n}"
		} else {
			ret = ident + "(d)"
		}
		out = append(out, "// Default"+itoa(mi.Index)+" returns the class's default "+mi.Name+" for dictionary d.\n"+
			"func (d *"+id+") Default"+itoa(mi.Index)+"() any {\nreturn "+ret+"\n}")
	}
	for _, d := range c.Defaults {
		out = append(out, e.def(d, globalIdent(d.Name)))
	}
	return out
}

// joinPre joins with ", " and prefixes ", " when not empty.
func joinPre(xs []string) string {
	if len(xs) == 0 {
		return ""
	}
	return ", " + strings.Join(xs, ", ")
}

// ---------------------------------------------------------------------------
// Instances

// instance returns the declaration of an instance's dictionary and, for an
// instance without context, the assignments that must run after every
// instance's function methods are set (value methods and defaults).
func (e *emitter) instance(in *core.Instance) (string, []string) {
	if in.Info == nil {
		e.fail("instance without info")
	}
	id := in.Info.ID
	ident := core.InstanceIdent(id)
	dt := e.dictType(id.Class)
	self := ident
	if len(in.Context) > 0 {
		self = e.temp()
	}
	f := &fnCtx{e: e, inst: &instCtx{id: id, context: in.Context, self: self}}
	var early, late []string
	for i, s := range in.Supers {
		early = append(early, self+".S"+itoa(i)+" = "+f.dict(s).code)
	}
	for _, mi := range in.Methods {
		field := self + ".M" + itoa(mi.Index)
		switch {
		case mi.Default:
			late = append(late, field+" = "+self+".Default"+itoa(mi.Index)+"()")
		default:
			// Class methods are always functions (doc/architecture.md,
			// "Dictionaries"); nil Params means arity 0.
			if mi.Body == nil {
				e.fail("instance %s: method %s has no body", id, mi.Name)
			}
			early = append(early, e.directive(mi.Span)+field+" = "+f.closure(mi.Dicts, mi.Params, mi.Body))
		}
	}
	doc := "// " + ident + " is the dictionary of instance " + types.TypeString(in.Info.Type) + " of " + id.Class.String() + ".\n"
	doc = strings.ReplaceAll(doc, "\n", " ")
	doc = strings.TrimSpace(doc) + "\n"
	if len(in.Context) == 0 {
		decl := doc + "var " + ident + " = &" + dt[1:] + "{}"
		if len(early) > 0 {
			decl += "\n\nfunc init() {\n" + strings.Join(early, "\n") + "\n}"
		}
		return decl, late
	}
	var ps []string
	for _, d := range in.Context {
		ps = append(ps, dictParam(d)+" any")
	}
	body := append([]string{self + " := &" + dt[1:] + "{}"}, early...)
	body = append(body, late...)
	body = append(body, "return "+self)
	return e.topDirective(in.Span) + doc + "func " + ident + "(" + strings.Join(ps, ", ") + ") " + dt + " {\n" +
		strings.Join(body, "\n") + "\n}", nil
}

// ---------------------------------------------------------------------------
// Definitions

// arity returns the number of parameters of a Def, or -1 for a value.
func (e *emitter) arity(d *core.Def) int {
	if d.Scheme == nil {
		e.fail("definition %s has no scheme", d.Name)
	}
	fn, ok := d.Scheme.Type.(*types.Func)
	if !ok {
		if d.Params != nil && !d.Native {
			e.fail("definition %s is a value but has parameters", d.Name)
		}
		return -1
	}
	if d.Native && d.Params == nil {
		return len(fn.Params)
	}
	if len(d.Params) != len(fn.Params) {
		e.fail("definition %s: %d parameters for a function type of arity %d", d.Name, len(d.Params), len(fn.Params))
	}
	return len(d.Params)
}

func (e *emitter) def(d *core.Def, ident string) string {
	n := e.arity(d)
	dir := e.topDirective(d.Span)
	if d.Native {
		if len(d.Dicts) > 0 {
			e.fail("native %s takes dictionaries", d.Name)
		}
		native := e.rt(types.NativeName(d.Name))
		if n < 0 {
			return dir + "func " + ident + "() any { return " + native + " }"
		}
		var ps, args []string
		for i := 0; i < n; i++ {
			p := "T_a" + itoa(i)
			ps = append(ps, p+" any")
			args = append(args, p)
		}
		return dir + "func " + ident + "(ctx *" + e.rt("Ctx") + joinPre(ps) + ") any {\nreturn " + native + "(ctx" + joinPre(args) + ")\n}"
	}
	if d.Body == nil {
		e.fail("definition %s has no body", d.Name)
	}
	var dps []string
	for _, dv := range d.Dicts {
		dps = append(dps, dictParam(dv)+" any")
	}
	if n < 0 {
		f := &fnCtx{e: e}
		inner := "func(ctx *" + e.rt("Ctx") + ") any {\n" + f.bodyOf(d.Body) + "\n}"
		if len(d.Dicts) > 0 {
			return dir + "func " + ident + "(" + strings.Join(dps, ", ") + ") any {\nreturn " + inner + "(nil)\n}"
		}
		cell := e.temp()
		return "var " + cell + " " + e.rt("Lazy") + "\n\n" +
			dir + "func " + ident + "() any {\nreturn " + cell + ".Get(" + inner + ")\n}"
	}
	f := &fnCtx{e: e}
	params := append([]string{"ctx *" + e.rt("Ctx")}, dps...)
	b := &block{}
	if f.hasSelfTail(d, d.Body) {
		f.self = d
		var rebindL, rebindR []string
		for _, p := range d.Params {
			t := e.temp()
			f.loopVars = append(f.loopVars, t)
			params = append(params, t+" any")
			if e.used[p] {
				rebindL = append(rebindL, e.local(p))
				rebindR = append(rebindR, t)
			}
		}
		inner := &block{}
		if len(rebindL) > 0 {
			inner.add(strings.Join(rebindL, ", ") + " := " + strings.Join(rebindR, ", "))
		}
		f.tail(inner, d.Body, cont{kind: kRet})
		b.add("for {\n" + inner.String() + "\n}")
	} else {
		for _, p := range d.Params {
			params = append(params, e.local(p)+" any")
		}
		f.tail(b, d.Body, cont{kind: kRet})
	}
	return dir + "func " + ident + "(" + strings.Join(params, ", ") + ") any {\n" + b.String() + "\n}"
}

// ---------------------------------------------------------------------------
// Tests

func (e *emitter) tests() string {
	defs := map[types.QName]*core.Def{}
	for _, d := range e.m.Defs {
		defs[d.Name] = d
	}
	var items []string
	for _, t := range e.m.Tests {
		d := defs[t.Def]
		if d == nil || d.Native {
			e.fail("test %s: no definition %s in the module", t.Name, t.Def)
		}
		if e.arity(d) != 0 || len(d.Dicts) > 0 {
			e.fail("test %s is not a function without parameters or dictionaries", t.Name)
		}
		items = append(items, "{Module: "+quote(e.m.Name)+", Name: "+quote(t.Name)+", Pure: "+fmt.Sprint(t.Pure)+
			", Span: "+e.spanCode(t.Span)+", Fn: "+globalIdent(d.Name)+"}")
	}
	return "var " + testsIdent + " = []" + e.rt("Test") + "{\n" + strings.Join(items, ",\n") + ",\n}"
}

func (e *emitter) spanCode(s diag.Span) string {
	return fmt.Sprintf("%s(%s, %d, %d, %d, %d, %d, %d)", e.rt("Sp"), quote(s.File),
		s.Start.Offset, s.Start.Line, s.Start.Col, s.End.Offset, s.End.Line, s.End.Col)
}
