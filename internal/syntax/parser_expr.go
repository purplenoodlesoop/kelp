package syntax

import (
	"strconv"

	"line/internal/diag"
)

// ---------------------------------------------------------------------------
// Types

func canStartType(k Kind) bool {
	return k == UpperIdent || k == LowerIdent || k == LParen || k == LBrace
}

// badHere reports "expected what" and returns the span of the offending
// token, consuming it unless it is likely to be a synchronization point.
func (p *parser) badHere(what string) diag.Span {
	p.errExpected(what)
	t := p.cur()
	switch t.Kind {
	case RParen, RBracket, RBrace, Comma, Newline, EOF, FatArrow, Assign, Gt:
		return p.emptyPrev()
	}
	if p.atDeclStart() {
		return p.emptyPrev()
	}
	p.advance()
	return t.Span
}

func (p *parser) parseType() Type {
	if !p.enter() {
		p.leave()
		return &BadType{Loc{p.emptyPrev()}}
	}
	defer p.leave()
	start := p.cur().Span.Start
	var t Type
	switch p.kind() {
	case UpperIdent:
		tn := &TypeName{Name: p.qualName(UpperIdent)}
		if p.kind() == Lt {
			tn.Args = p.typeArgs()
		}
		tn.Range = p.spanFrom(start)
		t = tn
	case LowerIdent:
		tok := p.advance()
		tv := &TypeVar{Name: tok.Text}
		if p.kind() == Lt {
			tv.Args = p.typeArgs()
		}
		tv.Range = p.spanFrom(start)
		t = tv
	case LParen:
		return p.parseParenType()
	case LBrace:
		if p.peek(1).Kind == UpperIdent {
			t = p.parseRowBraces()
		} else {
			t = p.parseRecordType()
		}
	default:
		return &BadType{Loc{p.badHere("a type")}}
	}
	if arrow := p.cur(); arrow.Kind == Arrow {
		ts := t.Span()
		p.report(diag.Errorf(CodeUnexpectedToken, ts, "function parameters are written in parentheses").
			WithFix("add parentheses",
				diag.TextEdit{Span: diag.Span{File: p.file, Start: ts.Start, End: ts.Start}, NewText: "("},
				diag.TextEdit{Span: diag.Span{File: p.file, Start: ts.End, End: ts.End}, NewText: ")"}))
		return p.finishFuncType(start, []Type{t})
	}
	return t
}

// finishFuncType parses "-> R" and an optional "! Row".
func (p *parser) finishFuncType(start diag.Pos, params []Type) Type {
	p.advance() // ->
	fn := &FuncType{Params: params, Result: p.parseType()}
	if p.got(Bang) {
		fn.Effects = p.parseRow()
	}
	fn.Range = p.spanFrom(start)
	return fn
}

func (p *parser) parseParenType() Type {
	open := p.advance()
	start := open.Span.Start
	elems := []Type{}
	p.commaList(RParen, canStartType, func() { elems = append(elems, p.parseType()) })
	p.expectClose(RParen, open)
	if p.kind() == Arrow {
		return p.finishFuncType(start, elems)
	}
	switch len(elems) {
	case 0:
		return &UnitType{Loc{p.spanFrom(start)}}
	case 1:
		return &ParenType{Loc: Loc{p.spanFrom(start)}, Inner: elems[0]}
	}
	return &TupleType{Loc: Loc{p.spanFrom(start)}, Elems: elems}
}

func (p *parser) typeArgs() []Type {
	open := p.advance() // <
	args := []Type{}
	p.withSkip(true, func() {
		p.commaList(Gt, canStartType, func() { args = append(args, p.parseType()) })
		p.expectGt(open)
	})
	return args
}

// parseRow parses the effect row after "!": "{E, F<T> | r}" or "r".
func (p *parser) parseRow() *RowType {
	switch t := p.cur(); t.Kind {
	case LBrace:
		return p.parseRowBraces()
	case LowerIdent:
		p.advance()
		return &RowType{Loc: Loc{t.Span}, Tail: &Name{Loc: Loc{t.Span}, Text: t.Text}, Bare: true}
	}
	return &RowType{Loc: Loc{p.badHere("an effect row such as {Go} or a row variable")}}
}

