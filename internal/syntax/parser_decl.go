package syntax

import (
	"strings"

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
				p.afterDecl(t)
			}
			p.syncDecl()
		}
		if p.pos == start {
			p.advance()
		}
	}
}

// afterDecl reports what follows a declaration on its line.
func (p *parser) afterDecl(t Token) {
	switch {
	case t.Kind == LowerIdent && t.Text == "where":
		p.whereLesson()
	case !p.stray(t):
		p.errorf(CodeUnexpectedToken, t.Span, "expected end of line after declaration, found %s", describe(t))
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
			if n := p.toks[p.pos]; n.Span.Start.Col == 1 && (n.Kind == LowerIdent || n.Kind == UpperIdent || n.Kind == KwFn || p.atDeclStart()) {
				return
			}
			continue
		case LParen, LBracket, LBrace, StrHead:
			depth++
		case RParen, RBracket, RBrace, StrTail:
			depth--
		}
		if p.pos > 0 && p.atDeclStart() && p.toks[p.pos-1].Kind == Newline {
			return
		}
		p.pos++
		p.prevEnd = t.Span.End
	}
}

// findUnit records whether the module has its own name "Unit"; if not, a
// type "Unit" is the old spelling of "()".
func (p *parser) findUnit(imports []Import) {
	for i := range imports {
		for _, n := range imports[i].Names {
			p.hasUnit = p.hasUnit || n.Text == "Unit"
		}
	}
	for i, t := range p.toks {
		if t.Kind == UpperIdent && t.Text == "Unit" && i > 0 {
			switch p.toks[i-1].Kind {
			case KwType, KwEffect, KwClass:
				p.hasUnit = true
			}
		}
	}
}

// isOldUnit reports whether the token at index i is the old type "Unit".
func (p *parser) isOldUnit(i int) bool {
	t := p.toks[p.at(i)]
	k := p.kindAt(p.at(i) + 1)
	return t.Kind == UpperIdent && t.Text == "Unit" && !p.hasUnit && k != Dot && k != Lt
}

func (p *parser) parseDecl() Decl {
	doc := p.takeDoc()
	if t := p.cur(); t.Kind == KwExport {
		if p.peek(1).Kind == KwImport {
			p.errorf(CodeImportAfterDecl, t.Span, "imports must come before every declaration")
			p.toLineEnd()
			return nil
		}
		p.advance()
		p.report(diag.Errorf(CodeOldSyntax, t.Span, "declarations are visible without \"export\"; a name that begins with _ is private to its module").
			WithFix("remove \"export\"", diag.TextEdit{Span: p.textRange(t.Span.Start, p.cur().Span.Start)}))
	}
	for t := p.cur(); t.Kind == LowerIdent || t.Kind == KwFn; t = p.cur() {
		at := p.pos
		if p.foreignDecl(t) {
			return nil
		}
		if p.pos == at {
			break
		}
	}
	start := p.cur().Span.Start
	var old *Requirements // requirements in braces, before the declaration
	if p.kind() == LBrace && p.oldReqsAt(p.pos) {
		old = p.requirementList(RBrace)
	}
	noReqs := func(what string) {
		if old != nil {
			p.errorf(CodeOldSyntax, old.Range, "%s has no requirements; they belong to functions, classes and instances", what)
		}
	}
	switch t := p.cur(); t.Kind {
	case KwOpaque:
		noReqs("a type declaration")
		p.advance()
		if p.kind() != KwType {
			p.errExpected("\"type\" after \"opaque\"")
			return nil
		}
		return p.parseTypeDecl(start, doc, &t)
	case KwType:
		noReqs("a type declaration")
		return p.parseTypeDecl(start, doc, nil)
	case KwEffect:
		noReqs("an effect declaration")
		return p.parseEffect(start, doc)
	case KwClass:
		return p.parseClass(start, doc, old)
	case KwInstance:
		return p.parseInstance(start, doc, old)
	case KwImport:
		p.errorf(CodeImportAfterDecl, t.Span, "imports must come before every declaration")
		p.toLineEnd()
		return nil
	case Underscore:
		p.errorf(CodeBadName, t.Span, "\"_\" is not a name; a top-level declaration needs one")
		return nil
	case LowerIdent:
		next := p.peek(1)
		switch {
		case p.colonAfterCurrent():
			p.signatureLine(t)
			return nil
		case next.Kind == LParen || next.Kind == LBracket || p.genericsAhead(p.pos+1):
			return p.parseFunc(start, doc, nil, old, ctxTop)
		case t.Text == "data" && next.Kind == UpperIdent:
			p.report(diag.Errorf(CodeOldSyntax, t.Span, "Kelp declares types with \"type\", not \"data\"").
				WithFix("replace with type", diag.TextEdit{Span: t.Span, NewText: "type"}))
			return p.parseTypeDecl(start, doc, nil)
		case t.Text == "test" && next.Kind == String:
			p.errorf(CodeOldSyntax, t.Span, "a test is a function that requires Test: testName[Test]() { ... }")
			p.skipConstruct()
			return nil
		case next.Kind == Assign:
			p.errorf(CodeOldSyntax, t.Span, "a constant states its type first: Type %s = ...", t.Text)
			p.advance()
			p.advance()
			d := &ConstDecl{Doc: doc, Type: &BadType{Loc{t.Span}}, Name: &Name{Loc: Loc{t.Span}, Text: t.Text}}
			d.Value = p.parseExpr()
			d.Range = p.spanFrom(start)
			return d
		}
	}
	if !canStartType(p.kind()) {
		p.errExpected("a declaration")
		return nil
	}
	return p.parseTyped(start, doc, old)
}

// oldReqsAt reports whether the "{" at token index i holds requirements
// written before a declaration's name, as in an earlier syntax: its "}" is
// followed by a declaration keyword or by a lower-case name and "(".
func (p *parser) oldReqsAt(i int) bool {
	j := p.closeOf[i]
	if j < 0 {
		return false
	}
	switch p.kindAt(j + 1) {
	case KwClass, KwInstance, KwType, KwEffect, KwOpaque:
		return true
	case LowerIdent:
		return p.kindAt(p.at(j+1)+1) == LParen
	}
	return false
}

