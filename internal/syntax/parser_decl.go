package syntax

import (
	"kelp/internal/diag"
)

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
			if n := p.toks[p.pos]; n.Span.Start.Col == 1 && (n.Kind == LowerIdent || n.Kind == UpperIdent || p.atDeclStart()) {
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

// skipLine consumes tokens up to the Newline ending the current
// declaration (not consumed) without reporting anything.
func (p *parser) skipLine() {
	p.advance()
	p.syncTo(Newline)
}

func (p *parser) parseDecl() Decl {
	start := p.cur().Span.Start
	export := false
	var exportTok Token
	if p.kind() == KwExport {
		exportTok = p.advance()
		export = true
	}
	var reqs *Requirements
	if p.kind() == LBrace {
		if p.requirementsAt(p.pos) {
			reqs = p.parseRequirements()
		} else if j := p.closeOf[p.pos]; j > 0 && (p.toks[j+1].Kind == KwType || p.toks[j+1].Kind == KwEffect) {
			reqs = p.parseRequirements() // reported below
		}
	}
	noReqs := func(what string) {
		if reqs != nil {
			p.errorf(CodeUnexpectedToken, reqs.Range, "%s has no requirements; requirements go before a function, class or instance", what)
		}
	}
	switch t := p.cur(); t.Kind {
	case KwType:
		noReqs("a type declaration")
		return p.parseTypeDecl(start, export)
	case KwEffect:
		noReqs("an effect declaration")
		return p.parseEffect(start, export)
	case KwClass:
		return p.parseClass(start, export, reqs)
	case KwInstance:
		if export {
			p.report(diag.Errorf(CodeExportInstance, exportTok.Span, "instances are always exported; remove \"export\"").
				WithFix("remove \"export\"", diag.TextEdit{Span: diag.Span{File: p.file, Start: exportTok.Span.Start, End: p.toks[p.indexAfter(exportTok)].Span.Start}}))
		}
		return p.parseInstance(start, reqs)
	case KwImport:
		p.errorf(CodeImportAfterDecl, t.Span, "imports must come before every declaration")
		for p.kind() != Newline && p.kind() != EOF {
			p.advance()
		}
		return nil
	case LowerIdent:
		next := p.peek(1)
		switch {
		case p.colonAfterCurrent():
			// "name: Type", an old signature; the lexer reported the colon.
			p.skipLine()
			return nil
		case next.Kind == LParen:
			return p.parseFunc(start, export, reqs, ctxTop)
		case t.Text == "data" && next.Kind == UpperIdent:
			p.report(diag.Errorf(CodeOldSyntax, t.Span, "Kelp declares types with \"type\", not \"data\"").
				WithFix("replace with type", diag.TextEdit{Span: t.Span, NewText: "type"}))
			return p.parseTypeDecl(start, export)
		case t.Text == "test" && next.Kind == String:
			p.errorf(CodeOldSyntax, t.Span, "a test is a function that requires Test: { Test } testName() -> Unit { ... }")
			p.skipLine()
			return nil
		case next.Kind == Assign:
			p.errorf(CodeOldSyntax, t.Span, "a constant states its type first: Type %s = ...", t.Text)
			p.advance()
			p.advance()
			d := &ConstDecl{Export: export, Type: &BadType{Loc{p.emptyPrev()}}, Name: &Name{Loc: Loc{t.Span}, Text: t.Text}}
			d.Value = p.parseExpr()
			d.Range = p.spanFrom(start)
			return d
		}
	}
	if !canStartType(p.kind()) {
		p.errExpected("a declaration")
		return nil
	}
	noReqs("a constant")
	return p.parseConst(start, export)
}

// indexAfter returns the index of the token after t (which must be a
// token of p.toks, found by its offset).
func (p *parser) indexAfter(t Token) int {
	for i := p.pos; i > 0; i-- {
		if p.toks[i-1].Span.Start.Offset == t.Span.Start.Offset {
			return i
		}
	}
	return p.pos
}

// colonAfterCurrent reports whether a ":" was lexed right after the
// current token.
func (p *parser) colonAfterCurrent() bool {
	a := p.cur().Span.End.Offset
	b := p.peek(1).Span.Start.Offset
	for _, c := range p.colons {
		if c >= a && c < b {
			return true
		}
	}
	return false
}

func (p *parser) parseConst(start diag.Pos, export bool) Decl {
	d := &ConstDecl{Export: export}
	d.Type = p.parseType()
	t := p.cur()
	if t.Kind != LowerIdent {
		p.errExpected("the constant's name after its type")
		d.Name = &Name{Loc: Loc{p.emptyPrev()}}
		d.Range = p.spanFrom(start)
		return d
	}
	p.advance()
	d.Name = &Name{Loc: Loc{t.Span}, Text: t.Text}
	if p.got(Assign) {
		d.Value = p.parseExpr()
	}
	d.Range = p.spanFrom(start)
	return d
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

// parseRequirements parses "{ Users, Show<a>, e }".
func (p *parser) parseRequirements() *Requirements {
	open := p.advance()
	r := &Requirements{Items: []Type{}}
	p.withSkip(true, func() {
		p.commaList(RBrace, func(k Kind) bool { return k == UpperIdent || k == LowerIdent }, func() {
			r.Items = append(r.Items, p.requirement())
		})
		p.expectClose(RBrace, open)
	})
	r.Range = p.spanFrom(open.Span.Start)
	return r
}

func (p *parser) requirement() Type {
	t := p.cur()
	start := t.Span.Start
	if t.Kind == LowerIdent {
		p.advance()
		if p.kind() == Lt {
			p.errorf(CodeUnexpectedToken, p.cur().Span, "a row variable in requirements takes no type arguments")
			p.typeArgs()
		}
		return &TypeVar{Loc: Loc{p.spanFrom(start)}, Name: t.Text}
	}
	tn := &TypeName{Name: p.qualName(UpperIdent)}
	if p.kind() == Lt {
		tn.Args = p.typeArgs()
	}
	tn.Range = p.spanFrom(start)
	return tn
}

func (p *parser) parseTypeDecl(start diag.Pos, export bool) Decl {
	p.advance() // type (or data)
	d := &TypeDecl{Export: export}
	d.Name = p.declName()
	d.Params = p.typeParams()
	switch open := p.cur(); open.Kind {
	case Assign:
		p.advance()
		d.Kind = TypeAlias
		d.Alias = p.parseType()
	case LBrace:
		p.advance()
		var first *bool // true: variants
		p.withSkip(true, func() {
			p.commaList(RBrace, canStartType, func() {
				t := p.cur()
				isVariant := false
				if t.Kind == UpperIdent {
					switch p.peek(1).Kind {
					case LParen, Comma, RBrace:
						isVariant = true
					}
				}
				if first == nil {
					first = &isVariant
					if isVariant {
						d.Kind = TypeVariants
						d.Variants = []*Variant{}
					} else {
						d.Fields = []*FieldType{}
					}
				}
				if isVariant {
					v := p.parseVariant()
					if !*first {
						p.errorf(CodeMixedTypeBody, v.Range, "a type body holds either record fields (Type name) or variants (Name, Name(T)), not both")
						return
					}
					d.Variants = append(d.Variants, v)
					return
				}
				f := p.fieldType()
				if *first {
					p.errorf(CodeMixedTypeBody, f.Range, "a type body holds either record fields (Type name) or variants (Name, Name(T)), not both")
					return
				}
				d.Fields = append(d.Fields, f)
			})
			p.expectClose(RBrace, open)
		})
		if first == nil {
			d.Kind = TypeRecord
			d.Fields = []*FieldType{}
		}
		if t := p.cur(); t.Kind == LowerIdent && t.Text == "deriving" {
			p.advance()
			if lp := p.cur(); lp.Kind == LParen && p.closeOf[p.pos] > 0 {
				p.pos = p.closeOf[p.pos]
				p.advance()
			}
			p.errorf(CodeOldSyntax, p.spanFrom(t.Span.Start), "Kelp has no deriving clause; write the instances")
		}
	default:
		p.errExpected("\"=\" (an alias) or \"{\" (fields or variants)")
		d.Kind = TypeAlias
		d.Alias = &BadType{Loc{p.emptyPrev()}}
	}
	d.Range = p.spanFrom(start)
	return d
}

func (p *parser) parseVariant() *Variant {
	start := p.cur().Span.Start
	v := &Variant{Name: p.declName()}
	if open := p.cur(); open.Kind == LParen {
		p.advance()
		v.Fields = []*Param{}
		p.commaList(RParen, canStartType, func() { v.Fields = append(v.Fields, p.parseParam()) })
		p.expectClose(RParen, open)
	}
	v.Range = p.spanFrom(start)
	return v
}

// fieldType parses "Type name" (a record field). The old "name: Type"
// shape is recovered silently, since the lexer reported the colon.
func (p *parser) fieldType() *FieldType {
	start := p.cur().Span.Start
	f := &FieldType{}
	t := p.parseType()
	if tv, ok := t.(*TypeVar); ok && tv.Args == nil && p.colonBefore() {
		f.Name = &Name{Loc: Loc{tv.Range}, Text: tv.Name}
		f.Type = p.parseType()
		f.Range = p.spanFrom(start)
		return f
	}
	f.Type = t
	if n := p.cur(); n.Kind == LowerIdent {
		p.advance()
		f.Name = &Name{Loc: Loc{n.Span}, Text: n.Text}
	} else {
		p.errExpected("the field's name after its type (Type name)")
		f.Name = &Name{Loc: Loc{p.emptyPrev()}}
	}
	f.Range = p.spanFrom(start)
	return f
}

// parseParam parses "Type" or "Type name".
func (p *parser) parseParam() *Param {
	start := p.cur().Span.Start
	pr := &Param{}
	t := p.parseType()
	if tv, ok := t.(*TypeVar); ok && tv.Args == nil && p.colonBefore() {
		pr.Name = &Name{Loc: Loc{tv.Range}, Text: tv.Name}
		pr.Type = p.parseType()
		pr.Range = p.spanFrom(start)
		return pr
	}
	pr.Type = t
	// The name is on the type's line: inside parentheses the lexer drops
	// newlines, and a name on a later line is more likely the start of the
	// next declaration after an unclosed "(".
	if n := p.cur(); n.Kind == LowerIdent && n.Span.Start.Line == p.prevEnd.Line {
		p.advance()
		pr.Name = &Name{Loc: Loc{n.Span}, Text: n.Text}
	}
	pr.Range = p.spanFrom(start)
	return pr
}

type funcCtx uint8

const (
	ctxTop funcCtx = iota
	ctxOp
	ctxMethod
)

// parseFunc parses "name(params) -> Result [{ body }]" after any export
// and requirements.
func (p *parser) parseFunc(start diag.Pos, export bool, reqs *Requirements, ctx funcCtx) *FuncDecl {
	t := p.advance()
	d := &FuncDecl{Export: export, Reqs: reqs, Name: &Name{Loc: Loc{t.Span}, Text: t.Text}, Params: []*Param{}}
	if open, ok := p.expect(LParen); ok {
		p.commaList(RParen, canStartType, func() { d.Params = append(d.Params, p.parseParam()) })
		p.expectClose(RParen, open)
	}
	switch p.kind() {
	case Arrow:
		p.advance()
		d.Result = p.parseType()
		p.oldTrailers()
	case Assign:
		p.errorf(CodeOldSyntax, p.cur().Span, "a function is written name(Type param) -> Result { body }")
		d.Result = &BadType{Loc{p.emptyPrev()}}
		p.advance()
		p.parseExpr()
		d.Range = p.spanFrom(start)
		return d
	default:
		p.report(diag.Errorf(CodeMissingResult, p.emptyPrev(), "missing result type: write \"-> Type\" after the parameters").
			WithNote("a function that returns nothing is written -> Unit"))
		d.Result = &BadType{Loc{p.emptyPrev()}}
	}
	if p.kind() == LBrace {
		d.Body = p.parseBlock()
	}
	switch ctx {
	case ctxOp:
		if d.Body != nil {
			p.errorf(CodeUnexpectedToken, d.Body.Range, "an effect operation has no body")
			d.Body = nil
		}
	}
	if d.Body != nil {
		for _, pr := range d.Params {
			if pr.Name == nil {
				p.report(diag.Errorf(CodeMissingParamName, pr.Range, "this parameter needs a name, since the function has a body: Type name"))
			}
		}
	}
	d.Range = p.spanFrom(start)
	return d
}

// oldTrailers reports and skips an effect row after "!" or a "where"
// clause following a function's result type.
func (p *parser) oldTrailers() {
	if p.kind() == Bang {
		p.skipOldRow()
	}
	if t := p.cur(); t.Kind == LowerIdent && t.Text == "where" && t.Span.Start.Line == p.prevEnd.Line {
		p.advance()
		for p.kind() == UpperIdent {
			p.qualName(UpperIdent)
			if p.kind() == Lt {
				p.typeArgs()
			}
			if p.kind() != Comma || p.peek(1).Kind != UpperIdent {
				break
			}
			p.advance()
		}
		p.errorf(CodeOldSyntax, p.spanFrom(t.Span.Start), "class constraints are requirements, written in braces before the function: { Show<a> } name(...)")
	}
}

// skipOldRow reports and skips "! {E, ...}" or "! r".
func (p *parser) skipOldRow() {
	bang := p.advance()
	switch p.kind() {
	case LBrace:
		if j := p.closeOf[p.pos]; j > 0 {
			p.pos = j
		}
		p.advance()
	case LowerIdent:
		p.advance()
	}
	p.errorf(CodeOldSyntax, p.spanFrom(bang.Span.Start), "effects are requirements, written in braces before the function: { Users } name(...) or { Users } (A) -> B")
}

func (p *parser) parseEffect(start diag.Pos, export bool) Decl {
	p.advance()
	d := &EffectDecl{Export: export}
	d.Name = p.declName()
	d.Params = p.typeParams()
	d.Ops = []*FuncDecl{}
	if open, ok := p.expect(LBrace); ok {
		p.withSkip(true, func() {
			p.commaList(RBrace, func(k Kind) bool { return k == LowerIdent || k == LBrace }, func() {
				s := p.cur().Span.Start
				if p.kind() == LBrace {
					r := p.parseRequirements()
					p.errorf(CodeUnexpectedToken, r.Range, "an effect operation has no requirements")
				}
				if p.kind() != LowerIdent {
					p.errExpected("an operation name")
					return
				}
				if p.peek(1).Kind != LParen {
					p.advance()
					p.errExpected("\"(\" and the operation's parameter types")
					return
				}
				d.Ops = append(d.Ops, p.parseFunc(s, false, nil, ctxOp))
			})
			p.expectClose(RBrace, open)
		})
	}
	d.Range = p.spanFrom(start)
	return d
}

func (p *parser) parseClass(start diag.Pos, export bool, reqs *Requirements) Decl {
	p.advance()
	d := &ClassDecl{Export: export, Reqs: reqs}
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
	d.Methods = []*FuncDecl{}
	if open, ok := p.expect(LBrace); ok {
		p.withSkip(true, func() {
			p.commaList(RBrace, func(k Kind) bool { return k == LowerIdent || k == LBrace }, func() {
				s := p.cur().Span.Start
				var r *Requirements
				if p.kind() == LBrace {
					r = p.parseRequirements()
				}
				if p.kind() != LowerIdent || p.peek(1).Kind != LParen {
					p.errExpected("a method: name(Type param, ...) -> Result")
					return
				}
				d.Methods = append(d.Methods, p.parseFunc(s, false, r, ctxMethod))
			})
			p.expectClose(RBrace, open)
		})
	}
	d.Range = p.spanFrom(start)
	return d
}

func (p *parser) parseInstance(start diag.Pos, reqs *Requirements) Decl {
	p.advance()
	d := &InstanceDecl{Reqs: reqs}
	if p.kind() != UpperIdent {
		p.errExpected("the class name, as in instance Show<Int>")
		s := p.emptyPrev()
		d.Class = &QualName{Loc: Loc{s}}
		d.Type = &BadType{Loc{s}}
	} else {
		d.Class = p.qualName(UpperIdent)
		if open := p.cur(); open.Kind == Lt {
			args := p.typeArgs()
			switch len(args) {
			case 1:
				d.Type = args[0]
			case 0:
				d.Type = &BadType{Loc{p.spanFrom(open.Span.Start)}}
				p.errorf(CodeUnexpectedToken, p.spanFrom(open.Span.Start), "an instance names exactly one type")
			default:
				d.Type = args[0]
				p.errorf(CodeUnexpectedToken, args[1].Span(), "classes have a single parameter; an instance names exactly one type")
			}
		} else {
			p.errExpected("\"<\" and the instance type")
			d.Type = &BadType{Loc{p.emptyPrev()}}
		}
	}
	if t := p.cur(); t.Kind == LowerIdent && t.Text == "where" {
		p.advance()
		for p.kind() == UpperIdent {
			p.qualName(UpperIdent)
			if p.kind() == Lt {
				p.typeArgs()
			}
			if !p.got(Comma) {
				break
			}
		}
		p.errorf(CodeOldSyntax, p.spanFrom(t.Span.Start), "an instance context is written as requirements before it: { Show<a> } instance Show<Option<a>>")
	}
	d.Methods = []*InstanceMethod{}
	if open, ok := p.expect(LBrace); ok {
		p.withSkip(true, func() {
			p.commaList(RBrace, func(k Kind) bool { return k == LowerIdent }, func() {
				if m := p.parseInstanceMethod(); m != nil {
					d.Methods = append(d.Methods, m)
				}
			})
			p.expectClose(RBrace, open)
		})
	}
	d.Range = p.spanFrom(start)
	return d
}

func (p *parser) parseInstanceMethod() *InstanceMethod {
	t := p.advance()
	m := &InstanceMethod{Name: &Name{Loc: Loc{t.Span}, Text: t.Text}, Params: []*Name{}}
	if open, ok := p.expect(LParen); ok {
		typed := false
		p.commaList(RParen, canStartType, func() {
			n := p.cur()
			if n.Kind == LowerIdent {
				if k := p.peek(1).Kind; k == Comma || k == RParen {
					p.advance()
					m.Params = append(m.Params, &Name{Loc: Loc{n.Span}, Text: n.Text})
					return
				}
			}
			pr := p.parseParam()
			if !typed {
				p.errorf(CodeUnexpectedToken, pr.Range, "instance methods are written without types, as in eq(left, right) { ... }; the class gives the types")
				typed = true
			}
			if pr.Name != nil {
				m.Params = append(m.Params, pr.Name)
			}
		})
		p.expectClose(RParen, open)
	}
	if p.kind() == Arrow {
		a := p.advance()
		p.parseType()
		p.errorf(CodeUnexpectedToken, p.spanFrom(a.Span.Start), "instance methods are written without a result type; the class gives it")
	}
	switch p.kind() {
	case LBrace:
		m.Body = p.parseBlock()
	case Assign:
		// Old "name(x) = expr": a block body with that expression.
		eq := p.advance()
		x := p.parseExpr()
		xs := x.Span()
		p.report(diag.Errorf(CodeOldSyntax, eq.Span, "an instance method has a block body: %s(...) { ... }", t.Text).
			WithFix("use a block body",
				diag.TextEdit{Span: diag.Span{File: p.file, Start: eq.Span.Start, End: xs.Start}, NewText: "{ "},
				diag.TextEdit{Span: diag.Span{File: p.file, Start: xs.End, End: xs.End}, NewText: " }"}))
		m.Body = &Block{Loc: Loc{xs}, Stmts: []Stmt{}, Result: x}
	default:
		p.errExpected("\"{\" and the method's body")
		s := p.emptyPrev()
		m.Body = &Block{Loc: Loc{s}, Stmts: []Stmt{}, Result: &BadExpr{Loc{s}}}
	}
	m.Range = p.spanFrom(t.Span.Start)
	return m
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
