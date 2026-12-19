package syntax

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"kelp/internal/diag"
)

// The lexer implements SPEC.md section 2 including "Braces, commas and
// newlines", with one documented exception (doc/decisions-syntax.md): a
// line that ends in ">" keeps its Newline token, because ">" at the end of
// a line almost always closes type arguments ("-> Option<Int>"). The parser
// skips a Newline that follows a binary ">" in an expression, so "a >\n b"
// still continues.
//
// A newline is significant (emitted as a Newline token) unless
//   - the innermost open bracket is "(" or "[";
//   - the last token of the line is a binary operator other than ">", or
//     ",", "=", "->", "(", "[" or "{";
//   - the next line's first token is ".", "..." or "|>";
//   - it is the first line break of the input (nothing to terminate).
//
// Consecutive line breaks collapse into one Newline token, whose span is
// the first line break. Comments are not tokens; they are collected in
// order into comments. A ";" is reported (Kelp has no semicolons) and then
// treated as a line break, so "a = 1; a" recovers as intended. Two
// constructs of the earlier syntax are recognised here because they are
// unambiguous at the character level: ":" (CodeColon, with a fix turning
// "name: Type" into "Type name" when the shape is simple) and "=>"
// (CodeOldSyntax, lexed as "->" with a fix).
type lexer struct {
	file      string
	src       string // src[i] is at file offset base+i
	base      int
	i         int
	line      int // line of src[i]
	lineStart int // file offset of the start of the current line
	toks      []Token
	diags     []diag.Diagnostic
	stack     []Kind // open brackets
	last      Kind   // last emitted non-newline token
	hasLast   bool
	nlPending bool
	nlSpan    diag.Span
	comments  []*Comment
}

func newLexer(file, src string, base, line int) *lexer {
	return &lexer{file: file, src: src, base: base, line: line, lineStart: base,
		toks: make([]Token, 0, len(src)/2+8)} // about one token per 2.5 bytes in typical code
}

func (l *lexer) skipBOM() {
	if strings.HasPrefix(l.src, "\uFEFF") {
		l.i = 3
	}
}

// pos returns the position of src index i, which must be on the current
// line (or be the index just past it).
func (l *lexer) pos(i int) diag.Pos {
	off := l.base + i
	return diag.Pos{Offset: off, Line: l.line, Col: off - l.lineStart + 1}
}

func (l *lexer) span(i, j int) diag.Span {
	return diag.Span{File: l.file, Start: l.pos(i), End: l.pos(j)}
}

func (l *lexer) errorf(code diag.Code, i, j int, format string, args ...any) {
	l.diags = append(l.diags, diag.Errorf(code, l.span(i, j), format, args...))
}

func (l *lexer) run() {
	for l.i < len(l.src) {
		c := l.src[l.i]
		switch {
		case c == '\n':
			l.lineBreak(diag.Span{File: l.file, Start: l.pos(l.i),
				End: diag.Pos{Offset: l.base + l.i + 1, Line: l.line + 1, Col: 1}})
			l.i++
			l.line++
			l.lineStart = l.base + l.i
		case c == ' ' || c == '\t' || c == '\r':
			l.i++
		case c == '/' && l.i+1 < len(l.src) && l.src[l.i+1] == '/':
			start := l.i
			for l.i < len(l.src) && l.src[l.i] != '\n' {
				l.i++
			}
			end := l.i
			for end > start && l.src[end-1] == '\r' {
				end--
			}
			l.comments = append(l.comments, &Comment{Loc: Loc{l.span(start, end)}, Text: l.src[start:end]})
		case c == ';':
			l.semicolon()
		case isLetter(c):
			l.ident()
		case c >= '0' && c <= '9':
			l.number()
		case c == '"':
			l.str()
		default:
			l.punct(c)
		}
	}
	end := len(l.src)
	if l.nlPending && l.significant(EOF) {
		l.toks = append(l.toks, Token{Kind: Newline, Span: l.nlSpan})
	}
	l.toks = append(l.toks, Token{Kind: EOF, Span: l.span(end, end)})
}

func isLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' }

func isIdentByte(c byte) bool { return isLetter(c) || c >= '0' && c <= '9' }

func (l *lexer) lineBreak(s diag.Span) {
	if !l.nlPending {
		l.nlPending = true
		l.nlSpan = s
	}
}

