package emit

// Bookkeeping shared by the emitter: temporaries, package markers and
// imports, directives, variable uses, and small helpers over core.

import (
	"fmt"
	"os"
	"runtime/debug"
	"sort"
	"strings"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/types"
)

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
	msg := fmt.Sprintf(format, args...)
	if os.Getenv("KELP_EMIT_TRACE") != "" {
		msg += "\n" + string(debug.Stack())
	}
	panic(failure{msg})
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

// joinPre joins with ", " and prefixes ", " when not empty.
func joinPre(xs []string) string {
	if len(xs) == 0 {
		return ""
	}
	return ", " + strings.Join(xs, ", ")
}

func (e *emitter) spanCode(s diag.Span) string {
	return fmt.Sprintf("%s(%s, %d, %d, %d, %d, %d, %d)", e.rt("Sp"), quote(s.File),
		s.Start.Offset, s.Start.Line, s.Start.Col, s.End.Offset, s.End.Line, s.End.Col)
}

type contKind int

const (
	kRet     contKind = iota // return the value
	kAssign                  // assign the value to name
	kDiscard                 // evaluate for effects only
)

// cont says what to do with the value of an expression in tail position
// of a statement sequence.
type cont struct {
	kind contKind
	name string
}

func codes(gs []gexpr) []string {
	out := make([]string, len(gs))
	for i, g := range gs {
		out[i] = g.code
	}
	return out
}

func allPure(gs []gexpr) bool {
	for _, g := range gs {
		if !g.pure {
			return false
		}
	}
	return true
}

func isControl(e core.Expr) bool {
	switch e.(type) {
	case *core.If, *core.Match, *core.Block:
		return true
	}
	return false
}

func isSelfCallOf(d *core.Def, c *core.Call) bool {
	switch fn := c.Fn.(type) {
	case *core.Global:
		return fn.Name == d.Name && len(d.Dicts) == 0
	case *core.DictApp:
		g, ok := fn.Fn.(*core.Global)
		if !ok || g.Name != d.Name || len(fn.Dicts) != len(d.Dicts) {
			return false
		}
		for i, x := range fn.Dicts {
			r, ok := x.(*core.DictRef)
			if !ok || r.Var != d.Dicts[i] {
				return false
			}
		}
		return true
	}
	return false
}

func (e *emitter) usesIn(x core.Expr) {
	switch x := x.(type) {
	case nil:
	case *core.Local:
		e.used[x.Var] = true
	case *core.DictApp:
		e.usesIn(x.Fn)
	case *core.Call:
		e.usesIn(x.Fn)
		e.usesAll(x.Args)
	case *core.Perform:
		e.usesAll(x.Args)
	case *core.GoCall:
		e.usesIn(x.Recv)
		e.usesAll(x.Args)
	case *core.GoRead:
		e.usesIn(x.Recv)
	case *core.Construct:
		e.usesAll(x.Args)
	case *core.Lambda:
		e.usesIn(x.Body)
	case *core.Block:
		for _, s := range x.Stmts {
			switch s := s.(type) {
			case *core.Let:
				e.usesIn(s.Value)
			case *core.Do:
				e.usesIn(s.X)
			}
		}
		e.usesIn(x.Result)
	case *core.If:
		e.usesIn(x.Cond)
		e.usesIn(x.Then)
		e.usesIn(x.Else)
	case *core.Match:
		e.usesIn(x.Scrutinee)
		for _, a := range x.Arms {
			e.usesIn(a.Body)
		}
	case *core.BoolOp:
		e.usesIn(x.X)
		e.usesIn(x.Y)
	case *core.Tuple:
		e.usesAll(x.Elems)
	case *core.Array:
		e.usesAll(x.Elems)
	case *core.Record:
		for _, fl := range x.Fields {
			e.usesIn(fl.Value)
		}
	case *core.Select:
		e.usesIn(x.Record)
	case *core.Update:
		e.usesIn(x.Record)
		for _, fl := range x.Fields {
			e.usesIn(fl.Value)
		}
	case *core.Handle:
		e.usesIn(x.Body)
		for _, h := range x.Effects {
			for _, c := range h.Clauses {
				e.usesIn(c.Body)
			}
		}
		if x.Return != nil {
			e.usesIn(x.Return.Body)
		}
	case *core.Abort:
		e.usesIn(x.Value)
	}
}

