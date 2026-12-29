package syntax

import (
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"

	"kelp/internal/diag"
)

// ---------------------------------------------------------------------------
// Types

func canStartType(k Kind) bool {
	switch k {
	case UpperIdent, LowerIdent, LParen, KwFn, String:
		return true
	case LBrace, LBracket: // earlier syntax, reported by parseType
		return true
	}
	return false
}

// badHere reports "expected what" and returns the span of the offending
// token, consuming it unless it is likely to be a synchronization point.
func (p *parser) badHere(what string) diag.Span {
	p.errExpected(what)
	t := p.cur()
	switch t.Kind {
	case RParen, RBracket, RBrace, StrMid, StrTail, Comma, Newline, EOF, Arrow, Assign, Gt:
		return p.emptyPrev()
	case Other:
		p.advance()
		p.syncTo(Comma, Newline)
		return t.Span
	}
	if p.atDeclStart() {
		return p.emptyPrev()
	}
	p.advance()
	return t.Span
}

// parseType parses a type (SPEC.md section 5). "T fn(A)" is read left to
// right: each "fn[reqs](params)" after a type makes it the result of a
// function type.
func (p *parser) parseType() Type {
	if !p.enter() {
		p.leave()
		return &BadType{Loc{p.emptyPrev()}}
	}
	defer p.leave()
	start := p.cur().Span.Start
	var t Type
	switch tok := p.cur(); tok.Kind {
	case UpperIdent:
		if p.isOldUnit(p.pos) {
			p.report(diag.Errorf(CodeOldSyntax, tok.Span, "the type of nothing is written (); there is no name Unit").
				WithFix("write ()", diag.TextEdit{Span: tok.Span, NewText: "()"}))
			p.advance()
			t = &UnitType{Loc{tok.Span}}
			break
		}
		t = p.typeName()
	case LowerIdent:
		p.advance()
		tv := &TypeVar{Name: tok.Text}
		if p.kind() == Lt {
			tv.Args = p.typeArgs()
		}
		tv.Range = p.spanFrom(start)
		t = tv
	case LParen:
		t = p.parseParenType()
	case KwFn:
		t = p.parseFuncType(start, nil)
	case LBrace, LBracket:
		if tok.Kind == LBracket {
			if a := p.arrayType(); a != nil {
				return a
			}
		}
		t = p.oldBracketType()
	case String:
		p.advance()
		p.errorf(CodeUnexpectedToken, tok.Span, "a label stands only among type arguments, as in Field<\"id\", String, rest>")
		return &BadType{Loc{tok.Span}}
	default:
		return &BadType{Loc{p.badHere("a type")}}
	}
	t = p.typeSuffix(start, t)
	for p.kind() == KwFn {
		t = p.parseFuncType(start, t)
	}
	if p.kind() == Arrow {
		t = p.oldFuncType(start, nil, t)
	}
	return t
}

// parseFuncType parses "fn[reqs](T, ...)" after the result type, if any.
func (p *parser) parseFuncType(start diag.Pos, result Type) Type {
	kw := p.advance()
	if u, ok := result.(*UnitType); ok {
		p.report(diag.Errorf(CodeUnitResult, u.Range, "a function type that returns nothing has no result type: fn(...)").
			WithFix("remove it", diag.TextEdit{Span: p.textRange(u.Range.Start, kw.Span.Start)}))
		result = nil
	}
	fn := &FuncType{Result: result, Reqs: p.parseRequirements(), Params: []Type{}}
	if open, ok := p.expect(LParen); ok {
		p.commaList(RParen, canStartType, func() {
			t, name := p.typedName(false)
			if name != nil {
				d := diag.Errorf(CodeUnexpectedToken, name.Range, "the parameters of a function type have no names").
					WithNote("a function on one anonymous record has the record's own parentheses: Int fn((Int x, Int y))")
				if end := t.Span().End; end.Offset <= name.Range.Start.Offset { // not the old "name: Type"
					d = d.WithFix("remove the name", diag.TextEdit{Span: p.textRange(end, name.Range.End)})
				}
				p.report(d)
			}
			fn.Params = append(fn.Params, t)
		})
		p.expectClose(RParen, open)
	}
	fn.Range = p.spanFrom(start)
	return fn
}

// oldFuncType reports and parses the rest of a function type of an earlier
// syntax, "(A, B) -> R", whose parameters (and requirements before them) are
// already parsed.
func (p *parser) oldFuncType(start diag.Pos, reqs *Requirements, params Type) Type {
	arrow := p.advance()
	nd := len(p.diags)
	unit := p.isOldUnit(p.pos)
	var result Type
	if unit {
		p.advance()
	} else {
		result = p.parseType()
		_, unit = result.(*UnitType)
	}
	fn := &FuncType{Reqs: reqs}
	text := p.textOf(params.Span())
	switch t := params.(type) {
	case *UnitType:
		fn.Params = []Type{}
	case *ParenType:
		fn.Params = []Type{t.Inner}
	case *TupleType:
		fn.Params = t.Elems
	default:
		fn.Params = []Type{t}
		text = "(" + text + ")"
	}
	if p.kind() == Bang {
		p.skipOldRow()
		nd = -1
	}
	repl := "fn" + text
	if reqs != nil {
		in := strings.TrimSpace(strings.Trim(p.textOf(reqs.Range), "{}[]"))
		repl = "fn[" + in + "]" + text
		if in == "" {
			fn.Reqs = nil
			repl = "fn" + text
		}
	}
	if !unit {
		repl = p.textOf(result.Span()) + " " + repl
	}
	fn.Range = p.spanFrom(start)
	d := diag.Errorf(CodeOldSyntax, arrow.Span, "a function type is written with its result first: B fn(A), or fn(A) when it returns nothing")
	if len(p.diags) == nd {
		d = d.WithFix("rewrite the type", diag.TextEdit{Span: fn.Range, NewText: repl})
	}
	p.report(d)
	// The result was written after the parameters; keep the tree's spans in
	// order by dropping it from the parameters' side.
	fn.Result = result
	if unit {
		fn.Result = nil
	}
	return fn
}

// oldBracketType parses a "{" or "[" in type position: requirements before
// an old function type, or an old record type.
func (p *parser) oldBracketType() Type {
	open := p.cur()
	start := open.Span.Start
	i := p.closeOf[p.pos]
	if i >= 0 && p.kindAt(i+1) == LParen {
		closer := RBrace
		if open.Kind == LBracket {
			closer = RBracket
		}
		reqs := p.requirementList(closer)
		if p.kind() != LParen {
			p.errExpected("\"(\"")
			return &BadType{Loc{p.spanFrom(start)}}
		}
		params := p.parseParenType()
		if p.kind() == Arrow {
			return p.oldFuncType(start, reqs, params)
		}
		p.errorf(CodeUnexpectedToken, reqs.Range, "requirements in a type belong to a function type: B fn[Users](A)")
		return params
	}
	if open.Kind == LBracket {
		p.errorf(CodeUnexpectedToken, open.Span, "expected a type, found \"[\"; an array type is written Array<a>, and a list of effects stands only among type arguments, Route<[Go]>")
		p.pos = max(p.pos+1, i+1)
		p.prevEnd = p.toks[p.pos-1].Span.End
		return &BadType{Loc{p.spanFrom(start)}}
	}
	nd := len(p.diags)
	fields := p.fieldList(RBrace, false)
	r := &RecordType{Loc: Loc{p.spanFrom(start)}, Fields: fields}
	d := diag.Errorf(CodeOldSyntax, open.Span, "an anonymous record type is written in parentheses: (String id, Int age)")
	clean := len(p.diags) == nd
	left, right := "(", ")"
	if len(fields) > 0 && fields[0].Name == nil {
		if n, ok := fields[0].Type.(*TypeName); ok && builtinEffects[n.Name.String()] {
			d.Message = "a list of effects is written in brackets: type App = [Go, Async]"
			left, right = "[", "]"
		}
	}
	edits := []diag.TextEdit{{Span: open.Span, NewText: left}}
	for _, f := range fields {
		// "id: String", whose colon the lexer reported.
		if f.Name != nil && f.Name.Range.Start.Offset < f.Type.Span().Start.Offset {
			s := p.textRange(f.Name.Range.Start, f.Type.Span().End)
			edits = append(edits, diag.TextEdit{Span: s, NewText: p.textOf(f.Type.Span()) + " " + f.Name.Text})
		}
	}
	if i >= 0 && clean {
		d = d.WithFix("rewrite the type", append(edits, diag.TextEdit{Span: p.toks[i].Span, NewText: right})...)
		p.lesson(d, open.Span.Start, r.Range.End)
	} else {
		p.report(d)
	}
	return r
}

