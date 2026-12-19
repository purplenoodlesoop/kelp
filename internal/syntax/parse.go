// Package syntax holds Line's tokens, lexer, AST and parser (SPEC.md
// sections 2 to 7).
//
// The parser engineer owns the behaviour of everything in this package; the
// AST and token types are the shared contract and change only by agreement
// (doc/architecture.md).
//
// Parsing never stops at the first error: Parse returns a Module even when
// it reports diagnostics, with malformed parts dropped or replaced so that
// the checker can still run name resolution on the rest when the driver
// chooses to.
package syntax

import (
	"io"

	"line/internal/diag"
)

// Parse parses one source file. filename becomes Span.File of every node
// and diagnostic (doc/architecture.md, "Spans and file names"). The
// returned Module is never nil.
func Parse(filename string, src []byte) (*Module, []diag.Diagnostic) {
	imports, diags, rest, line, lineStart := scanHeader(filename, src)
	l := newLexer(filename, string(src[rest:]), rest, line)
	l.lineStart = lineStart
	l.run()
	diags = append(diags, l.diags...)
	p := newParser(filename, l.toks)
	m := &Module{File: filename, Imports: imports, Decls: []Decl{}}
	p.parseModule(m)
	diags = append(diags, p.diags...)
	if imports == nil {
		m.Imports = []Import{}
	}
	m.Range = diag.Span{File: filename, Start: diag.Pos{Line: 1, Col: 1}, End: l.toks[len(l.toks)-1].Span.End}
	diag.Sort(diags)
	return m, diags
}

// ParseImports reads only the import header of a file: it stops at the
// first line that is not blank, a comment or an import. It must be cheap
// (no full lex of the file) because the driver calls it on every file to
// build the module graph before anything is parsed. The Imports it returns
// are identical to Parse(filename, src).Imports.
func ParseImports(filename string, src []byte) ([]Import, []diag.Diagnostic) {
	imports, diags, _, _, _ := scanHeader(filename, src)
	if imports == nil {
		imports = []Import{}
	}
	diag.Sort(diags)
	return imports, diags
}

// Dump writes a deterministic, indented S-expression rendering of an AST
// node and its children to w, for golden-file tests. Every node is printed
// as "(TypeName line:col-line:col field...)"; slices print in order; empty
// optional fields are omitted. The exact format is the parser engineer's to
// define, but it must not depend on map order or pointer values.
func Dump(w io.Writer, n Node) error {
	return dump(w, n, true)
}

// Format pretty-prints a module back to Line source in canonical layout.
// Parse(Format(m)) must produce an AST equal to m up to spans. Optional in
// v0; used by round-trip tests once implemented.
func Format(w io.Writer, m *Module) error {
	return format(w, m)
}
