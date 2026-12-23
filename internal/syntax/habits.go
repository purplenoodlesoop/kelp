package syntax

import (
	"strings"

	"kelp/internal/diag"
)

// What people write by habit from other languages, and the answers to it.
//
// Whoever meets Kelp for the first time learns it from its errors, so a
// construct of Haskell, Go, Rust, TypeScript or Python gets one error that
// names the Kelp way, instead of what the parser stumbles over. Every form
// here is recognised only where Kelp's own grammar has nothing to offer: "for",
// "return" and the others stay ordinary names. The checker does the same for
// names (check/habits.go).

// claim is a stretch of source that one diagnostic explains whole: nothing
// else is reported there.
type claim struct {
	from, to int
	keep     int // index in parser.diags
}

// lesson reports d and claims the source from a to b for it.
func (p *parser) lesson(d diag.Diagnostic, a, b diag.Pos) {
	n := len(p.diags)
	p.report(d)
	if len(p.diags) > n {
		p.claims = append(p.claims, claim{a.Offset, b.Offset, n})
	}
}

// settle joins the lexer's diagnostics and the parser's, without those inside
// what another one explains.
func (p *parser) settle(lex []diag.Diagnostic) []diag.Diagnostic {
	claimed := func(d diag.Diagnostic, i int) bool {
		for _, c := range p.claims {
			if c.keep != i && c.from <= d.Span.Start.Offset && d.Span.Start.Offset < c.to {
				return true
			}
		}
		return false
	}
	var out []diag.Diagnostic
	for _, d := range lex {
		if !claimed(d, -1) {
			out = append(out, d)
		}
	}
	for i, d := range p.diags {
		if !claimed(d, i) {
			out = append(out, d)
		}
	}
	return out
}

func foreign(s diag.Span, format string, args ...any) diag.Diagnostic {
	return diag.Errorf(CodeOldSyntax, s, format, args...)
}

func (p *parser) replace(a, b diag.Pos, text string) diag.TextEdit {
	return diag.TextEdit{Span: p.textRange(a, b), NewText: text}
}

// ForeignType returns Kelp's name of a type that other languages call name.
func ForeignType(name string) (string, bool) {
	k, ok := foreignTypes[name]
	return k, ok
}

var foreignTypes = map[string]string{
	"int": "Int", "integer": "Int", "Integer": "Int", "i64": "Int", "int64": "Int", "isize": "Int", "usize": "Int",
	"long": "Int", "Long": "Int", "number": "Int", "Number": "Int", "Int64": "Int", "bigint": "Int", "uint": "Int",
	"string": "String", "str": "String", "Text": "String", "bool": "Bool", "boolean": "Bool", "Boolean": "Bool",
	"float": "Float", "double": "Float", "Double": "Float", "f64": "Float", "float64": "Float", "Float64": "Float",
	"char": "Char", "rune": "Char", "Character": "Char", "byte": "Byte", "u8": "UInt8", "uint8": "UInt8",
	"i8": "Int8", "i16": "Int16", "i32": "Int32", "int8": "Int8", "int16": "Int16", "int32": "Int32",
	"u16": "UInt16", "u32": "UInt32", "u64": "UInt64", "uint16": "UInt16", "uint32": "UInt32", "uint64": "UInt64",
	"f32": "Float32", "float32": "Float32", "Vec": "Array", "List": "Array", "Seq": "Array", "Slice": "Array",
	"Vector": "Array", "Maybe": "Option", "Optional": "Option", "Either": "Result", "Exception": "Fail",
}

// ---------------------------------------------------------------------------
// Types

// typeReader rewrites a type of another language, given as tokens, in Kelp.
type typeReader struct {
	toks    []Token
	i       int
	generic bool // a single upper-case letter is a type variable
}

func (r *typeReader) kind(n int) Kind {
	if r.i+n < len(r.toks) {
		return r.toks[r.i+n].Kind
	}
	return EOF
}

// kelpType is the Kelp spelling of the type the tokens hold; "" stands for
// nothing, as of "void". ok is false for what it does not understand.
func kelpType(toks []Token, generic bool) (text string, ok bool) {
	r := &typeReader{toks: toks, generic: generic}
	text, ok = r.typ()
	return text, ok && r.i == len(toks)
}

func (r *typeReader) list(closer Kind) ([]string, bool) {
	var out []string
	for r.kind(0) != closer {
		t, ok := r.typ()
		if !ok || t == "" {
			return nil, false
		}
		out = append(out, t)
		if r.kind(0) == Comma {
			r.i++
		} else if r.kind(0) != closer {
			return nil, false
		}
	}
	r.i++
	return out, true
}

func (r *typeReader) typ() (string, bool) {
	t, unit := "", false
	switch k := r.kind(0); k {
	case Star:
		r.i++
		return r.typ()
	case LBracket:
		r.i++
		if r.kind(0) == RBracket { // Go's []T
			r.i++
			e, ok := r.typ()
			return "Array<" + e + ">", ok && e != ""
		}
		es, ok := r.list(RBracket)
		if !ok || len(es) != 1 {
			return "", false
		}
		t = "Array<" + es[0] + ">"
	case LParen:
		r.i++
		es, ok := r.list(RParen)
		if !ok {
			return "", false
		}
		t, unit = "("+strings.Join(es, ", ")+")", len(es) == 0
		if len(es) == 1 {
			t = es[0]
		}
		if r.kind(0) == Arrow {
			r.i++
			res, ok := r.typ()
			return strings.TrimSpace(res + " fn(" + strings.Join(es, ", ") + ")"), ok
		}
	case LowerIdent, UpperIdent:
		t = r.toks[r.i].Text
		r.i++
		switch {
		case t == "void" || t == "None" || t == "Void":
			unit = true
		case r.generic && k == UpperIdent && len(t) == 1:
			t = strings.ToLower(t)
		case foreignTypes[t] != "":
			t = foreignTypes[t]
		case k == LowerIdent && len(t) > 2:
			return "", false
		}
		for k == UpperIdent && r.kind(0) == Dot && r.kind(1) == UpperIdent {
			t += "." + r.toks[r.i+1].Text
			r.i += 2
		}
		if r.kind(0) == Lt {
			r.i++
			as, ok := r.list(Gt)
			if !ok {
				return "", false
			}
			t += "<" + strings.Join(as, ", ") + ">"
		}
	default:
		return "", false
	}
	for !unit {
		switch {
		case r.kind(0) == LBracket && r.kind(1) == RBracket:
			t = "Array<" + t + ">"
			r.i += 2
			continue
		case r.kind(0) == Other && r.toks[r.i].Text == "?":
			t = "Option<" + t + ">"
			r.i++
			continue
		}
		break
	}
	if r.kind(0) == Arrow {
		r.i++
		res, ok := r.typ()
		if unit {
			t = ""
		}
		return strings.TrimSpace(res + " fn(" + t + ")"), ok
	}
	if unit {
		t = ""
	}
	return t, true
}

