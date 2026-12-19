package syntax

import (
	"strconv"

	"kelp/internal/diag"
)

// maxDepth bounds the nesting of expressions, types and patterns so that
// no input can exhaust the stack.
const maxDepth = 1000

// parser is a recursive-descent parser over the token stream.
//
// Newline handling: the lexer has already removed every newline SPEC.md
// makes insignificant by looking at tokens. What remains is decided here:
// inside a brace that holds comma-separated members (record literal, record
// type, requirements, record pattern, match arms, type, effect, class and
// instance bodies) nlSkip is set and Newline tokens are invisible; at the
// top level and inside a block they separate declarations and steps.
type parser struct {
	file    string
	toks    []Token
	pos     int
	nlSkip  bool
	prevEnd diag.Pos // end of the last consumed token
	diags   []diag.Diagnostic
	lastErr int // offset of the last parser error, to suppress cascades
	depth   int
	aborted bool  // nesting limit hit; the rest of the file is skipped
	closeOf []int // for each opening bracket token, the index of its closer or -1
	colons  []int // offsets of ":" characters the lexer reported (sorted)
}

func newParser(file string, toks []Token) *parser {
	p := &parser{file: file, toks: toks, lastErr: -1}
	p.closeOf = make([]int, len(toks))
	var stack []int
	for i, t := range toks {
		p.closeOf[i] = -1
		switch t.Kind {
		case LParen, LBracket, LBrace:
			stack = append(stack, i)
		case RParen, RBracket, RBrace:
			open := openerOf(t.Kind)
			for n := len(stack) - 1; n >= 0; n-- {
				if toks[stack[n]].Kind == open {
					p.closeOf[stack[n]] = i
					stack = stack[:n]
					break
				}
			}
		}
	}
	if len(toks) > 0 {
		p.prevEnd = toks[0].Span.Start
	}
	return p
}

// ---------------------------------------------------------------------------
// Token access

// cur returns the current token, skipping Newline tokens when they are
// insignificant.
func (p *parser) cur() Token {
	if p.nlSkip {
		for p.toks[p.pos].Kind == Newline {
			p.pos++
		}
	}
	return p.toks[p.pos]
}

func (p *parser) kind() Kind { return p.cur().Kind }

// peek returns the n-th token after the current one, skipping Newlines
// when they are insignificant.
func (p *parser) peek(n int) Token {
	p.cur()
	i := p.pos
	for n > 0 && i < len(p.toks)-1 {
		i++
		if p.nlSkip && p.toks[i].Kind == Newline {
			continue
		}
		n--
	}
	return p.toks[i]
}

// peekSkipNL is peek that always skips Newline tokens.
func (p *parser) peekSkipNL(n int) Token {
	i := p.pos
	for p.toks[i].Kind == Newline && i < len(p.toks)-1 {
		i++
	}
	for n > 0 && i < len(p.toks)-1 {
		i++
		if p.toks[i].Kind == Newline {
			continue
		}
		n--
	}
	return p.toks[i]
}

func (p *parser) advance() Token {
	t := p.cur()
	if t.Kind != EOF {
		p.pos++
		p.prevEnd = t.Span.End
	}
	return t
}

func (p *parser) got(k Kind) bool {
	if p.kind() == k {
		p.advance()
		return true
	}
	return false
}

func (p *parser) skipNewlines() {
	for p.toks[p.pos].Kind == Newline {
		p.pos++
	}
}

// spanFrom is the span from start to the end of the last consumed token.
// A node that consumed nothing (start after prevEnd) gets the zero-width
// span at prevEnd, where its missing children are placed too, so that
// children always lie inside their parents.
func (p *parser) spanFrom(start diag.Pos) diag.Span {
	if p.prevEnd.Offset < start.Offset {
		return diag.Span{File: p.file, Start: p.prevEnd, End: p.prevEnd}
	}
	return diag.Span{File: p.file, Start: start, End: p.prevEnd}
}

// emptyPrev is a zero-width span at the end of the last consumed token:
// where a missing construct goes, so that it stays inside its parent.
func (p *parser) emptyPrev() diag.Span {
	return diag.Span{File: p.file, Start: p.prevEnd, End: p.prevEnd}
}

// emptyAt is a zero-width span at the start of the current token.
func (p *parser) emptyAt() diag.Span {
	s := p.cur().Span.Start
	return diag.Span{File: p.file, Start: s, End: s}
}

// ---------------------------------------------------------------------------
// Diagnostics

func (p *parser) report(d diag.Diagnostic) {
	if p.aborted || d.Span.Start.Offset == p.lastErr {
		return
	}
	p.lastErr = d.Span.Start.Offset
	p.diags = append(p.diags, d)
}

