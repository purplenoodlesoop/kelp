package syntax

import (
	"bytes"
	"strconv"
	"strings"

	"kelp/internal/diag"
)

// maxDepth bounds the nesting of expressions, types and patterns so that
// no input can exhaust the stack.
const maxDepth = 1000

// parser is a recursive-descent parser over the token stream.
//
// Newline handling: the lexer has already removed every newline SPEC.md
// makes insignificant by looking at tokens. What remains is decided here:
// inside a brace that holds comma-separated members (match arms, effect,
// class and instance bodies) nlSkip is set and Newline tokens are invisible;
// at the top level and inside a block they separate declarations and steps.
type parser struct {
	file    string
	src     string // the whole file, for fixes that move source text
	toks    []Token
	pos     int
	nlSkip  bool
	prevEnd diag.Pos // end of the last consumed token
	diags   []diag.Diagnostic
	lastErr int // offset of the last parser error, to suppress cascades
	depth   int
	aborted bool  // nesting limit hit; the rest of the file is skipped
	closeOf []int // for each opening bracket token, the index of its closer or -1
	openOf  []int // for each closing bracket token, the index of its opener or -1
	colons  []int // offsets of ":" characters the lexer reported (sorted)
	arrow   int   // index of the "->" that ends the guard being parsed, or 0
	hasUnit bool  // the module itself declares or imports a name "Unit"
	docs    []*docBlock
	pipes   []*Pipe
	claims  []claim      // see habits.go
	inHead  bool         // in the condition of an "if" or what a "match" looks at, outside brackets
	typed   *[]typedPart // the typed names in the parameter of a lambda being parsed
	bodyEnd int          // index of the "}" that ends the function being parsed, or 0
	// taken are the keywords that were written as a name; their uses are not
	// reported again.
	taken map[Kind]bool
}

func newParser(file, src string, toks []Token) *parser {
	p := &parser{file: file, src: src, toks: toks, lastErr: -1}
	p.closeOf = make([]int, len(toks))
	p.openOf = make([]int, len(toks))
	var stack []int
	for i, t := range toks {
		p.closeOf[i], p.openOf[i] = -1, -1
		switch t.Kind {
		case LParen, LBracket, LBrace, StrHead:
			stack = append(stack, i)
		case RParen, RBracket, RBrace:
			open := openerOf(t.Kind)
			for n := len(stack) - 1; n >= 0 && !isStrOpen(toks[stack[n]].Kind); n-- {
				if toks[stack[n]].Kind == open {
					p.closeOf[stack[n]], p.openOf[i] = i, stack[n]
					stack = stack[:n]
					break
				}
			}
		case StrMid, StrTail:
			n := len(stack) - 1
			for n >= 0 && !isStrOpen(toks[stack[n]].Kind) {
				n--
			}
			if n >= 0 {
				p.closeOf[stack[n]], p.openOf[i] = i, stack[n]
				stack = stack[:n]
			}
			if t.Kind == StrMid {
				stack = append(stack, i)
			}
		}
	}
	if len(toks) > 0 {
		p.prevEnd = toks[0].Span.Start
	}
	return p
}

func isStrOpen(k Kind) bool { return k == StrHead || k == StrMid }

func isOpener(k Kind) bool {
	return k == LParen || k == LBracket || k == LBrace || isStrOpen(k)
}

func isCloserKind(k Kind) bool {
	return k == RParen || k == RBracket || k == RBrace || k == StrMid || k == StrTail
}

// groupEnd returns the index of the token closing the bracketed group (or
// the interpolated string) opening at token index i, or -1.
func (p *parser) groupEnd(i int) int {
	for i = p.closeOf[i]; i >= 0 && p.toks[i].Kind == StrMid; {
		i = p.closeOf[i]
	}
	return i
}

// at returns the index of the first token at or after index i that is
// visible: Newline tokens are skipped when they are insignificant.
func (p *parser) at(i int) int {
	for p.nlSkip && i < len(p.toks)-1 && p.toks[i].Kind == Newline {
		i++
	}
	return min(i, len(p.toks)-1)
}

func (p *parser) kindAt(i int) Kind { return p.toks[p.at(i)].Kind }

// textOf is the source text of a span.
func (p *parser) textOf(s diag.Span) string { return p.src[s.Start.Offset:s.End.Offset] }

// textRange is the span from a to b.
func (p *parser) textRange(a, b diag.Pos) diag.Span {
	return diag.Span{File: p.file, Start: a, End: b}
}