// arrayType reports a type of another language that begins with "[": "[Int]"
// or "[]Int". It returns nil when the bracket holds something else.
func (p *parser) arrayType() Type {
	open, j := p.cur(), p.closeOf[p.pos]
	if j < 0 {
		return nil
	}
	end := j + 1
	if j == p.pos+1 {
		if end = p.typeEnd(j + 1); end < 0 || p.toks[j+1].Span.Start.Line != p.toks[j].Span.End.Line {
			return nil
		}
	} else if n := p.toks[p.pos+1]; n.Kind == UpperIdent && (n.Text == "Go" || n.Text == "Async") {
		return nil
	}
	text, ok := kelpType(p.toks[p.pos:end], false)
	if !ok {
		return nil
	}
	p.pos, p.prevEnd = end, p.toks[end-1].Span.End
	s := p.spanFrom(open.Span.Start)
	p.lesson(foreign(s, "an array type is written Array<a>: %s", text).
		WithFix("write "+text, diag.TextEdit{Span: s, NewText: text}), s.Start, s.End)
	return &BadType{Loc{s}}
}

// typeSuffix reports "T[]" and "T?" after a type t that starts at start.
func (p *parser) typeSuffix(start diag.Pos, t Type) Type {
	for {
		n := p.cur()
		if n.Span.Start != p.prevEnd {
			return t
		}
		var wrap, msg string
		switch {
		case n.Kind == Other && n.Text == "?":
			wrap, msg = "Option", "a value that may be missing has the type %s: Some(x) or None"
		case n.Kind == LBracket && p.closeOf[p.pos] == p.pos+1:
			p.advance()
			wrap, msg = "Array", "an array type is written Array<a>: %s"
		default:
			return t
		}
		p.advance()
		s := p.spanFrom(start)
		text := wrap + "<" + p.textOf(t.Span()) + ">"
		p.lesson(foreign(s, msg, text).WithFix("write "+text, diag.TextEdit{Span: s, NewText: text}), s.Start, s.End)
		t = &BadType{Loc{s}}
	}
}

// appliedType reports type arguments written after a type without brackets,
// "Option Int", when a type's name can only be followed by something else.
func (p *parser) appliedType(start diag.Pos, t Type) Type {
	tn, ok := t.(*TypeName)
	if !ok || tn.Args != nil || p.kind() != UpperIdent || p.cur().Span.Start.Line != p.prevEnd.Line {
		return t
	}
	var args []string
	for p.kind() == UpperIdent && p.cur().Span.Start.Line == p.prevEnd.Line {
		args = append(args, p.textOf(p.parseType().Span()))
	}
	s := p.spanFrom(start)
	text := tn.Name.String() + "<" + strings.Join(args, ", ") + ">"
	p.lesson(foreign(s, "type arguments are written in angle brackets: %s", text).
		WithFix("write "+text, diag.TextEdit{Span: s, NewText: text}), s.Start, s.End)
	return &BadType{Loc{s}}
}

// ---------------------------------------------------------------------------
// Skipping

// skipConstruct skips the rest of a construct that is not parsed: to the end
// of its line, the brackets opened there, the lines indented further, and the
// lines that begin with one of more.
func (p *parser) skipConstruct(more ...string) {
	first := p.pos
	for first > 0 && p.toks[first-1].Kind != Newline && p.toks[first-1].Span.End.Line == p.toks[first].Span.Start.Line {
		first--
	}
	line, col := p.toks[first].Span.Start.Line, p.toks[first].Span.Start.Col
	for {
		t := p.toks[p.pos]
		switch {
		case t.Kind == EOF || t.Kind == Comma || isCloserKind(t.Kind):
			return
		case t.Span.Start.Col == 1 && t.Span.Start.Line > line && t.Kind != Newline:
			return
		case t.Kind == Newline:
			n := p.toks[p.pos+1]
			goesOn := false
			for _, w := range more {
				goesOn = goesOn || n.Text == w
			}
			if n.Kind == EOF || isCloserKind(n.Kind) || n.Span.Start.Col <= col && !goesOn {
				return
			}
			p.pos++
			continue
		case isOpener(t.Kind):
			if j := p.groupEnd(p.pos); j > p.pos {
				p.pos = j
			}
		}
		p.prevEnd = p.toks[p.pos].Span.End
		p.pos++
	}
}

// skipped reports d for a construct from the current token on, and skips it.
func (p *parser) skipped(d diag.Diagnostic, more ...string) Expr {
	start := p.cur().Span.Start
	p.skipConstruct(more...)
	s := p.spanFrom(start)
	p.lesson(d, start, s.End)
	return &BadExpr{Loc{s}}
}

// ---------------------------------------------------------------------------
// Expressions

// heads reports whether the word t, the current token, begins a construct: on
// its line something follows that cannot follow a name.
func (p *parser) heads(t Token) bool {
	n := p.peek(1)
	if n.Span.Start.Line != t.Span.End.Line {
		return false
	}
	switch n.Kind {
	case LowerIdent:
		return !infixWords[n.Text]
	case UpperIdent, Int, Float, Char, String, StrHead, KwIf, KwMatch, KwFn:
		return true
	}
	return false
}

// headsBlock reports whether the word t is followed by a block, or by
// parentheses and a block.
func (p *parser) headsBlock(t Token) bool {
	if p.inHead {
		return false // the block may be that of the "if" or "match"
	}
	i := p.pos + 1
	if p.toks[i].Kind == LParen {
		if i = p.closeOf[i] + 1; i <= 0 {
			return false
		}
	}
	return p.toks[i].Kind == LBrace && p.toks[i].Span.Start.Line == p.toks[i-1].Span.End.Line
}

var infixWords = map[string]bool{"and": true, "or": true, "in": true, "then": true, "of": true, "is": true, "where": true, "catch": true}