// parseParenType parses "(...)": the unit type, grouping, a tuple or an
// anonymous record.
func (p *parser) parseParenType() Type {
	open := p.cur()
	start := open.Span.Start
	var fields []*FieldType
	p.advance()
	p.commaList(RParen, canStartType, func() {
		fields = append(fields, p.field(false))
		if bar := p.cur(); bar.Kind == Bar && len(fields) > 0 {
			p.advance()
			p.got(LowerIdent)
			p.errorf(CodeOldSyntax, p.spanFrom(bar.Span.Start), "there are no open record types; a record type lists all its fields")
		}
	})
	p.expectClose(RParen, open)
	loc := Loc{p.spanFrom(start)}
	if len(fields) == 0 {
		return &UnitType{loc}
	}
	p.checkFields(fields, false)
	for _, f := range fields {
		if f.Name != nil {
			return &RecordType{Loc: loc, Fields: fields}
		}
	}
	if len(fields) == 1 {
		return &ParenType{Loc: loc, Inner: fields[0].Type}
	}
	t := &TupleType{Loc: loc}
	for _, f := range fields {
		t.Elems = append(t.Elems, f.Type)
	}
	return t
}

func (p *parser) typeArgs() []Type {
	open := p.advance() // <
	args := []Type{}
	p.withSkip(true, func() {
		p.commaList(Gt, func(k Kind) bool { return k == Int || canStartType(k) }, func() {
			if t := p.cur(); t.Kind == String && !strings.HasPrefix(t.Text, `"""`) {
				p.advance()
				args = append(args, &StringType{Loc: Loc{t.Span}, Value: decodeString(t.Text)})
				return
			}
			if t := p.cur(); t.Kind == Int {
				p.advance()
				v, err := parseInt(t.Text)
				if err != nil {
					p.errorf(CodeBadNumber, t.Span, "integer literal %s does not fit in 64 bits", t.Text)
				}
				args = append(args, &SizeType{Loc: Loc{t.Span}, Value: v})
				return
			}
			if p.kind() == LBracket {
				// "[Go] (a) -> b" is a function type of an earlier syntax.
				if j := p.closeOf[p.pos]; j < 0 || p.kindAt(j+1) != LParen {
					r := p.requirementList(RBracket)
					args = append(args, &RowType{Loc: r.Loc, Items: r.Items})
					return
				}
			}
			args = append(args, p.parseType())
		})
		p.expectGt(open)
	})
	return args
}

// ---------------------------------------------------------------------------
// Expressions

