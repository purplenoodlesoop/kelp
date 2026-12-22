package syntax

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"kelp/internal/diag"
)

// The lexer implements SPEC.md section 2, including "Braces, commas and
// newlines".
//
// A newline is significant (emitted as a Newline token) unless
//   - the innermost open bracket is "(", "[" or the "${" of a string;
//   - the last token of the line is a binary operator other than ">", or
//     ",", "=", "->", "(", "[" or "{";
//   - the next line's first token is ".", "...", "|>" or "|";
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
//
// Interpolation: when a string reaches "${", interpEnd finds the matching
// "}" by a light scan that knows only strings, characters, comments and
// braces. The lexer then emits StrHead, lexes the expression with the main
// loop, and resumes the string at that "}" (StrMid or StrTail). A "${"
// without a matching "}" is reported and kept as text, so the string tokens
// are always balanced.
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
	first     int         // file offset of the start of the first line
	interp    []interp    // open interpolations, innermost last
	interpAt  map[int]int // memo of interpEnd

	// interpDeep is set when interpolations nest beyond maxDepth; the rest of
	// the file's are then taken as unclosed, so that no input takes quadratic
	// time.
	interpDeep bool
}

// interp is an open "${": its string resumes at the "}" at src index end.
type interp struct {
	end   int
	multi bool
	open  diag.Span // the string's first token, for "unterminated"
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
// line, be the index just past it, or lie before it (inside a multi-line
// string).
func (l *lexer) pos(i int) diag.Pos {
	off := l.base + i
	if off < l.lineStart {
		p := diag.Pos{Offset: off, Line: l.line - strings.Count(l.src[i:l.lineStart-l.base], "\n")}
		ls := l.first
		if n := strings.LastIndexByte(l.src[:i], '\n'); n >= 0 {
			ls = l.base + n + 1
		}
		p.Col = off - ls + 1
		return p
	}
	return diag.Pos{Offset: off, Line: l.line, Col: off - l.lineStart + 1}
}

func (l *lexer) span(i, j int) diag.Span {
	return diag.Span{File: l.file, Start: l.pos(i), End: l.pos(j)}
}

func (l *lexer) errorf(code diag.Code, i, j int, format string, args ...any) {
	l.diags = append(l.diags, diag.Errorf(code, l.span(i, j), format, args...))
}

func (l *lexer) run() {
	l.first = l.lineStart
	for l.i < len(l.src) {
		if n := len(l.interp); n > 0 && l.i >= l.interp[n-1].end {
			in := l.interp[n-1]
			l.interp = l.interp[:n-1]
			l.strPiece(l.i, l.i+1, in.multi, in.open)
			continue
		}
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
			n := 1
			if strings.HasPrefix(l.src[l.i:], `"""`) {
				n = 3
			}
			l.strPiece(l.i, l.i+n, n == 3, diag.Span{})
		case c == '\'':
			l.char()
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
	case Dot, Ellipsis, PipeGt, Bar:
		return false
	}
	return true
}

func (l *lexer) emit(k Kind, i, j int) {
	if l.nlPending {
		l.nlPending = false
		if k != StrMid && k != StrTail && l.significant(k) {
			l.toks = append(l.toks, Token{Kind: Newline, Span: l.nlSpan})
		}
	}
	l.toks = append(l.toks, Token{Kind: k, Text: l.src[i:j], Span: l.span(i, j)})
	l.last, l.hasLast = k, true
	switch k {
	case LParen, LBracket, LBrace, StrHead:
		l.stack = append(l.stack, k)
	case RParen, RBracket, RBrace:
		open := openerOf(k)
		for n := len(l.stack) - 1; n >= 0 && l.stack[n] != StrHead; n-- {
			if l.stack[n] == open {
				l.stack = l.stack[:n]
				break
			}
		}
	case StrMid, StrTail:
		n := len(l.stack) - 1
		for n > 0 && l.stack[n] != StrHead {
			n--
		}
		if k == StrMid {
			n++
		}
		l.stack = l.stack[:max(n, 0)]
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
		ind := max(l.lineStart-l.base, 0) // a byte order mark lies before src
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
	k := 0
	for k < len(text) && text[k] == '_' {
		k++
	}
	switch {
	case text == "_":
		l.emit(Underscore, i, j)
	case k == len(text) || text[k] >= '0' && text[k] <= '9':
		l.errorf(CodeBadName, i, j, "%q is not a name: a name needs a letter after its underscores", text)
		l.emit(LowerIdent, i, j)
	case text[k] >= 'A' && text[k] <= 'Z':
		l.emit(UpperIdent, i, j)
	default:
		if kw, ok := Keywords[text]; ok {
			l.emit(kw, i, j)
		} else {
			l.emit(LowerIdent, i, j)
		}
	}
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// digits returns the index after the digits (of the given base) and
// underscores starting at src index j, and whether every underscore is
// between two digits and there is at least one digit.
func (l *lexer) digits(j, base int) (int, bool) {
	ok := true
	start := j
	last := byte('_')
	for j < len(l.src) {
		c := l.src[j]
		if c == '_' {
			if last == '_' {
				ok = false
			}
		} else if v := digitVal(c); v < 0 || v >= base {
			break
		}
		last = c
		j++
	}
	return j, ok && j > start && last != '_'
}

func digitVal(c byte) int {
	switch {
	case isDigit(c):
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

func (l *lexer) number() {
	i := l.i
	at := func(j int) byte {
		if j < len(l.src) {
			return l.src[j]
		}
		return 0
	}
	kind := Int
	var j int
	var ok bool
	// Leading zeros (and underscores) of a decimal number and of its
	// exponent, which starts at exp.
	zeros, exp, expZeros := 0, 0, 0
	leading := func(from, to int) int {
		n := from
		for n < to-1 && (at(n) == '0' || at(n) == '_') {
			n++
		}
		return n - from
	}
	switch p := at(i + 1); {
	case l.src[i] == '0' && p == 'x':
		j, ok = l.digits(i+2, 16)
	case l.src[i] == '0' && p == 'b':
		j, ok = l.digits(i+2, 2)
	case l.src[i] == '0' && p == 'o':
		j, ok = l.digits(i+2, 8)
	default:
		j, ok = l.digits(i, 10)
		zeros = leading(i, j)
		if at(j) == '.' && isDigit(at(j+1)) {
			kind = Float
			var ok2 bool
			j, ok2 = l.digits(j+1, 10)
			ok = ok && ok2
		}
		if at(j) == 'e' && (isDigit(at(j+1)) || at(j+1) == '-' && isDigit(at(j+2))) {
			kind = Float
			if at(j+1) == '-' {
				j++
			}
			var ok2 bool
			exp = j + 1
			j, ok2 = l.digits(exp, 10)
			ok = ok && ok2
			expZeros = leading(exp, j)
		}
	}
	end := j
	for end < len(l.src) && isIdentByte(l.src[end]) {
		end++
	}
	switch {
	case end > j || !ok:
		d := diag.Errorf(CodeBadNumber, l.span(i, end), "malformed number %q", l.src[i:end])
		l.diags = append(l.diags, d.WithNote("numbers are written 42, 1_000_000, 0xFF, 0b1010, 0o17, 1.5, 1e9 and 1.5e-9"))
	case kind == Int && at(j) == '.' && at(j+1) != '.' && !isLetter(at(j+1)):
		l.errorsFix(CodeBadNumber, i, j+1, "a float needs a digit after its point: "+l.src[i+zeros:j]+".0", "add a zero", l.src[i+zeros:j]+".0")
		end = j + 1
		kind = Float
	case zeros > 0 || expZeros > 0:
		var edits []diag.TextEdit
		if zeros > 0 {
			edits = append(edits, diag.TextEdit{Span: l.span(i, i+zeros)})
		}
		fixed := l.src[i+zeros : end]
		if expZeros > 0 {
			edits = append(edits, diag.TextEdit{Span: l.span(exp, exp+expZeros)})
			fixed = l.src[i+zeros:exp] + l.src[exp+expZeros:end]
		}
		l.diags = append(l.diags, diag.Errorf(CodeBadNumber, l.span(i, end), "a decimal number and its exponent have no leading zero: %s", fixed).
			WithFix("remove the leading zeros", edits...))
	}
	l.emit(kind, i, end)
	l.i = end
}

// charEnd returns the index after the character literal starting at src
// index i, or -1 when its closing quote is not on the line.
func (l *lexer) charEnd(i int) int {
	for j := i + 1; j < len(l.src) && l.src[j] != '\n'; j++ {
		switch l.src[j] {
		case '\'':
			return j + 1
		case '\\':
			if j+1 < len(l.src) && l.src[j+1] != '\n' {
				j++
			}
		}
	}
	return -1
}

func (l *lexer) char() {
	i := l.i
	j := l.charEnd(i)
	if j < 0 {
		l.errorf(CodeBadCharacter, i, i+1, "unexpected character '\\''; a character literal is written 'a' and a string \"a\"")
		l.i++
		return
	}
	bad := false
	s := decodeText(l.src[i+1:j-1], func(a, b int, code diag.Code, msg string) {
		bad = true
		l.errorf(code, i+1+a, i+1+b, "%s", msg)
	})
	if n := utf8.RuneCountInString(s); n != 1 && !bad {
		d := diag.Errorf(CodeBadChar, l.span(i, j), "a character literal holds exactly one character, found %d", n)
		if n > 1 {
			d = d.WithFix("write a string", diag.TextEdit{Span: l.span(i, j), NewText: quoteString(s)})
		}
		l.diags = append(l.diags, d)
	}
	l.emit(Char, i, j)
	l.i = j
}

// strPiece lexes one piece of a string token: from src index i, whose
// contents start at j (after the opening quotes, or after the "}" of an
// interpolation, when open is the string's first token), up to the closing
// quotes or the next "${".
func (l *lexer) strPiece(i, j int, multi bool, open diag.Span) {
	first := !open.IsValid()
	text := j
	kind, end := StrTail, -1
	if first {
		kind = String
	}
	var in *interp
	startPos := l.pos(i)
scan:
	for j < len(l.src) {
		switch c := l.src[j]; {
		case c == '\n':
			if !multi {
				break scan
			}
			j++
			l.line++
			l.lineStart = l.base + j
		case c == '"' && !multi:
			end = j
			j++
			break scan
		case c == '"' && strings.HasPrefix(l.src[j:], `"""`):
			end = j
			j += 3
			break scan
		case c == '\\' && j+1 < len(l.src) && l.src[j+1] != '\n':
			j += 2
		case c == '$' && j+1 < len(l.src) && l.src[j+1] == '{':
			e := l.interpEnd(j + 2)
			if e < 0 {
				l.diags = append(l.diags, diag.Errorf(CodeInterpolation, l.span(j, j+2), "this \"${\" is never closed").
					WithNote("a literal \"${\" is written \\${").
					WithFix("escape the $", diag.TextEdit{Span: l.span(j, j), NewText: "\\"}))
				j += 2
				continue
			}
			end = j
			j += 2
			kind = StrMid
			if first {
				kind = StrHead
			}
			in = &interp{end: e, multi: multi}
			break scan
		default:
			j++
		}
	}
	closed := end >= 0
	if !closed {
		end = j
	}
	decodeText(l.src[text:end], func(a, b int, code diag.Code, msg string) {
		l.errorf(code, text+a, text+b, "%s", msg)
	})
	if !closed {
		e := j
		for e > i && l.src[e-1] == '\r' {
			e--
		}
		sp := diag.Span{File: l.file, Start: startPos, End: l.pos(e)}
		if multi {
			// Point at the opening quotes, not at the rest of the file.
			sp = open
			if first {
				sp = l.span(i, i+3)
			}
		}
		d := diag.Errorf(CodeUnterminatedString, sp, "unterminated string literal")
		if !multi && looksContinued(l.src[j:]) {
			d = d.WithNote("a string ends on its line. For text over several lines, write \"\"\" here, the text on the lines below, and \"\"\" on a line of its own")
		}
		l.diags = append(l.diags, d)
	}
	l.emit(kind, i, j)
	if in != nil {
		in.open = open
		if first {
			in.open = l.span(i, text)
		}
		l.interp = append(l.interp, *in)
	}
	l.i = j
}

// looksContinued reports whether the lines after an unterminated string look like
// more of it: one of the next has a lone quote that closes rather than opens.
func looksContinued(rest string) bool {
	lines := strings.SplitN(rest, "\n", 42)
	for i := 1; i < len(lines) && i < 41; i++ {
		line := lines[i]
		if strings.Count(line, `"`)-strings.Count(line, `\"`) != 1 {
			continue
		}
		before := strings.TrimRight(line[:strings.IndexByte(line, '"')], " \t")
		return before == "" || !strings.ContainsRune("([{=,+>|", rune(before[len(before)-1]))
	}
	return false
}

// interpEnd returns the src index of the "}" closing the interpolation
// whose expression starts at src index k, or -1 when there is none: at the
// end of the input, or when a nested one-line string is not closed on its
// line (then the "}" was probably forgotten before the string's own quote).
func (l *lexer) interpEnd(k int) int { return l.scanInterp(k, 0) }

func (l *lexer) scanInterp(k, depth int) int {
	if e, ok := l.interpAt[k]; ok {
		return e
	}
	if l.interpAt == nil {
		l.interpAt = map[int]int{}
	}
	e := -1
	if depth > maxDepth {
		l.interpDeep = true
	}
	if !l.interpDeep {
		e = l.scanInterpBody(k, depth)
	}
	l.interpAt[k] = e
	return e
}

func (l *lexer) scanInterpBody(k, depth int) int {
	braces := 0
	for i := k; i < len(l.src); {
		switch c := l.src[i]; {
		case c == '}':
			if braces == 0 {
				return i
			}
			braces--
			i++
		case c == '{':
			braces++
			i++
		case c == '"':
			if i = l.scanString(i, depth); i < 0 {
				return -1
			}
		case c == '\'':
			if e := l.charEnd(i); e > 0 {
				i = e
			} else {
				i++
			}
		case c == '/' && i+1 < len(l.src) && l.src[i+1] == '/':
			for i < len(l.src) && l.src[i] != '\n' {
				i++
			}
		default:
			i++
		}
	}
	return -1
}

func (l *lexer) scanString(i, depth int) int {
	multi := strings.HasPrefix(l.src[i:], `"""`)
	if i++; multi {
		i += 2
	}
	for i < len(l.src) {
		switch c := l.src[i]; {
		case c == '\n' && !multi:
			return -1
		case c == '"' && !multi:
			return i + 1
		case c == '"' && strings.HasPrefix(l.src[i:], `"""`):
			return i + 3
		case c == '\\' && i+1 < len(l.src) && l.src[i+1] != '\n':
			i += 2
		case c == '$' && i+1 < len(l.src) && l.src[i+1] == '{':
			if e := l.scanInterp(i+2, depth+1); e >= 0 {
				i = e + 1
			} else {
				i += 2
			}
		default:
			i++
		}
	}
	return -1
}

// decodeString decodes the raw text of a one-line String token, with its
// quotes. It ignores errors, which the lexer has reported.
func decodeString(raw string) string {
	return decodeText(strings.TrimSuffix(strings.TrimPrefix(raw, `"`), `"`), nil)
}

// decodeText decodes the escapes of the text s of a string or character
// literal, without quotes. report, if non-nil, receives malformed escapes
// and encodings as byte ranges of s.
func decodeText(s string, report func(i, j int, code diag.Code, msg string)) string {
	if report == nil {
		report = func(int, int, diag.Code, string) {}
	}
	var b strings.Builder
	b.Grow(len(s))
	for k := 0; k < len(s); {
		c := s[k]
		switch {
		case c == '\\':
			if k+1 >= len(s) {
				report(k, k+1, CodeBadEscape, "unfinished escape sequence")
				return b.String()
			}
			e := s[k+1]
			if e == 'u' {
				r, n, ok := unicodeEscape(s[k:])
				if !ok {
					report(k, k+n, CodeBadEscape, "malformed unicode escape; write \\u{XXXX} with 1 to 6 hex digits naming a Unicode scalar value")
				} else {
					b.WriteRune(r)
				}
				k += n
				continue
			}
			if i := strings.IndexByte("ntr0\"'\\$", e); i >= 0 {
				b.WriteByte("\n\t\r\x00\"'\\$"[i])
				k += 2
				continue
			}
			_, size := utf8.DecodeRuneInString(s[k+1:])
			report(k, k+1+size, CodeBadEscape, fmt.Sprintf("unknown escape sequence %q; the escapes are \\n \\t \\r \\0 \\\" \\' \\\\ \\$ \\u{...}", s[k:k+1+size]))
			k += 1 + size
		case c < utf8.RuneSelf:
			b.WriteByte(c)
			k++
		default:
			r, size := utf8.DecodeRuneInString(s[k:])
			if r == utf8.RuneError && size == 1 {
				report(k, k+1, CodeBadCharacter, "invalid UTF-8 encoding in string literal")
			} else {
				b.WriteString(s[k : k+size])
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
		if next >= '0' && next <= '9' && !(len(l.toks) > 0 && l.toks[len(l.toks)-1].Span.End.Offset == l.base+i) {
			// ".5"; directly after a token it is a tuple access, which the
			// parser reports.
			j, _ := l.digits(i+1, 10)
			l.errorsFix(CodeBadNumber, i, j, "a float needs a digit before its point: 0"+l.src[i:j], "add a zero", "0"+l.src[i:j])
			l.i = j
			l.emit(Float, i, j)
			return
		}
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