// foreignExpr answers a word that begins an expression in another language,
// or returns nil.
func (p *parser) foreignExpr(t Token) Expr {
	block := p.headsBlock(t)
	heads := p.heads(t)
	n := p.peek(1)
	if n.Kind == Arrow && p.at(p.pos+1) != p.arrow {
		return p.bareLambda([]Token{t}, t.Span.Start)
	}
	switch t.Text {
	case "return":
		if !heads && !(n.Span.Start.Line == t.Span.End.Line && (n.Kind == LBracket || n.Kind == LBrace && !p.inHead)) {
			return nil
		}
		p.advance()
		x := p.parseExpr()
		d := foreign(t.Span, "Kelp has no return: the value of a function is the last expression of its block")
		if p.inTail() {
			d = d.WithFix("remove return", p.replace(t.Span.Start, n.Span.Start, ""))
		} else {
			d = d.WithNote("nothing leaves a function early: put what comes after into an else branch, `if done { early } else { rest }`, or stop with fail(error)")
		}
		p.lesson(d, t.Span.Start, t.Span.End)
		return x
	case "throw", "raise":
		if !heads {
			return nil
		}
		p.advance()
		x := p.parseExpr()
		p.lesson(foreign(t.Span, "Kelp has no exceptions: a failure is an effect, fail(error)").
			WithNote("the function then lists it, `Int parse[Fail<String>](String text) { ... }`, and a caller turns it into a value with `try(() -> parse(text))`, which is Ok(value) or Err(error)"),
			t.Span.Start, t.Span.End)
		return x
	case "await", "yield":
		if !heads {
			return nil
		}
		p.advance()
		x := p.parseExpr()
		d := foreign(t.Span, "Kelp has no %s: a call that waits is written like any other", t.Text).
			WithNote("a function that waits lists Async in its requirements: name[Async](...)")
		if t.Text == "await" {
			d = d.WithFix("remove await", p.replace(t.Span.Start, n.Span.Start, ""))
		}
		p.lesson(d, t.Span.Start, t.Span.End)
		return x
	case "new":
		if n.Kind != UpperIdent || !heads {
			return nil
		}
		p.advance()
		x := p.parseExpr()
		p.lesson(foreign(t.Span, "Kelp has no new: a value is built by its type's name, User(id = \"1\")").
			WithFix("remove new", p.replace(t.Span.Start, n.Span.Start, "")), t.Span.Start, t.Span.End)
		return x
	case "not":
		if !heads {
			return nil
		}
		p.advance()
		x := p.parseBinary(4)
		edits := []diag.TextEdit{p.replace(t.Span.Start, n.Span.Start, "!")}
		if _, ok := x.(*Binary); ok {
			edits = []diag.TextEdit{p.replace(t.Span.Start, n.Span.Start, "!("), p.insert(x.Span().End, ")")}
		}
		p.lesson(foreign(t.Span, "\"not\" is written !").WithFix("write !", edits...), t.Span.Start, t.Span.End)
		return x
	case "for", "foreach":
		if heads || block {
			return p.skipped(foreign(t.Span, "Kelp has no loops: a function goes through a collection").
				WithNote("Foldable.forEach(xs, (x) -> ...) acts on every element, Functor.map(xs, (x) -> ...) makes a new collection, Foldable.fold(xs, 0, (sum, x) -> sum + x) computes one value; Array.range(0, 10) has the numbers from 0 to 9"))
		}
	case "while", "loop", "until":
		if heads || block {
			return p.skipped(foreign(t.Span, "Kelp has no loops: a function calls itself to go on").
				WithNote("Int countdown(Int n) { if n > 0 { countdown(n - 1) } else { n } }; a call in the last place does not grow the stack"))
		}
	case "do", "unsafe":
		if n.Kind == LBrace && block {
			p.advance()
			x := p.parseBlock()
			p.lesson(foreign(t.Span, "a block of steps needs no word before it: { ... }").
				WithFix("remove "+t.Text, p.replace(t.Span.Start, n.Span.Start, "")), t.Span.Start, t.Span.End)
			return x
		}
	case "try":
		if n.Kind == LBrace && block || heads {
			return p.skipped(foreign(t.Span, "try is a function: try(() -> action()) is Ok(value) or Err(error)").
				WithNote("match try(() -> parse(text)) { Ok(value) -> value, Err(error) -> 0 }"), "catch", "finally", "except")
		}
	case "switch", "case", "when", "select":
		if heads || block {
			return p.skipped(foreign(t.Span, "choosing by a value is written match x { 0 -> \"none\", else n -> \"${n}\" }").
				WithNote("the arms are separated by commas, their braces are required, and the last one may be `else -> ...`"))
		}
	case "function", "func", "fun", "lambda", "def":
		if heads || block || n.Kind == LParen && !p.inHead && p.lambdaAhead(p.pos+1) {
			return p.skipped(foreign(t.Span, "a function inside another is a lambda without a word before it: (x) -> x + 1").
				WithNote("one that calls itself is bound to a name: count = (Int n) -> if n > 0 { count(n - 1) } else { 0 }"))
		}
	case "go", "async", "spawn":
		if heads || block {
			return p.skipped(foreign(t.Span, "a task is started inside a scope: Task.scope(() -> { Task.start(() -> work()) ... })").
				WithNote("the functions are in Std.Task and require Async; Task.all(items, 8, (item) -> ...) runs one task for each item"))
		}
	case "defer", "using":
		if heads {
			return p.skipped(foreign(t.Span, "Kelp has no %s: with file = using(() -> open(), (file) -> close(file)) closes at the end of the block, whatever happens", t.Text))
		}
	case "with":
		if heads {
			return p.skipped(diag.Errorf(CodeWith, t.Span, "\"with\" is a step of a block, on a line of its own, and gives what follows to a function").
				WithNote("a body that begins with it has braces: (x) -> { with f(x) ... }"))
		}
	case "use":
		if a := p.peek(2); n.Kind == LowerIdent && a.Kind == Lt && p.peek(3).Kind == Minus {
			return p.skipped(foreign(t.Span, "the rest of a block is given to a function by \"with\": with %s = f(x)", n.Text).
				WithFix("write with", diag.TextEdit{Span: t.Span, NewText: "with"}, diag.TextEdit{Span: a.Span.Join(p.peek(3).Span), NewText: "="}))
		}
	}
	return nil
}

// lambdaAhead reports whether the parentheses at index i are followed by the
// body of a function: "{", "=>", "->" or a result type and "{".
func (p *parser) lambdaAhead(i int) bool {
	j := p.closeOf[i]
	if j < 0 {
		return false
	}
	switch n := p.toks[j+1]; n.Kind {
	case LBrace, Arrow:
		return true
	case UpperIdent, LowerIdent:
		return n.Span.Start.Line == p.toks[j].Span.End.Line && !infixWords[n.Text]
	}
	return false
}

// bareLambda reports a lambda whose parameters, names, are not in parentheses.
// The current token is the last of them, or what closes them.
func (p *parser) bareLambda(names []Token, start diag.Pos) Expr {
	p.advance()
	var ts []string
	for _, n := range names {
		ts = append(ts, n.Text)
	}
	params := "(" + strings.Join(ts, ", ") + ") ->"
	end := p.prevEnd
	if p.kind() == Arrow {
		end = p.advance().Span.End
	}
	s := p.textRange(start, end)
	p.lesson(foreign(s, "a lambda has its parameters in parentheses: %s ...", params).
		WithFix("write "+params, diag.TextEdit{Span: s, NewText: params}), start, end)
	x := p.parseExpr()
	return &BadExpr{Loc{p.textRange(start, x.Span().End)}}
}

// strayExpr answers a character or operator that begins an expression in
// another language, or returns nil.
func (p *parser) strayExpr(t Token) Expr {
	i := p.pos + 1
	var names []Token
	for ; p.toks[i].Kind == LowerIdent || p.toks[i].Kind == Underscore || t.Kind == Bar && p.toks[i].Kind == Comma; i++ {
		if p.toks[i].Kind != Comma {
			names = append(names, p.toks[i])
		}
	}
	switch {
	case len(names) == 0:
		return nil
	case t.Kind == Bar && p.toks[i].Kind == Bar, t.Text == "\\" && p.toks[i].Kind == Arrow:
		p.pos = i
		if t.Text == "\\" {
			p.pos--
		}
		return p.bareLambda(names, t.Span.Start)
	}
	return nil
}

// afterExpr answers what follows an expression in another language: "? :",
// "and", "or", "x[0]", "f x" and others.
func (p *parser) afterExpr(x Expr) Expr {
	t := p.cur()
	if t.Span.Start.Line != p.prevEnd.Line {
		return x
	}
	start := x.Span().Start
	switch {
	case t.Kind == Other && t.Text == "?":
		return p.question(x, t)
	case t.Kind == Other && t.Text == "$":
		p.advance()
		y := p.parseExpr()
		s := p.spanFrom(start)
		p.lesson(foreign(t.Span, "Kelp has no \"$\": a call has parentheses, %s(%s)", p.textOf(x.Span()), p.textOf(y.Span())).
			WithFix("write the call", p.replace(x.Span().End, y.Span().Start, "("), p.insert(y.Span().End, ")")), t.Span.Start, s.End)
		return &BadExpr{Loc{s}}
	}
	return x
}