func (p *parser) rowTail() *Name {
	p.advance() // |
	t, ok := p.expect(LowerIdent)
	if !ok {
		return nil
	}
	return &Name{Loc: Loc{t.Span}, Text: t.Text}
}

func (p *parser) parseRowBraces() *RowType {
	open := p.advance()
	r := &RowType{Effects: []*TypeName{}}
	p.withSkip(true, func() {
		p.commaList(RBrace, func(k Kind) bool { return k == UpperIdent || k == Bar || k == LowerIdent }, func() {
			if r.Tail != nil {
				p.errorf(CodeUnexpectedToken, p.cur().Span, "the row variable after \"|\" must come last")
			}
			switch t := p.cur(); t.Kind {
			case UpperIdent:
				s := t.Span.Start
				tn := &TypeName{Name: p.qualName(UpperIdent)}
				if p.kind() == Lt {
					tn.Args = p.typeArgs()
				}
				tn.Range = p.spanFrom(s)
				r.Effects = append(r.Effects, tn)
			case LowerIdent:
				p.errorf(CodeUnexpectedToken, t.Span, "expected an effect name; a row variable is written after \"|\" ({E | %s}) or alone (! %s)", t.Text, t.Text)
				p.advance()
				return
			}
			if p.kind() == Bar {
				r.Tail = p.rowTail()
			}
		})
		p.expectClose(RBrace, open)
	})
	r.Range = p.spanFrom(open.Span.Start)
	return r
}

func (p *parser) parseRecordType() *RecordType {
	open := p.advance()
	rt := &RecordType{Fields: []*FieldType{}}
	p.withSkip(true, func() {
		p.commaList(RBrace, func(k Kind) bool { return k == LowerIdent || k == Bar }, func() {
			if rt.Tail != nil {
				p.errorf(CodeUnexpectedToken, p.cur().Span, "the row variable after \"|\" must come last")
			}
			if t := p.cur(); t.Kind == LowerIdent {
				p.advance()
				f := &FieldType{Name: &Name{Loc: Loc{t.Span}, Text: t.Text}}
				if _, ok := p.expect(Colon); ok {
					f.Type = p.parseType()
				} else {
					f.Type = &BadType{Loc{p.emptyPrev()}}
				}
				f.Range = p.spanFrom(t.Span.Start)
				rt.Fields = append(rt.Fields, f)
			}
			if p.kind() == Bar {
				rt.Tail = p.rowTail()
			}
		})
		p.expectClose(RBrace, open)
	})
	rt.Range = p.spanFrom(open.Span.Start)
	return rt
}

// ---------------------------------------------------------------------------
// Expressions

func canStartExpr(k Kind) bool {
	switch k {
	case Int, Float, String, LowerIdent, UpperIdent, LParen, LBracket, LBrace,
		KwIf, KwMatch, KwHandle, KwAbort, Minus, Bang:
		return true
	}
	return false
}

type assoc uint8

const (
	assocLeft assoc = iota
	assocRight
	assocNone
)

// binPrec returns the precedence (1 lowest, 0 for "not a binary operator")
// and associativity of a token, per SPEC.md section 2.
func binPrec(k Kind) (int, assoc, BinaryOp) {
	switch k {
	case PipeGt:
		return 1, assocLeft, 0
	case OrOr:
		return 2, assocLeft, OpOr
	case AndAnd:
		return 3, assocLeft, OpAnd
	case EqEq:
		return 4, assocNone, OpEq
	case NotEq:
		return 4, assocNone, OpNe
	case Lt:
		return 4, assocNone, OpLt
	case LtEq:
		return 4, assocNone, OpLe
	case Gt:
		return 4, assocNone, OpGt
	case GtEq:
		return 4, assocNone, OpGe
	case PlusPlus:
		return 5, assocRight, OpAppend
	case Plus:
		return 6, assocLeft, OpAdd
	case Minus:
		return 6, assocLeft, OpSub
	case Star:
		return 7, assocLeft, OpMul
	case Slash:
		return 7, assocLeft, OpDiv
	case Percent:
		return 7, assocLeft, OpMod
	}
	return 0, 0, 0
}