func (p *parser) insert(at diag.Pos, text string) diag.TextEdit {
	return diag.TextEdit{Span: p.textRange(at, at), NewText: text}
}

// ---------------------------------------------------------------------------
// Documentation comments

// docBlock is a run of "///" lines, each alone on its line.
type docBlock struct {
	span diag.Span
	text string
	used bool
	own  bool // false for a "///" comment after code on its line
}

func isDocComment(c *Comment) bool {
	return strings.HasPrefix(c.Text, "///") && !strings.HasPrefix(c.Text, "////")
}

// setDocs groups the documentation comments of the file into blocks.
func (p *parser) setDocs(comments []*Comment) {
	var last *docBlock
	for _, c := range comments {
		if !isDocComment(c) {
			last = nil
			continue
		}
		text := strings.TrimPrefix(c.Text[3:], " ")
		ls := c.Range.Start.Offset - (c.Range.Start.Col - 1)
		own := strings.TrimLeft(strings.TrimPrefix(p.src[ls:c.Range.Start.Offset], "\uFEFF"), " \t\r") == ""
		if own && last != nil && last.own && last.span.End.Line == c.Range.Start.Line-1 {
			last.text += "\n" + text
			last.span.End = c.Range.End
			continue
		}
		last = &docBlock{span: c.Range, text: text, own: own}
		p.docs = append(p.docs, last)
	}
}