func (e *emitter) usesAll(xs []core.Expr) {
	for _, x := range xs {
		e.usesIn(x)
	}
}

// binds reports whether p binds a used variable.
func (e *emitter) binds(p core.Pattern) bool {
	switch p := p.(type) {
	case *core.PVar:
		return e.used[p.Var]
	case *core.PCtor:
		for _, x := range p.Args {
			if e.binds(x) {
				return true
			}
		}
	case *core.PTuple:
		for _, x := range p.Elems {
			if e.binds(x) {
				return true
			}
		}
	case *core.PRecord:
		for _, x := range p.Fields {
			if e.binds(x.Pat) {
				return true
			}
		}
	}
	return false
}

// tupleArms reports whether every arm pattern is a tuple pattern of n
// elements or matches anything without binding.
func (e *emitter) tupleArms(arms []*core.Arm, n int) bool {
	for _, a := range arms {
		switch p := a.Pat.(type) {
		case *core.PTuple:
			if len(p.Elems) != n {
				return false
			}
		case *core.PWild:
		case *core.PVar:
			if e.used[p.Var] {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func spanString(s diag.Span) string {
	if !s.IsValid() {
		return s.File
	}
	return s.String()
}

// failure is the panic value of emitter errors; Module turns it into an
// error.
type failure struct{ msg string }

// countUses records every variable that is referenced, so that bindings
// of unused variables can be dropped (Go rejects unused locals).
func (e *emitter) countUses() {
	m := e.m
	for _, c := range m.Classes {
		for _, d := range c.Defaults {
			e.usesIn(d.Body)
		}
	}
	for _, in := range m.Instances {
		for _, mi := range in.Methods {
			e.usesIn(mi.Body)
		}
	}
	for _, d := range m.Defs {
		e.usesIn(d.Body)
	}
}

// trivial reports whether p matches anything and binds nothing used.
func (e *emitter) trivial(p core.Pattern) bool {
	switch p := p.(type) {
	case *core.PWild:
		return true
	case *core.PVar:
		return !e.used[p.Var]
	case *core.PLit:
		return p.Lit != nil && p.Lit.Kind == core.LitUnit
	case *core.PTuple:
		for _, x := range p.Elems {
			if !e.trivial(x) {
				return false
			}
		}
		return true
	case *core.PRecord:
		for _, x := range p.Fields {
			if !e.trivial(x.Pat) {
				return false
			}
		}
		return true
	}
	return false
}

// goType renders a Go type with the emitted file's import names.
func (e *emitter) goType(t *types.GoType) string {
	if t == nil {
		e.fail("missing Go type")
	}
	switch t.Kind {
	case types.GoBasicType:
		return t.Basic
	case types.GoNamedType:
		if t.Pkg == "" {
			return t.Name
		}
		return e.goPkg(t.Pkg) + "." + t.Name
	case types.GoPointerType:
		return "*" + e.goType(t.Elem)
	case types.GoSliceType:
		return "[]" + e.goType(t.Elem)
	case types.GoMapType:
		return "map[" + e.goType(t.Key) + "]" + e.goType(t.Elem)
	case types.GoFuncType:
		if t.Sig == nil {
			e.fail("Go func type without signature")
		}
		var ps []string
		for i := range t.Sig.Params {
			p := &t.Sig.Params[i]
			if t.Sig.Variadic && i == len(t.Sig.Params)-1 && p.Kind == types.GoSliceType {
				ps = append(ps, "..."+e.goType(p.Elem))
				continue
			}
			ps = append(ps, e.goType(p))
		}
		s := "func(" + strings.Join(ps, ", ") + ")"
		switch len(t.Sig.Results) {
		case 0:
		case 1:
			s += " " + e.goType(&t.Sig.Results[0])
		default:
			var rs []string
			for i := range t.Sig.Results {
				rs = append(rs, e.goType(&t.Sig.Results[i]))
			}
			s += " (" + strings.Join(rs, ", ") + ")"
		}
		return s
	case types.GoAnyType:
		return "any"
	}
	e.fail("unsupported Go type %s", t.String())
	return ""
}