func (p *parser) parseExpr() Expr { return p.parseBinary(1) }

func (p *parser) parseBinary(min int) Expr {
	left := p.parseUnary()
	var cmp diag.Span // the comparison operator already applied at this level
	for {
		t := p.cur()
		prec, as, op := binPrec(t.Kind)
		if prec == 0 || prec < min {
			return left
		}
		p.advance()
		// A line ending in ">" keeps its Newline (see lexer.go); in an
		// expression it continues like every other binary operator.
		p.skipNewlines()
		var right Expr
		if as == assocRight {
			right = p.parseBinary(prec)
		} else {
			right = p.parseBinary(prec + 1)
		}
		if as == assocNone {
			if cmp.IsValid() {
				p.report(diag.Errorf(CodeNonAssociative, t.Span, "comparison operators cannot be chained; combine the comparisons with && or add parentheses").
					WithRelated(cmp, "the previous comparison"))
			}
			cmp = t.Span
		} else {
			cmp = diag.Span{}
		}
		span := left.Span().Join(right.Span())
		if t.Kind == PipeGt {
			left = &Pipe{Loc: Loc{span}, Left: left, Right: right}
		} else {
			left = &Binary{Loc: Loc{span}, Op: op, OpPos: t.Span, Left: left, Right: right}
		}
	}
}

func (p *parser) parseUnary() Expr {
	if !p.enter() {
		p.leave()
		return &BadExpr{Loc{p.emptyPrev()}}
	}
	defer p.leave()
	t := p.cur()
	if t.Kind == Minus || t.Kind == Bang {
		p.advance()
		op := OpNeg
		if t.Kind == Bang {
			op = OpNot
		}
		x := p.parseUnary()
		return &Unary{Loc: Loc{p.spanFrom(t.Span.Start)}, Op: op, X: x}
	}
	return p.parsePostfix()
}

func (p *parser) parsePostfix() Expr {
	x := p.parsePrimary()
	for {
		switch t := p.cur(); t.Kind {
		case LParen:
			p.advance()
			args := p.exprList(RParen)
			p.expectClose(RParen, t)
			x = &Call{Loc: Loc{p.spanFrom(x.Span().Start)}, Fn: x, Args: args}
		case Dot:
			p.advance()
			n := p.cur()
			if n.Kind != LowerIdent && n.Kind != UpperIdent {
				p.errExpected("a field or method name after \".\"")
				return x
			}
			p.advance()
			x = &Select{Loc: Loc{p.spanFrom(x.Span().Start)}, X: x, Name: n.Text, NameSpan: n.Span}
		default:
			return x
		}
	}
}

func (p *parser) exprList(closer Kind) []Expr {
	xs := []Expr{}
	p.commaList(closer, canStartExpr, func() { xs = append(xs, p.parseExpr()) })
	return xs
}