func (p *parser) question(x Expr, t Token) Expr {
	start := x.Span().Start
	p.advance()
	n := p.cur()
	if n.Span.Start.Line != t.Span.End.Line || !canStartExpr(n.Kind) {
		if n.Kind == Other && n.Text == "?" {
			p.advance()
			s := p.textRange(t.Span.Start, n.Span.End)
			y := p.parseExpr()
			d := foreign(s, "a missing value is replaced with getOr(option, default)")
			d = d.WithFix("write getOr", p.insert(start, "getOr("), p.replace(x.Span().End, y.Span().Start, ", "), p.insert(y.Span().End, ")"))
			p.lesson(d, s.Start, s.End)
			return &BadExpr{Loc{p.spanFrom(start)}}
		}
		if n.Kind == Dot {
			p.advance()
			p.got(LowerIdent)
			p.lesson(foreign(t.Span, "Kelp has no \"?.\": Functor.map(option, (value) -> value.name) goes on when there is a value").
				WithNote("Monad.flatMap is for a function that returns an Option itself"), t.Span.Start, p.prevEnd)
			return &BadExpr{Loc{p.spanFrom(start)}}
		}
		p.lesson(foreign(t.Span, "Kelp has no \"?\": a failure needs no mark where it passes through").
			WithNote("a function that lists Fail<e> stops the caller by itself; orFail(option, error) turns an Option into such a failure, and getOr(option, default) replaces a missing value"),
			t.Span.Start, t.Span.End)
		return &BadExpr{Loc{p.spanFrom(start)}}
	}
	a := p.parseExpr()
	d := foreign(t.Span, "a choice is written if condition { a } else { b }")
	if p.colonBefore() && canStartExpr(p.kind()) {
		b := p.parseExpr()
		d = d.WithFix("write if and else", p.insert(start, "if "), p.replace(x.Span().End, a.Span().Start, " { "),
			p.replace(a.Span().End, b.Span().Start, " } else { "), p.insert(b.Span().End, " }"))
	}
	p.lesson(d, start, p.prevEnd)
	return &BadExpr{Loc{p.spanFrom(start)}}
}

// callable reports whether x is a name that can be called or indexed.
func callable(x Expr) bool {
	switch x := x.(type) {
	case *Ident:
		return !strings.HasPrefix(x.Name.Name, "_")
	case *Select:
		return true
	}
	return false
}

// index reports "x[i]", with the bracket directly after x.
func (p *parser) index(x Expr, open Token) Expr {
	closer := p.closeOf[p.pos]
	p.advance()
	n := len(p.diags)
	i := ""
	if p.kind() != RBracket && canStartExpr(p.kind()) {
		i = p.textOf(p.parseExpr().Span())
	}
	whole := p.kind() == RBracket && i != "" && len(p.diags) == n
	if closer > 0 {
		p.pos = max(p.pos, closer)
	} else {
		p.syncTo(RBracket, Newline)
	}
	p.got(RBracket)
	s := p.textRange(open.Span.Start, p.prevEnd)
	at := "Array.get(xs, 0)"
	if whole {
		at = "Array.get(" + p.textOf(x.Span()) + ", " + i + ")"
	}
	p.lesson(foreign(s, "an element is read with %s, which is an Option: Some(element), or None when there is none", at).
		WithNote("it is in Std.Array; String.get(text, 0) reads a Char, Map.get(entries, key) a map. The first elements can also be matched: match xs { [first, ...rest] -> ..., [] -> ... }"),
		open.Span.Start, s.End)
	return &BadExpr{Loc{p.spanFrom(x.Span().Start)}}
}

// afterStepWord answers what follows a whole step on its line. It reports
// whether it did.
func (p *parser) afterStepWord(x Expr) bool {
	t := p.cur()
	if x == nil || t.Span.Start.Line != p.prevEnd.Line {
		return false
	}
	_, isIf := x.(*If)
	switch {
	case p.colonBefore() && t.Kind == UpperIdent && callable(x) && p.typeEnd(p.pos) > 0:
		p.skipConstruct()
		p.lesson(foreign(t.Span, "a name is bound together with its value: Int %s = 1", p.textOf(x.Span())), x.Span().Start, p.prevEnd)
	case p.colonBefore() && canStartExpr(t.Kind):
		// Haskell's "x : xs".
		from, y := x.Span(), p.parseExpr()
		s := p.textRange(from.Start, p.prevEnd)
		p.lesson(foreign(s, "arrays are joined with ++, also for one element before the others: [%s] ++ %s", p.textOf(from), p.textOf(y.Span())).
			WithFix("write ++", p.insert(from.Start, "["), p.replace(from.End, y.Span().Start, "] ++ ")), s.Start, s.End)
	case t.Kind == LowerIdent && isIf && (t.Text == "elif" || t.Text == "elsif" || t.Text == "elseif"):
		p.skipConstruct()
		p.lesson(foreign(t.Span, "\"%s\" is written else if", t.Text).
			WithFix("write else if", diag.TextEdit{Span: t.Span, NewText: "else if"}), t.Span.Start, p.prevEnd)
	case t.Kind == LowerIdent && t.Text == "where":
		p.whereLesson()
	case t.Kind == LowerIdent && t.Text == "in":
		p.skipConstruct()
		p.lesson(foreign(t.Span, "a binding has no \"in\": it is a step on a line of its own, and the next lines use it"), t.Span.Start, p.prevEnd)
	case callable(x) && canStartExpr(t.Kind) && t.Kind != LBrace && t.Kind != KwIf && t.Kind != KwMatch && t.Kind != KwAbort:
		p.applied(x, t)
	default:
		return false
	}
	return true
}

// applied reports a call without parentheses, "f x y".
func (p *parser) applied(x Expr, t Token) {
	var args []string
	n := len(p.diags)
	for canStartExpr(p.kind()) && p.cur().Span.Start.Line == t.Span.Start.Line && len(p.diags) == n {
		args = append(args, p.textOf(p.parsePostfix().Span()))
	}
	name := p.textOf(x.Span())
	d := foreign(t.Span, "a call has its arguments in parentheses: %s(%s)", name, strings.Join(args, ", "))
	if k := p.kind(); len(p.diags) == n && (k == Newline || k == RBrace) {
		s := p.textRange(x.Span().End, p.prevEnd)
		d = d.WithFix("write the call", diag.TextEdit{Span: s, NewText: "(" + strings.Join(args, ", ") + ")"})
	} else {
		p.skipConstruct()
	}
	p.lesson(d, t.Span.Start, p.prevEnd)
}

func (p *parser) whereLesson() {
	t := p.cur()
	p.skipConstruct()
	p.lesson(foreign(t.Span, "Kelp has no where: bind the names first, each on a line of the block, and end with the value").
		WithNote("Int f(Int x) { y = x + 1 ... y * 2 }, with a line for each step; a helper for the whole module is a function of its own, and one that begins with _ is private"),
		t.Span.Start, p.prevEnd)
}