func (p *parser) errorf(code diag.Code, s diag.Span, format string, args ...any) {
	p.report(diag.Errorf(code, s, format, args...))
}

// describe renders a token for "found ..." messages.
func describe(t Token) string {
	switch t.Kind {
	case EOF:
		return "end of file"
	case Newline:
		return "end of line"
	case LowerIdent, UpperIdent:
		return "identifier " + strconv.Quote(t.Text)
	case Int, Float:
		return "number " + t.Text
	case String:
		return "string " + t.Text
	}
	if t.Kind >= KwImport && t.Kind <= KwAbort {
		return "keyword \"" + t.Text + "\""
	}
	return "\"" + t.Kind.String() + "\""
}

func quoteKind(k Kind) string {
	switch k {
	case LowerIdent:
		return "a lower-case name"
	case UpperIdent:
		return "an upper-case name"
	case String:
		return "a string"
	case Newline:
		return "end of line"
	}
	return "\"" + k.String() + "\""
}

// errExpected reports "expected X, found Y" at the current token.
func (p *parser) errExpected(what string) {
	t := p.cur()
	p.errorf(CodeUnexpectedToken, t.Span, "expected %s, found %s", what, describe(t))
}

// expect consumes a token of kind k or reports an error. It returns the
// token and whether it was found.
func (p *parser) expect(k Kind) (Token, bool) {
	if t := p.cur(); t.Kind == k {
		return p.advance(), true
	}
	p.errExpected(quoteKind(k))
	return p.cur(), false
}

// expectClose consumes the closer of open or reports it missing.
func (p *parser) expectClose(closer Kind, open Token) bool {
	t := p.cur()
	if t.Kind == closer {
		p.advance()
		return true
	}
	if t.Kind == EOF || p.atNewDecl() {
		d := diag.Errorf(CodeUnclosed, open.Span, "unclosed %q", open.Kind.String())
		if t.Kind == EOF {
			d = d.WithRelated(t.Span, "end of file reached while looking for %q", closer.String())
		} else {
			d = d.WithRelated(t.Span, "the next declaration starts here")
		}
		p.report(d)
		return false
	}
	p.report(diag.Errorf(CodeUnexpectedToken, t.Span, "expected %q, found %s", closer.String(), describe(t)).
		WithRelated(open.Span, "to close this %q", open.Kind.String()))
	return false
}

// atDeclStart reports whether the current token is a keyword that only
// starts a declaration and sits in column 1: a sign that an earlier
// bracket was left open.
func (p *parser) atDeclStart() bool {
	t := p.toks[p.pos]
	if p.nlSkip {
		t = p.cur()
	}
	if t.Span.Start.Col != 1 {
		return false
	}
	switch t.Kind {
	case KwExport, KwType, KwEffect, KwClass, KwInstance, KwImport:
		return true
	}
	return false
}

// atNewDecl is atDeclStart extended with the shapes that start a
// function declaration at the start of a line in column 1: "name(...) ->"
// and "{ ... }" followed by "class", "instance" or "name(". Neither can
// continue a parenthesized list or a block, so the parser uses it there
// (where the lexer may have dropped the newlines) to recover from an
// unclosed bracket. Brace bodies with comma-separated members use only
// atDeclStart.
func (p *parser) atNewDecl() bool {
	if p.atDeclStart() {
		return true
	}
	t := p.cur()
	if t.Span.Start.Col != 1 || t.Span.Start.Line <= p.prevEnd.Line {
		return false
	}
	i := p.pos
	switch t.Kind {
	case LowerIdent:
		if p.toks[i+1].Kind == LParen {
			if j := p.closeOf[i+1]; j > 0 && p.toks[j+1].Kind == Arrow {
				return true
			}
		}
	case LBrace:
		return p.requirementsAt(i)
	}
	return false
}

// requirementsAt reports whether the "{" at token index i opens the
// requirements of a declaration: its "}" is followed by "class",
// "instance" or a lower-case name and "(".
func (p *parser) requirementsAt(i int) bool {
	j := p.closeOf[i]
	if j < 0 || j+2 >= len(p.toks) {
		return false
	}
	switch n := p.toks[j+1]; n.Kind {
	case KwClass, KwInstance:
		return true
	case LowerIdent:
		return p.toks[j+2].Kind == LParen
	}
	return false
}

// colonBefore reports whether the lexer saw a ":" between the previous
// token and the current one (it has already reported it).
func (p *parser) colonBefore() bool {
	a, b := p.prevEnd.Offset, p.cur().Span.Start.Offset
	for _, c := range p.colons {
		if c >= a && c < b {
			return true
		}
	}
	return false
}