func (p *parser) parsePrimary() Expr {
	t := p.cur()
	switch t.Kind {
	case Int:
		p.advance()
		v, err := strconv.ParseUint(t.Text, 10, 64)
		if err != nil {
			p.errorf(CodeBadNumber, t.Span, "integer literal %s does not fit in 64 bits", t.Text)
		}
		return &IntLit{Loc: Loc{t.Span}, Text: t.Text, Value: v}
	case Float:
		p.advance()
		v, err := strconv.ParseFloat(t.Text, 64)
		if err != nil {
			p.errorf(CodeBadNumber, t.Span, "float literal %s is out of range", t.Text)
		}
		return &FloatLit{Loc: Loc{t.Span}, Text: t.Text, Value: v}
	case String:
		p.advance()
		return &StringLit{Loc: Loc{t.Span}, Value: decodeString(t.Text, nil)}
	case LowerIdent:
		p.advance()
		return &Ident{Loc: Loc{t.Span}, Name: &QualName{Loc: Loc{t.Span}, Name: t.Text, NameSpan: t.Span}}
	case UpperIdent:
		if (t.Text == "True" || t.Text == "False") && !p.qualifiedNext() {
			p.advance()
			return &BoolLit{Loc: Loc{t.Span}, Value: t.Text == "True"}
		}
		q := p.qualName(UpperIdent)
		return &Ident{Loc: Loc{q.Range}, Name: q}
	case LParen:
		return p.parseParenExpr()
	case LBracket:
		p.advance()
		elems := p.exprList(RBracket)
		p.expectClose(RBracket, t)
		return &Array{Loc: Loc{p.spanFrom(t.Span.Start)}, Elems: elems}
	case LBrace:
		return p.parseBraceExpr()
	case KwIf:
		return p.parseIf()
	case KwMatch:
		return p.parseMatch()
	case KwHandle:
		return p.parseHandle()
	case KwAbort:
		p.advance()
		v := p.parseExpr()
		return &Abort{Loc: Loc{p.spanFrom(t.Span.Start)}, Value: v}
	case KwLet:
		p.errorf(CodeUnexpectedToken, t.Span, "\"let\" starts a step of a block; it is not an expression")
		p.syncTo(Comma, Newline)
		return &BadExpr{Loc{p.spanFrom(t.Span.Start)}}
	}
	return &BadExpr{Loc{p.badHere("an expression")}}
}

// qualifiedNext reports whether the current upper-case identifier is
// followed by ".name".
func (p *parser) qualifiedNext() bool {
	if p.peek(1).Kind != Dot {
		return false
	}
	k := p.peek(2).Kind
	return k == LowerIdent || k == UpperIdent
}

// nextAfter returns the first token after index i, skipping Newline tokens
// when they are insignificant.
func (p *parser) nextAfter(i int) Token {
	i++
	for p.nlSkip && i < len(p.toks)-1 && p.toks[i].Kind == Newline {
		i++
	}
	if i >= len(p.toks) {
		i = len(p.toks) - 1
	}
	return p.toks[i]
}

func (p *parser) parseParenExpr() Expr {
	open := p.cur()
	start := open.Span.Start
	if j := p.closeOf[p.pos]; j > 0 && p.nextAfter(j).Kind == FatArrow {
		p.advance()
		params := p.patternList(RParen)
		p.expectClose(RParen, open)
		p.expect(FatArrow)
		body := p.parseExpr()
		return &Lambda{Loc: Loc{p.spanFrom(start)}, Params: params, Body: body}
	}
	p.advance()
	elems := p.exprList(RParen)
	p.expectClose(RParen, open)
	switch len(elems) {
	case 0:
		return &UnitLit{Loc{p.spanFrom(start)}}
	case 1:
		return &Paren{Loc: Loc{p.spanFrom(start)}, Inner: elems[0]}
	}
	return &Tuple{Loc: Loc{p.spanFrom(start)}, Elems: elems}
}

// parseBraceExpr parses a "{" in expression position, which is a record
// literal, a record update or a block. The rule, looking past newlines:
//
//	{}               empty record (SPEC.md: an empty block is not allowed)
//	{ ...            record update
//	{ name :         record literal
//	{ name ,         record literal (punned first field)
//	{ name }         record literal with one punned field, {name: name}
//	anything else    block
//
// So "{ x }" is a record: a block holding only a name is never needed
// (write the name), while the punned record is the only way to write
// {x: x} briefly. "{ f(x) \n y }", "{ let a = 1 \n a }", "{ x + 1 }" and
// "{ 42 }" are blocks. Positions that require a block (if/else branches,
// test bodies) do not use this rule; there "{ x }" is a block.
func (p *parser) parseBraceExpr() Expr {
	t1 := p.peekSkipNL(1)
	switch {
	case t1.Kind == RBrace, t1.Kind == Ellipsis:
		return p.parseRecord()
	case t1.Kind == LowerIdent:
		switch p.peekSkipNL(2).Kind {
		case Colon, Comma, RBrace:
			return p.parseRecord()
		}
	}
	return p.parseBlock()
}

