// Package syntax holds Kelp's tokens, lexer, AST and parser (SPEC.md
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
	"slices"
	"sync"

	"kelp/internal/diag"
)

// Parse parses one source file. filename becomes Span.File of every node
// and diagnostic (doc/architecture.md, "Spans and file names"). The
// returned Module is never nil.
func Parse(filename string, src []byte) (*Module, []diag.Diagnostic) {
	var comments []*Comment
	imports, diags, rest, line, lineStart := scanHeader(filename, src, &comments)
	l := newLexer(filename, string(src[rest:]), rest, line)
	// Nothing of the result refers to the tokens, and they take more memory than
	// all else of a parse.
	room := tokenRoom.Get().(*[]Token)
	l.toks = (*room)[:0]
	defer func() {
		clear(l.toks)
		*room = l.toks
		tokenRoom.Put(room)
	}()
	l.lineStart = lineStart
	l.run()
	header := diags
	diags = append(diags[:len(diags):len(diags)], l.diags...)
	p := newParser(filename, string(src), l.toks)
	p.setDocs(append(comments[:len(comments):len(comments)], l.comments...))
	for _, d := range l.diags {
		if d.Code == CodeColon {
			p.colons = append(p.colons, d.Span.Start.Offset)
		}
	}
	m := &Module{File: filename, src: src, Imports: imports, Decls: []Decl{}, Comments: append(comments, l.comments...)}
	p.findUnit(imports)
	clean := len(diags) == 0
	p.parseModule(m)
	p.finishDocs(m, clean && len(p.diags) == 0)
	m.Pipes = p.pipes
	m.unnamed = unnamed(m.Imports, l.toks)
	diags = append(header, p.settle(l.diags)...)
	if m.Imports == nil {
		m.Imports = []Import{}
	}
	if m.Comments == nil {
		m.Comments = []*Comment{}
	}
	m.Range = diag.Span{File: filename, Start: diag.Pos{Line: 1, Col: 1}, End: l.toks[len(l.toks)-1].Span.End}
	diag.Sort(diags)
	return m, untilUnterminated(diags)
}

// unnamed are the imports that no token after them names (Module.Unnamed).
func unnamed(imports []Import, toks []Token) []*Import {
	if len(imports) == 0 {
		return nil
	}
	quals, names := map[string]bool{}, map[string]bool{}
	for i := range imports {
		quals[imports[i].Qualifier()] = false
		for _, n := range imports[i].Names {
			names[n.Text] = false
		}
	}
	for i, t := range toks {
		if t.Kind != UpperIdent {
			continue
		}
		if _, ok := names[t.Text]; ok {
			names[t.Text] = true
		}
		if _, ok := quals[t.Text]; ok && i+1 < len(toks) && toks[i+1].Kind == Dot {
			quals[t.Text] = true
		}
	}
	var out []*Import
	for i := range imports {
		im := &imports[i]
		if !quals[im.Qualifier()] && !slices.ContainsFunc(im.Names, func(n *Name) bool { return names[n.Text] }) {
			out = append(out, im)
		}
	}
	return out
}

var tokenRoom = sync.Pool{New: func() any { return new([]Token) }}

// untilUnterminated drops what follows from a string without its closing
// quote: everything reported from its line on is about text read wrongly, so
// the string is the one error.
func untilUnterminated(diags []diag.Diagnostic) []diag.Diagnostic {
	i := slices.IndexFunc(diags, func(d diag.Diagnostic) bool { return d.Code == CodeUnterminatedString })
	if i < 0 {
		return diags
	}
	bad := diags[i]
	kept := diags[:0:0]
	for _, d := range diags {
		if d.Span.Start.Line < bad.Span.Start.Line {
			kept = append(kept, d)
		}
	}
	kept = append(kept, bad)
	diag.Sort(kept)
	return kept
}

// ParseImports reads only the import header of a file: it stops at the
// first line that is not blank, a comment or an import. It must be cheap
// (no full lex of the file) because the driver calls it on every file to
// build the module graph before anything is parsed. The Imports it returns
// are identical to Parse(filename, src).Imports.
func ParseImports(filename string, src []byte) ([]Import, []diag.Diagnostic) {
	imports, diags, _, _, _ := scanHeader(filename, src, nil)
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

// Format prints a module in the canonical layout of `kelp fmt` (SPEC.md
// "Formatter"; the rules are in doc/decisions-syntax.md): idempotent, with
// every comment of m.Comments preserved, and Parse(Format(m)) equal to m up
// to spans. m should come from Parse without diagnostics; a tree with Bad
// nodes prints them as "?".
func Format(w io.Writer, m *Module) error {
	return format(w, m)
}