// syncTo skips tokens until one of the stop kinds at bracket depth 0, an
// unmatched closing bracket, a declaration keyword in column 1, or EOF.
// Newline is a stop kind only when given (and only seen when significant).
func (p *parser) syncTo(stops ...Kind) {
	depth := 0
	for {
		t := p.cur()
		if t.Kind == EOF {
			return
		}
		if depth == 0 {
			for _, k := range stops {
				if t.Kind == k {
					return
				}
			}
			if p.atDeclStart() || !p.nlSkip && p.atNewDecl() {
				return
			}
		}
		switch t.Kind {
		case LParen, LBracket, LBrace:
			depth++
		case RParen, RBracket, RBrace:
			if depth == 0 {
				return
			}
			depth--
		}
		p.advance()
	}
}

// enter guards recursion depth; it returns false (after reporting once and
// skipping to EOF) when the limit is exceeded.
func (p *parser) enter() bool {
	p.depth++
	if p.depth > maxDepth {
		if !p.aborted {
			p.errorf(CodeTooDeep, p.cur().Span, "nesting is too deep (more than %d levels); the rest of the file is not parsed", maxDepth)
			p.aborted = true
		}
		p.pos = len(p.toks) - 1
		return false
	}
	return true
}

func (p *parser) leave() { p.depth-- }

// commaList parses "item, item, ..." up to closer (not consumed), allowing
// a trailing comma. A missing comma between items on different lines is
// reported with a fix and parsing continues with the next item. canStart
// tells whether a token can begin an item.
func (p *parser) commaList(closer Kind, canStart func(Kind) bool, item func()) {
	isCloser := func(k Kind) bool { return k == closer || closer == Gt && k == GtEq }
	atDecl := p.atDeclStart
	if closer == RParen || closer == RBracket {
		atDecl = p.atNewDecl
	}
	for {
		t := p.cur()
		if isCloser(t.Kind) || t.Kind == EOF || atDecl() {
			return
		}
		start := p.pos
		nd := len(p.diags)
		if !canStart(t.Kind) {
			p.errExpected("an item or " + quoteKind(closer))
			p.syncTo(Comma, closer)
		} else {
			item()
			if len(p.diags) > nd {
				p.syncTo(Comma, closer)
			}
		}
		t = p.cur()
		switch {
		case t.Kind == Comma:
			c := p.advance()
			if n := p.cur(); isCloser(n.Kind) {
				p.report(diag.Errorf(CodeTrailingComma, c.Span, "members are separated by commas, with no trailing comma").
					WithFix("remove the comma", diag.TextEdit{Span: c.Span}))
				return
			}
		case isCloser(t.Kind) || t.Kind == EOF || atDecl():
			return
		case canStart(t.Kind) && len(p.diags) == nd:
			// A missing comma: report it with a fix and go on with the
			// next item as if the comma were there.
			at := diag.Span{File: p.file, Start: p.prevEnd, End: p.prevEnd}
			p.report(diag.Errorf(CodeUnexpectedToken, t.Span, "expected \",\" between items, found %s", describe(t)).
				WithFix("insert a comma", diag.TextEdit{Span: at, NewText: ","}))
		default:
			p.errExpected("\",\" or " + quoteKind(closer))
			p.syncTo(Comma, closer)
			p.got(Comma)
		}
		if p.pos == start {
			p.advance() // guarantee progress
		}
	}
}

// withSkip runs f with Newline tokens insignificant (inside a
// comma-separated brace body) or significant (inside a block).
func (p *parser) withSkip(skip bool, f func()) {
	old := p.nlSkip
	p.nlSkip = skip
	f()
	p.nlSkip = old
}

// ---------------------------------------------------------------------------
// Imports

// scanHeader reads the import header line by line (SPEC.md section 3): it
// stops at the first line that is not blank, a comment or an import line,
// and returns the byte offset and line number where the rest begins. Each
// import line is lexed on its own, so an import never continues onto the
// next line, and nothing after the header is looked at.
func scanHeader(file string, src []byte, comments *[]*Comment) (imports []Import, diags []diag.Diagnostic, rest, restLine, restLineStart int) {
	off, line := 0, 1
	lastStart := 0
	if len(src) >= 3 && src[0] == 0xEF && src[1] == 0xBB && src[2] == 0xBF {
		off = 3
	}
	for off < len(src) {
		end := off
		for end < len(src) && src[end] != '\n' {
			end++
		}
		k := off
		for k < end && (src[k] == ' ' || src[k] == '\t' || src[k] == '\r') {
			k++
		}
		isComment := k+1 < end && src[k] == '/' && src[k+1] == '/'
		if isComment && comments != nil {
			ce := end
			for ce > k && src[ce-1] == '\r' {
				ce--
			}
			ls := off
			if line == 1 {
				ls = 0
			}
			sp := diag.Span{File: file,
				Start: diag.Pos{Offset: k, Line: line, Col: k - ls + 1},
				End:   diag.Pos{Offset: ce, Line: line, Col: ce - ls + 1}}
			*comments = append(*comments, &Comment{Loc: Loc{sp}, Text: string(src[k:ce])})
		}
		blank := k == end || isComment
		if !blank {
			if !isImportWord(src[k:end]) {
				break
			}
			l := newLexer(file, string(src[off:end]), off, line)
			if line == 1 {
				l.lineStart = 0 // a byte order mark still counts as column bytes
			}
			l.run()
			diags = append(diags, l.diags...)
			if comments != nil {
				*comments = append(*comments, l.comments...)
			}
			p := newParser(file, l.toks)
			if im, ok := p.parseImportLine(); ok {
				imports = append(imports, im)
			}
			diags = append(diags, p.diags...)
		}
		lastStart = off
		if line == 1 {
			lastStart = 0
		}
		off = end + 1
		line++
	}
	if off > len(src) {
		return imports, diags, len(src), line - 1, lastStart
	}
	ls := off
	if ls == 3 && line == 1 {
		ls = 0
	}
	return imports, diags, off, line, ls
}