func (p *parser) parseRecord() Expr {
	open := p.advance()
	var base Expr
	fields := []*FieldInit{}
	p.withSkip(true, func() {
		if p.kind() == Ellipsis {
			p.advance()
			base = p.parseExpr()
			if p.kind() != RBrace && p.kind() != EOF {
				p.expect(Comma)
			}
		}
		p.commaList(RBrace, func(k Kind) bool { return k == LowerIdent }, func() {
			t := p.advance()
			f := &FieldInit{Name: &Name{Loc: Loc{t.Span}, Text: t.Text}}
			if p.got(Colon) {
				f.Value = p.parseExpr()
			} else {
				f.Punned = true
				f.Value = &Ident{Loc: Loc{t.Span}, Name: &QualName{Loc: Loc{t.Span}, Name: t.Text, NameSpan: t.Span}}
			}
			f.Range = p.spanFrom(t.Span.Start)
			fields = append(fields, f)
		})
		p.expectClose(RBrace, open)
	})
	span := p.spanFrom(open.Span.Start)
	if base != nil {
		return &RecordUpdate{Loc: Loc{span}, Base: base, Fields: fields}
	}
	return &RecordLit{Loc: Loc{span}, Fields: fields}
}

// parseBlock parses "{ steps }" where a block is required.
func (p *parser) parseBlock() *Block {
	open := p.cur()
	if open.Kind != LBrace {
		s := p.emptyPrev()
		p.errExpected("\"{\" starting a block")
		return &Block{Loc: Loc{s}, Result: &BadExpr{Loc{s}}}
	}
	p.advance()
	b := &Block{}
	var steps []Stmt
	p.withSkip(false, func() {
		for {
			p.skipNewlines()
			t := p.cur()
			if t.Kind == RBrace || t.Kind == EOF || p.atNewDecl() {
				break
			}
			start := p.pos
			nd := len(p.diags)
			if st := p.parseStep(); st != nil {
				steps = append(steps, st)
			}
			if len(p.diags) > nd {
				p.syncTo(Newline, RBrace)
			}
			switch t := p.cur(); t.Kind {
			case Newline, RBrace, EOF:
			default:
				if !p.atNewDecl() {
					if len(p.diags) == nd {
						p.errorf(CodeUnexpectedToken, t.Span, "expected end of line or \"}\" after a step, found %s", describe(t))
					}
					p.syncTo(Newline, RBrace)
				}
			}
			if p.pos == start {
				p.advance()
			}
		}
		p.expectClose(RBrace, open)
	})
	b.Range = p.spanFrom(open.Span.Start)
	if len(steps) == 0 {
		p.report(diag.Errorf(CodeEmptyBlock, b.Range, "a block needs at least one expression").
			WithNote("the empty record is {} where an expression is expected; a block that does nothing is { () }"))
		b.Stmts = []Stmt{}
		b.Result = &BadExpr{Loc{diag.Span{File: p.file, Start: b.Range.End, End: b.Range.End}}}
		return b
	}
	last := steps[len(steps)-1]
	if es, ok := last.(*ExprStmt); ok {
		b.Stmts = steps[:len(steps)-1]
		b.Result = es.X
	} else if _, ok := last.(*AssertStmt); ok {
		// A block may end with "assert e" (test bodies usually do); its
		// value is then (), an implicit UnitLit with a zero-width span at
		// the end of the assert.
		b.Stmts = steps
		end := last.Span().End
		b.Result = &UnitLit{Loc{diag.Span{File: p.file, Start: end, End: end}}}
	} else {
		p.report(diag.Errorf(CodeBlockEndsWithLet, last.Span(), "a block must end with an expression, its value").
			WithNote("add the block's result on a new line after this step"))
		b.Stmts = steps
		b.Result = &BadExpr{Loc{diag.Span{File: p.file, Start: last.Span().End, End: last.Span().End}}}
	}
	if b.Stmts == nil {
		b.Stmts = []Stmt{}
	}
	return b
}