func canStartExpr(k Kind) bool {
	switch k {
	case Int, Float, Char, String, StrHead, LowerIdent, UpperIdent, LParen, LBracket, LBrace,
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

func (p *parser) parseExpr() Expr { return p.afterExpr(p.parseBinary(1)) }

func (p *parser) parseBinary(min int) Expr {
	left := p.parseUnary()
	var cmp diag.Span // the comparison operator already applied at this level
	for {
		t := p.cur()
		prec, as, op := binPrec(t.Kind)
		if t.Kind == LowerIdent && (t.Text == "and" || t.Text == "or") && t.Span.Start.Line == p.prevEnd.Line && canStartExpr(p.peek(1).Kind) {
			sign := "&&"
			prec, as, op = 3, assocLeft, OpAnd
			if t.Text == "or" {
				prec, op, sign = 2, OpOr, "||"
			}
			if prec >= min {
				p.lesson(foreign(t.Span, "%q is written %s", t.Text, sign).
					WithFix("write "+sign, diag.TextEdit{Span: t.Span, NewText: sign}), t.Span.Start, t.Span.End)
			}
		}
		if prec == 0 || prec < min {
			return left
		}
		p.advance()
		if n := p.cur(); t.Kind == Gt && n.Kind == Newline {
			p.report(diag.Errorf(CodeUnexpectedToken, t.Span, "a line that ends in \">\" does not continue on the next line").
				WithNote("put the right side on the same line, or the comparison in parentheses"))
			p.skipNewlines()
		}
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
			pipe := &Pipe{Loc: Loc{span}, Left: left, Right: right}
			p.pipes = append(p.pipes, pipe)
			left = pipe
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
			return p.postfix(p.negLiteral())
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

// negLiteral parses "-" and the number after it as one literal.
func (p *parser) negLiteral() Expr {
	start := p.advance().Span.Start
	lit := p.parsePrimary()
	switch l := lit.(type) {
	case *IntLit:
		l.Neg = true
		l.Range = p.spanFrom(start)
	case *FloatLit:
		l.Neg = true
		l.Range = p.spanFrom(start)
	}
	return lit
}

func (p *parser) parsePostfix() Expr {
	return p.postfix(p.parsePrimary())
}

// postfix applies calls and field accesses to x.
func (p *parser) postfix(x Expr) Expr {
	for {
		switch t := p.cur(); t.Kind {
		case LParen:
			x = p.parseCall(x)
		case LBracket:
			if t.Span.Start != p.prevEnd || !indexable(x) {
				return x
			}
			x = p.index(x, t)
		case LBrace:
			if y := p.braceProduct(x); y != nil {
				return y
			}
			return x
		case Lt:
			if end := p.argsEnd(p.pos); end > 0 && p.colonBefore() { // "f::<Int>()"
				from := p.prevEnd
				for p.pos < end {
					p.advance()
				}
				p.lesson(foreign(p.textRange(from, p.prevEnd), "a call has no type arguments: what it is used for decides, or a type before a name, Int x = %s()", p.textOf(x.Span())), from, p.prevEnd)
				continue
			}
			// Type arguments, and not a comparison: comparisons do not chain, so
			// "Name<...>(" means nothing else.
			if end := p.argsEnd(p.pos); !endsUpper(x) || end < 0 || p.kindAt(end) != LParen {
				return x
			}
			args := p.typeArgs()
			if p.kind() != LParen {
				return x
			}
			x = p.parseCall(x)
			if c, ok := x.(*Call); ok {
				c.TypeArgs = args
			}
		case Dot:
			p.advance()
			n := p.cur()
			if neg, text := negative(x); neg && n.Kind == LowerIdent {
				p.report(diag.Errorf(CodeUnexpectedToken, x.Span(), "%s before a dot can be read in two ways", p.textOf(x.Span())).
					WithNote("write (-%s).%s for the negative number, or -(%s.%s(...)) for the negative of the result", text, n.Text, text, n.Text).
					WithFix("write (-"+text+")", p.insert(x.Span().Start, "("), p.insert(x.Span().End, ")")))
			}
			if (n.Kind == Int || n.Kind == Float) && n.Span.Start == p.prevEnd {
				p.advance()
				p.errorf(CodeUnexpectedToken, n.Span, "a tuple's parts have no names; take it apart with a pattern: (first, second) = pair")
				return x
			}
			if n.Kind == Dot || n.Kind == Ellipsis {
				p.advance()
				p.got(Assign)
				if canStartExpr(p.kind()) {
					p.parseExpr()
				}
				p.lesson(foreign(t.Span, "Kelp has no ranges: Array.range(1, 4) has the numbers 1, 2 and 3"), x.Span().Start, p.prevEnd)
				return x
			}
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

// negative reports whether x is a number with a minus sign, and its text without
// the sign.
func negative(x Expr) (bool, string) {
	switch x := x.(type) {
	case *IntLit:
		return x.Neg, x.Text
	case *FloatLit:
		return x.Neg, x.Text
	}
	return false, ""
}

// indexable reports whether "[" directly after x reads an element in other
// languages.
func indexable(x Expr) bool {
	switch x.(type) {
	case *Ident, *Select, *Call, *Paren, *BadExpr:
		return true
	}
	return false
}

// braceProduct reports a product in braces, "User { id: "1" }", or a changed
// copy, "user { id = "2" }", after x; nil when the braces hold something else,
// such as the body of an "if".
func (p *parser) braceProduct(x Expr) Expr {
	open := p.cur()
	if p.inHead || !callable(x) || open.Span.Start.Line != p.prevEnd.Line || !p.isOldRecord() || p.peekSkipNL(1).Kind == RBrace {
		return nil
	}
	n := len(p.diags)
	r := p.oldRecord().Span()
	if len(p.diags) > n && p.diags[len(p.diags)-1].Span == open.Span {
		d := &p.diags[len(p.diags)-1]
		name := p.textOf(x.Span())
		if endsUpper(x) {
			d.Message = "a value is built in parentheses, with = after a field's name: " + name + "(id = \"1\")"
			if d.Fix != nil {
				d.Fix.Edits[0].Span.Start = x.Span().End
			}
		} else {
			d.Message = "a changed copy is built by the type's name: User(..." + name + ", id = \"2\")"
			d.Fix = nil
		}
	}
	return &BadExpr{Loc{p.textRange(x.Span().Start, r.End)}}
}

// endsUpper reports whether x is a name, or a selection, whose last part is
// upper-case.
func endsUpper(x Expr) bool {
	switch x := x.(type) {
	case *Ident:
		return x.Name.IsUpper()
	case *Select:
		return IsUpperName(x.Name)
	}
	return false
}

// argList parses the items of a call or of a product: "...value", "name =
// value" and "value", up to closer. It reports a "..." that does not come
// first; what the items mean is for the caller to check.
func (p *parser) argList(closer Kind) (spread Expr, dots Token, args []*Arg) {
	args = []*Arg{}
	p.commaList(closer, func(k Kind) bool {
		return k == Ellipsis || k == Underscore || k == Bar || k == Other || k == KwFn || canStartExpr(k)
	}, func() {
		t := p.cur()
		if t.Kind == Ellipsis {
			p.advance()
			if k := p.kind(); k == closer || k == Comma {
				p.errorf(CodeRest, t.Span, "when building, \"...\" is followed by the value that supplies the other fields: ...value")
				return
			}
			x := p.parseExpr()
			if spread != nil || len(args) > 0 {
				p.errorf(CodeRest, t.Span, "\"...value\" comes first, and only once")
				return
			}
			spread, dots = x, t
			return
		}
		a := &Arg{}
		if (t.Kind == LowerIdent || t.Kind == UpperIdent) && p.peek(1).Kind == Assign {
			p.advance()
			p.advance()
			a.Name = &Name{Loc: Loc{t.Span}, Text: t.Text}
		}
		a.Value = p.parseExpr()
		a.Range = p.spanFrom(t.Span.Start)
		args = append(args, a)
	})
	return spread, dots, args
}

// parseCall parses the arguments of a call of fn.
func (p *parser) parseCall(fn Expr) Expr {
	open := p.advance()
	spread, dots, args := p.argList(RParen)
	p.expectClose(RParen, open)
	c := &Call{Loc: Loc{p.spanFrom(fn.Span().Start)}, Fn: fn, Spread: spread, Args: args}
	var named *Arg
	for _, a := range args {
		if a.Name != nil {
			named = a
			break
		}
	}
	if named == nil && spread == nil {
		return c
	}
	if id, ok := fn.(*Ident); !ok || !id.Name.IsUpper() {
		if spread != nil {
			p.errorf(CodeNamedArgument, dots.Span, "\"...\" supplies the fields of a product; an ordinary function takes its arguments by position")
		} else {
			p.report(diag.Errorf(CodeNamedArgument, named.Name.Range, "an ordinary function has no named arguments; naming is for the fields of a product").
				WithNote("a record as the only argument has its own parentheses: f((%s = ...))", named.Name.Text))
		}
		for _, a := range args {
			a.Name = nil
		}
		c.Spread = nil
		return c
	}
	for _, a := range args {
		if a.Name == nil && a.BareName() == "" {
			d := diag.Errorf(CodeMixedFields, a.Range, "the fields of a product are all named or all unnamed; this one has no name")
			if named != nil {
				d = d.WithRelated(named.Range, "this field is named")
			}
			p.report(d)
			break
		}
	}
	return c
}

func (p *parser) parsePrimary() Expr {
	t := p.cur()
	switch t.Kind {
	case Int:
		p.advance()
		v, err := parseInt(t.Text)
		if errors.Is(err, strconv.ErrRange) {
			p.errorf(CodeBadNumber, t.Span, "integer literal %s does not fit in 64 bits", t.Text)
		}
		return &IntLit{Loc: Loc{t.Span}, Text: t.Text, Value: v}
	case Float:
		p.advance()
		v, err := strconv.ParseFloat(strings.ReplaceAll(t.Text, "_", ""), 64)
		if errors.Is(err, strconv.ErrRange) {
			p.errorf(CodeBadNumber, t.Span, "float literal %s is out of range", t.Text)
		}
		return &FloatLit{Loc: Loc{t.Span}, Text: t.Text, Value: v}
	case Char:
		p.advance()
		r, _ := utf8.DecodeRuneInString(decodeText(t.Text[1:len(t.Text)-1], nil))
		return &CharLit{Loc: Loc{t.Span}, Value: r}
	case String, StrHead:
		return p.parseString()
	case Underscore:
		p.advance()
		p.report(diag.Errorf(CodeBadName, t.Span, "\"_\" is not a value").
			WithNote("it is the wildcard of patterns; to leave an argument open write a lambda: (x) -> add(x, 1)"))
		return &BadExpr{Loc{t.Span}}
	case KwFn:
		p.advance()
		p.errorf(CodeUnexpectedToken, t.Span, "\"fn\" begins a function type; a lambda is written (x) -> x + 1")
		if p.kind() == LParen {
			if j := p.closeOf[p.pos]; j < 0 || p.toks[j+1].Kind != Arrow { // "fn(x) { ... }"
				p.skipConstruct()
				p.claims = append(p.claims, claim{t.Span.Start.Offset, p.prevEnd.Offset, len(p.diags) - 1})
				return &BadExpr{Loc{p.spanFrom(t.Span.Start)}}
			}
			return p.parseParenExpr()
		}
		return &BadExpr{Loc{t.Span}}
	case LowerIdent:
		if t.Text == "handle" {
			if n := p.peek(1); n.Span.Start.Line == t.Span.End.Line && canStartExpr(n.Kind) && n.Kind != LParen && n.Kind != LBrace && n.Kind != Minus && n.Kind != Bang {
				p.report(diag.Errorf(CodeOldSyntax, t.Span, "effects are handled with match: match action() { Users.find(id) -> ..., else value -> ... }").
					WithFix("replace with match", diag.TextEdit{Span: t.Span, NewText: "match"}))
				return p.parseMatch()
			}
		}
		if x := p.foreignExpr(t); x != nil {
			return x
		}
		p.advance()
		return &Ident{Loc: Loc{t.Span}, Name: &QualName{Loc: Loc{t.Span}, Name: t.Text, NameSpan: t.Span}}
	case Bar, Other:
		if x := p.strayExpr(t); x != nil {
			return x
		}
	case UpperIdent:
		if (t.Text == "True" || t.Text == "False") && !p.qualifiedNext() {
			p.advance()
			return &BoolLit{Loc: Loc{t.Span}, Value: t.Text == "True"}
		}
		q := p.qualName()
		return &Ident{Loc: Loc{q.Range}, Name: q}
	case LParen:
		return p.parseParenExpr()
	case LBracket:
		p.advance()
		elems := []Expr{}
		p.commaList(RBracket, func(k Kind) bool { return k == Ellipsis || k == Underscore || canStartExpr(k) }, func() {
			if e := p.cur(); e.Kind == Ellipsis {
				p.advance()
				p.errorf(CodeRest, e.Span, "\"...\" in brackets matches the rest of an array, in a pattern only; join arrays with ++")
			}
			elems = append(elems, p.parseExpr())
			if b := p.cur(); b.Kind == Bar || b.Kind == LowerIdent && b.Text == "for" {
				// "[x + 1 | x <- xs]", "[x + 1 for x in xs]"
				from := elems[len(elems)-1].Span().Start
				for p.kind() != EOF && p.kind() != RBracket {
					if g := p.groupEnd(p.pos); isOpener(p.kind()) && g > p.pos {
						p.pos = g
					}
					p.advance()
				}
				p.lesson(foreign(b.Span, "an array is computed from another with a function: xs.map((x) -> x + 1)").
					WithNote("xs.filter((x) -> x > 0) keeps some elements; flatMap goes through several arrays"), from, p.prevEnd)
			}
		})
		p.expectClose(RBracket, t)
		return &Array{Loc: Loc{p.spanFrom(t.Span.Start)}, Elems: elems}
	case LBrace:
		if x := p.dictionary(); x != nil {
			return x
		}
		if p.isOldRecord() {
			return p.oldRecord()
		}
		return p.parseBlock()
	case KwIf:
		return p.parseIf()
	case KwMatch:
		return p.parseMatch()
	case KwAbort:
		p.advance()
		v := p.parseExpr()
		return &Abort{Loc: Loc{p.spanFrom(t.Span.Start)}, Value: v}
	}
	if p.taken[t.Kind] {
		p.advance()
		return &BadExpr{Loc{t.Span}}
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

func parseInt(text string) (uint64, error) {
	text = strings.ReplaceAll(text, "_", "")
	if len(text) > 2 && text[0] == '0' && !isDigit(text[1]) {
		return strconv.ParseUint(text, 0, 64)
	}
	return strconv.ParseUint(text, 10, 64)
}

// parseString parses a string literal, with its interpolated expressions.
func (p *parser) parseString() Expr {
	first := p.cur()
	multi := strings.HasPrefix(first.Text, `"""`)
	quotes := 1
	if multi {
		quotes = 3
	}
	// content is the text of a piece without its delimiters, and its
	// position.
	content := func(t Token, open int) (string, int) {
		s := t.Text[open:]
		switch t.Kind {
		case StrHead, StrMid:
			s = strings.TrimSuffix(s, "${")
		default:
			s = strings.TrimSuffix(s, first.Text[:quotes])
		}
		return s, t.Span.Start.Offset + open
	}
	p.advance()
	s, off := content(first, quotes)
	texts, offs := []string{s}, []int{off}
	exprs := []Expr{}
	last := first
	for t := first; t.Kind != String && t.Kind != StrTail; {
		p.withSkip(true, func() {
			exprs = append(exprs, p.parseExpr())
			if k := p.cur(); k.Kind != StrMid && k.Kind != StrTail {
				p.errorf(CodeUnexpectedToken, k.Span, "expected \"}\" after the interpolated expression, found %s", describe(k))
				for k = p.cur(); k.Kind != EOF && (k.Kind != StrMid && k.Kind != StrTail); k = p.cur() {
					if g := p.closeOf[p.pos]; g > p.pos && p.toks[g].Kind != StrMid && p.toks[g].Kind != StrTail {
						p.pos = g
					} else if g := p.groupEnd(p.pos); g > p.pos {
						p.pos = g
					}
					p.advance()
				}
			}
		})
		t = p.cur()
		if t.Kind == EOF {
			break
		}
		p.advance()
		s, off = content(t, 1)
		texts, offs = append(texts, s), append(offs, off)
		last = t
	}
	loc := Loc{p.spanFrom(first.Span.Start)}
	if multi {
		p.stripIndent(texts, offs, first, last)
	}
	for i, s := range texts {
		texts[i] = decodeText(s, nil)
	}
	if len(exprs) == 0 {
		return &StringLit{Loc: loc, Value: texts[0], Multi: multi}
	}
	for len(texts) <= len(exprs) {
		texts = append(texts, "") // the string was cut off
	}
	return &InterpString{Loc: loc, Texts: texts, Exprs: exprs, Multi: multi}
}

// stripIndent removes the layout of a multi-line string from its texts: the
// line break after the opening quotes, the last line break with the
// indentation of the closing quotes, and that indentation from every line.
func (p *parser) stripIndent(texts []string, offs []int, first, last Token) {
	bad := func(s diag.Span, msg string) {
		p.report(diag.Errorf(CodeMultilineString, s, "%s", msg).
			WithNote("the text stands on the lines between the quotes, indented at least as far as the closing quotes; that indentation is not part of it"))
	}
	// The closing quotes, alone on their line.
	n := len(texts) - 1
	end := last.Span.End
	closing := p.textRange(end, end)
	if end.Col > 3 {
		closing.Start = diag.Pos{Offset: end.Offset - 3, Line: end.Line, Col: end.Col - 3}
	}
	nl := strings.IndexByte(texts[0], '\n')
	if nl < 0 || strings.Trim(texts[0][:nl], " \t\r") != "" {
		open := first.Span
		open.End = diag.Pos{Offset: open.Start.Offset + 3, Line: open.Start.Line, Col: open.Start.Col + 3}
		bad(open, "the text of a multi-line string begins on the line after its opening quotes")
		return
	}
	cut := strings.LastIndexByte(texts[n], '\n')
	if cut < 0 || strings.Trim(texts[n][cut+1:], " \t") != "" {
		bad(closing, "the closing quotes of a multi-line string stand on their own line")
		return
	}
	indent := texts[n][cut+1:]
	if n == 0 && cut == nl {
		texts[0] = ""
		return
	}
	texts[n] = strings.TrimSuffix(texts[n][:cut], "\r")
	texts[0] = texts[0][nl+1:]
	offs[0] += nl + 1
	for i, s := range texts {
		var b strings.Builder
		off := offs[i]
		for j, line := range strings.Split(s, "\n") {
			if j > 0 {
				b.WriteByte('\n')
			}
			size := len(line) + 1
			whole := i == n || j < strings.Count(s, "\n") // the line ends in this piece
			if whole {
				line = strings.TrimSuffix(line, "\r")
			}
			if j > 0 || i == 0 {
				rest, ok := strings.CutPrefix(line, indent)
				switch {
				case ok:
					line = rest
				case whole && strings.Trim(line, " \t") == "":
					line = ""
				default:
					at := p.posOf(first.Span.Start, off)
					bad(p.textRange(at, at), "this line is indented less than the closing quotes of its string")
				}
			}
			b.WriteString(line)
			off += size
		}
		texts[i] = b.String()
	}
}

// posOf returns the position of a file offset at or after a known position.
func (p *parser) posOf(from diag.Pos, offset int) diag.Pos {
	s := p.src[from.Offset:offset]
	pos := diag.Pos{Offset: offset, Line: from.Line + strings.Count(s, "\n"), Col: from.Col + len(s)}
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		pos.Col = len(s) - i
	}
	return pos
}

// parseParenExpr parses "(...)": a lambda when "->" follows, otherwise the
// unit value, grouping, a tuple or an anonymous record. In a guard, the
// "->" that ends it makes no lambda.
func (p *parser) parseParenExpr() Expr {
	open := p.cur()
	start := open.Span.Start
	if j := p.closeOf[p.pos]; j > 0 && p.kindAt(j+1) == Arrow && p.at(j+1) != p.arrow {
		return p.parseLambda()
	}
	p.advance()
	spread, _, args := p.argList(RParen)
	p.expectClose(RParen, open)
	loc := Loc{p.spanFrom(start)}
	record := spread != nil
	for _, a := range args {
		record = record || a.Name != nil
	}
	if record {
		r := &RecordLit{Loc: loc, Spread: spread, Fields: []*FieldInit{}}
		for _, a := range args {
			f := &FieldInit{Loc: a.Loc, Name: a.Name, Value: a.Value}
			if a.Name == nil {
				d := diag.Errorf(CodeMixedFields, a.Range, "the fields of an anonymous record all have their names written: name = value")
				f.Name = &Name{Loc: Loc{p.textRange(a.Range.Start, a.Range.Start)}}
				if n := a.BareName(); n != "" {
					f.Name.Text = n
					d = d.WithNote("a bare name stands for a field only after a type's name").
						WithFix("write the name", p.insert(a.Range.Start, n+" = "))
				}
				p.report(d)
			}
			r.Fields = append(r.Fields, f)
		}
		return r
	}
	switch len(args) {
	case 0:
		return &UnitLit{loc}
	case 1:
		return &Paren{Loc: loc, Inner: args[0].Value}
	}
	t := &Tuple{Loc: loc}
	for _, a := range args {
		t.Elems = append(t.Elems, a.Value)
	}
	return t
}

func (p *parser) parseLambda() Expr {
	open := p.advance()
	l := &Lambda{Params: []*LambdaParam{}}
	p.commaList(RParen, canStartParam, func() { l.Params = append(l.Params, p.lambdaParam()) })
	p.expectClose(RParen, open)
	for _, q := range l.Params {
		if (q.Type == nil) != (l.Params[0].Type == nil) {
			p.mixedParams(l.Params, q)
			break
		}
	}
	p.expect(Arrow)
	old := p.bodyEnd
	if p.kind() == LBrace {
		p.bodyEnd = p.closeOf[p.pos]
	}
	l.Body = p.bodyExpr("a lambda")
	p.bodyEnd = old
	l.Range = p.spanFrom(open.Span.Start)
	return l
}

// mixedParams reports a lambda some of whose parameters have a type.
func (p *parser) mixedParams(ps []*LambdaParam, at *LambdaParam) {
	d := diag.Errorf(CodeMixedFields, at.Range, "the parameters of a lambda are all typed or all untyped")
	var bare, typed []string
	for _, q := range ps {
		text := p.textOf(q.Range)
		if q.Type == nil {
			bare = append(bare, text)
			typed = append(typed, "Type "+text)
			continue
		}
		typed = append(typed, text)
		bare = append(bare, strings.TrimSpace(strings.TrimPrefix(text, p.textOf(q.Type.Span()))))
	}
	p.report(d.WithNote("write the types of all, (%s) -> ..., or of none, (%s) -> ...", strings.Join(typed, ", "), strings.Join(bare, ", ")).
		WithNote("they are needed where the lambda gets a name first, and not where it is given to a function whose type tells them"))
}

func canStartParam(k Kind) bool { return canStartPattern(k) || k == KwFn }

// typedPart is a name with a type inside a parameter that is taken apart.
type typedPart struct {
	t    Type
	name *Name
}

// typedParts reports the types inside the parameter x, as in
// ((Int cents, Int count)) -> ....
func (p *parser) typedParts(x Pattern, parts []typedPart) {
	if len(parts) == 0 {
		return
	}
	var edits []diag.TextEdit
	var ts, names []string
	for _, a := range parts {
		edits = append(edits, diag.TextEdit{Span: p.textRange(a.t.Span().Start, a.name.Range.Start)})
		ts, names = append(ts, p.textOf(a.t.Span())), append(names, a.name.Text)
	}
	d := diag.Errorf(CodePatternForm, x.Span(), "the parts of a parameter that is taken apart have no types of their own")
	for {
		in, ok := x.(*ParenPat)
		if !ok {
			break
		}
		x = in.Inner
	}
	if tp, ok := x.(*TuplePat); ok && len(tp.Elems) == len(parts) {
		d = d.WithNote("where the types have to be stated, name the whole and take it apart inside: ((%s) both) -> { (%s) = both ... }", strings.Join(ts, ", "), strings.Join(names, ", "))
	}
	p.report(d.WithFix("leave the types out", edits...))
}

func (p *parser) lambdaParam() *LambdaParam {
	start := p.cur().Span.Start
	q := &LambdaParam{}
	if i := p.typeEnd(p.pos); i > 0 {
		if n := p.toks[p.at(i)]; n.Kind == LowerIdent || n.Kind == Underscore {
			q.Type = p.parseType()
		}
	}
	if q.Type != nil {
		q.Pattern = p.boundName()
	} else {
		var typed []typedPart
		old := p.typed
		p.typed = &typed
		q.Pattern = p.parsePattern()
		p.typed = old
		p.typedParts(q.Pattern, typed)
		p.onlyInArms(q.Pattern)
	}
	q.Range = p.spanFrom(start)
	return q
}

// boundName parses the name after a type in a typed binding or lambda
// parameter: a variable or "_".
func (p *parser) boundName() Pattern {
	switch n := p.cur(); n.Kind {
	case LowerIdent:
		p.advance()
		return &VarPat{Loc: Loc{n.Span}, Name: n.Text}
	case Underscore:
		p.advance()
		return &WildcardPat{Loc{n.Span}}
	}
	p.errExpected("a name after the type")
	return &BadPattern{Loc{p.emptyPrev()}}
}

// isOldRecord reports whether the "{" at the current token opens a record
// literal of an earlier syntax: "{}", "{ ...", "{ name,", "{ name = e," or
// "{ name = e }" on one line.
func (p *parser) isOldRecord() bool {
	t1, t2 := p.peekSkipNL(1), p.peekSkipNL(2)
	switch {
	case t1.Kind == RBrace, t1.Kind == Ellipsis:
		return true
	case t1.Kind != LowerIdent && t1.Kind != UpperIdent:
		return false
	case t2.Kind == Comma || p.colonAt(t1, t2):
		return true
	case t2.Kind != Assign:
		return false
	}
	end := p.closeOf[p.pos]
	for i := p.pos + 1; i < end; i++ {
		switch k := p.toks[i].Kind; {
		case k == Comma:
			return true
		case k == Newline:
			return false
		case isOpener(k):
			if i = p.groupEnd(i); i < 0 {
				return false
			}
		}
	}
	return end >= 0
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

// oldRecord reports and parses a record literal in braces.
func (p *parser) oldRecord() Expr {
	open := p.advance()
	j := p.closeOf[p.pos-1]
	nd := len(p.diags)
	r := &RecordLit{Fields: []*FieldInit{}}
	edits := []diag.TextEdit{{Span: open.Span, NewText: "("}}
	var colons []diag.Span // what stands between a name and its value
	p.withSkip(true, func() {
		p.commaList(RBrace, func(k Kind) bool { return k == LowerIdent || k == UpperIdent || k == Ellipsis }, func() {
			t := p.advance()
			if t.Kind == Ellipsis {
				r.Spread = p.parseExpr()
				return
			}
			f := &FieldInit{Name: &Name{Loc: Loc{t.Span}, Text: t.Text}}
			if eq := p.kind() == Assign; eq || p.colonBefore() {
				if eq {
					p.advance()
				} else {
					colons = append(colons, p.textRange(p.prevEnd, p.cur().Span.Start))
					edits = append(edits, diag.TextEdit{Span: colons[len(colons)-1], NewText: " = "})
				}
				f.Value = p.parseExpr()
			} else {
				f.Value = &Ident{Loc: Loc{t.Span}, Name: &QualName{Loc: Loc{t.Span}, Name: t.Text, NameSpan: t.Span}}
				edits = append(edits, p.insert(t.Span.End, " = "+t.Text))
			}
			f.Range = p.spanFrom(t.Span.Start)
			r.Fields = append(r.Fields, f)
		})
		p.expectClose(RBrace, open)
	})
	r.Range = p.spanFrom(open.Span.Start)
	if len(r.Fields) == 0 && r.Spread == nil {
		if len(p.diags) == nd {
			p.report(diag.Errorf(CodeEmptyBlock, r.Range, "a block needs at least one expression").
				WithNote("a block that does nothing is { () }"))
		}
		return &BadExpr{Loc{r.Range}}
	}
	d := diag.Errorf(CodeOldSyntax, open.Span, "braces hold code; a record is written in parentheses: (id = \"1\"), or User(id = \"1\") for a declared type")
	if r.Spread != nil {
		d = diag.Errorf(CodeOldSyntax, open.Span, "braces hold code; a changed copy is written User(...user, name = \"Anna\"), or (...user, name = \"Anna\") for an anonymous record")
	}
	if j >= 0 && len(p.diags) == nd {
		d = d.WithFix("use parentheses", append(edits, diag.TextEdit{Span: p.toks[j].Span, NewText: ")"})...)
	}
	n := len(p.diags)
	p.report(d)
	if len(p.diags) > n {
		for _, c := range colons {
			p.claims = append(p.claims, claim{c.Start.Offset, c.End.Offset, n})
		}
	}
	return r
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
	return p.finishBlock(open)
}

// finishBlock parses the steps of a block and its closing brace.
func (p *parser) finishBlock(open Token) *Block {
	b := &Block{}
	var steps []Stmt
	defer func(old bool, depth int) { p.inHead, p.depth = old, depth }(p.inHead, p.depth)
	p.inHead = false
	p.withSkip(false, func() {
		for {
			p.skipNewlines()
			t := p.cur()
			if t.Kind == RBrace || t.Kind == EOF || isCloserKind(t.Kind) && p.openOf[p.pos] >= 0 || p.atNewDecl() {
				break
			}
			start := p.pos
			nd := len(p.diags)
			st := p.parseStep()
			if st != nil {
				steps = append(steps, st)
			}
			if len(p.diags) > nd {
				p.syncTo(Newline, RBrace)
			}
			p.afterStep(nd, st)
			if p.pos == start {
				p.advance()
			}
		}
		p.expectClose(RBrace, open)
	})
	b.Range = p.spanFrom(open.Span.Start)
	if len(steps) == 0 {
		p.report(diag.Errorf(CodeEmptyBlock, b.Range, "a block needs at least one expression").
			WithNote("a block that does nothing is { () }"))
		b.Stmts = []Stmt{}
		b.Result = &BadExpr{Loc{diag.Span{File: p.file, Start: b.Range.End, End: b.Range.End}}}
		return b
	}
	p.endBlock(b, p.nestWith(steps))
	return b
}

// nestWith gives every step "with" the steps below it: they become the body of
// its lambda, and its call the result of the steps up to there.
func (p *parser) nestWith(steps []Stmt) []Stmt {
	end := steps[len(steps)-1].Span().End
	for i := len(steps) - 1; i >= 0; i-- {
		w, ok := steps[i].(*withStmt)
		if !ok {
			continue
		}
		rest := &Block{Stmts: []Stmt{}}
		if below := steps[i+1:]; len(below) > 0 {
			rest.Range = diag.Span{File: p.file, Start: below[0].Span().Start, End: end}
			p.endBlock(rest, below)
		} else {
			if !w.bad {
				p.report(diag.Errorf(CodeWith, w.Range, "nothing follows this \"with\", which gives the rest of the block to the function").
					WithNote("write the steps below it, or call the function with the action in parentheses"))
			}
			rest.Range = diag.Span{File: p.file, Start: end, End: end}
			rest.Result = &BadExpr{Loc{rest.Range}}
		}
		w.lambda.Body = rest
		steps = append(steps[:i:i], &ExprStmt{Loc: w.Loc, X: w.call})
	}
	return steps
}

// endBlock splits the steps of a block into those before its result and that.
func (p *parser) endBlock(b *Block, steps []Stmt) {
	last := steps[len(steps)-1]
	if es, ok := last.(*ExprStmt); ok {
		b.Stmts = steps[:len(steps)-1]
		b.Result = es.X
	} else if Discards(last) {
		b.Stmts = steps
	} else {
		p.report(diag.Errorf(CodeBlockEndsWithLet, last.Span(), "a block must end with an expression, its value").
			WithNote("add the block's result on a new line after this binding, or write `_ = ...` to discard the value"))
		b.Stmts = steps
		b.Result = &BadExpr{Loc{diag.Span{File: p.file, Start: last.Span().End, End: last.Span().End}}}
	}
	if b.Stmts == nil {
		b.Stmts = []Stmt{}
	}
}

// afterStep checks that the step st ends at a newline or the closing brace.
func (p *parser) afterStep(nd int, st Stmt) {
	var last Expr
	switch st := st.(type) {
	case *ExprStmt:
		last = st.X
	case *BindStmt:
		last = st.Value
	case *withStmt:
		if p.afterWith(st) {
			return
		}
	}
	switch t := p.cur(); t.Kind {
	case Newline, RBrace, EOF:
	case StrMid, StrTail: // reported as the unclosed "{" of the block
	default:
		if !p.atNewDecl() {
			if len(p.diags) == nd && !p.afterStepWord(last) && !p.stray(t) {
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
	i := p.pos
	if t := p.cur(); t.Kind == LowerIdent && t.Text == "with" && p.peek(1).Kind == UpperIdent {
		i++ // "with Map<String, Int> x = ..."
	}
	if j := p.typeEnd(i); j > 0 {
		i = j // the commas of "Map<String, Int> x = ..." end nothing
	}
	for ; i < len(p.toks); i++ {
		switch k := p.toks[i].Kind; {
		case k == Assign:
			return i
		case k == EOF || k == Newline || k == Comma || isCloserKind(k):
			return -1
		case isOpener(k):
			if i = p.groupEnd(i); i < 0 {
				return -1
			}
		}
	}
	return -1
}

// parseStep parses a binding or an expression step. A step is a binding
// exactly when it has "=" at bracket depth 0; its left side is "Type name"
// when it is longer than one token, ends with a lower-case name or "_" and
// that name does not follow "as", and an irrefutable pattern otherwise.
func (p *parser) parseStep() Stmt {
	t := p.cur()
	start := t.Span.Start
	if p.severalNames() {
		return &ExprStmt{Loc: Loc{p.spanFrom(start)}, X: &BadExpr{Loc{p.spanFrom(start)}}}
	}
	eq := p.stepAssign()
	if p.atWith(eq) {
		return p.parseWith(eq)
	}
	if eq < 0 {
		if t.Kind == LowerIdent && t.Text == "assert" {
			if n := p.peek(1); n.Kind != LParen && canStartExpr(n.Kind) && n.Span.Start.Line == t.Span.End.Line {
				return p.oldAssert()
			}
		}
		if lt, minus := p.peek(1), p.peek(2); t.Kind == LowerIdent && lt.Kind == Lt && minus.Kind == Minus &&
			lt.Span.End == minus.Span.Start && p.peek(3).Span.Start.Offset > minus.Span.End.Offset {
			p.advance()
			p.advance()
			p.advance()
			s := p.textRange(lt.Span.Start, minus.Span.End)
			p.lesson(foreign(s, "a binding is written with =, whatever effects the value has: %s = ...", t.Text).
				WithFix("write =", diag.TextEdit{Span: s, NewText: "="}), s.Start, s.End)
			x := p.parseExpr()
			return &BindStmt{Loc: Loc{p.spanFrom(start)}, Pattern: &VarPat{Loc: Loc{t.Span}, Name: t.Text}, Value: x}
		}
		x := p.parseExpr()
		return &ExprStmt{Loc: Loc{x.Span()}, X: x}
	}
	if t.Kind == LowerIdent && eq > p.pos+1 && p.foreignBinding(t, eq) {
		b := &BindStmt{Pattern: &BadPattern{Loc{p.emptyPrev()}}}
		p.advance() // =
		b.Value = p.parseExpr()
		b.Range = p.spanFrom(b.Pattern.Span().Start)
		return b
	}
	if t.Kind == LowerIdent && t.Text == "let" && eq > p.pos+1 && p.letIn(eq) {
		return &ExprStmt{Loc: Loc{p.spanFrom(start)}, X: &BadExpr{Loc{p.spanFrom(start)}}}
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
	} else {
		b.Type, b.Pattern = p.leftSide(eq)
	}
	if _, ok := p.expect(Assign); ok {
		b.Value = p.parseExpr()
	} else {
		b.Value = &BadExpr{Loc{p.emptyPrev()}}
	}
	b.Range = p.spanFrom(start)
	return b
}

// leftSide parses what stands before the "=" at index eq: a type and a name, or
// a pattern.
func (p *parser) leftSide(eq int) (Type, Pattern) {
	last := p.toks[eq-1].Kind
	if eq-1 == p.pos || last != LowerIdent && last != Underscore || p.toks[eq-2].Kind == KwAs {
		x := p.parsePattern()
		p.onlyInArms(x)
		return nil, x
	}
	if p.toks[eq-2].Kind == Dot {
		p.errorf(CodeUnexpectedToken, p.textRange(p.cur().Span.Start, p.toks[eq-1].Span.End), "there is no assignment; build a changed copy: User(...user, name = \"Anna\")")
		p.pos, p.prevEnd = eq, p.toks[eq-1].Span.End
		return nil, &BadPattern{Loc{p.emptyPrev()}}
	}
	t := p.parseType()
	return t, p.boundName()
}

// oldAssert recovers "assert e" as the call "Test.assert(e)".
func (p *parser) oldAssert() Stmt {
	t := p.advance()
	x := p.parseExpr()
	xs := x.Span()
	p.report(diag.Errorf(CodeOldSyntax, t.Span, "assert is an operation of the Test effect: Test.assert(condition)").
		WithFix("call the operation",
			diag.TextEdit{Span: diag.Span{File: p.file, Start: t.Span.Start, End: xs.Start}, NewText: "Test.assert("},
			diag.TextEdit{Span: diag.Span{File: p.file, Start: xs.End, End: xs.End}, NewText: ")"}))
	fn := &Ident{Loc: Loc{t.Span}, Name: &QualName{Loc: Loc{t.Span}, Qualifier: "Test", QualSpan: t.Span, Name: t.Text, NameSpan: t.Span}}
	call := &Call{Loc: Loc{p.spanFrom(t.Span.Start)}, Fn: fn, Args: []*Arg{{Loc: Loc{xs}, Value: x}}}
	return &ExprStmt{Loc: call.Loc, X: call}
}

func (p *parser) parseIf() Expr {
	kw := p.advance()
	n := &If{Cond: p.headExpr()}
	if t := p.cur(); t.Kind == LowerIdent && t.Text == "then" {
		return p.ifThen(kw, t)
	}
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
		} else if b := p.cur(); b.Kind != LBrace && canStartExpr(b.Kind) {
			x := p.parseExpr()
			p.lesson(foreign(b.Span, "the branches of an if are blocks: if condition { a } else { b }").
				WithFix("use braces", p.insert(b.Span.Start, "{ "), p.insert(x.Span().End, " }")), b.Span.Start, b.Span.End)
			n.Else = &BadExpr{Loc{x.Span()}}
		} else {
			n.Else = p.parseBlock()
		}
	}
	n.Range = p.spanFrom(kw.Span.Start)
	return n
}

func canStartArm(k Kind) bool { return k == KwElse || k == KwFn || canStartPattern(k) }

func (p *parser) parseMatch() Expr {
	kw := p.advance()
	m := &Match{Scrutinee: p.headExpr(), Arms: []Arm{}}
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
		return p.bodyExpr("an arm")
	}
	return &BadExpr{Loc{p.emptyPrev()}}
}

// bodyExpr parses what stands after the "->" of a lambda or an arm, which is an
// expression, and answers a step there: () -> _ = f().
func (p *parser) bodyExpr(of string) Expr {
	t := p.cur()
	if t.Kind != LowerIdent && t.Kind != Underscore || p.peek(1).Kind != Assign {
		return p.parseExpr()
	}
	p.advance()
	p.advance()
	value := p.cur().Span.Start
	nd := len(p.diags)
	x := p.parseExpr()
	if len(p.diags) > nd {
		return x
	}
	step := p.spanFrom(t.Span.Start)
	d := diag.Errorf(CodeUnexpectedToken, p.textRange(t.Span.Start, value), "`%s =` is a step of a block, and %s has an expression after its ->", t.Text, of)
	if t.Kind == Underscore {
		d = d.WithNote("a block in braces is an expression, and this one gives nothing: { _ = f() }").
			WithFix("write the braces", p.insert(step.Start, "{ "), p.insert(step.End, " }"))
	} else {
		d = d.WithNote("several steps go into braces, { %s = f() ... }, and the last one is the value; a value alone needs no name", t.Text).
			WithNote("a name is bound once and never changed: nothing outside sees this %s", t.Text)
	}
	p.report(d)
	return x
}

// noGuard reports and skips a guard on an arm that cannot have one.
func (p *parser) noGuard(what string) {
	if t := p.cur(); t.Kind == KwIf {
		p.parseGuard()
		p.errorf(CodeGuard, p.spanFrom(t.Span.Start), "%s has no guard; only pattern arms do", what)
	}
}

// parseGuard parses "if condition". The first "->" at bracket depth 0 ends
// the guard, so "if (a) -> b" is the guard (a) and not a lambda.
func (p *parser) parseGuard() Expr {
	p.advance()
	old := p.arrow
	p.arrow = 0
	for i := p.at(p.pos); i < len(p.toks) && p.arrow == 0; i++ {
		switch k := p.toks[i].Kind; {
		case k == Arrow:
			p.arrow = i
		case k == EOF || isCloserKind(k):
			p.arrow = -1
		case isOpener(k):
			if i = p.groupEnd(i); i < 0 {
				p.arrow = -1
			}
		}
		if i < 0 {
			break
		}
	}
	x := p.parseExpr()
	p.arrow = old
	return x
}

func (p *parser) parseArm() Arm {
	t := p.cur()
	start := t.Span.Start
	if t.Kind == KwElse {
		p.advance()
		e := &ElseArm{}
		switch n := p.cur(); n.Kind {
		case LowerIdent:
			p.advance()
			e.Name = &Name{Loc: Loc{n.Span}, Text: n.Text}
		case Underscore:
			p.advance()
			p.report(diag.Errorf(CodeBadName, n.Span, "\"_\" is not a name; the catch-all arm is else -> ...").
				WithFix("remove it", diag.TextEdit{Span: p.textRange(t.Span.End, n.Span.End)}))
		}
		p.noGuard("an else arm")
		e.Body = p.armBody()
		e.Range = p.spanFrom(start)
		return e
	}
	if n := p.peek(1); t.Kind == LowerIdent && t.Text == "case" && n.Kind != LParen && canStartPattern(n.Kind) {
		p.advance()
		p.lesson(foreign(t.Span, "an arm has no \"case\": pattern -> value").
			WithFix("remove case", p.replace(t.Span.Start, n.Span.Start, "")), t.Span.Start, t.Span.End)
		return p.parseArm()
	}
	if t.Kind == LowerIdent && p.peek(1).Kind == LParen {
		return p.oldArm()
	}
	if n := p.opArmName(); n > 0 {
		return p.parseOpArm(n)
	}
	a := &PatternArm{Pattern: p.armPattern()}
	if _, ok := bareArm(a.Pattern); ok && p.kind() == KwIf {
		p.report(diag.Errorf(CodeBareArm, a.Pattern.Span(), "a guard belongs to a pattern, and a bare name is not one").
			WithNote("write the catch-all arm with the condition inside: else n -> if ... { ... } else { ... }"))
	} else if ok {
		name, _ := bareArm(a.Pattern)
		fix := "else"
		e := &ElseArm{}
		if name != nil && (name.Text == "default" || name.Text == "otherwise") {
			name = nil
		}
		if name != nil {
			fix = "else " + name.Text
			e.Name = name
		}
		d := diag.Errorf(CodeBareArm, a.Pattern.Span(), "a catch-all arm is written with else: \"%s -> ...\"", fix)
		if p.kind() == Arrow {
			d = d.WithFix("use else", diag.TextEdit{Span: a.Pattern.Span(), NewText: fix})
		}
		p.report(d)
		e.Body = p.armBody()
		e.Range = p.spanFrom(start)
		return e
	}
	if p.kind() == KwIf {
		a.Guard = p.parseGuard()
	}
	a.Body = p.armBody()
	a.Range = p.spanFrom(start)
	return a
}

// bareArm reports whether an arm's whole pattern is a variable or "_",
// possibly in parentheses or with "as", and the name it binds if any.
func bareArm(x Pattern) (*Name, bool) {
	switch x := x.(type) {
	case *VarPat:
		return &Name{Loc: x.Loc, Text: x.Name}, true
	case *WildcardPat:
		return nil, true
	case *ParenPat:
		return bareArm(x.Inner)
	case *AsPat:
		_, ok := bareArm(x.Pattern)
		return x.Name, ok
	}
	return nil, false
}

// opArmName returns the number of components of the operation name at the
// current token, "Effect.op" (2) or "Module.Effect.op" (3), or 0.
func (p *parser) opArmName() int {
	if p.kind() != UpperIdent || p.peek(1).Kind != Dot {
		return 0
	}
	switch p.peek(2).Kind {
	case LowerIdent:
		return 2
	case UpperIdent:
		if p.peek(3).Kind == Dot && p.peek(4).Kind == LowerIdent {
			return 3
		}
	}
	return 0
}

func (p *parser) parseOpArm(parts int) Arm {
	t := p.advance()
	a := &OpArm{Effect: &QualName{Loc: Loc{t.Span}, Name: t.Text, NameSpan: t.Span}}
	p.advance() // .
	if parts == 3 {
		n := p.advance()
		a.Effect = &QualName{Loc: Loc{p.spanFrom(t.Span.Start)}, Qualifier: t.Text, QualSpan: t.Span, Name: n.Text, NameSpan: n.Span}
		p.advance() // .
	}
	op := p.advance()
	a.Op = &Name{Loc: Loc{op.Span}, Text: op.Text}
	a.Params = []Pattern{}
	if open := p.cur(); open.Kind == LParen {
		a.Params = p.patternList()
	} else {
		p.errExpected("\"(\": an operation arm always has parentheses")
	}
	p.noGuard("an operation arm")
	a.Body = p.armBody()
	a.Range = p.spanFrom(t.Span.Start)
	return a
}

// oldArm parses "op(x) -> e", an operation arm without its effect, and the
// result arm "return(x) -> e" of an earlier syntax.
func (p *parser) oldArm() Arm {
	t := p.advance()
	params := p.patternList()
	span := p.spanFrom(t.Span.Start)
	e := &ElseArm{}
	if t.Text == "return" {
		d := diag.Errorf(CodeOldSyntax, span, "the arm receiving the final result is written else value -> ...")
		if len(params) == 1 {
			if v, ok := params[0].(*VarPat); ok {
				e.Name = &Name{Loc: v.Loc, Text: v.Name}
				d = d.WithFix("use else", diag.TextEdit{Span: span, NewText: "else " + v.Name})
			}
		}
		p.report(d)
		e.Body = p.armBody()
		e.Range = p.spanFrom(t.Span.Start)
		return e
	}
	p.errorf(CodeOldSyntax, t.Span, "an operation arm names its effect, as the operation is called: Effect.%s(...)", t.Text)
	p.noGuard("an operation arm")
	a := &PatternArm{Pattern: &BadPattern{Loc{span}}}
	a.Body = p.armBody()
	a.Range = p.spanFrom(t.Span.Start)
	return a
}

// ---------------------------------------------------------------------------
// Patterns

func canStartPattern(k Kind) bool {
	switch k {
	case LowerIdent, UpperIdent, Underscore, Int, Float, Char, String, StrHead, Minus, LParen, LBracket, LBrace:
		return true
	}
	return false
}

func canStartField(k Kind) bool { return canStartPattern(k) || k == Ellipsis || k == KwFn }

// patternList parses "(p, ...)".
func (p *parser) patternList() []Pattern {
	open := p.advance()
	ps := []Pattern{}
	p.commaList(RParen, canStartPattern, func() { ps = append(ps, p.parsePattern()) })
	p.expectClose(RParen, open)
	return ps
}

// armPattern parses the whole pattern of an arm: a type test "Type name" or
// a pattern.
func (p *parser) armPattern() Pattern {
	if t := p.typeTest(); t != nil {
		if n := p.cur(); n.Kind == Bar || n.Kind == KwAs {
			p.errorf(CodePatternForm, t.Range, "a type test is a whole arm; it has no alternatives and no \"as\"")
			p.syncTo(Arrow, KwIf, Comma)
		}
		return t
	}
	return p.parsePattern()
}

// typeTest parses "Type name" or "Type _" when the tokens have that shape. No other
// pattern has a lower-case name or "_" after something shaped like a type.
func (p *parser) typeTest() *TypePat {
	t := p.cur()
	if t.Kind != UpperIdent && t.Kind != LParen && t.Kind != KwFn {
		return nil
	}
	i := p.typeEnd(p.pos)
	if i < 0 || p.kindAt(i) != LowerIdent && p.kindAt(i) != Underscore {
		return nil
	}
	tp := &TypePat{Type: p.parseType()}
	n := p.cur()
	switch n.Kind {
	case LowerIdent:
		p.advance()
		tp.Name = &Name{Loc: Loc{n.Span}, Text: n.Text}
	case Underscore:
		p.advance()
	default:
		p.errExpected("a name after the type")
		tp.Name = &Name{Loc: Loc{p.emptyPrev()}}
	}
	tp.Range = p.spanFrom(t.Span.Start)
	return tp
}

// parsePattern parses "p", "p as name" or "p | q | ...".
func (p *parser) parsePattern() Pattern {
	if !p.enter() {
		p.leave()
		return &BadPattern{Loc{p.emptyPrev()}}
	}
	defer p.leave()
	start := p.cur().Span.Start
	x := p.asPattern()
	if p.kind() != Bar {
		return x
	}
	alts := []Pattern{x}
	for p.got(Bar) {
		alts = append(alts, p.asPattern())
	}
	for _, a := range alts {
		if as, ok := a.(*AsPat); ok {
			p.errorf(CodePatternForm, as.Range, "\"as\" beside \"|\" needs parentheses: (A | B) as name")
			break
		}
	}
	return &OrPat{Loc: Loc{p.spanFrom(start)}, Alts: alts}
}

func (p *parser) asPattern() Pattern {
	start := p.cur().Span.Start
	x := p.consPattern(p.primaryPattern())
	for p.kind() == KwAs {
		as := p.advance()
		n := p.cur()
		if n.Kind != LowerIdent {
			p.nameExpected("the name for the whole value after \"as\"")
			return x
		}
		p.advance()
		if _, twice := x.(*AsPat); twice {
			p.errorf(CodePatternForm, p.spanFrom(as.Span.Start), "a pattern has at most one \"as\"")
			continue
		}
		x = &AsPat{Loc: Loc{p.spanFrom(start)}, Pattern: x, Name: &Name{Loc: Loc{n.Span}, Text: n.Text}}
	}
	return x
}

// onlyInArms reports alternatives in a pattern outside a match.
func (p *parser) onlyInArms(x Pattern) {
	switch x := x.(type) {
	case *OrPat:
		p.errorf(CodePatternForm, x.Range, "alternatives (\"|\") are allowed in match arms only")
	case *AsPat:
		p.onlyInArms(x.Pattern)
	case *ParenPat:
		p.onlyInArms(x.Inner)
	case *TuplePat:
		for _, e := range x.Elems {
			p.onlyInArms(e)
		}
	case *ArrayPat:
		for _, e := range x.Elems {
			p.onlyInArms(e)
		}
	case *VariantPat:
		for _, f := range x.Args {
			p.onlyInArms(f.Pattern)
		}
	case *RecordPat:
		for _, f := range x.Fields {
			p.onlyInArms(f.Pattern)
		}
	}
}

func (p *parser) primaryPattern() Pattern {
	t := p.cur()
	if tt := p.typeTest(); tt != nil {
		if p.typed != nil && tt.Name != nil {
			*p.typed = append(*p.typed, typedPart{tt.Type, tt.Name})
			return &VarPat{Loc: tt.Name.Loc, Name: tt.Name.Text}
		}
		p.errorf(CodePatternForm, tt.Range, "a type test (Type name) is a whole match arm, not part of another pattern")
		return &BadPattern{Loc{tt.Range}}
	}
	switch t.Kind {
	case LowerIdent:
		p.advance()
		return &VarPat{Loc: Loc{t.Span}, Name: t.Text}
	case Underscore:
		p.advance()
		return &WildcardPat{Loc{t.Span}}
	case Int, Float, Char, String:
		return litPat(p.parsePrimary())
	case StrHead:
		p.parsePrimary()
		span := p.spanFrom(t.Span.Start)
		p.errorf(CodeInterpolation, span, "a string in a pattern has no interpolation")
		return &BadPattern{Loc{span}}
	case Minus:
		if k := p.peek(1).Kind; k != Int && k != Float {
			p.advance()
			return &BadPattern{Loc{p.badHere("a number after \"-\" in a pattern")}}
		}
		return litPat(p.negLiteral())
	case UpperIdent:
		if (t.Text == "True" || t.Text == "False") && !p.qualifiedNext() {
			return litPat(p.parsePrimary())
		}
		return p.variantPattern()
	case LParen:
		return p.parenPattern()
	case LBracket:
		return p.arrayPattern()
	case LBrace:
		return p.oldRecordPattern()
	}
	return &BadPattern{Loc{p.badHere("a pattern")}}
}

func litPat(lit Expr) Pattern { return &LitPat{Loc: Loc{lit.Span()}, Lit: lit} }

func (p *parser) variantPattern() Pattern {
	start := p.cur().Span.Start
	q := p.qualName()
	if !q.IsUpper() {
		p.errorf(CodeUnexpectedToken, q.NameSpan, "expected a variant name, found %q", q.Name)
	}
	c := &VariantPat{Variant: q}
	if open := p.cur(); open.Kind == LParen {
		nd := len(p.diags)
		c.Args, c.Rest = p.fieldPatterns()
		span := p.spanFrom(open.Span.Start)
		if len(c.Args) == 0 && c.Rest == nil {
			c.Args = nil
			if len(p.diags) == nd {
				p.report(diag.Errorf(CodeEmptyParens, span, "without fields it is written without parentheses: %s; to skip its fields write %s(...)", q, q).
					WithFix("remove the parentheses", diag.TextEdit{Span: span}))
			}
		}
		var named *FieldPat
		for _, f := range c.Args {
			if f.Name != nil && named == nil {
				named = f
			}
		}
		for _, f := range c.Args {
			if named != nil && f.Name == nil && f.BareName() == "" {
				p.report(diag.Errorf(CodeMixedFields, f.Range, "the fields of a product are all named or all unnamed; this one has no name").
					WithRelated(named.Range, "this field is named"))
				break
			}
		}
	}
	c.Range = p.spanFrom(start)
	return c
}

// fieldPatterns parses "(p, name = q, ...)".
func (p *parser) fieldPatterns() ([]*FieldPat, *Rest) {
	open := p.advance()
	fields := []*FieldPat{}
	var rest *Rest
	p.commaList(RParen, canStartField, func() {
		t := p.cur()
		if rest != nil {
			p.errorf(CodeRest, rest.Range, "\"...\" comes last in a pattern")
		}
		if t.Kind == Ellipsis {
			p.advance()
			if n := p.cur(); n.Kind == LowerIdent || n.Kind == Underscore {
				p.advance()
				p.errorf(CodeRest, n.Span, "in a product's pattern \"...\" stands alone; it skips the other fields")
			}
			rest = &Rest{Loc: Loc{t.Span}}
			return
		}
		f := &FieldPat{}
		if (t.Kind == LowerIdent || t.Kind == UpperIdent) && p.peek(1).Kind == Assign {
			p.advance()
			p.advance()
			f.Name = &Name{Loc: Loc{t.Span}, Text: t.Text}
		}
		f.Pattern = p.parsePattern()
		f.Range = p.spanFrom(t.Span.Start)
		fields = append(fields, f)
	})
	p.expectClose(RParen, open)
	return fields, rest
}

// parenPattern parses "(...)": the unit value, grouping, a tuple or an
// anonymous record.
func (p *parser) parenPattern() Pattern {
	start := p.cur().Span.Start
	fields, rest := p.fieldPatterns()
	loc := Loc{p.spanFrom(start)}
	record := false
	for _, f := range fields {
		record = record || f.Name != nil
	}
	if record {
		for _, f := range fields {
			if f.Name != nil {
				continue
			}
			d := diag.Errorf(CodeMixedFields, f.Range, "the fields of an anonymous record all have their names written: name = pattern")
			f.Name = &Name{Loc: Loc{p.textRange(f.Range.Start, f.Range.Start)}}
			if v, ok := f.Pattern.(*VarPat); ok {
				f.Name.Text = v.Name
				d = d.WithNote("a bare name stands for a field only after a type's name").
					WithFix("write the name", p.insert(f.Range.Start, v.Name+" = "))
			}
			p.report(d)
		}
		return &RecordPat{Loc: loc, Fields: fields, Rest: rest}
	}
	switch {
	case len(fields) == 0 && rest != nil:
		p.report(diag.Errorf(CodeRest, loc.Range, "a pattern that skips everything is written _").
			WithFix("write _", diag.TextEdit{Span: loc.Range, NewText: "_"}))
		return &WildcardPat{loc}
	case len(fields) == 0:
		return &LitPat{Loc: loc, Lit: &UnitLit{loc}}
	case len(fields) == 1 && rest == nil:
		return &ParenPat{Loc: loc, Inner: fields[0].Pattern}
	}
	t := &TuplePat{Loc: loc, Rest: rest}
	for _, f := range fields {
		t.Elems = append(t.Elems, f.Pattern)
	}
	return t
}

// arrayPattern parses "[]", "[a, b]", "[first, ...rest]", "[first, ...]" and
// "[...rest, last]".
func (p *parser) arrayPattern() Pattern {
	open := p.advance()
	a := &ArrayPat{Elems: []Pattern{}}
	p.commaList(RBracket, func(k Kind) bool { return canStartField(k) || k == Dot }, func() {
		t := p.cur()
		if a.Rest != nil && (t.Kind == Ellipsis || t.Kind == Dot) {
			p.errorf(CodeRest, a.Rest.Range, "the pattern of an array has one \"...\"")
		}
		if t.Kind == Dot && p.peek(1).Kind == Dot {
			p.advance()
			p.advance()
			s := p.spanFrom(t.Span.Start)
			p.got(LowerIdent)
			p.lesson(foreign(s, "the rest of an array has three points: [first, ...rest]").
				WithFix("write ...", diag.TextEdit{Span: s, NewText: "..."}), s.Start, s.End)
			a.Rest, a.After = &Rest{Loc: Loc{s}}, 0
			return
		}
		if t.Kind != Ellipsis {
			a.Elems = append(a.Elems, p.parsePattern())
			if a.Rest != nil {
				a.After++
			}
			return
		}
		p.advance()
		a.Rest, a.After = &Rest{}, 0
		switch n := p.cur(); n.Kind {
		case LowerIdent:
			p.advance()
			a.Rest.Name = &Name{Loc: Loc{n.Span}, Text: n.Text}
		case Underscore:
			p.advance()
			p.report(diag.Errorf(CodeRest, n.Span, "a rest without a name is written \"...\" alone").
				WithFix("remove the _", diag.TextEdit{Span: n.Span}))
		}
		a.Rest.Range = p.spanFrom(t.Span.Start)
	})
	p.expectClose(RBracket, open)
	a.Range = p.spanFrom(open.Span.Start)
	if len(a.Elems) == 0 && a.Rest != nil && a.Rest.Name == nil {
		p.report(diag.Errorf(CodeRest, a.Range, "a pattern that skips everything is written _").
			WithFix("write _", diag.TextEdit{Span: a.Range, NewText: "_"}))
	}
	return a
}

// oldRecordPattern reports and skips a record pattern in braces.
func (p *parser) oldRecordPattern() Pattern {
	open := p.cur()
	if j := p.closeOf[p.pos]; j >= 0 {
		p.pos = j
	}
	p.advance()
	p.errorf(CodeOldSyntax, open.Span, "a record is matched in parentheses: User(id, name) for a declared type, (id = id, name = name) for an anonymous record")
	return &BadPattern{Loc{p.spanFrom(open.Span.Start)}}
}