// continues reports whether a line ending in a token of kind k continues
// on the next line.
func continues(k Kind) bool {
	switch k {
	case Comma, Assign, Arrow, LParen, LBracket, LBrace,
		PipeGt, OrOr, AndAnd, EqEq, NotEq, Lt, LtEq, GtEq, PlusPlus,
		Plus, Minus, Star, Slash, Percent:
		return true
	}
	return false
}

// significant decides whether a pending line break before a token of kind
// next is a Newline token.
func (l *lexer) significant(next Kind) bool {
	if !l.hasLast || continues(l.last) {
		return false
	}
	if n := len(l.stack); n > 0 && l.stack[n-1] != LBrace {
		return false
	}
	switch next {
	case Dot, Ellipsis, PipeGt:
		return false
	}
	return true
}

func (l *lexer) emit(k Kind, i, j int) {
	if l.nlPending {
		l.nlPending = false
		if l.significant(k) {
			l.toks = append(l.toks, Token{Kind: Newline, Span: l.nlSpan})
		}
	}
	l.toks = append(l.toks, Token{Kind: k, Text: l.src[i:j], Span: l.span(i, j)})
	l.last, l.hasLast = k, true
	switch k {
	case LParen, LBracket, LBrace:
		l.stack = append(l.stack, k)
	case RParen, RBracket, RBrace:
		open := openerOf(k)
		for n := len(l.stack) - 1; n >= 0; n-- {
			if l.stack[n] == open {
				l.stack = l.stack[:n]
				break
			}
		}
	}
}

func openerOf(k Kind) Kind {
	switch k {
	case RParen:
		return LParen
	case RBracket:
		return LBracket
	}
	return LBrace
}

func (l *lexer) semicolon() {
	i := l.i
	j := i + 1
	// Is the rest of the line blank or a comment?
	k := j
	for k < len(l.src) && (l.src[k] == ' ' || l.src[k] == '\t' || l.src[k] == '\r') {
		k++
	}
	atEnd := k >= len(l.src) || l.src[k] == '\n' || strings.HasPrefix(l.src[k:], "//")
	d := diag.Errorf(CodeSemicolon, l.span(i, j), "Kelp has no semicolons")
	if atEnd {
		d = d.WithFix("remove the semicolon", diag.TextEdit{Span: l.span(i, j)})
	} else {
		ind := l.lineStart - l.base
		e := ind
		for e < len(l.src) && (l.src[e] == ' ' || l.src[e] == '\t') {
			e++
		}
		d = d.WithNote("a newline ends a step; put the next step on its own line").
			WithFix("start a new line", diag.TextEdit{Span: l.span(i, k), NewText: "\n" + l.src[ind:e]})
	}
	l.diags = append(l.diags, d)
	l.lineBreak(l.span(i, j))
	l.i = j
}

func (l *lexer) ident() {
	i := l.i
	j := i + 1
	for j < len(l.src) && isIdentByte(l.src[j]) {
		j++
	}
	l.i = j
	text := l.src[i:j]
	switch {
	case text[0] >= 'A' && text[0] <= 'Z':
		l.emit(UpperIdent, i, j)
	default:
		if k, ok := Keywords[text]; ok {
			l.emit(k, i, j)
		} else {
			l.emit(LowerIdent, i, j)
		}
	}
}

func (l *lexer) number() {
	i := l.i
	j := i
	for j < len(l.src) && l.src[j] >= '0' && l.src[j] <= '9' {
		j++
	}
	kind := Int
	if j+1 < len(l.src) && l.src[j] == '.' && l.src[j+1] >= '0' && l.src[j+1] <= '9' {
		kind = Float
		j++
		for j < len(l.src) && l.src[j] >= '0' && l.src[j] <= '9' {
			j++
		}
	}
	end := j
	for end < len(l.src) && isIdentByte(l.src[end]) {
		end++
	}
	if end > j {
		l.errorf(CodeBadNumber, i, end, "malformed number %q", l.src[i:end])
	}
	l.emit(kind, i, j)
	l.i = end
}

