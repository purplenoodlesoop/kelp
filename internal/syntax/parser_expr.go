package syntax

import (
	"strconv"

	"kelp/internal/diag"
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
	case RParen, RBracket, RBrace, Comma, Newline, EOF, Arrow, Assign, Gt:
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
		return p.parseParenType(nil)
	case LBrace:
		if j := p.closeOf[p.pos]; j > 0 && p.nextAfter(j).Kind == LParen {
			reqs := p.parseRequirements()
			if p.kind() != LParen {
				p.errExpected("\"(\" starting the function type")
				return &BadType{Loc{p.spanFrom(start)}}
			}
			return p.parseParenType(reqs)
		}
		t = p.parseBraceType()
	default:
		return &BadType{Loc{p.badHere("a type")}}
	}
	if arrow := p.cur(); arrow.Kind == Arrow {
		ts := t.Span()
		p.report(diag.Errorf(CodeUnexpectedToken, ts, "function parameters are written in parentheses").
			WithFix("add parentheses",
				diag.TextEdit{Span: diag.Span{File: p.file, Start: ts.Start, End: ts.Start}, NewText: "("},
				diag.TextEdit{Span: diag.Span{File: p.file, Start: ts.End, End: ts.End}, NewText: ")"}))
		return p.finishFuncType(start, nil, []Type{t})
	}
	return t
}

// finishFuncType parses "-> R" after a parameter list.
func (p *parser) finishFuncType(start diag.Pos, reqs *Requirements, params []Type) Type {
	p.advance() // ->
	fn := &FuncType{Reqs: reqs, Params: params, Result: p.parseType()}
	if p.kind() == Bang {
		p.skipOldRow()
	}
	fn.Range = p.spanFrom(start)
	return fn
}