func isImportWord(b []byte) bool {
	const w = "import"
	if len(b) < len(w) || string(b[:len(w)]) != w {
		return false
	}
	return len(b) == len(w) || !isIdentByte(b[len(w)])
}

// parseImportLine parses one import and checks that nothing follows it on
// its line. ok is false when the import is too malformed to use.
func (p *parser) parseImportLine() (Import, bool) {
	im, ok := p.parseImport()
	if t := p.cur(); t.Kind != Newline && t.Kind != EOF {
		if ok {
			p.errorf(CodeImportForm, t.Span, "unexpected %s after import; an import is one line: import A.B, import A.B as M, import A.B (x, y), import go \"path\" as M or import js \"path\" as M", describe(t))
		}
		for p.kind() != Newline && p.kind() != EOF {
			p.advance()
		}
	}
	return im, ok
}

func (p *parser) parseImport() (Import, bool) {
	kw := p.advance() // import
	im := Import{}
	start := kw.Span.Start
	if t := p.cur(); t.Kind == LowerIdent && (t.Text == "go" || t.Text == "js") {
		p.advance()
		kind := ImportGo
		if t.Text == "js" {
			kind = ImportJS
		}
		return p.parseForeignImport(im, start, kind)
	}
	return p.parseModuleImport(im, start)
}

func (p *parser) parseForeignImport(im Import, start diag.Pos, kind ImportKind) (Import, bool) {
	{
		t, ok := p.expect(String)
		if !ok {
			return im, false
		}
		im.Kind = kind
		im.Path = decodeString(t.Text, nil)
		im.PathSpan = t.Span
		if p.kind() != KwAs {
			p.report(diag.Errorf(CodeImportForm, p.cur().Span, "a foreign import needs a name: import go %s as Name", t.Text))
			return im, false
		}
		p.advance()
		a, ok := p.expect(UpperIdent)
		if !ok {
			return im, false
		}
		im.Alias, im.AliasSpan = a.Text, a.Span
		im.Range = p.spanFrom(start)
		return im, true
	}
}

func (p *parser) parseModuleImport(im Import, start diag.Pos) (Import, bool) {
	// Dotted module path of upper-case components.
	first, ok := p.expect(UpperIdent)
	if !ok {
		return im, false
	}
	path := first.Text
	pathEnd := first.Span.End
	for p.kind() == Dot {
		p.advance()
		c := p.cur()
		if c.Kind != UpperIdent {
			p.errorf(CodeImportForm, c.Span, "expected an upper-case module name component, found %s", describe(c))
			return im, false
		}
		p.advance()
		path += "." + c.Text
		pathEnd = c.Span.End
	}
	im.Path = path
	im.PathSpan = diag.Span{File: p.file, Start: first.Span.Start, End: pathEnd}
	im.Kind = ImportModule
	if p.got(KwAs) {
		a, ok := p.expect(UpperIdent)
		if !ok {
			return im, false
		}
		im.Alias, im.AliasSpan = a.Text, a.Span
		im.Kind = ImportAlias
	}
	if open := p.cur(); open.Kind == LParen {
		p.advance()
		im.Kind = ImportNames
		im.Names = []*Name{}
		p.commaList(RParen, func(k Kind) bool { return k == LowerIdent || k == UpperIdent }, func() {
			t := p.advance()
			im.Names = append(im.Names, &Name{Loc: Loc{t.Span}, Text: t.Text})
		})
		if !p.expectClose(RParen, open) {
			im.Range = p.spanFrom(start)
			return im, true
		}
	}
	im.Range = p.spanFrom(start)
	return im, true
}