// inTail reports whether nothing follows here in the function: only the "}"
// of branches and of its own body.
func (p *parser) inTail() bool {
	if p.bodyEnd <= 0 {
		return false
	}
	for i := p.pos; i <= p.bodyEnd; i++ {
		switch p.toks[i].Kind {
		case Newline:
		case RBrace:
			if i == p.bodyEnd {
				return true
			}
			// Another branch may follow: go on after it.
			for p.toks[i+1].Kind == KwElse {
				j := i + 2
				for j < p.bodyEnd && p.toks[j].Kind != LBrace {
					j++
				}
				if i = p.closeOf[j]; i < 0 {
					return false
				}
			}
			if i == p.bodyEnd {
				return true
			}
		default:
			return false
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Declarations

// foreignDecl answers a word that begins a declaration in another language.
// done is false when there is nothing to answer; after a word that is only to
// be removed, the declaration goes on.
func (p *parser) foreignDecl(t Token) (done bool) {
	n := p.peek(1)
	if n.Span.Start.Line != t.Span.End.Line || p.isTypeVar(t, n) {
		return false
	}
	// remove reports a word that is left out and goes on after it.
	remove := func(msg string) bool {
		p.advance()
		p.lesson(foreign(t.Span, "%s", msg).
			WithFix("remove "+t.Text, p.replace(t.Span.Start, n.Span.Start, "")), t.Span.Start, t.Span.End)
		return false
	}
	named := n.Kind == UpperIdent
	name := "Shape"
	if named {
		name = n.Text
	}
	form := func(format string, args ...any) diag.Diagnostic { return foreign(t.Span, format, args...) }
	if t.Kind == KwFn {
		if n.Kind != LowerIdent && n.Kind != UpperIdent {
			return false
		}
		return p.foreignHeader(t)
	}
	isType := named || n.Kind >= KwImport && n.Kind <= KwAbort || declWords[n.Text]
	switch t.Text {
	case "func", "function", "def", "fun":
		if n.Kind == LParen && t.Text == "func" && p.closeOf[p.pos+1] > 0 && p.toks[p.closeOf[p.pos+1]+1].Kind == UpperIdent {
			p.skipped(form("Kelp has no methods: the value is the first parameter, String name(User user) { ... }").
				WithNote("it is called name(user), or Users.name(user) from another module"))
			return true
		}
		if n.Kind == LowerIdent || named {
			return p.foreignHeader(t)
		}
	case "pub", "public", "extern", "static", "inline", "override", "abstract":
		if isType {
			return remove("declarations are visible without \"" + t.Text + "\"; a name that begins with _ is private to its module")
		}
	case "private", "protected":
		if isType {
			p.skipped(form("what is private to a module has a name that begins with _: Int _helper(Int x) { ... }"))
			return true
		}
	case "async":
		if n.Kind == LowerIdent || isType {
			p.advance()
			d := form("\"async\" is a requirement in Kelp: name[Async](...)")
			if n.Kind == LowerIdent && p.peek(1).Kind == LParen {
				d = d.WithFix("write the requirement", p.replace(t.Span.Start, n.Span.Start, ""), p.insert(n.Span.End, "[Async]"))
			}
			p.lesson(d, t.Span.Start, t.Span.End)
			return false
		}
	case "void":
		if k := p.peek(2).Kind; n.Kind == LowerIdent && (k == LParen || k == LBracket) {
			p.advance()
			p.lesson(diag.Errorf(CodeUnitResult, t.Span, "a function that returns nothing has no result type").
				WithFix("remove it", p.replace(t.Span.Start, n.Span.Start, "")), t.Span.Start, t.Span.End)
			return false
		}
	case "const", "let", "var", "val", "final":
		if named && p.typeEnd(p.pos+1) > 0 {
			return remove("Kelp has no \"" + t.Text + "\": a constant is written Int limit = 10")
		}
		if n.Kind == LowerIdent {
			p.skipped(form("a constant is written with its type and without \"%s\": Int %s = 10", t.Text, n.Text))
			return true
		}
	case "enum", "union":
		if named {
			d := form("a type with several variants is written type %s = Circle(Float radius) | Dot", name)
			p.typeBody(d, t.Span.Start, name, true)
			return true
		}
	case "struct", "record", "object":
		if named {
			d := form("a type with fields is written type %s(String id, Int age)", name)
			p.typeBody(d, t.Span.Start, name, false)
			return true
		}
	case "interface", "trait", "protocol":
		if named {
			p.skipped(form("what several types have in common is a class: class %s<a> { Float area(a value) }", name).
				WithNote("a type joins it with instance %s<Circle> { area(circle) { ... } }; what a function needs from outside, such as a store or a clock, is an effect instead: effect %s { save(User user) }", name, name))
			return true
		}
	case "impl":
		if named {
			of := "User"
			if p.toks[p.pos+2].Text == "for" && p.toks[p.pos+3].Kind == UpperIdent {
				of = p.toks[p.pos+3].Text
			}
			d := form("an instance is written instance %s<%s> { name(value) { ... } }", name, of).
				WithNote("its methods have the names of their parameters and no types, which the class gives")
			if p.toks[p.pos+2].Text != "for" {
				d = form("Kelp has no methods: a function takes the value as its first parameter, String name(User user) { ... }").
					WithNote("the functions of a type stand beside it in its module")
			}
			p.skipped(d)
			return true
		}
	case "newtype":
		if named {
			p.skipped(form("a type around another one is written type %s(String)", name).
				WithNote("%s(\"text\") builds it, and %s(text) = value takes it apart; opaque type hides that from other modules", name, name))
			return true
		}
	case "typedef", "alias":
		if named || n.Kind == LowerIdent {
			p.skipped(form("another name for a type is written type Id = String; a type of its own is type Id(String)"))
			return true
		}
	case "module", "package", "namespace":
		if named || n.Kind == LowerIdent {
			p.skipped(form("a file has no \"%s\" line: Shop/Cart.kelp is the module Shop.Cart", t.Text))
			return true
		}
	case "use", "using", "require", "from", "open", "include":
		if named || n.Kind == String || n.Kind == LowerIdent {
			p.skipped(form("a module is imported with import Std.Array, before every declaration").
				WithNote("its functions are then written Array.length(xs); import Std.Time (Instant) also brings the listed types"))
			return true
		}
	case "forall":
		if n.Kind == LowerIdent {
			p.skipped(form("type variables are not declared: every lower-case name in a type is one, as in a first((a, b) pair) { ... }"))
			return true
		}
	}
	return false
}

// isTypeVar reports whether the word t before the name n is a type variable, the
// result type of a function: "use first(use a, use b)". The words that other
// languages have right there are taken for theirs unless a parameter mentions
// them, too.
func (p *parser) isTypeVar(t, n Token) bool {
	if t.Kind != LowerIdent || n.Kind != LowerIdent {
		return false
	}
	i := p.pos + 2
	if p.toks[i].Kind != LParen && p.toks[i].Kind != LBracket && !p.genericsAhead(i) {
		return false
	}
	switch t.Text {
	case "void", "async", "func", "function", "fun", "def":
		for ; p.toks[i].Kind != LBrace && p.toks[i].Kind != Newline && p.toks[i].Kind != EOF; i++ {
			if p.toks[i].Kind == LowerIdent && p.toks[i].Text == t.Text {
				return true
			}
		}
		return false
	}
	return !declWords[n.Text]
}

var declWords = map[string]bool{"func": true, "function": true, "def": true, "fun": true, "static": true, "async": true, "struct": true,
	"enum": true, "interface": true, "trait": true, "const": true, "void": true, "final": true, "abstract": true, "record": true}

// foreignHeader reports a function whose header is that of another language,
// "fn f(x: Int) -> Int {", with a fix when all of it is understood, and
// parses its body. The current token is the word before the name.
func (p *parser) foreignHeader(word Token) bool {
	name := p.toks[p.pos+1]
	i := p.pos + 2
	generic := false
	var gens string
	if p.toks[i].Kind == Lt || p.toks[i].Kind == LBracket {
		generic = true
		j := i
		if p.toks[i].Kind == Lt {
			j = p.genericsEnd(i) - 1
		} else {
			j = p.closeOf[i]
		}
		for k := i + 1; k < j; k++ {
			if p.toks[k].Kind == UpperIdent && len(p.toks[k].Text) == 1 || p.toks[k].Kind == Comma || p.toks[k].Kind == LowerIdent && len(p.toks[k].Text) == 1 {
				continue
			}
			gens = "?" // constraints are not rewritten
		}
		i = j + 1
	}
	d := foreign(word.Span, "a function is written with its result type first and without \"%s\": Int f(Int x) { ... }", word.Text)
	if i <= 0 || p.toks[i].Kind != LParen || p.closeOf[i] < 0 {
		p.skipped(d)
		return true
	}
	closer := p.closeOf[i]
	params, ok := p.foreignParams(i+1, closer, generic)
	ok = ok && gens == "" && name.Kind == LowerIdent
	// The result: "-> T", ": T" or, in Go, "T", up to the body.
	j, body := closer+1, -1
	if p.toks[j].Kind == Arrow {
		j++
	}
	end := j
	for ; p.toks[end].Kind != EOF && p.toks[end].Kind != Newline; end++ {
		if p.toks[end].Kind == LBrace {
			body = end
			break
		}
		if g := p.groupEnd(end); isOpener(p.toks[end].Kind) && g > end {
			end = g
		}
	}
	result := ""
	if j < end && ok {
		result, ok = kelpType(p.toks[j:end], generic)
	}
	if body < 0 {
		p.skipped(d)
		return true
	}
	if ok {
		head := strings.TrimSpace(result+" "+name.Text) + "(" + params + ")"
		d = foreign(word.Span, "a function is written with its result type first and without \"%s\": %s { ... }", word.Text, head).
			WithFix("write "+head, p.replace(word.Span.Start, p.toks[body].Span.Start, head+" "))
	}
	start := word.Span.Start
	p.pos, p.prevEnd = body, p.toks[body-1].Span.End
	p.lesson(d, start, p.prevEnd)
	p.functionBody()
	return true
}

// foreignParams rewrites the parameters between the token indices i and end:
// "x: Int", "x Int", or "Int x" as Kelp has them.
func (p *parser) foreignParams(i, end int, generic bool) (string, bool) {
	type param struct{ name, typ string }
	var ps []param
	for i < end {
		j, depth := i, 0
		for ; j < end && (p.toks[j].Kind != Comma || depth > 0); j++ {
			switch p.toks[j].Kind {
			case Lt:
				depth++
			case Gt:
				depth--
			}
			if g := p.groupEnd(j); isOpener(p.toks[j].Kind) && g > j && g < end {
				j = g
			}
		}
		ts := p.toks[i:j]
		i = j + 1
		if len(ts) > 0 && ts[0].Text == "mut" {
			ts = ts[1:]
		}
		switch {
		case len(ts) == 0:
			return "", false
		case len(ts) == 1 && ts[0].Kind == LowerIdent:
			ps = append(ps, param{name: ts[0].Text}) // Go: the next type counts
		case ts[0].Kind == LowerIdent:
			t, ok := kelpType(ts[1:], generic)
			if !ok || t == "" {
				return "", false
			}
			ps = append(ps, param{ts[0].Text, t})
		case ts[len(ts)-1].Kind == LowerIdent:
			t, ok := kelpType(ts[:len(ts)-1], generic)
			if !ok || t == "" {
				return "", false
			}
			ps = append(ps, param{ts[len(ts)-1].Text, t})
		default:
			return "", false
		}
	}
	var out []string
	for k := len(ps) - 1; k >= 0; k-- {
		if ps[k].typ == "" {
			if k == len(ps)-1 {
				return "", false
			}
			ps[k].typ = ps[k+1].typ
		}
	}
	for _, q := range ps {
		out = append(out, q.typ+" "+q.name)
	}
	return strings.Join(out, ", "), true
}

// genericsEnd returns the index after a "<...>" at index i that ends on its
// line, or 0.
func (p *parser) genericsEnd(i int) int {
	depth := 0
	for ; ; i++ {
		switch p.toks[i].Kind {
		case Lt:
			depth++
		case Gt:
			if depth--; depth == 0 {
				return i + 1
			}
		case EOF, Newline, LBrace, LParen, RParen:
			return 0
		}
	}
}

// genericsAhead reports whether the token at index i opens type parameters of
// a function, "id<a>(".
func (p *parser) genericsAhead(i int) bool {
	if p.toks[i].Kind != Lt {
		return false
	}
	j := p.genericsEnd(i)
	return j > 0 && (p.toks[j].Kind == LParen || p.toks[j].Kind == LBracket)
}

// generics reports the type parameters of a function, which are not declared.
func (p *parser) generics() {
	from, j := p.pos, p.genericsEnd(p.pos)
	var reqs []string
	ok := true
	for i := from + 1; i < j-1; i++ {
		t := p.toks[i]
		switch {
		case t.Kind == Comma:
		case t.Kind == LowerIdent && p.toks[i+1].Kind == UpperIdent && p.colonAt(t, p.toks[i+1]):
			reqs = append(reqs, p.toks[i+1].Text+"<"+t.Text+">")
			i++
		case t.Kind != LowerIdent:
			ok = false
		}
	}
	start := p.toks[from].Span.Start
	p.pos, p.prevEnd = j, p.toks[j-1].Span.End
	s := p.spanFrom(start)
	d := foreign(s, "type variables are not declared: every lower-case name in a type is one").
		WithNote("what a type must have is a requirement, in brackets before the parameters: String shown[Show<a>](a value)")
	if ok && (len(reqs) == 0 || p.kind() != LBracket) {
		text := ""
		if len(reqs) > 0 {
			text = "[" + strings.Join(reqs, ", ") + "]"
		}
		d = d.WithFix("leave them out", diag.TextEdit{Span: s, NewText: text})
	}
	p.lesson(d, s.Start, s.End)
}

// typeBody reports a type of another language called name, "struct User {
// ... }" or "enum Shape { ... }", that begins at start, with a fix when its body is understood, and
// skips it. The fix replaces the whole declaration.
func (p *parser) typeBody(d diag.Diagnostic, start diag.Pos, name string, variants bool) {
	open := p.pos
	for k := p.toks[open].Kind; k != LBrace && k != Newline && k != EOF; k = p.toks[open].Kind {
		open++
	}
	var fields []string
	ok := p.toks[open].Kind == LBrace && p.closeOf[open] > 0 && open <= p.pos+3
	if ok {
		for i, end := open+1, p.closeOf[open]; i < end; i++ {
			j := i
			for ; j < end && p.toks[j].Kind != Comma && p.toks[j].Kind != Newline; j++ {
				if g := p.groupEnd(j); isOpener(p.toks[j].Kind) && g > j {
					j = g
				}
				if p.toks[j].Kind == Lt {
					j = max(j, p.genericsEnd(j)-1)
				}
			}
			ts := p.toks[i:j]
			i = j
			if len(ts) == 0 {
				continue
			}
			if !variants {
				f, good := p.foreignParams(i-len(ts), i, false)
				ok = ok && good
				fields = append(fields, f)
				continue
			}
			f := ts[0].Text
			ok = ok && ts[0].Kind == UpperIdent
			if len(ts) > 1 {
				g := p.closeOf[j-len(ts)+1]
				in, good := "", false
				if ts[1].Kind == LParen && g == j-1 {
					in, good = kelpType(ts[2:len(ts)-1], false)
				} else if ts[1].Kind == LBrace && g == j-1 {
					in, good = p.foreignParams(j-len(ts)+2, j-1, false)
				}
				ok = ok && good && in != ""
				f += "(" + in + ")"
			}
			fields = append(fields, f)
		}
	}
	p.skipConstruct()
	if ok && len(fields) > 0 {
		text := "type " + name + "(" + strings.Join(fields, ", ") + ")"
		if variants && len(fields) > 1 {
			text = "type " + name + " = " + strings.Join(fields, " | ")
		} else if variants {
			ok = false
		}
		if ok {
			d.Message = d.Message[:strings.Index(d.Message, " is written ")] + " is written " + text
			d = d.WithFix("write "+text, p.replace(start, p.prevEnd, text))
		}
	}
	p.lesson(d, start, p.prevEnd)
}

// signatureLine reports Haskell's "f :: Int -> Int" with the equations of f
// below it, or "f: Type".
func (p *parser) signatureLine(t Token) {
	start := t.Span.Start
	from := p.pos + 1
	p.skipConstruct()
	head := "Int " + t.Text + "(Int x)"
	if ty, ok := kelpType(p.toks[from:p.pos], false); ok && ty != "" {
		// "a fn(b) fn(c)" reads "c -> b -> a".
		res, args := ty, []string{}
		for {
			i := strings.LastIndex(res, "fn(")
			if i < 0 || !strings.HasSuffix(res, ")") || strings.ContainsAny(res[i+3:len(res)-1], "()") {
				break
			}
			if a := res[i+3 : len(res)-1]; !strings.Contains(a, "<") {
				args = append(args, strings.Split(a, ", ")...)
			} else {
				args = append(args, a)
			}
			res = strings.TrimSpace(res[:i])
		}
		if len(args) > 0 && !strings.Contains(res, "fn(") {
			if len(args) == 1 && args[0] == "" {
				args = nil
			}
			for i := range args {
				args[i] += " " + string("xyzuvw"[min(i, 5)])
			}
			head = strings.TrimSpace(res+" "+t.Text) + "(" + strings.Join(args, ", ") + ")"
		}
	}
	for p.toks[p.pos].Kind == Newline && p.toks[p.pos+1].Kind == LowerIdent && p.toks[p.pos+1].Text == t.Text {
		p.pos++
		p.skipConstruct()
	}
	p.lesson(foreign(t.Span, "a function's types stand in its header, before the names: %s { ... }", head).
		WithNote("the body is a block in braces, whose last expression is the value"), start, p.prevEnd)
}

// equation reports "f x = x + 1", a function without types, parentheses and
// braces. The current token is the first of its parameters.
func (p *parser) equation(name Token) bool {
	i, n := p.pos, 0
	for ; p.toks[i].Kind == LowerIdent || p.toks[i].Kind == Underscore; i++ {
		n++
	}
	if n == 0 || p.toks[i].Kind != Assign {
		return false
	}
	if n == 1 {
		// "f x = ..." could be a constant x of any type f, unless x is used.
		used := false
		for j := i + 1; p.toks[j].Kind != Newline && p.toks[j].Kind != EOF; j++ {
			used = used || p.toks[j].Kind == LowerIdent && p.toks[j].Text == p.toks[p.pos].Text
		}
		if !used {
			return false
		}
	}
	var ps []string
	for _, t := range p.toks[p.pos:i] {
		ps = append(ps, "Int "+t.Text)
	}
	p.skipConstruct()
	p.lesson(foreign(name.Span, "a function states its types, and has parentheses and braces: Int %s(%s) { ... }", name.Text, strings.Join(ps, ", ")),
		name.Span.Start, p.prevEnd)
	return true
}

// foreignBinding reports a binding with its type after the name, "x: Int =
// 1", or with a word before it, "let mut x = 1", "var x Int = 1". It leaves the
// parser at the "=", index eq.
func (p *parser) foreignBinding(t Token, eq int) bool {
	i := p.pos
	word := ""
	switch t.Text {
	case "let", "var", "const", "val":
		word = t.Text
		i++
		if p.toks[i].Text == "mut" && i+1 < eq {
			word += " mut"
			i++
		}
	}
	name := p.toks[i]
	more := i+1 < eq
	typed := more && name.Kind == LowerIdent && (p.colonAt(name, p.toks[i+1]) || word != "" && p.toks[i+1].Kind == UpperIdent)
	if !typed && word != "let mut" {
		return false
	}
	text, ok := name.Text, name.Kind == LowerIdent && (typed || !more)
	if typed {
		ty, good := kelpType(p.toks[i+1:eq], false)
		text, ok = ty+" "+text, good && ty != ""
	}
	d := foreign(t.Span, "a binding is written name = value, or with its type first: Int count = 1")
	if word != "" {
		d.Message = "Kelp has no " + word + ": " + d.Message
	}
	if word == "let mut" || word == "var" {
		d = d.WithNote("a name keeps its value; what changes on the way is passed on by Foldable.fold or by a function that calls itself")
	}
	if ok {
		d = d.WithFix("write "+text, p.replace(t.Span.Start, p.toks[eq-1].Span.End, text))
	}
	p.pos, p.prevEnd = eq, p.toks[eq-1].Span.End
	p.lesson(d, t.Span.Start, p.toks[eq].Span.Start)
	return true
}

// ifThen reports and parses "if c then a else b"; kw is the "if".
func (p *parser) ifThen(kw, then Token) Expr {
	cond := p.prevEnd
	p.advance()
	p.skipNewlines()
	a := p.parseExpr()
	edits := []diag.TextEdit{p.replace(cond, a.Span().Start, " { ")}
	if p.peekSkipNL(0).Kind == KwElse {
		p.skipNewlines()
		p.advance()
		p.skipNewlines()
		b := p.parseExpr()
		edits = append(edits, p.replace(a.Span().End, b.Span().Start, " } else { "), p.insert(b.Span().End, " }"))
	} else {
		edits = append(edits, p.insert(a.Span().End, " }"))
	}
	p.lesson(foreign(then.Span, "the branches of an if are blocks: if condition { a } else { b }").
		WithFix("use braces", edits...), then.Span.Start, then.Span.End)
	return &BadExpr{Loc{p.spanFrom(kw.Span.Start)}}
}

// consPattern reports "x : rest", "x :: rest" and "name @ pattern" after the
// pattern x.
func (p *parser) consPattern(x Pattern) Pattern {
	n := p.cur()
	if v, ok := x.(*VarPat); ok && n.Kind == Other && n.Text == "@" && canStartPattern(p.peek(1).Kind) {
		p.advance()
		y := p.primaryPattern()
		s := p.textRange(x.Span().Start, y.Span().End)
		text := p.textOf(y.Span()) + " as " + v.Name
		p.lesson(foreign(n.Span, "the name for a whole value comes after its pattern: %s", text).
			WithFix("write as", diag.TextEdit{Span: s, NewText: text}), s.Start, s.End)
		return &BadPattern{Loc{s}}
	}
	if !canStartPattern(n.Kind) || !p.colonBefore() || n.Span.Start.Line != p.prevEnd.Line {
		return x
	}
	var firsts []string
	rest := x
	for canStartPattern(p.kind()) && p.colonBefore() {
		firsts = append(firsts, p.textOf(rest.Span()))
		rest = p.primaryPattern()
	}
	s := p.textRange(x.Span().Start, rest.Span().End)
	d := foreign(s, "the first elements of an array and its rest are matched with [first, ...rest]")
	text := strings.Join(firsts, ", ")
	switch r := rest.(type) {
	case *VarPat:
		text += ", ..." + r.Name
	case *WildcardPat:
		text += ", ..."
	case *ArrayPat:
		if len(r.Elems) > 0 {
			text = ""
		}
	default:
		text = ""
	}
	if text != "" {
		text = "[" + text + "]"
		d = d.WithFix("write "+text, diag.TextEdit{Span: s, NewText: text})
	}
	p.lesson(d, s.Start, s.End)
	return &BadPattern{Loc{s}}
}

// foreignImport answers an import line of another language. The current token
// is "import" or "export".
func (p *parser) foreignImport() (diag.Diagnostic, bool) {
	kw, n := p.cur(), p.peek(1)
	bad := func(format string, args ...any) diag.Diagnostic {
		return diag.Errorf(CodeImportForm, n.Span, format, args...)
	}
	if kw.Kind != KwImport {
		return diag.Diagnostic{}, false
	}
	switch {
	case n.Kind == String && !strings.HasPrefix(n.Text, `"""`):
		path := decodeString(n.Text)
		name := path[strings.LastIndexByte(path, '/')+1:]
		if name == "" || !isLetter(name[0]) || strings.HasPrefix(path, ".") {
			break
		}
		for i := 0; i < len(name); i++ {
			if !isIdentByte(name[i]) {
				name = name[:i]
			}
		}
		name = strings.ToUpper(name[:1]) + name[1:]
		d := bad("a Go package is imported with the name it has here: import go %s as %s", n.Text, name)
		if k := p.peek(2).Kind; k == Newline || k == EOF {
			d = d.WithFix("write the import", p.insert(n.Span.Start, "go "), p.insert(n.Span.End, " as "+name))
		}
		return d, true
	case n.Kind == LBrace || n.Kind == Star:
		return bad("an import names the module first: import Std.Time (Clock, Instant)").
			WithNote("the list has types, classes and effects; functions are written with their module, Time.seconds(1), which import Std.Time alone allows"), true
	case n.Kind == LowerIdent && (n.Text == "qualified" || n.Text == "static") && p.peek(2).Kind == UpperIdent:
		return bad("an import is always qualified: import Std.Array gives Array.length, and import Std.Array as A gives A.length").
			WithFix("remove "+n.Text, p.replace(n.Span.Start, p.peek(2).Span.Start, "")), true
	case n.Kind == LowerIdent && n.Text != "go" && n.Text != "js":
		return bad("a module's name has upper-case parts, as in import Std.Array; a Go package is imported with import go \"fmt\" as Fmt"), true
	}
	return diag.Diagnostic{}, false
}

var builtinEffects = map[string]bool{"Go": true, "Async": true, "Fail": true, "State": true, "Test": true, "Random": true, "Clock": true}

// letIn reports Haskell's "let x = 1 in x" on one line, whose "=" is at index
// eq, and skips it.
func (p *parser) letIn(eq int) bool {
	in := eq
	for in = eq; p.toks[in].Text != "in" || p.toks[in].Kind != LowerIdent; in++ {
		if g := p.groupEnd(in); isOpener(p.toks[in].Kind) && g > in {
			in = g
		}
		if k := p.toks[in].Kind; k == EOF || k == Newline || isCloserKind(k) && p.openOf[in] < p.pos {
			return false
		}
	}
	t, from, to := p.cur(), p.toks[in-1].Span.End, p.toks[in+1].Span.Start
	d := foreign(t.Span, "Kelp has no let: a binding is a step on a line of its own, and the next lines use it")
	if col := t.Span.Start.Col; strings.TrimSpace(p.src[t.Span.Start.Offset-col+1:t.Span.Start.Offset]) == "" {
		d = d.WithFix("write two steps", p.replace(t.Span.Start, p.toks[p.pos+1].Span.Start, ""), p.replace(from, to, "\n"+strings.Repeat(" ", col-1)))
	}
	p.skipConstruct()
	p.lesson(d, t.Span.Start, p.prevEnd)
	return true
}

// severalNames reports and skips "x, y = 1, 2".
func (p *parser) severalNames() bool {
	i := p.pos
	for p.toks[i].Kind == LowerIdent && p.toks[i+1].Kind == Comma || p.toks[i].Kind == Underscore && p.toks[i+1].Kind == Comma {
		i += 2
	}
	if i == p.pos || p.toks[i].Kind != LowerIdent && p.toks[i].Kind != Underscore || p.toks[i+1].Kind != Assign {
		return false
	}
	start, last := p.cur().Span.Start, p.toks[i].Span.End
	p.pos, p.prevEnd = i+2, p.toks[i+1].Span.End
	n := len(p.diags)
	first := p.parseExpr().Span()
	end, count := first.End, 1
	for p.got(Comma) {
		end = p.parseExpr().Span().End
		count++
	}
	d := foreign(p.textRange(start, last), "several names are bound by the pattern of a tuple: (first, second) = pair")
	if len(p.diags) == n {
		edits := []diag.TextEdit{p.insert(start, "("), p.replace(last, first.Start, ") = ")}
		if count > 1 {
			edits = []diag.TextEdit{p.insert(start, "("), p.replace(last, first.Start, ") = ("), p.insert(end, ")")}
		}
		d = d.WithFix("write tuples", edits...)
	}
	p.lesson(d, start, end)
	return true
}

func lowerFirst(s string) string {
	if s == strings.ToUpper(s) {
		return strings.ToLower(s)
	}
	return strings.ToLower(s[:1]) + s[1:]
}

// dictionary reports and skips "{ "a": 1 }", or returns nil.
func (p *parser) dictionary() Expr {
	a, b := p.peekSkipNL(1), p.peekSkipNL(2)
	if a.Kind != String && a.Kind != Int && a.Kind != Char || !p.colonAt(a, b) || p.closeOf[p.pos] < 0 {
		return nil
	}
	start := p.cur().Span.Start
	p.pos = p.closeOf[p.pos]
	p.advance()
	s := p.spanFrom(start)
	p.lesson(foreign(s, "a map is made from pairs: Map.fromArray([(\"a\", 1), (\"b\", 2)])").
		WithNote("it is in Std.Map; what always has the same fields is a type, type User(String id, Int age)"), start, s.End)
	return &BadExpr{Loc{s}}
}