// parseParenType parses "(...)": unit, a parenthesized type, a tuple, or
// with "->" a function type (reqs, if non-nil, were written before it).
func (p *parser) parseParenType(reqs *Requirements) Type {
	start := p.cur().Span.Start
	if reqs != nil {
		start = reqs.Range.Start
	}
	open := p.advance()
	elems := []Type{}
	p.commaList(RParen, canStartType, func() { elems = append(elems, p.parseType()) })
	p.expectClose(RParen, open)
	if p.kind() == Arrow {
		return p.finishFuncType(start, reqs, elems)
	}
	if reqs != nil {
		p.errExpected("\"->\": requirements in a type belong to a function type")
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

// parseBraceType parses a "{" in type position that is not followed by a
// function type: a record type when its members are "Type name" (or it is
// empty, or starts with "|"), otherwise an effect row of bare names.
func (p *parser) parseBraceType() Type {
	open := p.advance()
	var rec *RecordType
	var row *Requirements
	p.withSkip(true, func() {
		switch p.kind() {
		case RBrace, Bar:
			rec = &RecordType{Fields: []*FieldType{}}
		}
		p.commaList(RBrace, func(k Kind) bool { return canStartType(k) || k == Bar }, func() {
			if p.kind() == Bar {
				if rec == nil {
					p.errorf(CodeUnexpectedToken, p.cur().Span, "\"|\" introduces the row variable of an open record type")
					rec = &RecordType{Fields: []*FieldType{}}
				}
				rec.Tail = p.rowTail()
				return
			}
			if rec != nil && rec.Tail != nil {
				p.errorf(CodeUnexpectedToken, p.cur().Span, "the row variable after \"|\" must come last")
			}
			s := p.cur().Span.Start
			t := p.parseType()
			n := p.cur()
			isField := n.Kind == LowerIdent
			colon := false
			if tv, ok := t.(*TypeVar); ok && tv.Args == nil && p.colonBefore() {
				isField, colon = true, true
			}
			if rec == nil && row == nil {
				if isField {
					rec = &RecordType{Fields: []*FieldType{}}
				} else {
					row = &Requirements{Items: []Type{}}
				}
			}
			if rec != nil {
				f := &FieldType{Type: t}
				switch {
				case colon:
					tv := t.(*TypeVar)
					f.Name = &Name{Loc: Loc{tv.Range}, Text: tv.Name}
					f.Type = p.parseType()
				case isField:
					p.advance()
					f.Name = &Name{Loc: Loc{n.Span}, Text: n.Text}
				default:
					p.errExpected("the field's name after its type (Type name)")
					f.Name = &Name{Loc: Loc{p.emptyPrev()}}
				}
				f.Range = p.spanFrom(s)
				rec.Fields = append(rec.Fields, f)
				if p.kind() == Bar {
					rec.Tail = p.rowTail()
				}
				return
			}
			switch tt := t.(type) {
			case *TypeName:
			case *TypeVar:
				if tt.Args != nil {
					p.errorf(CodeUnexpectedToken, tt.Range, "a row variable takes no type arguments")
				}
			default:
				p.errorf(CodeUnexpectedToken, t.Span(), "an effect row holds effect names and at most one row variable")
			}
			if isField {
				p.errorf(CodeUnexpectedToken, n.Span, "an effect row holds bare names; a record type holds \"Type name\" fields")
				p.advance()
			}
			row.Items = append(row.Items, t)
		})
		p.expectClose(RBrace, open)
	})
	span := p.spanFrom(open.Span.Start)
	if row != nil {
		row.Range = span
		return row
	}
	if rec == nil {
		rec = &RecordType{Fields: []*FieldType{}}
	}
	rec.Range = span
	return rec
}

func (p *parser) rowTail() *Name {
	p.advance() // |
	t, ok := p.expect(LowerIdent)
	if !ok {
		return nil
	}
	return &Name{Loc: Loc{t.Span}, Text: t.Text}
}

// ---------------------------------------------------------------------------
// Expressions

func canStartExpr(k Kind) bool {
	switch k {
	case Int, Float, String, LowerIdent, UpperIdent, LParen, LBracket, LBrace,
		KwIf, KwMatch, KwAbort, Minus, Bang:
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
	if t.Kind == Minus {
		if k := p.peek(1).Kind; k == Int || k == Float {
			// "-5" is one literal; postfix operators apply to it.
			p.advance()
			lit := p.parsePrimary()
			switch l := lit.(type) {
			case *IntLit:
				l.Neg = true
				l.Range = p.spanFrom(t.Span.Start)
			case *FloatLit:
				l.Neg = true
				l.Range = p.spanFrom(t.Span.Start)
			}
			return p.postfix(lit)
		}
	}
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
	return p.postfix(p.parsePrimary())
}

// postfix applies calls and field accesses to x.
func (p *parser) postfix(x Expr) Expr {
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
		if t.Text == "handle" {
			if n := p.peek(1); n.Span.Start.Line == t.Span.End.Line && canStartExpr(n.Kind) && n.Kind != LParen && n.Kind != LBrace && n.Kind != Minus && n.Kind != Bang {
				p.report(diag.Errorf(CodeOldSyntax, t.Span, "effects are handled with match: match action() { op(x) -> ..., else value -> ... }").
					WithFix("replace with match", diag.TextEdit{Span: t.Span, NewText: "match"}))
				return p.parseMatch()
			}
		}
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
	case KwAbort:
		p.advance()
		v := p.parseExpr()
		return &Abort{Loc: Loc{p.spanFrom(t.Span.Start)}, Value: v}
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
	if j := p.closeOf[p.pos]; j > 0 && p.nextAfter(j).Kind == Arrow {
		p.advance()
		params := p.patternList(RParen)
		p.expectClose(RParen, open)
		p.expect(Arrow)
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

// parseBraceExpr parses a "{" in expression position: a record literal, a
// record update or a block (doc/architecture.md, "Braces"), looking past
// newlines:
//
//	{}                        empty record
//	{ ...                     record update
//	{ name ,                  record (punned first field)
//	{ name = e  then , or }   record
//	{ name = e  then newline  block whose first step is a binding
//	anything else             block; { x } is the block whose value is x
//
// For "{ name = e" the field and its value are parsed once, then the next
// token decides whether they become a FieldInit or a BindStmt; nothing is
// parsed twice.
func (p *parser) parseBraceExpr() Expr {
	t1 := p.peekSkipNL(1)
	switch {
	case t1.Kind == RBrace, t1.Kind == Ellipsis:
		return p.parseRecord()
	case t1.Kind == LowerIdent:
		switch t2 := p.peekSkipNL(2); {
		case t2.Kind == Comma:
			return p.parseRecord()
		case t2.Kind == Assign:
			return p.parseBindOrRecord()
		case p.colonAt(t1, t2):
			return p.parseRecord()
		}
	}
	return p.parseBlock()
}

// colonAt reports whether the lexer saw a ":" between tokens a and b.
func (p *parser) colonAt(a, b Token) bool {
	for _, c := range p.colons {
		if c >= a.Span.End.Offset && c < b.Span.Start.Offset {
			return true
		}
	}
	return false
}

func (p *parser) parseBindOrRecord() Expr {
	open := p.advance()
	var first Stmt
	var field *FieldInit
	p.withSkip(false, func() {
		p.skipNewlines()
		n := p.advance()
		p.advance() // =
		v := p.parseExpr()
		i := p.pos
		for p.toks[i].Kind == Newline {
			i++
		}
		if k := p.toks[i].Kind; k == Comma || k == RBrace {
			p.pos = i
			field = &FieldInit{Loc: Loc{p.spanFrom(n.Span.Start)}, Name: &Name{Loc: Loc{n.Span}, Text: n.Text}, Value: v}
			return
		}
		first = &BindStmt{Loc: Loc{p.spanFrom(n.Span.Start)}, Pattern: &VarPat{Loc: Loc{n.Span}, Name: n.Text}, Value: v}
	})
	if field != nil {
		return p.finishRecord(open, nil, []*FieldInit{field})
	}
	return p.finishBlock(open, []Stmt{first})
}

func (p *parser) parseRecord() Expr {
	open := p.advance()
	var base Expr
	p.withSkip(true, func() {
		if p.kind() == Ellipsis {
			p.advance()
			base = p.parseExpr()
			if p.kind() != RBrace && p.kind() != EOF {
				p.expect(Comma)
			}
		}
	})
	return p.finishRecord(open, base, nil)
}

// finishRecord parses the remaining fields of a record literal or update
// whose first fields (if any) are already parsed, and its closing brace.
func (p *parser) finishRecord(open Token, base Expr, fields []*FieldInit) Expr {
	if fields == nil {
		fields = []*FieldInit{}
	}
	p.withSkip(true, func() {
		if len(fields) > 0 {
			if p.kind() != Comma {
				p.expectClose(RBrace, open)
				return
			}
			c := p.advance()
			if p.kind() == RBrace {
				p.report(diag.Errorf(CodeTrailingComma, c.Span, "members are separated by commas, with no trailing comma").
					WithFix("remove the comma", diag.TextEdit{Span: c.Span}))
			}
		}
		p.commaList(RBrace, func(k Kind) bool { return k == LowerIdent }, func() {
			t := p.advance()
			f := &FieldInit{Name: &Name{Loc: Loc{t.Span}, Text: t.Text}}
			if p.got(Assign) || p.colonBefore() {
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
		return &Block{Loc: Loc{s}, Stmts: []Stmt{}, Result: &BadExpr{Loc{s}}}
	}
	p.advance()
	return p.finishBlock(open, nil)
}

// finishBlock parses the remaining steps of a block whose first steps (if
// any) are already parsed, and its closing brace.
func (p *parser) finishBlock(open Token, steps []Stmt) *Block {
	b := &Block{}
	p.withSkip(false, func() {
		if len(steps) > 0 {
			p.afterStep(len(p.diags))
		}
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
			p.afterStep(nd)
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
	} else {
		p.report(diag.Errorf(CodeBlockEndsWithLet, last.Span(), "a block must end with an expression, its value").
			WithNote("add the block's result on a new line after this binding"))
		b.Stmts = steps
		b.Result = &BadExpr{Loc{diag.Span{File: p.file, Start: last.Span().End, End: last.Span().End}}}
	}
	if b.Stmts == nil {
		b.Stmts = []Stmt{}
	}
	return b
}

// afterStep checks that a step ends at a newline or the closing brace.
func (p *parser) afterStep(nd int) {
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
}

// stepAssign returns the index of the "=" at bracket depth 0 in the step
// starting at the current token, or -1. The step ends at a Newline, comma
// or closing bracket at depth 0.
func (p *parser) stepAssign() int {
	depth := 0
	for i := p.pos; i < len(p.toks); i++ {
		switch p.toks[i].Kind {
		case EOF:
			return -1
		case LParen, LBracket, LBrace:
			depth++
		case RParen, RBracket, RBrace:
			if depth == 0 {
				return -1
			}
			depth--
		case Newline, Comma:
			if depth == 0 {
				return -1
			}
		case Assign:
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// parseStep parses a binding or an expression step. A step is a binding
// exactly when it has "=" at bracket depth 0; its left side is
// "Type name" when it is longer than one token and ends with a lower-case
// name, and an irrefutable pattern otherwise.
func (p *parser) parseStep() Stmt {
	t := p.cur()
	start := t.Span.Start
	eq := p.stepAssign()
	if eq < 0 {
		if t.Kind == LowerIdent && t.Text == "assert" {
			if n := p.peek(1); n.Kind != LParen && canStartExpr(n.Kind) && n.Span.Start.Line == t.Span.End.Line {
				return p.oldAssert()
			}
		}
		x := p.parseExpr()
		return &ExprStmt{Loc: Loc{x.Span()}, X: x}
	}
	if t.Kind == LowerIdent && t.Text == "let" && eq > p.pos+1 {
		n := p.toks[p.pos+1]
		p.report(diag.Errorf(CodeOldSyntax, t.Span, "Kelp has no let; a binding is written name = value").
			WithFix("remove let", diag.TextEdit{Span: diag.Span{File: p.file, Start: t.Span.Start, End: n.Span.Start}}))
		p.advance()
	}
	b := &BindStmt{}
	if eq == p.pos {
		p.errorf(CodeUnexpectedToken, t.Span, "expected a name or a pattern before \"=\"")
		b.Pattern = &BadPattern{Loc{p.emptyAt()}}
	} else if last := p.toks[eq-1]; eq-1 > p.pos && last.Kind == LowerIdent {
		b.Type = p.parseType()
		n := p.cur()
		if n.Kind == LowerIdent {
			p.advance()
			if n.Text == "_" {
				b.Pattern = &WildcardPat{Loc{n.Span}}
			} else {
				b.Pattern = &VarPat{Loc: Loc{n.Span}, Name: n.Text}
			}
		} else {
			p.errExpected("the name being bound after its type")
			b.Pattern = &BadPattern{Loc{p.emptyPrev()}}
		}
	} else {
		b.Pattern = p.parsePattern()
	}
	if _, ok := p.expect(Assign); ok {
		b.Value = p.parseExpr()
	} else {
		b.Value = &BadExpr{Loc{p.emptyPrev()}}
	}
	b.Range = p.spanFrom(start)
	return b
}

// oldAssert recovers "assert e" as the call "assert(e)".
func (p *parser) oldAssert() Stmt {
	t := p.advance()
	x := p.parseExpr()
	xs := x.Span()
	p.report(diag.Errorf(CodeOldSyntax, t.Span, "assert is an operation of the Test effect and is called like a function: assert(condition)").
		WithFix("call assert",
			diag.TextEdit{Span: diag.Span{File: p.file, Start: t.Span.End, End: xs.Start}, NewText: "("},
			diag.TextEdit{Span: diag.Span{File: p.file, Start: xs.End, End: xs.End}, NewText: ")"}))
	fn := &Ident{Loc: Loc{t.Span}, Name: &QualName{Loc: Loc{t.Span}, Name: t.Text, NameSpan: t.Span}}
	call := &Call{Loc: Loc{p.spanFrom(t.Span.Start)}, Fn: fn, Args: []Expr{x}}
	return &ExprStmt{Loc: call.Loc, X: call}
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

func canStartArm(k Kind) bool { return k == KwElse || canStartPattern(k) }

func (p *parser) parseMatch() Expr {
	kw := p.advance()
	m := &Match{Scrutinee: p.parseExpr(), Arms: []Arm{}}
	if open, ok := p.expect(LBrace); ok {
		p.withSkip(true, func() {
			p.commaList(RBrace, canStartArm, func() {
				if a := p.parseArm(); a != nil {
					m.Arms = append(m.Arms, a)
				}
			})
			p.expectClose(RBrace, open)
		})
	}
	var firstElse *ElseArm
	for i, a := range m.Arms {
		e, ok := a.(*ElseArm)
		if !ok {
			continue
		}
		switch {
		case firstElse != nil:
			p.report(diag.Errorf(CodeElseArmNotLast, e.Range, "a match has at most one else arm").
				WithRelated(firstElse.Range, "the first else arm"))
		case i != len(m.Arms)-1:
			p.errorf(CodeElseArmNotLast, e.Range, "the else arm must be the last arm")
		}
		if firstElse == nil {
			firstElse = e
		}
	}
	m.Range = p.spanFrom(kw.Span.Start)
	return m
}

// armBody parses "-> body".
func (p *parser) armBody() Expr {
	if _, ok := p.expect(Arrow); ok {
		return p.parseExpr()
	}
	return &BadExpr{Loc{p.emptyPrev()}}
}

func (p *parser) parseArm() Arm {
	t := p.cur()
	start := t.Span.Start
	switch {
	case t.Kind == KwElse:
		p.advance()
		e := &ElseArm{}
		if n := p.cur(); n.Kind == LowerIdent {
			p.advance()
			e.Name = &Name{Loc: Loc{n.Span}, Text: n.Text}
		}
		e.Body = p.armBody()
		e.Range = p.spanFrom(start)
		return e
	case t.Kind == LowerIdent && p.peek(1).Kind != LParen:
		// A bare variable or "_" as the whole arm.
		p.advance()
		e := &ElseArm{}
		fix := "else"
		if t.Text != "_" {
			e.Name = &Name{Loc: Loc{t.Span}, Text: t.Text}
			fix = "else " + t.Text
		}
		p.report(diag.Errorf(CodeBareArm, t.Span, "a catch-all arm is written with else: \"%s -> ...\"", fix).
			WithFix("use else", diag.TextEdit{Span: t.Span, NewText: fix}))
		e.Body = p.armBody()
		e.Range = p.spanFrom(start)
		return e
	case t.Kind == LowerIdent || t.Kind == UpperIdent && p.qualifiedNext() && p.peek(2).Kind == LowerIdent:
		q := p.qualName(t.Kind)
		var params []Pattern
		if open := p.cur(); open.Kind == LParen {
			p.advance()
			params = p.patternList(RParen)
			p.expectClose(RParen, open)
		} else {
			p.errExpected("\"(\": an operation arm always has parentheses")
			params = []Pattern{}
		}
		if q.Qualifier == "" && q.Name == "return" {
			// The old handler's result clause.
			span := p.spanFrom(start)
			e := &ElseArm{}
			d := diag.Errorf(CodeOldSyntax, span, "the arm receiving the final result is written else value -> ...")
			if len(params) == 1 {
				if v, ok := params[0].(*VarPat); ok {
					e.Name = &Name{Loc: Loc{v.Range}, Text: v.Name}
					d = d.WithFix("use else", diag.TextEdit{Span: span, NewText: "else " + v.Name})
				}
			}
			p.report(d)
			e.Body = p.armBody()
			e.Range = p.spanFrom(start)
			return e
		}
		a := &OpArm{Op: q, Params: params}
		a.Body = p.armBody()
		a.Range = p.spanFrom(start)
		return a
	}
	a := &PatternArm{Pattern: p.parsePattern()}
	a.Body = p.armBody()
	a.Range = p.spanFrom(start)
	return a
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
			p.errorf(CodeUnexpectedToken, q.NameSpan, "expected a variant name, found %q", q.Name)
		}
		c := &VariantPat{Variant: q}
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
				if p.got(Assign) || p.colonBefore() {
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