func (l *lexer) str() {
	i := l.i
	j := i + 1
	closed := false
	for j < len(l.src) {
		c := l.src[j]
		if c == '\n' {
			break
		}
		if c == '"' {
			j++
			closed = true
			break
		}
		if c == '\\' && j+1 < len(l.src) && l.src[j+1] != '\n' {
			j += 2
			continue
		}
		j++
	}
	raw := l.src[i:j]
	decodeString(raw, func(a, b int, code diag.Code, msg string) {
		l.errorf(code, i+a, i+b, "%s", msg)
	})
	if !closed {
		end := j
		for end > i && (l.src[end-1] == '\r') {
			end--
		}
		l.errorf(CodeUnterminatedString, i, end, "unterminated string literal")
	}
	l.emit(String, i, j)
	l.i = j
}

// decodeString decodes the raw text of a string token (starting with its
// opening quote, possibly unterminated). report, if non-nil, receives
// malformed escapes and encodings as byte ranges of raw.
func decodeString(raw string, report func(i, j int, code diag.Code, msg string)) string {
	if report == nil {
		report = func(int, int, diag.Code, string) {}
	}
	var b strings.Builder
	b.Grow(len(raw))
	for k := 1; k < len(raw); {
		c := raw[k]
		switch {
		case c == '"':
			return b.String()
		case c == '\\':
			if k+1 >= len(raw) {
				report(k, k+1, CodeBadEscape, "unfinished escape sequence")
				return b.String()
			}
			switch e := raw[k+1]; e {
			case 'n':
				b.WriteByte('\n')
				k += 2
			case 't':
				b.WriteByte('\t')
				k += 2
			case '"', '\\':
				b.WriteByte(e)
				k += 2
			case 'u':
				r, n, ok := unicodeEscape(raw[k:])
				if !ok {
					report(k, k+n, CodeBadEscape, "malformed unicode escape; write \\u{XXXX} with 1 to 6 hex digits naming a Unicode scalar value")
				} else {
					b.WriteRune(r)
				}
				k += n
			default:
				_, size := utf8.DecodeRuneInString(raw[k+1:])
				report(k, k+1+size, CodeBadEscape, fmt.Sprintf("unknown escape sequence %q; the escapes are \\n \\t \\\" \\\\ \\u{...}", raw[k:k+1+size]))
				k += 1 + size
			}
		case c < utf8.RuneSelf:
			b.WriteByte(c)
			k++
		default:
			r, size := utf8.DecodeRuneInString(raw[k:])
			if r == utf8.RuneError && size == 1 {
				report(k, k+1, CodeBadCharacter, "invalid UTF-8 encoding in string literal")
			} else {
				b.WriteString(raw[k : k+size])
			}
			k += size
		}
	}
	return b.String()
}

// unicodeEscape decodes "\u{...}" at the start of s. n is the number of
// bytes consumed (at least 2), also when the escape is malformed.
func unicodeEscape(s string) (r rune, n int, ok bool) {
	n = 2
	if n >= len(s) || s[n] != '{' {
		return 0, n, false
	}
	n++
	digits := 0
	var v rune
	for n < len(s) && digits <= 6 {
		c := s[n]
		var d rune
		switch {
		case c >= '0' && c <= '9':
			d = rune(c - '0')
		case c >= 'a' && c <= 'f':
			d = rune(c-'a') + 10
		case c >= 'A' && c <= 'F':
			d = rune(c-'A') + 10
		case c == '}':
			n++
			if digits == 0 || digits > 6 || v > unicode.MaxRune || v >= 0xD800 && v <= 0xDFFF {
				return 0, n, false
			}
			return v, n, true
		default:
			return 0, n, false
		}
		v = v*16 + d
		digits++
		n++
	}
	return 0, n, false
}

