package emit

// Names, imports and source positions in the generated file.

import (
	"fmt"
	"sort"
	"strings"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/types"
)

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
	if module == e.m.Name || e.m.Whole {
		return ""
	}
	if module == "" {
		e.fail("reference to an entity without a module")
	}
	return marker(markKelp, module) + "."
}

// goPkg returns the qualifier of a Go package (without the dot).
func (e *emitter) goPkg(path string) string {
	if path == core.RuntimePackage {
		return marker(markRT, "")
	}
	return marker(markGo, path)
}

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
	// A Go package may do its work by being imported: a database driver
	// registers itself.
	for _, g := range e.m.GoImports {
		if !seen[g.Path] {
			seen[g.Path] = true
			imports = append(imports, "_ "+quote(g.Path))
		}
	}
	// And so may one below a Kelp module, whose code can have been copied here
	// without a call of it.
	if e.m.Optimized {
		for _, m := range e.m.Imports {
			if path := core.PackagePath(e.opt.GenImportPath, m); !seen[path] {
				seen[path] = true
				imports = append(imports, "_ "+quote(path))
			}
		}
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

// name is the name of a declaration that its Go identifier is made from:
// with the module in front where one package holds a whole program.
func (e *emitter) name(q types.QName) string {
	if e.m.Whole {
		return q.String()
	}
	return q.Name
}

// globalIdent returns the Go identifier of a top-level Def.
func (e *emitter) globalIdent(q types.QName) string {
	name := e.name(q)
	if i := strings.Index(name, "$default$"); i >= 0 {
		return core.DefaultMethodIdent(name[:i], name[i+len("$default$"):])
	}
	return core.ValueIdent(name)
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

func (e *emitter) spanCode(s diag.Span) string {
	return fmt.Sprintf("%s(%s, %d, %d, %d, %d, %d, %d)", e.rt("Sp"), quote(s.File),
		s.Start.Offset, s.Start.Line, s.Start.Col, s.End.Offset, s.End.Line, s.End.Col)
}

func spanString(s diag.Span) string {
	if !s.IsValid() {
		return s.File
	}
	return s.String()
}