// moveReqs reports requirements in braces before a name, with a fix that
// moves them into brackets at the position at, unless there are already
// some.
func (p *parser) moveReqs(old, now *Requirements, next, at diag.Pos) {
	if old == nil {
		return
	}
	d := diag.Errorf(CodeOldSyntax, old.Range, "requirements are written in brackets, after the name and before the parameters: name[Users, Show<a>](...)")
	if now == nil {
		edits := []diag.TextEdit{{Span: p.textRange(old.Range.Start, next)}}
		if in := strings.TrimSpace(strings.Trim(p.textOf(old.Range), "{}")); in != "" {
			edits = append(edits, p.insert(at, "["+strings.TrimSpace(strings.TrimSuffix(in, ","))+"]"))
		}
		d = d.WithFix("move the requirements", edits...)
	}
	p.report(d)
}

func (p *parser) toLineEnd() {
	for p.kind() != Newline && p.kind() != EOF {
		p.advance()
	}
}

// parseTyped parses a declaration that begins with a type: a function with
// a result type or a constant.
func (p *parser) parseTyped(start diag.Pos, doc string, old *Requirements) Decl {
	word := p.cur()
	typ := p.parseResult()
	if t := p.cur(); t.Kind == UpperIdent && t.Span.Start.Line == p.prevEnd.Line {
		if k := p.peek(1).Kind; k == Assign || k == LParen || k == LBracket {
			p.skipConstruct()
			p.lesson(diag.Errorf(CodeUnexpectedToken, t.Span, "the name of a function or constant begins with a lower-case letter: %s", lowerFirst(t.Text)).
				WithNote("names that begin with a capital are types, variants, classes, effects and modules"), t.Span.Start, p.prevEnd)
			return &ConstDecl{Loc: Loc{p.spanFrom(start)}, Doc: doc, Type: typ, Name: &Name{Loc: Loc{t.Span}, Text: t.Text}}
		}
	}
	typ = p.appliedType(word.Span.Start, typ)
	if tv, ok := typ.(*TypeVar); ok && tv.Args == nil && p.equation(word) {
		return nil
	}
	if p.kind() == LBrace && old == nil && p.oldReqsAt(p.pos) {
		old = p.requirementList(RBrace)
	}
	t := p.cur()
	if t.Kind == LowerIdent {
		if k := p.peek(1).Kind; k == LParen || k == LBracket || p.genericsAhead(p.pos+1) {
			return p.parseFunc(start, doc, typ, old, ctxTop)
		}
	}
	if k := p.peek(1).Kind; t.Kind >= KwImport && t.Kind <= KwAbort && (k == LParen || k == LBracket) && t.Span.Start.Line == p.prevEnd.Line {
		p.report(diag.Errorf(CodeUnexpectedToken, t.Span, "%q is a keyword and cannot be a name", t.Text).
			WithNote("choose another name for the function, %sAll or do%s for example", t.Text, strings.ToUpper(t.Text[:1])+t.Text[1:]))
		return p.parseFunc(start, doc, typ, old, ctxTop)
	}
	d := &ConstDecl{Doc: doc, Type: typ}
	if t.Kind != LowerIdent {
		p.nameExpected("the name of the function or constant after its type")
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

// parseResult parses the type before a declared name. "()" and the old
// "Unit" before a function are an error with a fix, since a function that
// returns nothing has no result type; the result is then nil.
func (p *parser) parseResult() Type {
	i := p.at(p.pos)
	j := i + 1
	unit := p.isOldUnit(i)
	if p.toks[i].Kind == LParen && p.closeOf[i] == p.at(i+1) {
		unit = true
		j = p.closeOf[i] + 1
	}
	if unit && p.kindAt(j) == LowerIdent {
		if k := p.kindAt(p.at(j) + 1); k == LParen || k == LBracket {
			start := p.cur().Span.Start
			end := p.toks[j-1].Span.End
			for p.pos < j {
				p.advance()
			}
			p.report(diag.Errorf(CodeUnitResult, p.textRange(start, end), "a function that returns nothing has no result type").
				WithFix("remove it", diag.TextEdit{Span: p.textRange(start, p.cur().Span.Start)}))
			return nil
		}
	}
	return p.parseType()
}

// keywordNote says what to write in place of a keyword. A parameter and a field are
// parsed alike, so the note speaks of both.
func keywordNote(word string) string {
	return "choose another name, " + word + "Value for example; only the field of a type can keep the word for others, as in String " + word + "Value as \"" + word + "\""
}

// nameExpected reports a missing lower-case name, with advice when a
// keyword or "_" stands in its place.
func (p *parser) nameExpected(what string) {
	switch t := p.cur(); {
	case t.Kind >= KwImport && t.Kind <= KwAbort && t.Span.Start.Line == p.prevEnd.Line:
		p.report(diag.Errorf(CodeUnexpectedToken, t.Span, "%q is a keyword and cannot be a name", t.Text).
			WithNote("%s", keywordNote(t.Text)))
		if p.taken == nil {
			p.taken = map[Kind]bool{}
		}
		p.taken[t.Kind] = true
		p.advance()
	case t.Kind == Underscore:
		p.errorf(CodeBadName, t.Span, "\"_\" is not a name")
		p.advance()
	default:
		p.errExpected(what)
	}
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

// declName parses an upper-case declared name, rejecting True and False.
func (p *parser) declName() *Name {
	if t := p.cur(); t.Kind == LowerIdent {
		p.advance()
		p.errorf(CodeUnexpectedToken, t.Span, "the name of a type, variant, class or effect begins with a capital: %s", strings.ToUpper(t.Text[:1])+t.Text[1:])
		return &Name{Loc: Loc{t.Span}, Text: t.Text}
	}
	t, ok := p.expect(UpperIdent)
	if !ok {
		return &Name{Loc: Loc{p.emptyPrev()}}
	}
	if t.Text == "True" || t.Text == "False" {
		d := diag.Errorf(CodeReservedName, t.Span, "%s is a value of the built-in type Bool and cannot be declared", t.Text)
		if n := len(p.diags); n > 0 && p.diags[n-1].Code == CodeReservedName && p.diags[n-1].Span.Start.Line == t.Span.Start.Line {
			d.Span = p.diags[n-1].Span // "True | False" is one mistake
			p.lastErr = d.Span.Start.Offset
		}
		p.report(d)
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
				p.errorf(CodeUnexpectedToken, t.Span, "type parameters are lower-case names, as in type Box<a>(a value); found %s", describe(t))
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

// parseRequirements parses optional requirements "[Users, Show<a>, r]"; nil
// when there is no "[" and, after reporting it, for an empty "[]".
func (p *parser) parseRequirements() *Requirements {
	if p.kind() != LBracket {
		return nil
	}
	nd := len(p.diags)
	r := p.requirementList(RBracket)
	if len(r.Items) == 0 {
		if len(p.diags) == nd {
			p.report(diag.Errorf(CodeEmptyRequirements, r.Range, "an empty list of requirements is not written; leave the brackets out").
				WithFix("remove the brackets", diag.TextEdit{Span: r.Range}))
		}
		return nil
	}
	return r
}

// requirementList parses a list of requirements in brackets, or in the
// braces of an earlier syntax.
func (p *parser) requirementList(closer Kind) *Requirements {
	open := p.advance()
	r := &Requirements{Items: []Type{}}
	p.withSkip(true, func() {
		p.commaList(closer, func(k Kind) bool { return k == UpperIdent || k == LowerIdent }, func() {
			r.Items = append(r.Items, p.requirement())
		})
		p.expectClose(closer, open)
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
	return p.typeName()
}

// typeName parses "Name", "Q.Name" and their type arguments.
func (p *parser) typeName() *TypeName {
	start := p.cur().Span.Start
	tn := &TypeName{Name: p.qualName()}
	if !tn.Name.IsUpper() {
		p.errorf(CodeUnexpectedToken, tn.Name.NameSpan, "expected an upper-case name after %q, found %q", tn.Name.Qualifier+".", tn.Name.Name)
	}
	if p.kind() == Lt {
		tn.Args = p.typeArgs()
	}
	tn.Range = p.spanFrom(start)
	return tn
}

// parseTypeDecl parses a type declaration from "type" on; opaque is the
// "opaque" token before it, if any.
func (p *parser) parseTypeDecl(start diag.Pos, doc string, opaque *Token) Decl {
	p.advance() // type (or data)
	d := &TypeDecl{Doc: doc, Opaque: opaque != nil}
	d.Name = p.declName()
	d.Params = p.typeParams()
	headEnd := p.prevEnd
	single := func() {
		d.Kind = TypeProduct
		d.Variants = []*Variant{{Name: d.Name}}
	}
	switch open := p.cur(); open.Kind {
	case LParen:
		single()
		v := d.Variants[0]
		v.Fields = p.variantFields(d.Name)
		v.Range = p.spanFrom(d.Name.Range.Start)
	case Assign:
		p.advance()
		switch {
		case p.kind() == LBracket:
			d.Kind = TypeRequirements
			d.Reqs = p.parseRequirements()
			if d.Reqs == nil {
				if n := len(p.diags); n > 0 && p.diags[n-1].Code == CodeEmptyRequirements {
					p.diags[n-1].Fix = nil // nothing would be left after "="
				}
				d.Reqs = &Requirements{Loc: Loc{p.emptyPrev()}, Items: []Type{}}
			}
		case p.variantsAhead():
			p.parseVariants(d, headEnd)
		default:
			d.Kind = TypeAlias
			brace := p.cur()
			d.Alias = p.appliedType(brace.Span.Start, p.parseType())
			if n := len(p.diags); brace.Kind == LBrace && n > 0 && p.diags[n-1].Span == brace.Span && p.diags[n-1].Fix != nil {
				// "type User = { id: String }": the type it is meant to be.
				if edits := p.diags[n-1].Fix.Edits; edits[0].NewText == "(" {
					edits[0].Span.Start = headEnd
					p.diags[n-1].Message = "a type with fields is written type " + d.Name.Text + "(String id, Int age)"
				}
			}
			if t := p.cur(); t.Kind == Bar {
				p.errorf(CodeUnexpectedToken, d.Alias.Span(), "a variant is a name with its fields in parentheses, Name or Name(Type field)")
				d.Variants = []*Variant{}
				d.Kind, d.Alias = TypeVariants, nil
				p.advance()
				p.moreVariants(d)
			}
		}
		if opaque != nil && (d.Kind == TypeAlias || d.Kind == TypeRequirements) {
			p.report(diag.Errorf(CodeOpaqueAlias, opaque.Span, "an alias cannot be opaque, since it is another name for the same type").
				WithNote("declare a type of its own: opaque type %s(...)", d.Name.Text))
			d.Opaque = false
		}
	case LBrace:
		p.oldTypeBody(d, headEnd)
	default:
		if open.Span.Start.Line == p.prevEnd.Line && (open.Kind == LowerIdent && open.Text != "deriving" || open.Kind == UpperIdent) {
			p.goType(start, d.Name.Text)
			return nil
		}
		single()
		d.Variants[0].Range = d.Name.Range
	}
	if before := p.prevEnd; d.Kind == TypeProduct && p.kind() == KwAs {
		if ext, span := p.externalName("Low as \"low\""); ext != nil {
			p.report(diag.Errorf(CodeExternalName, span, "only one of several variants has an external name").
				WithNote("a type with one variant is its fields outside the program, and its own name does not appear there").
				WithFix("remove it", p.replace(before, p.prevEnd, "")))
		}
	}
	if t := p.cur(); t.Kind == LowerIdent && t.Text == "deriving" {
		before := p.prevEnd
		p.advance()
		if lp := p.cur(); lp.Kind == LParen && p.closeOf[p.pos] > 0 {
			p.pos = p.closeOf[p.pos]
			p.advance()
		}
		p.report(diag.Errorf(CodeOldSyntax, p.spanFrom(t.Span.Start), "Kelp has no deriving clause; instances are derived automatically").
			WithFix("remove it", p.replace(before, p.prevEnd, "")))
	}
	d.Range = p.spanFrom(start)
	return d
}

// goType reports a type declared as in Go: "type User struct { ... }", "type
// Store interface { ... }" or "type Id string".
func (p *parser) goType(start diag.Pos, name string) {
	switch t := p.cur(); t.Text {
	case "struct":
		p.typeBody(foreign(t.Span, "a type with fields is written type %s(String id, Int age)", name), start, name, false)
	case "interface":
		p.skipped(foreign(t.Span, "what several types have in common is a class: class %s<a> { Float area(a value) }", name).
			WithNote("what a function needs from outside, such as a store or a clock, is an effect: effect %s { save(User user) }", name))
	default:
		from := p.pos
		p.skipConstruct()
		d := foreign(t.Span, "a type around another one has it in parentheses: type %s(String)", name)
		if text, ok := kelpType(p.toks[from:p.pos], false); ok && text != "" {
			d = d.WithFix("write "+name+"("+text+")", p.replace(p.toks[from-1].Span.End, p.prevEnd, "("+text+")"))
		}
		p.lesson(d, t.Span.Start, p.prevEnd)
	}
}

// variantsAhead reports whether the right side of "type T =" lists
// variants: it begins with "|", or with a name that is followed by "(", "|" or
// "as", or by types and a "|" on its line. Anything else is an alias.
func (p *parser) variantsAhead() bool {
	if p.kind() == Bar {
		return true
	}
	k := p.peek(1).Kind
	if p.kind() == UpperIdent && (k == UpperIdent || k == LowerIdent) {
		// "Circle Float | Dot": variants, with their fields as in Haskell.
		for i := p.pos + 1; p.toks[i].Kind != Newline && p.toks[i].Kind != EOF; i++ {
			if p.toks[i].Kind == Bar {
				return true
			}
		}
	}
	return p.kind() == UpperIdent && (k == LParen || k == Bar || k == KwAs || k == Assign && p.peek(2).Kind == String)
}

// parseVariants parses "A | B(T)" after "=". headEnd is the end of the
// declaration's name and type parameters.
func (p *parser) parseVariants(d *TypeDecl, headEnd diag.Pos) {
	d.Kind = TypeVariants
	d.Variants = []*Variant{}
	p.moreVariants(d)
	if len(d.Variants) != 1 {
		return
	}
	v := d.Variants[0]
	del := v.Name.Range.End
	p.report(diag.Errorf(CodeSingleVariant, v.Range, "a type with one variant has no \"=\": type %s%s", d.Name.Text, strings.TrimPrefix(p.textOf(v.Range), v.Name.Text)).
		WithFix("declare the type directly", diag.TextEdit{Span: p.textRange(headEnd, del)}))
	d.Kind = TypeProduct
}

// moreVariants parses variants separated by "|", the first of which may
// have one before it.
func (p *parser) moreVariants(d *TypeDecl) {
	for {
		doc := p.takeDoc()
		var bar diag.Span
		if t := p.cur(); t.Kind == Bar {
			p.advance()
			bar = t.Span
		}
		if p.kind() != UpperIdent {
			p.errExpected("a variant: Name or Name(Type field)")
			return
		}
		v := &Variant{Doc: doc, Bar: bar, Name: p.declName()}
		if p.kind() == LParen {
			v.Fields = p.variantFields(v.Name)
		}
		if eq := p.cur(); eq.Kind == Assign && p.peek(1).Kind == String {
			// "Low = "low"", as an enum of TypeScript or Python.
			p.advance()
			v.External = &StringLit{Loc: Loc{p.cur().Span}, Value: decodeString(p.cur().Text)}
			p.advance()
			p.lesson(foreign(p.spanFrom(eq.Span.Start), "the name of a variant outside the program is written with as: %s as %s", v.Name.Text, quoteString(v.External.Value)).
				WithFix("write as", p.replace(v.Name.Range.End, v.External.Range.Start, " as ")), eq.Span.Start, p.prevEnd)
		} else {
			v.External, _ = p.externalName(v.Name.Text + " as " + quoteString(strings.ToLower(v.Name.Text)))
		}
		v.Range = p.spanFrom(v.Name.Range.Start)
		d.Variants = append(d.Variants, v)
		if n := p.cur(); n.Kind == Comma && p.peek(1).Kind == UpperIdent {
			p.advance()
			p.lesson(foreign(n.Span, "variants are separated by |: type %s = A | B(Type field)", d.Name.Text).
				WithFix("write |", diag.TextEdit{Span: n.Span, NewText: " |"}), n.Span.Start, n.Span.End)
			continue
		}
		if n := p.cur(); v.Fields == nil && n.Span.Start.Line == p.prevEnd.Line && p.isFieldType(n) {
			var fields []string
			for k := p.kind(); (k == UpperIdent || k == LParen || k == LowerIdent && p.cur().Text != "deriving") && p.cur().Span.Start.Line == n.Span.Start.Line; k = p.kind() {
				fields = append(fields, p.textOf(p.parseType().Span()))
			}
			s := p.spanFrom(n.Span.Start)
			dg := foreign(s, "a variant has its fields in parentheses: %s(%s)", v.Name.Text, strings.Join(fields, ", "))
			if len(fields) == 1 {
				dg = dg.WithFix("use parentheses", p.replace(v.Range.End, s.End, "("+fields[0]+")"))
			} else {
				dg = foreign(s, "a variant has its fields in parentheses, and several fields have names: %s(Float width, Float height)", v.Name.Text)
			}
			p.lesson(dg, s.Start, s.End)
			if p.kind() == Bar {
				continue
			}
			return
		}
		if n := p.cur(); n.Kind == UpperIdent && n.Span.Start.Line == p.prevEnd.Line {
			p.report(diag.Errorf(CodeUnexpectedToken, n.Span, "expected \"|\" between variants, found %s", describe(n)).
				WithFix("insert |", p.insert(n.Span.Start, "| ")))
			continue
		}
		if p.kind() != Bar {
			return
		}
	}
}

// isFieldType reports whether t, after a variant's name, is rather the type of
// a field, "Circle Float", than a variant after a missing "|".
func (p *parser) isFieldType(t Token) bool {
	switch t.Kind {
	case LowerIdent:
		return t.Text != "deriving"
	case UpperIdent:
		switch t.Text {
		case "Int", "Float", "String", "Bool", "Char", "Byte", "Bytes", "Array", "Option", "Result", "Map", "Set":
			return true
		}
		return p.peek(1).Kind == Lt
	}
	return false
}

// variantFields parses the parenthesized fields of the variant or type
// called name; nil, after reporting them, for empty parentheses.
func (p *parser) variantFields(name *Name) []*FieldType {
	open := p.cur()
	nd := len(p.diags)
	fields := p.fieldList(RParen, true)
	span := p.spanFrom(open.Span.Start)
	if len(fields) == 0 {
		if len(p.diags) == nd {
			p.report(diag.Errorf(CodeEmptyParens, span, "without fields it is written without parentheses: %s", name.Text).
				WithFix("remove the parentheses", diag.TextEdit{Span: span}))
		}
		return nil
	}
	p.checkFields(fields, true)
	return fields
}

// fieldList parses a bracketed list of fields. declared allows external
// names.
func (p *parser) fieldList(closer Kind, declared bool) []*FieldType {
	open := p.advance()
	fields := []*FieldType{}
	p.withSkip(true, func() {
		p.commaList(closer, canStartType, func() { fields = append(fields, p.field(declared)) })
		p.expectClose(closer, open)
	})
	return fields
}

// checkFields reports fields of which some are named and some are not, and
// several unnamed fields in a declared type.
func (p *parser) checkFields(fields []*FieldType, declared bool) {
	var named, unnamed *FieldType
	for _, f := range fields {
		if f.Name != nil && named == nil {
			named = f
		}
		if f.Name == nil && unnamed == nil {
			unnamed = f
		}
	}
	switch {
	case named != nil && unnamed != nil:
		p.report(diag.Errorf(CodeMixedFields, unnamed.Range, "the fields of a product are all named or all unnamed; this one has no name").
			WithRelated(named.Range, "this field is named"))
	case declared && unnamed != nil && len(fields) > 1:
		p.report(diag.Errorf(CodeUnnamedFields, unnamed.Range, "with several fields, each one needs a name: Type name").
			WithNote("only a single field may be unnamed, as in Some(a); a tuple may have several"))
	}
}

// oldTypeBody reports and parses a type body in braces: fields "Type name"
// or variants.
func (p *parser) oldTypeBody(d *TypeDecl, headEnd diag.Pos) {
	open := p.cur()
	i := p.at(p.pos)
	j := p.closeOf[i]
	k1 := p.toks[min(i+1, len(p.toks)-1)]
	for n := i + 1; k1.Kind == Newline && n < len(p.toks); n++ {
		k1 = p.toks[n]
	}
	variants := false
	if k1.Kind == UpperIdent {
		p.withSkip(true, func() {
			switch p.peek(2).Kind {
			case LParen, Comma, RBrace:
				variants = true
			}
		})
	}
	nd := len(p.diags)
	toBrace := p.textRange(headEnd, open.Span.End)
	if !variants {
		d.Kind = TypeProduct
		fields := p.fieldList(RBrace, true)
		dg := diag.Errorf(CodeOldSyntax, open.Span, "a type's fields are written in parentheses: type %s(Type field, ...)", d.Name.Text)
		if len(fields) == 0 {
			fields = nil
			if j > 0 {
				dg = dg.WithFix("remove the braces", diag.TextEdit{Span: p.textRange(headEnd, p.prevEnd)})
			}
		} else if j > 0 && len(p.diags) == nd {
			dg = dg.WithFix("use parentheses", diag.TextEdit{Span: toBrace, NewText: "("}, diag.TextEdit{Span: p.toks[j].Span, NewText: ")"})
		}
		p.report(dg)
		d.Variants = []*Variant{{Loc: Loc{p.spanFrom(d.Name.Range.Start)}, Name: d.Name, Fields: fields}}
		return
	}
	d.Kind = TypeVariants
	d.Variants = []*Variant{}
	edits := []diag.TextEdit{{Span: toBrace, NewText: " ="}}
	p.advance()
	p.withSkip(true, func() {
		p.commaList(RBrace, func(k Kind) bool { return k == UpperIdent }, func() {
			v := &Variant{Doc: p.takeDoc(), Name: p.declName()}
			if p.kind() == LParen {
				v.Fields = p.variantFields(v.Name)
			}
			v.Range = p.spanFrom(v.Name.Range.Start)
			d.Variants = append(d.Variants, v)
			edits = append(edits, p.insert(v.Range.Start, "| "))
			if c := p.cur(); c.Kind == Comma {
				edits = append(edits, diag.TextEdit{Span: c.Span})
			}
		})
		p.expectClose(RBrace, open)
	})
	dg := diag.Errorf(CodeOldSyntax, open.Span, "a type's variants follow \"=\" and are separated by \"|\": type %s = A | B(Type field)", d.Name.Text)
	if len(d.Variants) == 1 {
		d.Kind = TypeProduct
		v := d.Variants[0]
		dg = diag.Errorf(CodeOldSyntax, open.Span, "a type with one variant has no braces: type %s%s", d.Name.Text, strings.TrimPrefix(p.textOf(v.Range), v.Name.Text))
		edits = []diag.TextEdit{{Span: p.textRange(headEnd, v.Name.Range.End)}, {Span: p.textRange(v.Range.End, p.prevEnd)}}
	} else if j > 0 {
		edits = append(edits, diag.TextEdit{Span: p.toks[j].Span})
	}
	if j > 0 && len(p.diags) == nd {
		dg = dg.WithFix("rewrite the declaration", edits...)
	}
	p.report(dg)
}

// typedName parses "Type", "Type name" and, when labels is set, "Type Name"
// (field names may be upper-case). A parameter that is not used has the name
// "_". The old "name: Type" shape is recovered
// silently, since the lexer reported the colon.
func (p *parser) typedName(labels bool) (Type, *Name) {
	start := p.cur().Span.Start
	t := p.parseType()
	if !labels {
		t = p.appliedType(start, t)
	}
	if tv, ok := t.(*TypeVar); ok && tv.Args == nil && p.colonBefore() {
		return p.parseType(), &Name{Loc: Loc{tv.Range}, Text: tv.Name}
	}
	// The name is on the type's line: inside parentheses the lexer drops
	// newlines, and a name on a later line is more likely the start of the
	// next declaration after an unclosed "(".
	n := p.cur()
	if n.Span.Start.Line != p.prevEnd.Line {
		return t, nil
	}
	switch {
	case n.Kind == LowerIdent || n.Kind == Underscore && !labels || labels && n.Kind == UpperIdent:
		p.advance()
		return t, &Name{Loc: Loc{n.Span}, Text: n.Text}
	case n.Kind == Underscore, n.Kind >= KwImport && n.Kind <= KwAbort && n.Kind != KwAs:
		p.nameExpected("a name")
		return t, &Name{Loc: Loc{n.Span}, Text: n.Text}
	}
	return t, nil
}

// field parses a field of a variant, or of an anonymous record or tuple
// type.
func (p *parser) field(declared bool) *FieldType {
	f := &FieldType{Doc: p.takeDoc()}
	start := p.cur().Span.Start
	f.Type, f.Name = p.typedName(true)
	if ext, span := p.externalName("String kind as \"type\""); ext != nil {
		switch {
		case !declared:
			p.errorf(CodeExternalName, span, "only the fields of a declared type have external names")
		case f.Name == nil:
			p.errorf(CodeExternalName, span, "only a named field has an external name")
		default:
			f.External = ext
		}
	}
	f.Range = p.spanFrom(start)
	return f
}

// externalName parses the "as "name"" after a field or variant, if there is
// one; span covers both words. example shows how it is written.
func (p *parser) externalName(example string) (ext *StringLit, span diag.Span) {
	as := p.cur()
	if as.Kind != KwAs {
		return nil, span
	}
	p.advance()
	t := p.cur()
	if t.Kind != String {
		p.errExpected("the external name, a string: " + example)
		return nil, span
	}
	p.advance()
	if strings.HasPrefix(t.Text, `"""`) {
		p.errorf(CodeExternalName, t.Span, "an external name is a one-line string")
	}
	return &StringLit{Loc: Loc{t.Span}, Value: decodeString(t.Text)}, p.spanFrom(as.Span.Start)
}

// parseParam parses "Type" or "Type name".
func (p *parser) parseParam() *Param {
	pr := &Param{Doc: p.takeDoc()}
	start := p.cur().Span.Start
	pr.Type, pr.Name = p.typedName(false)
	if n := p.cur(); pr.Name == nil && (n.Kind == LParen || n.Kind == LBracket) && n.Span.Start.Line == p.prevEnd.Line && p.closeOf[p.pos] > 0 {
		// "(Int, Int) (a, b)", a pattern where the name stands
		from := n.Span.Start
		for end := p.closeOf[p.pos]; p.pos <= end; {
			p.advance()
		}
		pr.Type, pr.apart = &BadType{Loc{p.spanFrom(start)}}, p.spanFrom(from)
	}
	if ar := p.cur(); ar.Kind == Arrow && pr.Name != nil {
		// "f(Show a => a x)"
		class := p.textOf(pr.Type.Span())
		p.advance()
		pr.Type, pr.Name = p.typedName(false)
		p.lesson(foreign(p.textRange(start, ar.Span.End), "what a type must have is a requirement, in brackets before the parameters: name[%s<a>](a value)", class), start, ar.Span.End)
	}
	if eq := p.cur(); eq.Kind == Assign {
		p.advance()
		p.parseExpr()
		p.lesson(foreign(p.spanFrom(eq.Span.Start), "a parameter has no default value").
			WithNote("give the shorter form a name of its own, or take one value of a type with fields: Options(...defaults, size = 3)"), eq.Span.Start, p.prevEnd)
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

// parseFunc parses "name[reqs](params) [{ body }]" after any result type.
// old holds requirements written in braces before the name.
func (p *parser) parseFunc(start diag.Pos, doc string, result Type, old *Requirements, ctx funcCtx) *FuncDecl {
	t := p.advance()
	d := &FuncDecl{Doc: doc, Result: result, Name: &Name{Loc: Loc{t.Span}, Text: t.Text}, Params: []*Param{}}
	if p.genericsAhead(p.pos) {
		p.generics()
	}
	d.Reqs = p.parseRequirements()
	p.moveReqs(old, d.Reqs, t.Span.Start, t.Span.End)
	if open, ok := p.expect(LParen); ok {
		p.commaList(RParen, canStartType, func() { d.Params = append(d.Params, p.parseParam()) })
		p.expectClose(RParen, open)
	}
	if p.kind() == Arrow || p.resultAhead() {
		p.oldResult(d, t.Span.Start)
	}
	p.throwsClause(d, t.Span.End)
	p.oldTrailers()
	if eq := p.cur(); eq.Kind == Assign {
		p.advance()
		x := p.parseExpr()
		if t := p.cur(); t.Kind == LowerIdent && t.Text == "where" {
			p.whereLesson()
			d.Range = p.spanFrom(start)
			return d
		}
		dg := foreign(eq.Span, "a function has a block body: %s(Type param) { ... }", t.Text)
		if p.kind() == Newline || p.kind() == EOF {
			dg = dg.WithFix("use a block", p.replace(eq.Span.Start, x.Span().Start, "{ "), p.insert(x.Span().End, " }"))
		}
		p.lesson(dg, eq.Span.Start, eq.Span.End)
	}
	if p.kind() == LBrace {
		d.Body = p.functionBody()
	}
	if ctx == ctxOp {
		if d.Reqs != nil {
			p.errorf(CodeUnexpectedToken, d.Reqs.Range, "an effect operation has no requirements")
			d.Reqs = nil
		}
		if d.Body != nil {
			p.errorf(CodeUnexpectedToken, d.Body.Range, "an effect operation has no body")
			d.Body = nil
		}
	}
	p.listedTypeVars(d)
	if d.Body != nil {
		for _, pr := range d.Params {
			if pr.Name == nil {
				d := diag.Errorf(CodeMissingParamName, pr.Range, "this parameter needs a name, since the function has a body: Type name")
				switch pr.Type.(type) {
				case *TupleType, *RecordType, *BadType:
					d = d.WithNote("a function takes nothing apart in its parameters: name the whole, and write (a, b) = name in the body")
					pr.Type = &BadType{Loc{pr.Range}} // those who call it are not wrong
				}
				p.report(d)
			}
		}
	} else {
		for _, pr := range d.Params {
			if pr.apart.IsValid() {
				p.report(diag.Errorf(CodeMissingParamName, pr.apart, "a name stands after the type of a parameter, not a pattern"))
			}
		}
	}
	d.Range = p.spanFrom(start)
	return d
}

// listedTypeVars reports type variables among the requirements of a function, as other
// languages declare them: name[Clock, a, r](a value, fn[r]() action). A bare name
// there is the row variable, so one that is the type of a value is surely meant as
// this habit has it.
func (p *parser) listedTypeVars(d *FuncDecl) {
	if d.Reqs == nil {
		return
	}
	ofValues := map[string]bool{}
	var value func(Type)
	value = func(t Type) {
		switch t := t.(type) {
		case *TypeVar:
			if len(t.Args) == 0 {
				ofValues[t.Name] = true
			}
		case *ParenType:
			value(t.Inner)
		case *TypeName:
			if n := t.Name.String(); n == "Array" || n == "Option" || n == "Result" {
				for _, a := range t.Args {
					value(a)
				}
			}
		case *TupleType:
			for _, e := range t.Elems {
				value(e)
			}
		case *RecordType:
			for _, f := range t.Fields {
				value(f.Type)
			}
		case *FuncType:
			value(t.Result)
			for _, q := range t.Params {
				value(q)
			}
		}
	}
	value(d.Result)
	for _, q := range d.Params {
		value(q.Type)
	}
	var names, keep []string
	for _, i := range d.Reqs.Items {
		if v, ok := i.(*TypeVar); ok && len(v.Args) == 0 && ofValues[v.Name] {
			names = append(names, v.Name)
		} else {
			keep = append(keep, p.textOf(i.Span()))
		}
	}
	if len(names) == 0 {
		return
	}
	text := ""
	if len(keep) > 0 {
		text = "[" + strings.Join(keep, ", ") + "]"
	}
	s := d.Reqs.Range
	p.lesson(foreign(s, "type variables are not declared: every lower-case name in a type is one").
		WithNote("the brackets list effects, classes and at most one row variable, for what an action needs; %s here means the type of a value", strings.Join(names, " or ")).
		WithFix("leave "+strings.Join(names, " and ")+" out", diag.TextEdit{Span: s, NewText: text}), s.Start, s.End)
}

// functionBody parses a block that is the whole body of a function.
func (p *parser) functionBody() *Block {
	old := p.bodyEnd
	p.bodyEnd = p.closeOf[p.pos]
	b := p.parseBlock()
	p.bodyEnd = old
	return b
}

// resultAhead reports whether a result type follows the parameters, as in Go
// or, after a colon, in TypeScript.
func (p *parser) resultAhead() bool {
	if p.cur().Span.Start.Line != p.prevEnd.Line || !p.colonBefore() && p.kind() != UpperIdent && p.kind() != LParen {
		return false
	}
	i := p.typeEnd(p.pos)
	return i > 0 && p.toks[i].Kind == LBrace && p.toks[i].Span.Start.Line == p.prevEnd.Line
}

// throwsClause reports "throws E" after the parameters; end is the end of the
// function's name.
func (p *parser) throwsClause(d *FuncDecl, end diag.Pos) {
	t := p.cur()
	if t.Kind != LowerIdent || t.Text != "throws" && t.Text != "raises" || !canStartType(p.peek(1).Kind) || t.Span.Start.Line != p.prevEnd.Line {
		return
	}
	from := p.prevEnd
	p.advance()
	e := p.textOf(p.parseType().Span())
	dg := foreign(t.Span, "how a function can fail is one of its requirements, before the parameters: %s[Fail<%s>](...)", d.Name.Text, e)
	if d.Reqs == nil {
		dg = dg.WithFix("write the requirement", p.insert(end, "[Fail<"+e+">]"), p.replace(from, p.prevEnd, ""))
	}
	p.lesson(dg, t.Span.Start, p.prevEnd)
}

// oldResult reports and takes over a result type written after the
// parameters, "-> T", ": T" or "T"; name is where the function's name starts.
func (p *parser) oldResult(d *FuncDecl, name diag.Pos) {
	from := p.prevEnd
	arrow := p.cur()
	if arrow.Kind == Arrow {
		p.advance()
	}
	nd := len(p.diags)
	var t Type
	if p.isOldUnit(p.pos) {
		p.advance()
	} else if t = p.parseType(); d.Result == nil {
		if _, unit := t.(*UnitType); unit {
			t = nil
		}
	}
	dg := diag.Errorf(CodeOldSyntax, arrow.Span, "the result type is written before the name: Type %s(...); nothing is written when nothing is returned", d.Name.Text)
	if len(p.diags) == nd && d.Result == nil {
		edits := []diag.TextEdit{{Span: p.textRange(from, p.prevEnd)}}
		if t != nil {
			edits = append(edits, p.insert(name, p.textOf(t.Span())+" "))
		}
		dg = dg.WithFix("move the result type", edits...)
		p.lesson(dg, from, p.prevEnd)
	} else {
		p.report(dg)
	}
	// The type stays out of the tree, since its place there is before the
	// name.
	if t != nil && d.Result == nil {
		d.Result = &BadType{Loc{p.textRange(name, name)}}
	}
}

// oldTrailers reports and skips an effect row after "!" or a "where"
// clause following a function's parameters.
func (p *parser) oldTrailers() {
	if p.kind() == Bang {
		p.skipOldRow()
	}
	if t := p.cur(); t.Kind == LowerIdent && t.Text == "where" && t.Span.Start.Line == p.prevEnd.Line {
		p.oldWhere("class constraints are requirements, written in brackets before the parameters: name[Show<a>](...)")
	}
}

func (p *parser) oldWhere(msg string) {
	t := p.advance()
	for p.kind() == UpperIdent {
		p.typeName()
		if p.kind() != Comma || p.peek(1).Kind != UpperIdent {
			break
		}
		p.advance()
	}
	p.errorf(CodeOldSyntax, p.spanFrom(t.Span.Start), "%s", msg)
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
	p.errorf(CodeOldSyntax, p.spanFrom(bang.Span.Start), "effects are requirements, written in brackets before the parameters: name[Users](...) or B fn[Users](A)")
}

func (p *parser) parseEffect(start diag.Pos, doc string) Decl {
	p.advance()
	d := &EffectDecl{Doc: doc}
	d.Name = p.declName()
	d.Params = p.typeParams()
	d.Ops = p.funcMembers(ctxOp, "an operation: Result name(Type, ...), or name(Type, ...) when it returns nothing")
	d.Range = p.spanFrom(start)
	return d
}

// funcMembers parses the operations of an effect or the methods of a class.
func (p *parser) funcMembers(ctx funcCtx, what string) []*FuncDecl {
	fs := []*FuncDecl{}
	open, ok := p.expect(LBrace)
	if !ok {
		return fs
	}
	p.withSkip(true, func() {
		p.commaList(RBrace, canStartType, func() {
			doc := p.takeDoc()
			s := p.cur().Span.Start
			var old *Requirements
			if p.kind() == LBrace && p.oldReqsAt(p.pos) {
				old = p.requirementList(RBrace)
			}
			if t := p.cur(); (t.Kind == KwFn || t.Text == "func" || t.Text == "function" || t.Text == "def") && p.peek(1).Kind == LowerIdent {
				form := "User find(String id)"
				if ctx == ctxMethod {
					form = "Float area(a value)"
				}
				p.skipped(foreign(t.Span, "an operation or a method has its result type first and no \"%s\": %s", t.Text, form))
				return
			}
			var result Type
			if k := p.peek(1).Kind; p.kind() != LowerIdent || k != LParen && k != LBracket {
				result = p.parseResult()
			}
			if k := p.peek(1).Kind; p.kind() != LowerIdent || k != LParen && k != LBracket {
				if p.kind() == LowerIdent {
					p.advance()
				}
				p.errExpected(what)
				return
			}
			fs = append(fs, p.parseFunc(s, doc, result, old, ctx))
		})
		p.expectClose(RBrace, open)
	})
	return fs
}

func (p *parser) parseClass(start diag.Pos, doc string, old *Requirements) Decl {
	kw := p.advance()
	d := &ClassDecl{Doc: doc}
	d.Name = p.declName()
	if t := p.cur(); t.Span.Start.Line == p.prevEnd.Line && (t.Kind == LowerIdent || t.Kind == LBrace || t.Kind == LParen) {
		// Haskell's "class Priced a where", or a class of objects.
		p.skipped(foreign(t.Span, "a class has its type parameter in angle brackets and its methods in braces: class %s<a> { Int price(a item) }", d.Name.Text).
			WithNote("a class says what several types can do, as in Haskell; a kind of object with fields is a type, type %s(String id, Int count), and its methods are functions that take one", d.Name.Text))
		return nil
	}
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
	head := p.prevEnd
	d.Reqs = p.parseRequirements()
	p.moveReqs(old, d.Reqs, kw.Span.Start, head)
	d.Methods = p.funcMembers(ctxMethod, "a method: Result name(Type param, ...), or name(Type param, ...) when it returns nothing")
	d.Range = p.spanFrom(start)
	return d
}

func (p *parser) parseInstance(start diag.Pos, doc string, old *Requirements) Decl {
	kw := p.advance()
	d := &InstanceDecl{Doc: doc}
	if p.kind() != UpperIdent {
		p.errExpected("the class name, as in instance Show<Int>")
		s := p.emptyPrev()
		d.Class = &QualName{Loc: Loc{s}, NameSpan: s}
		d.Type = &BadType{Loc{s}}
	} else {
		d.Class = p.qualName()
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
			if t := p.cur(); (t.Kind == UpperIdent || t.Kind == LParen) && t.Span.Start.Line == p.prevEnd.Line {
				ty := "User"
				if i := p.typeEnd(p.pos); i > 0 {
					if text, ok := kelpType(p.toks[p.pos:i], false); ok && text != "" {
						ty = text
					}
				}
				p.skipped(foreign(t.Span, "an instance has its type in angle brackets and its methods in braces: instance %s<%s> { name(value) { ... } }", d.Class, ty))
				return nil
			}
			p.errExpected("\"<\" and the instance type")
			d.Type = &BadType{Loc{p.emptyPrev()}}
		}
	}
	head := p.prevEnd
	d.Reqs = p.parseRequirements()
	p.moveReqs(old, d.Reqs, kw.Span.Start, head)
	if t := p.cur(); t.Kind == LowerIdent && t.Text == "where" {
		p.oldWhere("an instance's context is written as requirements after its head: instance Show<Option<a>>[Show<a>]")
	}
	d.Methods = []*InstanceMethod{}
	if k := p.kind(); k == Newline || k == EOF {
		d.Derived = true
	} else if open, ok := p.expect(LBrace); ok {
		p.withSkip(true, func() {
			p.commaList(RBrace, func(k Kind) bool { return k == LowerIdent }, func() {
				d.Methods = append(d.Methods, p.parseInstanceMethod())
			})
			p.expectClose(RBrace, open)
		})
	}
	d.Range = p.spanFrom(start)
	return d
}

func (p *parser) parseInstanceMethod() *InstanceMethod {
	doc := p.takeDoc()
	t := p.advance()
	m := &InstanceMethod{Doc: doc, Name: &Name{Loc: Loc{t.Span}, Text: t.Text}, Params: []*Name{}}
	if open, ok := p.expect(LParen); ok {
		typed := false
		p.commaList(RParen, func(k Kind) bool { return canStartType(k) || k == Underscore }, func() {
			n := p.cur()
			if n.Kind == LowerIdent || n.Kind == Underscore {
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

// qualName parses "Name" or "Q.Name"; the qualifier is always upper-case
// and the name may be of either case.
func (p *parser) qualName() *QualName {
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
