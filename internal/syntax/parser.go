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
// inside a brace that holds comma-separated items (record literal, record
// type, effect row, record pattern, match, handler, data, effect, class and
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
	closeOf []int // for each "(" token, the index of its ")" or -1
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

func (p *parser) spanFrom(start diag.Pos) diag.Span {
	end := p.prevEnd
	if end.Offset < start.Offset {
		end = start
	}
	return diag.Span{File: p.file, Start: start, End: end}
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
	if t.Kind >= KwImport && t.Kind <= KwAssert {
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
	case KwExport, KwType, KwData, KwEffect, KwClass, KwInstance, KwTest, KwImport:
		return true
	}
	return false
}

// atNewDecl is atDeclStart extended with the shape of a value
// declaration at the start of a line in column 1: "name:", "name =" or
// "name(...) =". None of these can continue a parenthesized list or a
// block, so the parser uses it there (where the lexer may have dropped the
// newlines) to recover from an unclosed bracket. Brace bodies with
// comma-separated items use only atDeclStart, since "a: 1" in column 1 is
// a valid record field.
func (p *parser) atNewDecl() bool {
	if p.atDeclStart() {
		return true
	}
	t := p.cur()
	if t.Kind != LowerIdent || t.Span.Start.Col != 1 || t.Span.Start.Line <= p.prevEnd.Line {
		return false
	}
	i := p.pos + 1
	for p.nlSkip && p.toks[i].Kind == Newline {
		i++
	}
	switch p.toks[i].Kind {
	case Colon, Assign:
		return true
	case LParen:
		if j := p.closeOf[i]; j > 0 && p.toks[j+1].Kind == Assign {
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
			p.advance()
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
func scanHeader(file string, src []byte) (imports []Import, diags []diag.Diagnostic, rest, restLine, restLineStart int) {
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
		blank := k == end || k+1 < end && src[k] == '/' && src[k+1] == '/'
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
			p.errorf(CodeImportForm, t.Span, "unexpected %s after import; an import is one line: import A.B, import A.B as M, import A.B (x, y) or import go \"path\" as M", describe(t))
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
	if p.got(KwGo) {
		t, ok := p.expect(String)
		if !ok {
			return im, false
		}
		im.Kind = ImportGo
		im.Path = decodeString(t.Text, nil)
		im.PathSpan = t.Span
		if p.kind() != KwAs {
			p.report(diag.Errorf(CodeImportForm, p.cur().Span, "a Go import needs a name: import go %s as Name", t.Text))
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

// ---------------------------------------------------------------------------
// Module and declarations

func (p *parser) parseModule(m *Module) {
	for {
		p.skipNewlines()
		t := p.cur()
		if t.Kind == EOF {
			return
		}
		start := p.pos
		nd := len(p.diags)
		if d := p.parseDecl(); d != nil {
			m.Decls = append(m.Decls, d)
		}
		t = p.cur()
		if t.Kind != Newline && t.Kind != EOF && !p.atNewDecl() {
			if len(p.diags) == nd {
				p.errorf(CodeUnexpectedToken, t.Span, "expected end of line after declaration, found %s", describe(t))
			}
			p.syncDecl()
		}
		if p.pos == start {
			p.advance()
		}
	}
}

// syncDecl skips to the end of the current declaration: a Newline at
// bracket depth 0, or the start of a line that looks like a declaration.
func (p *parser) syncDecl() {
	depth := 0
	for {
		t := p.toks[p.pos]
		switch t.Kind {
		case EOF:
			return
		case Newline:
			p.pos++
			if depth <= 0 {
				return
			}
			n := p.toks[p.pos]
			if n.Span.Start.Col == 1 && (n.Kind == LowerIdent || p.atDeclStart()) {
				return
			}
			continue
		case LParen, LBracket, LBrace:
			depth++
		case RParen, RBracket, RBrace:
			depth--
		}
		if p.pos > 0 && p.atDeclStart() && p.toks[p.pos-1].Kind == Newline {
			return
		}
		p.pos++
		p.prevEnd = t.Span.End
	}
}

func (p *parser) parseDecl() Decl {
	start := p.cur().Span.Start
	export := false
	var exportTok Token
	if p.kind() == KwExport {
		exportTok = p.advance()
		export = true
	}
	switch t := p.cur(); t.Kind {
	case KwType:
		return p.parseTypeAlias(start, export)
	case KwData:
		return p.parseData(start, export)
	case KwEffect:
		return p.parseEffect(start, export)
	case KwClass:
		return p.parseClass(start, export)
	case KwInstance:
		if export {
			p.report(diag.Errorf(CodeUnexpectedToken, exportTok.Span, "instances are always exported; remove \"export\"").
				WithFix("remove \"export\"", diag.TextEdit{Span: diag.Span{File: p.file, Start: exportTok.Span.Start, End: t.Span.Start}}))
		}
		return p.parseInstance(start)
	case KwTest:
		if export {
			p.errorf(CodeUnexpectedToken, exportTok.Span, "a test cannot be exported")
		}
		return p.parseTest(start)
	case KwImport:
		p.errorf(CodeImportAfterDecl, t.Span, "imports must come before every declaration")
		for p.kind() != Newline && p.kind() != EOF {
			p.advance()
		}
		return nil
	case LowerIdent:
		switch p.peek(1).Kind {
		case Colon:
			return p.parseSig(start, export)
		case LParen, Assign:
			return p.parseDef(start, export)
		}
		p.advance()
		p.errExpected("\":\" (a signature), \"(\" or \"=\" (a definition)")
		return nil
	default:
		if export {
			p.errExpected("a declaration after \"export\"")
		} else {
			p.errExpected("a declaration")
		}
		return nil
	}
}

// declName parses an upper-case declared name, rejecting True and False.
func (p *parser) declName() *Name {
	t, ok := p.expect(UpperIdent)
	if !ok {
		return &Name{Loc: Loc{p.emptyPrev()}}
	}
	if t.Text == "True" || t.Text == "False" {
		p.errorf(CodeReservedName, t.Span, "%s is a built-in boolean literal and cannot be declared", t.Text)
	}
	return &Name{Loc: Loc{t.Span}, Text: t.Text}
}

// typeParams parses an optional "<a, b>" list of declaration parameters.
func (p *parser) typeParams() []*TypeParam {
	open := p.cur()
	if open.Kind != Lt {
		return nil
	}
	p.advance()
	ps := []*TypeParam{}
	p.withSkip(true, func() {
		p.commaList(Gt, func(k Kind) bool { return k == LowerIdent || k == UpperIdent }, func() {
			t := p.advance()
			if t.Kind != LowerIdent {
				p.errorf(CodeUnexpectedToken, t.Span, "type parameters are lower-case names, found %s", describe(t))
				return
			}
			ps = append(ps, &TypeParam{Loc: Loc{t.Span}, Name: t.Text})
		})
		p.expectGt(open)
	})
	return ps
}

// expectGt consumes ">" closing type arguments or parameters; a ">=" token
// is split so that "type A<a>= B" parses.
func (p *parser) expectGt(open Token) {
	t := p.cur()
	if t.Kind == GtEq {
		gtEnd := t.Span.Start
		gtEnd.Offset++
		gtEnd.Col++
		p.prevEnd = gtEnd
		p.toks[p.pos] = Token{Kind: Assign, Text: "=", Span: diag.Span{File: t.Span.File, Start: gtEnd, End: t.Span.End}}
		return
	}
	p.expectClose(Gt, open)
}

func (p *parser) parseTypeAlias(start diag.Pos, export bool) Decl {
	p.advance()
	d := &TypeAliasDecl{Export: export}
	d.Name = p.declName()
	d.Params = p.typeParams()
	if _, ok := p.expect(Assign); ok {
		d.Type = p.parseType()
	} else {
		d.Type = &BadType{Loc{p.emptyPrev()}}
	}
	d.Range = p.spanFrom(start)
	return d
}

func (p *parser) parseData(start diag.Pos, export bool) Decl {
	p.advance()
	d := &DataDecl{Export: export}
	d.Name = p.declName()
	d.Params = p.typeParams()
	d.Ctors = []*CtorDecl{}
	if open, ok := p.expect(LBrace); ok {
		p.withSkip(true, func() {
			p.commaList(RBrace, func(k Kind) bool { return k == UpperIdent }, func() {
				cs := p.cur().Span.Start
				c := &CtorDecl{Name: p.declName()}
				if lp := p.cur(); lp.Kind == LParen {
					p.advance()
					c.Fields = []Type{}
					p.commaList(RParen, canStartType, func() { c.Fields = append(c.Fields, p.parseType()) })
					p.expectClose(RParen, lp)
				}
				c.Range = p.spanFrom(cs)
				d.Ctors = append(d.Ctors, c)
			})
			p.expectClose(RBrace, open)
		})
	}
	if t := p.cur(); t.Kind == LowerIdent && t.Text == "deriving" {
		p.advance()
		d.Deriving = []*QualName{}
		if open, ok := p.expect(LParen); ok {
			p.commaList(RParen, func(k Kind) bool { return k == UpperIdent }, func() {
				d.Deriving = append(d.Deriving, p.qualName(UpperIdent))
			})
			p.expectClose(RParen, open)
		}
	}
	d.Range = p.spanFrom(start)
	return d
}

func (p *parser) parseEffect(start diag.Pos, export bool) Decl {
	p.advance()
	d := &EffectDecl{Export: export}
	d.Name = p.declName()
	d.Params = p.typeParams()
	d.Ops = []*OpDecl{}
	if open, ok := p.expect(LBrace); ok {
		p.withSkip(true, func() {
			p.commaList(RBrace, func(k Kind) bool { return k == LowerIdent }, func() {
				t := p.advance()
				op := &OpDecl{Name: &Name{Loc: Loc{t.Span}, Text: t.Text}}
				if _, ok := p.expect(Colon); ok {
					op.Type = p.parseType()
				} else {
					op.Type = &BadType{Loc{p.emptyPrev()}}
				}
				op.Range = p.spanFrom(t.Span.Start)
				d.Ops = append(d.Ops, op)
			})
			p.expectClose(RBrace, open)
		})
	}
	d.Range = p.spanFrom(start)
	return d
}

func (p *parser) parseClass(start diag.Pos, export bool) Decl {
	p.advance()
	d := &ClassDecl{Export: export}
	d.Name = p.declName()
	if ps := p.typeParams(); len(ps) == 1 {
		d.Param = ps[0]
	} else {
		at := p.emptyPrev()
		if len(ps) > 1 {
			at = ps[1].Range
		}
		p.errorf(CodeUnexpectedToken, at, "a class has exactly one type parameter: class %s<a>", d.Name.Text)
		if len(ps) > 0 {
			d.Param = ps[0]
		} else {
			d.Param = &TypeParam{Loc: Loc{at}}
		}
	}
	if p.got(Colon) {
		d.Supers = p.constraints()
	}
	d.Methods = []*SigDecl{}
	if open, ok := p.expect(LBrace); ok {
		p.withSkip(true, func() {
			p.commaList(RBrace, func(k Kind) bool { return k == LowerIdent }, func() {
				s := p.cur().Span.Start
				if p.peek(1).Kind == Colon {
					d.Methods = append(d.Methods, p.parseSig(s, false).(*SigDecl))
				} else {
					d.Defaults = append(d.Defaults, p.parseDef(s, false).(*DefDecl))
				}
			})
			p.expectClose(RBrace, open)
		})
	}
	d.Range = p.spanFrom(start)
	return d
}

func (p *parser) parseInstance(start diag.Pos) Decl {
	p.advance()
	d := &InstanceDecl{}
	c := p.constraint()
	d.Class, d.Type = c.Class, c.Type
	if p.got(KwWhere) {
		d.Context = p.constraints()
	}
	d.Methods = []*DefDecl{}
	if open, ok := p.expect(LBrace); ok {
		p.withSkip(true, func() {
			p.commaList(RBrace, func(k Kind) bool { return k == LowerIdent }, func() {
				d.Methods = append(d.Methods, p.parseDef(p.cur().Span.Start, false).(*DefDecl))
			})
			p.expectClose(RBrace, open)
		})
	}
	d.Range = p.spanFrom(start)
	return d
}

// constraints parses "C<T>, D<U>, ...". A comma continues the list only
// when an upper-case name follows, so the list can end a class body item.
func (p *parser) constraints() []*Constraint {
	cs := []*Constraint{p.constraint()}
	for p.kind() == Comma && p.peek(1).Kind == UpperIdent {
		p.advance()
		cs = append(cs, p.constraint())
	}
	return cs
}

func (p *parser) constraint() *Constraint {
	start := p.cur().Span.Start
	c := &Constraint{}
	if p.kind() != UpperIdent {
		p.errExpected("a class constraint such as Show<a>")
		s := p.emptyPrev()
		c.Class = &QualName{Loc: Loc{s}}
		c.Type = &BadType{Loc{s}}
		c.Range = s
		return c
	}
	c.Class = p.qualName(UpperIdent)
	open := p.cur()
	if open.Kind != Lt {
		p.errExpected("\"<\" and the constrained type")
		c.Type = &BadType{Loc{p.emptyPrev()}}
		c.Range = p.spanFrom(start)
		return c
	}
	args := p.typeArgs()
	switch {
	case len(args) == 1:
		c.Type = args[0]
	case len(args) == 0:
		c.Type = &BadType{Loc{p.spanFrom(open.Span.Start)}}
		p.errorf(CodeUnexpectedToken, p.spanFrom(open.Span.Start), "a constraint names exactly one type")
	default:
		c.Type = args[0]
		p.errorf(CodeUnexpectedToken, args[1].Span(), "classes have a single parameter; a constraint names exactly one type")
	}
	c.Range = p.spanFrom(start)
	return c
}

func (p *parser) parseSig(start diag.Pos, export bool) Decl {
	t := p.advance()
	d := &SigDecl{Export: export, Name: &Name{Loc: Loc{t.Span}, Text: t.Text}}
	p.advance() // :
	d.Type = p.parseType()
	if p.got(KwWhere) {
		d.Constraints = p.constraints()
	}
	d.Range = p.spanFrom(start)
	return d
}

func (p *parser) parseDef(start diag.Pos, export bool) Decl {
	t, ok := p.expect(LowerIdent)
	d := &DefDecl{Export: export, Name: &Name{Loc: Loc{t.Span}, Text: t.Text}}
	if !ok {
		d.Name = &Name{Loc: Loc{p.emptyAt()}}
	}
	if open := p.cur(); open.Kind == LParen {
		p.advance()
		d.Params = p.patternList(RParen)
		p.expectClose(RParen, open)
	}
	if _, ok := p.expect(Assign); ok {
		d.Body = p.parseExpr()
	} else {
		d.Body = &BadExpr{Loc{p.emptyPrev()}}
	}
	d.Range = p.spanFrom(start)
	return d
}

func (p *parser) parseTest(start diag.Pos) Decl {
	p.advance()
	d := &TestDecl{}
	if t, ok := p.expect(String); ok {
		d.Name = decodeString(t.Text, nil)
		d.NameSpan = t.Span
	}
	d.Body = p.parseBlock()
	d.Range = p.spanFrom(start)
	return d
}

// qualName parses "Name" or "Q.Name" whose first token has kind first; the
// qualifier is always upper-case and the name may be either case.
func (p *parser) qualName(first Kind) *QualName {
	t := p.advance()
	q := &QualName{Name: t.Text, NameSpan: t.Span}
	if t.Kind == UpperIdent && p.kind() == Dot {
		if n := p.peek(1); n.Kind == UpperIdent || n.Kind == LowerIdent {
			p.advance()
			p.advance()
			q.Qualifier, q.QualSpan = t.Text, t.Span
			q.Name, q.NameSpan = n.Text, n.Span
		}
	}
	q.Range = diag.Span{File: p.file, Start: t.Span.Start, End: q.NameSpan.End}
	return q
}