// takeDoc returns the documentation directly before the current token: a
// block of "///" lines that ends on the line before it, with nothing in
// between.
func (p *parser) takeDoc() string {
	t := p.cur()
	lo, hi := 0, len(p.docs)
	for lo < hi {
		if mid := (lo + hi) / 2; p.docs[mid].span.Start.Offset < t.Span.Start.Offset {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	if lo == 0 {
		return ""
	}
	b := p.docs[lo-1]
	if !b.own || b.used || b.span.End.Line != t.Span.Start.Line-1 || p.pos > 0 && b.span.Start.Offset < p.prevEnd.Offset {
		return ""
	}
	b.used = true
	return b.text
}

// finishDocs takes the module's documentation, a block at the top of the
// file that no declaration has claimed, and reports the blocks that document
// nothing. Those are not reported in a file with other syntax errors, whose
// declarations may just not have been reached.
func (p *parser) finishDocs(m *Module, clean bool) {
	for i, b := range p.docs {
		if b.used {
			continue
		}
		if i == 0 && b.own && (len(m.Imports) == 0 || m.Imports[0].Range.Start.Offset > b.span.Start.Offset) &&
			(len(m.Decls) == 0 || m.Decls[0].Span().Start.Offset > b.span.Start.Offset) {
			m.Doc = b.text
			continue
		}
		if clean {
			p.diags = append(p.diags, diag.Errorf(CodeDocComment, b.span, "this documentation comment documents nothing").
				WithNote("\"///\" lines go directly before a declaration, field, variant, operation, method or parameter, without a blank line, or at the top of the file; write \"//\" for any other comment"))
		}
	}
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
	case Char:
		return "character " + t.Text
	case String:
		if strings.Contains(t.Text, "\n") {
			return "a multi-line string"
		}
		return "string " + t.Text
	case StrHead:
		return "a string"
	case StrMid, StrTail:
		return "the \"}\" of a string's ${...}"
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
	if p.stray(t) {
		return
	}
	p.errorf(CodeUnexpectedToken, t.Span, "expected %s, found %s", what, describe(t))
}

// stray reports a character that no token of Kelp has, if t is one.
func (p *parser) stray(t Token) bool {
	switch {
	case t.Kind != Other:
		return false
	case t.Text[0] == '`': // reported by the lexer
		p.lastErr = t.Span.Start.Offset
	case t.Text == "\\":
		p.errorf(CodeBadCharacter, t.Span, "unexpected character '\\'; a lambda is written (x) -> x + 1")
	case t.Text == "@":
		p.errorf(CodeBadCharacter, t.Span, "unexpected character '@'; Kelp has no annotations, and a pattern names a whole value with \"as\": Some(_) as option")
	case t.Text == "$":
		p.errorf(CodeBadCharacter, t.Span, "unexpected character '$'; in a string, ${x} puts a value in")
	default:
		p.errorf(CodeBadCharacter, t.Span, "unexpected character %q", t.Text[0])
	}
	return true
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
	if p.stray(t) {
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
	case KwExport, KwOpaque, KwType, KwEffect, KwClass, KwInstance, KwImport:
		return true
	}
	return false
}

// atNewDecl is atDeclStart extended with the shape that starts a function
// declaration at the start of a line in column 1: an optional result type, a
// lower-case name, optional requirements, parameters and "{". It can neither
// continue a parenthesized list nor be a step of a block, so the parser uses
// it there (where the lexer may have dropped the newlines) to recover from
// an unclosed bracket. Brace bodies with comma-separated members use only
// atDeclStart.
func (p *parser) atNewDecl() bool {
	if p.atDeclStart() {
		return true
	}
	t := p.cur()
	if t.Span.Start.Col != 1 || t.Span.Start.Line <= p.prevEnd.Line {
		return false
	}
	return p.funcHeaderAt(p.pos)
}

func (p *parser) funcHeaderAt(i int) bool {
	if k := p.toks[i+min(1, len(p.toks)-1-i)].Kind; p.toks[i].Kind != LowerIdent || k != LParen && k != LBracket {
		if i = p.typeEnd(i); i < 0 || p.kindAt(i) != LowerIdent {
			return false
		}
		i = p.at(i)
	}
	i++
	if p.kindAt(i) == LBracket {
		if i = p.closeOf[p.at(i)]; i < 0 {
			return false
		}
		i++
	}
	if p.kindAt(i) != LParen {
		return false
	}
	j := p.closeOf[p.at(i)]
	return j >= 0 && p.toks[j+1].Kind == LBrace && p.toks[j+1].Span.Start.Line == p.toks[j].Span.End.Line
}

// typeEnd returns the index after the type starting at token index i, or
// -1 when the tokens there do not have the shape of a type. It consumes and
// reports nothing.
func (p *parser) typeEnd(i int) int {
	i = p.at(i)
	switch p.toks[i].Kind {
	case UpperIdent:
		i++
		if p.kindAt(i) == Dot && p.kindAt(p.at(i)+1) == UpperIdent {
			i = p.at(p.at(i)+1) + 1
		}
		i = p.argsEnd(i)
	case LowerIdent:
		i = p.argsEnd(i + 1)
	case LParen:
		i = p.closeOf[i] + 1
	case KwFn:
	default:
		return -1
	}
	for i > 0 && p.kindAt(i) == KwFn {
		i = p.at(i) + 1
		if p.kindAt(i) == LBracket {
			i = p.closeOf[p.at(i)] + 1
		}
		if i <= 0 || p.kindAt(i) != LParen {
			return -1
		}
		i = p.closeOf[p.at(i)] + 1
	}
	if i <= 0 {
		return -1
	}
	return i
}

// argsEnd returns the index after optional type arguments at index i, or
// -1 when a "<" there opens none.
func (p *parser) argsEnd(i int) int {
	if p.kindAt(i) != Lt {
		return i
	}
	depth := 0
	for i = p.at(i); i < len(p.toks); i++ {
		switch p.toks[i].Kind {
		case Lt:
			depth++
		case Gt:
			if depth--; depth == 0 {
				return i + 1
			}
		case LParen, LBracket:
			if i = p.closeOf[i]; i < 0 {
				return -1
			}
		case Newline:
			// Only before "," or ">"; after a "," the lexer drops it.
			if k := p.toks[i+1].Kind; !p.nlSkip && k != Gt && k != Comma {
				return -1
			}
		case UpperIdent, LowerIdent, Dot, Comma, String, KwFn:
		case Int:
			// The size of Go.Array<Byte, 32>, and not a comparison with 32.
			if p.toks[i-1].Kind != Comma || p.toks[i+1].Kind != Gt {
				return -1
			}
		default:
			return -1
		}
	}
	return -1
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
		if isCloserKind(t.Kind) {
			if depth == 0 {
				return
			}
			depth--
		}
		if isOpener(t.Kind) {
			depth++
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

// commaList parses "item, item, ..." up to closer (not consumed). A
// trailing comma is accepted (the formatter removes it). A missing comma
// between two items is reported with a fix and parsing continues with the
// next item. canStart tells whether a token can begin an item. The list also
// ends at a closer that belongs to an outer bracket, which the caller's
// expectClose reports; a stray closer is skipped.
func (p *parser) commaList(closer Kind, canStart func(Kind) bool, item func()) {
	defer func(old bool) { p.inHead = old }(p.inHead)
	p.inHead = false
	isCloser := func(k Kind) bool { return k == closer || closer == Gt && k == GtEq }
	atDecl := p.atDeclStart
	if closer == RParen || closer == RBracket {
		atDecl = p.atNewDecl
	}
	done := func() bool {
		t := p.cur()
		return isCloser(t.Kind) || t.Kind == EOF || isCloserKind(t.Kind) && p.openOf[p.pos] >= 0 || atDecl()
	}
	for !done() {
		start := p.pos
		nd := len(p.diags)
		if !canStart(p.kind()) {
			p.errExpected("an item or " + quoteKind(closer))
			p.syncTo(Comma, closer)
		} else {
			item()
			if len(p.diags) > nd {
				p.syncTo(Comma, closer)
			}
		}
		t := p.cur()
		switch {
		case t.Kind == Comma:
			p.advance()
		case done():
			return
		case canStart(t.Kind) && len(p.diags) == nd:
			// A missing comma: report it with a fix and go on with the
			// next item as if the comma were there.
			p.report(diag.Errorf(CodeUnexpectedToken, t.Span, "expected \",\" between items, found %s", describe(t)).
				WithFix("insert a comma", p.insert(p.prevEnd, ",")))
		case t.Kind == Assign && len(p.diags) == nd:
			p.lesson(diag.Errorf(CodeUnexpectedToken, t.Span, "expected \",\" or %s, found \"=\"", quoteKind(closer)).
				WithNote("several steps are a block in braces, also after the -> of a lambda: (x) -> { y = x + 1 ... }"), t.Span.Start, t.Span.End)
			p.syncTo(Comma, closer)
			p.got(Comma)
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

// headExpr parses the condition of an "if" or what a "match" looks at.
func (p *parser) headExpr() Expr {
	old := p.inHead
	p.inHead = true
	x := p.parseExpr()
	p.inHead = old
	return x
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
// stops at the first line that is not blank, a comment or an import, and
// returns the byte offset and line number where the rest begins. Each import
// is lexed on its own, with the lines that its list goes on for, and nothing
// after the header is looked at.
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
			if !isImportLine(src[k:end]) {
				break
			}
			end = importEnd(src, k, end)
			l := newLexer(file, string(src[off:end]), off, line)
			if line == 1 {
				l.lineStart = 0 // a byte order mark still counts as column bytes
			}
			if last := bytes.LastIndexByte(src[off:end], '\n'); last >= 0 {
				line += bytes.Count(src[off:end], []byte{'\n'})
				off += last + 1
			}
			l.run()
			if comments != nil {
				*comments = append(*comments, l.comments...)
			}
			p := newParser(file, "", l.toks) // no import fix moves source text
			if im, ok := p.parseImportLine(); ok {
				imports = append(imports, im)
			}
			diags = append(diags, p.settle(l.diags)...)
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

// importEnd returns where the import ends whose first line is src[from:end]: at
// the end of that line, or, when its list of names is open there, of the line
// with the closing parenthesis. The lines between are indented, blank or
// comments; a list that is not closed ends before any other.
func importEnd(src []byte, from, end int) int {
	// Before a list stands no string and no comment.
	open := bytes.IndexAny(src[from:end], "(\"/")
	if open < 0 || src[from+open] != '(' {
		return end
	}
	for at, stop := from+open, end; ; {
		text, _, _ := bytes.Cut(src[at:stop], []byte("//"))
		if bytes.IndexByte(text, ')') >= 0 {
			return stop
		}
		if stop == len(src) {
			return stop
		}
		at = stop + 1
		if at < len(src) && !bytes.ContainsRune([]byte(" \t\r\n/)"), rune(src[at])) {
			return stop
		}
		if n := bytes.IndexByte(src[at:], '\n'); n >= 0 {
			stop = at + n
		} else {
			stop = len(src)
		}
	}
}

// isImportLine reports whether a line starts with "import" or "export
// import".
func isImportLine(b []byte) bool {
	s := string(b)
	if rest, ok := cutWord(s, "export"); ok {
		s = strings.TrimLeft(rest, " \t")
	}
	_, ok := cutWord(s, "import")
	return ok
}

func cutWord(s, w string) (string, bool) {
	rest, ok := strings.CutPrefix(s, w)
	return rest, ok && (rest == "" || !isIdentByte(rest[0]))
}

// parseImportLine parses one import and checks that nothing follows it on
// its last line. ok is false when the import is too malformed to use.
func (p *parser) parseImportLine() (Import, bool) {
	start := p.cur().Span.Start
	if d, ok := p.foreignImport(); ok {
		for p.kind() != Newline && p.kind() != EOF {
			p.advance()
		}
		p.lesson(d, start, p.prevEnd)
		return Import{}, false
	}
	im, ok := p.parseImport()
	if t := p.cur(); t.Kind != Newline && t.Kind != EOF {
		if ok {
			if t.Kind == LowerIdent && (t.Text == "hiding" || t.Text == "exposing") {
				from := im.Range.End
				for p.kind() != Newline && p.kind() != EOF {
					p.advance()
				}
				p.lesson(diag.Errorf(CodeImportForm, t.Span, "an import brings no function without its module, so there is nothing to hide or to choose: import %s", im.Path).
					WithFix("remove it", p.replace(from, p.prevEnd, "")), t.Span.Start, p.prevEnd)
				return im, ok
			}
			p.lesson(diag.Errorf(CodeImportForm, t.Span, "unexpected %s after import; an import has a line of its own: import A.B, import A.B as M, import A.B (T, U), import go \"path\" as M or import js \"path\" as M", describe(t)), t.Span.Start, p.toks[len(p.toks)-1].Span.End)
		}
		for p.kind() != Newline && p.kind() != EOF {
			p.advance()
		}
	}
	return im, ok
}

func (p *parser) parseImport() (Import, bool) {
	start := p.cur().Span.Start
	im := Import{Export: p.got(KwExport)}
	p.advance() // import
	if t := p.cur(); t.Kind == LowerIdent && (t.Text == "go" || t.Text == "js") {
		if im.Export {
			p.errorf(CodeImportForm, t.Span, "only a Kelp module's names can be re-exported: export import A.B (names)")
			return im, false
		}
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
		if strings.HasPrefix(t.Text, `"""`) {
			p.errorf(CodeImportForm, t.Span, "an import path is a one-line string")
			return im, false
		}
		im.Path = decodeString(t.Text)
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
			d := diag.Errorf(CodeImportForm, c.Span, "expected an upper-case module name component, found %s", describe(c))
			if c.Kind == LowerIdent && strings.Contains(path, ".") {
				d.Message = "a function is not imported itself: import " + path + ", and write " + path[strings.LastIndexByte(path, '.')+1:] + "." + c.Text
				if k := p.peek(1).Kind; k == Newline || k == EOF {
					d = d.WithFix("import the module", p.replace(pathEnd, c.Span.End, ""))
				}
			}
			p.report(d)
			return im, false
		}
		p.advance()
		path += "." + c.Text
		pathEnd = c.Span.End
	}
	im.Path = path
	im.PathSpan = diag.Span{File: p.file, Start: first.Span.Start, End: pathEnd}
	im.Kind = ImportModule
	if as := p.cur(); as.Kind == KwAs {
		if im.Export {
			p.errorf(CodeImportForm, as.Span, "a re-export has no alias: export import %s (names)", path)
			return im, false
		}
		p.advance()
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
			if t.Kind == LowerIdent && !im.Export {
				last := path[strings.LastIndexByte(path, '.')+1:]
				if im.Alias != "" {
					last = im.Alias
				}
				if n := len(p.diags); n > 0 && p.diags[n-1].Code == CodeImportLowerName {
					return // one error for the list
				}
				p.errorf(CodeImportLowerName, t.Span, "functions and constants cannot be listed, since they are always written with their module; write %s.%s where it is used", last, t.Text)
				return
			}
			im.Names = append(im.Names, &Name{Loc: Loc{t.Span}, Text: t.Text})
		})
		nd := len(p.diags)
		if nd > 0 && len(im.Names) == 0 && p.kind() == RParen && p.diags[nd-1].Code == CodeImportLowerName {
			p.diags[nd-1] = p.diags[nd-1].WithFix("import the module alone", p.replace(p.toks[p.openOf[p.pos]-1].Span.End, p.cur().Span.End, ""))
		}
		if !p.expectClose(RParen, open) {
			im.Range = p.spanFrom(start)
			return im, true
		}
		if len(im.Names) == 0 && nd == 0 {
			p.errorf(CodeImportForm, p.spanFrom(open.Span.Start), "an import list names at least one type, class or effect")
		}
	} else if im.Export {
		p.errorf(CodeImportForm, p.cur().Span, "a re-export lists its names: export import %s (names)", path)
		return im, false
	}
	im.Range = p.spanFrom(start)
	return im, true
}