func (l *lexer) punct(c byte) {
	i := l.i
	next := byte(0)
	if i+1 < len(l.src) {
		next = l.src[i+1]
	}
	two := func(k Kind) { l.i = i + 2; l.emit(k, i, i+2) }
	one := func(k Kind) { l.i = i + 1; l.emit(k, i, i+1) }
	switch c {
	case '(':
		one(LParen)
	case ')':
		one(RParen)
	case '[':
		one(LBracket)
	case ']':
		one(RBracket)
	case '{':
		one(LBrace)
	case '}':
		one(RBrace)
	case ',':
		one(Comma)
	case ':':
		l.colon()
	case '.':
		if next == '.' && i+2 < len(l.src) && l.src[i+2] == '.' {
			l.i = i + 3
			l.emit(Ellipsis, i, i+3)
		} else {
			one(Dot)
		}
	case '=':
		switch next {
		case '=':
			two(EqEq)
		case '>':
			l.errorsFix(CodeOldSyntax, i, i+2, "Kelp writes lambdas and match arms with \"->\", not \"=>\"", "replace with ->", "->")
			two(Arrow)
		default:
			one(Assign)
		}
	case '-':
		if next == '>' {
			two(Arrow)
		} else {
			one(Minus)
		}
	case '!':
		if next == '=' {
			two(NotEq)
		} else {
			one(Bang)
		}
	case '|':
		switch next {
		case '>':
			two(PipeGt)
		case '|':
			two(OrOr)
		default:
			one(Bar)
		}
	case '&':
		if next == '&' {
			two(AndAnd)
		} else {
			l.errorf(CodeBadCharacter, i, i+1, "unexpected character '&'; the logical and is \"&&\"")
			l.i++
		}
	case '<':
		if next == '=' {
			two(LtEq)
		} else {
			one(Lt)
		}
	case '>':
		if next == '=' {
			two(GtEq)
		} else {
			one(Gt)
		}
	case '+':
		if next == '+' {
			two(PlusPlus)
		} else {
			one(Plus)
		}
	case '*':
		one(Star)
	case '/':
		one(Slash)
	case '%':
		one(Percent)
	default:
		l.badChar()
	}
}

func (l *lexer) badChar() {
	i := l.i
	r, size := utf8.DecodeRuneInString(l.src[i:])
	l.i += size
	switch {
	case r == utf8.RuneError && size == 1:
		l.errorf(CodeBadCharacter, i, i+1, "invalid UTF-8 encoding")
	case r == '\'':
		l.errorf(CodeBadCharacter, i, i+size, "unexpected character '\\''; strings use double quotes")
	case unicode.IsLetter(r):
		l.errorf(CodeBadCharacter, i, i+size, "unexpected character %q (U+%04X); identifiers are ASCII", r, r)
	case unicode.IsPrint(r):
		l.errorf(CodeBadCharacter, i, i+size, "unexpected character %q", r)
	default:
		l.errorf(CodeBadCharacter, i, i+size, "unexpected character U+%04X", r)
	}
}

func (l *lexer) errorsFix(code diag.Code, i, j int, msg, fixMsg, newText string) {
	l.diags = append(l.diags, diag.Errorf(code, l.span(i, j), "%s", msg).
		WithFix(fixMsg, diag.TextEdit{Span: l.span(i, j), NewText: newText}))
}

// colon reports a ":" (Kelp has no colons). When the colon sits in the
// old "name: Type" shape, with a lower-case name right before it and a
// simple type after it on the same line (a name, possibly qualified, with
// balanced "<...>" arguments), the fix rewrites it to "Type name".
func (l *lexer) colon() {
	i := l.i
	l.i++
	d := diag.Errorf(CodeColon, l.span(i, i+1), "Kelp has no colons; declarations are written type first, as in \"String id\"")
	// Name before the colon.
	ns := i
	for ns > 0 && isIdentByte(l.src[ns-1]) {
		ns--
	}
	lineStart := l.lineStart - l.base
	if ns < i && ns >= lineStart && l.src[ns] >= 'a' && l.src[ns] <= 'z' && (ns == 0 || !isIdentByte(l.src[ns-1])) {
		// Simple type after the colon.
		ts := i + 1
		for ts < len(l.src) && (l.src[ts] == ' ' || l.src[ts] == '\t') {
			ts++
		}
		te := ts
		for te < len(l.src) && (isIdentByte(l.src[te]) || l.src[te] == '.') {
			te++
		}
		if te > ts && isLetter(l.src[ts]) {
			if te < len(l.src) && l.src[te] == '<' {
				depth := 0
				k := te
				for ; k < len(l.src) && l.src[k] != '\n'; k++ {
					if l.src[k] == '<' {
						depth++
					} else if l.src[k] == '>' {
						depth--
						if depth == 0 {
							k++
							break
						}
					}
				}
				if depth == 0 {
					te = k
				} else {
					te = -1
				}
			}
			if te > 0 {
				d = d.WithFix("write the type first", diag.TextEdit{Span: l.span(ns, te), NewText: l.src[ts:te] + " " + l.src[ns:i]})
			}
		}
	}
	l.diags = append(l.diags, d)
}