func (p *parser) parseStep() Stmt {
	t := p.cur()
	switch t.Kind {
	case KwLet:
		p.advance()
		pat := p.parsePattern()
		var v Expr
		if _, ok := p.expect(Assign); ok {
			v = p.parseExpr()
		} else {
			v = &BadExpr{Loc{p.emptyPrev()}}
		}
		return &LetStmt{Loc: Loc{p.spanFrom(t.Span.Start)}, Pattern: pat, Value: v}
	case KwAssert:
		p.advance()
		x := p.parseExpr()
		return &AssertStmt{Loc: Loc{p.spanFrom(t.Span.Start)}, X: x}
	}
	x := p.parseExpr()
	return &ExprStmt{Loc: Loc{x.Span()}, X: x}
}

func (p *parser) parseIf() Expr {
	kw := p.advance()
	n := &If{Cond: p.parseExpr()}
	n.Then = p.parseBlock()
	if t := p.toks[p.pos]; t.Kind == Newline && !p.nlSkip && p.toks[p.pos+1].Kind == KwElse {
		e := p.toks[p.pos+1]
		p.report(diag.Errorf(CodeElseOnNewLine, e.Span, "\"else\" must be on the same line as the \"}\" before it; the newline ended the \"if\"").
			WithFix("join the lines", diag.TextEdit{Span: diag.Span{File: p.file, Start: p.prevEnd, End: e.Span.Start}, NewText: " "}))
		p.pos++
	}
	if p.got(KwElse) {
		if p.kind() == KwIf {
			n.Else = p.parseIf()
		} else {
			n.Else = p.parseBlock()
		}
	}
	n.Range = p.spanFrom(kw.Span.Start)
	return n
}

func (p *parser) parseMatch() Expr {
	kw := p.advance()
	m := &Match{Scrutinee: p.parseExpr(), Arms: []*MatchArm{}}
	if open, ok := p.expect(LBrace); ok {
		p.withSkip(true, func() {
			p.commaList(RBrace, canStartPattern, func() {
				s := p.cur().Span.Start
				arm := &MatchArm{Pattern: p.parsePattern()}
				if _, ok := p.expect(FatArrow); ok {
					arm.Body = p.parseExpr()
				} else {
					arm.Body = &BadExpr{Loc{p.emptyPrev()}}
				}
				arm.Range = p.spanFrom(s)
				m.Arms = append(m.Arms, arm)
			})
			p.expectClose(RBrace, open)
		})
	}
	m.Range = p.spanFrom(kw.Span.Start)
	return m
}

func (p *parser) parseHandle() Expr {
	kw := p.advance()
	h := &Handle{Action: p.parseExpr(), Clauses: []*OpClause{}}
	if open, ok := p.expect(LBrace); ok {
		p.withSkip(true, func() {
			p.commaList(RBrace, func(k Kind) bool { return k == KwReturn || k == LowerIdent || k == UpperIdent }, func() {
				p.parseClause(h)
			})
			p.expectClose(RBrace, open)
		})
	}
	h.Range = p.spanFrom(kw.Span.Start)
	return h
}

func (p *parser) parseClause(h *Handle) {
	t := p.cur()
	start := t.Span.Start
	var q *QualName
	if t.Kind == KwReturn {
		p.advance()
	} else {
		q = p.qualName(t.Kind)
		if q.IsUpper() {
			p.errorf(CodeUnexpectedToken, q.NameSpan, "expected an effect operation name, found %q", q.Name)
		}
	}
	var params []Pattern
	if open := p.cur(); open.Kind == LParen {
		p.advance()
		params = p.patternList(RParen)
		p.expectClose(RParen, open)
	} else {
		p.errExpected("\"(\" and the operation's parameters")
		params = []Pattern{}
	}
	var body Expr
	if _, ok := p.expect(FatArrow); ok {
		body = p.parseExpr()
	} else {
		body = &BadExpr{Loc{p.emptyPrev()}}
	}
	span := p.spanFrom(start)
	if q != nil {
		h.Clauses = append(h.Clauses, &OpClause{Loc: Loc{span}, Op: q, Params: params, Body: body})
		return
	}
	rc := &ReturnClause{Loc: Loc{span}, Body: body}
	if len(params) == 1 {
		rc.Param = params[0]
	} else {
		p.errorf(CodeUnexpectedToken, span, "a return clause takes exactly one parameter: return(x) => ...")
		if len(params) > 0 {
			rc.Param = params[0]
		} else {
			rc.Param = &BadPattern{Loc{span}}
		}
	}
	if h.Return != nil {
		p.report(diag.Errorf(CodeUnexpectedToken, span, "a handler has at most one return clause").
			WithRelated(h.Return.Range, "the first return clause"))
		return
	}
	h.Return = rc
}

// ---------------------------------------------------------------------------
// Patterns

func canStartPattern(k Kind) bool {
	switch k {
	case LowerIdent, UpperIdent, Int, Float, String, Minus, LParen, LBrace:
		return true
	}
	return false
}

func (p *parser) patternList(closer Kind) []Pattern {
	ps := []Pattern{}
	p.commaList(closer, canStartPattern, func() { ps = append(ps, p.parsePattern()) })
	return ps
}

func (p *parser) parsePattern() Pattern {
	if !p.enter() {
		p.leave()
		return &BadPattern{Loc{p.emptyPrev()}}
	}
	defer p.leave()
	t := p.cur()
	switch t.Kind {
	case LowerIdent:
		p.advance()
		if t.Text == "_" {
			return &WildcardPat{Loc{t.Span}}
		}
		return &VarPat{Loc: Loc{t.Span}, Name: t.Text}
	case Int, Float, String:
		return &LitPat{Loc: Loc{t.Span}, Lit: p.parsePrimary()}
	case Minus:
		p.advance()
		if k := p.kind(); k != Int && k != Float {
			return &BadPattern{Loc{p.badHere("a number after \"-\" in a pattern")}}
		}
		lit := p.parsePrimary()
		return &LitPat{Loc: Loc{p.spanFrom(t.Span.Start)}, Lit: lit, Neg: true}
	case UpperIdent:
		if (t.Text == "True" || t.Text == "False") && !p.qualifiedNext() {
			p.advance()
			return &LitPat{Loc: Loc{t.Span}, Lit: &BoolLit{Loc: Loc{t.Span}, Value: t.Text == "True"}}
		}
		q := p.qualName(UpperIdent)
		if !q.IsUpper() {
			p.errorf(CodeUnexpectedToken, q.NameSpan, "expected a constructor name, found %q", q.Name)
		}
		c := &CtorPat{Ctor: q}
		if open := p.cur(); open.Kind == LParen {
			p.advance()
			c.Args = p.patternList(RParen)
			p.expectClose(RParen, open)
		}
		c.Range = p.spanFrom(t.Span.Start)
		return c
	case LParen:
		p.advance()
		elems := p.patternList(RParen)
		p.expectClose(RParen, t)
		span := p.spanFrom(t.Span.Start)
		switch len(elems) {
		case 0:
			return &LitPat{Loc: Loc{span}, Lit: &UnitLit{Loc{span}}}
		case 1:
			return &ParenPat{Loc: Loc{span}, Inner: elems[0]}
		}
		return &TuplePat{Loc: Loc{span}, Elems: elems}
	case LBrace:
		p.advance()
		rp := &RecordPat{Fields: []*FieldPat{}}
		p.withSkip(true, func() {
			p.commaList(RBrace, func(k Kind) bool { return k == LowerIdent }, func() {
				n := p.advance()
				f := &FieldPat{Name: &Name{Loc: Loc{n.Span}, Text: n.Text}}
				if p.got(Colon) {
					f.Pattern = p.parsePattern()
				} else {
					f.Punned = true
					f.Pattern = &VarPat{Loc: Loc{n.Span}, Name: n.Text}
				}
				f.Range = p.spanFrom(n.Span.Start)
				rp.Fields = append(rp.Fields, f)
			})
			p.expectClose(RBrace, t)
		})
		rp.Range = p.spanFrom(t.Span.Start)
		return rp
	}
	return &BadPattern{Loc{p.badHere("a pattern")}}
}
