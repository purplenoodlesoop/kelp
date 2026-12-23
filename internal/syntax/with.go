package syntax

import "kelp/internal/diag"

// A step "with f(x)" or "with name = f(x)" gives the rest of the block to f as its
// last argument (SPEC.md section 6). The parser writes the call out, so that nothing
// after it knows of the step but the formatter (Lambda.With). "with" is no
// reserved word: a step begins so only before the name of a function or before
// a binding, which cannot follow a name.

// withStmt is a step "with" until the block ends (nestWith).
type withStmt struct {
	Loc
	call   *Call
	lambda *Lambda
	bad    bool // reported: what is missing is not said again
}

func (*withStmt) stmtNode() {}

// atWith reports whether a step "with" begins here; eq is the index of the "=" of
// the step, or -1.
func (p *parser) atWith(eq int) bool {
	t := p.cur()
	if t.Kind != LowerIdent || t.Text != "with" {
		return false
	}
	if eq >= 0 {
		return eq > p.pos+1
	}
	// "with of(x)" calls a function that has the name of another language's operator.
	name, open := p.peek(1), p.peek(2)
	calls := name.Kind == LowerIdent && open.Kind == LParen && open.Span.Start == name.Span.End && name.Span.Start.Line == t.Span.End.Line
	return calls || p.heads(t)
}

// parseWith parses a step "with".
func (p *parser) parseWith(eq int) Stmt {
	kw := p.advance()
	nd := len(p.diags)
	p.enter() // left at the end of the block, whose steps below are inside this one
	lambda := &Lambda{Params: []*LambdaParam{}, With: true}
	name, lt, minus := p.cur(), p.peek(1), p.peek(2)
	switch {
	case eq >= 0:
		start := p.cur().Span.Start
		b := &LambdaParam{}
		b.Type, b.Pattern = p.leftSide(eq)
		b.Range = p.spanFrom(start)
		lambda.Params = append(lambda.Params, b)
		p.expect(Assign)
	case name.Kind == LowerIdent && lt.Kind == Lt && minus.Kind == Minus && lt.Span.End == minus.Span.Start:
		p.advance()
		p.advance()
		p.advance()
		s := p.textRange(lt.Span.Start, minus.Span.End)
		p.lesson(foreign(s, "what \"with\" binds is written with =: with %s = ...", name.Text).
			WithFix("write =", diag.TextEdit{Span: s, NewText: "="}), s.Start, s.End)
		lambda.Params = append(lambda.Params, &LambdaParam{Loc: Loc{name.Span}, Pattern: &VarPat{Loc: Loc{name.Span}, Name: name.Text}})
	}
	x := p.parseExpr()
	w := &withStmt{lambda: lambda}
	w.Range = p.spanFrom(kw.Span.Start)
	c, ok := x.(*Call)
	if up, isName := constructed(c); !ok || isName {
		c = &Call{Fn: x, Args: []*Arg{}}
		if w.bad = len(p.diags) > nd; !w.bad {
			w.bad = true
			d := diag.Errorf(CodeWith, x.Span(), "\"with\" needs a call, which gets the rest of the block as its last argument: with f(x)")
			switch _, sel := x.(*Select); {
			case isName:
				d = d.WithNote("%s builds a value; it takes no action", up)
			case callable(x) || sel:
				d = d.WithFix("write the call", p.insert(x.Span().End, "()"))
			default:
				d = d.WithNote("bind other values on a line of their own, before it")
			}
			p.report(d)
		}
	}
	w.bad = w.bad || len(p.diags) > nd
	w.call = &Call{Loc: w.Loc, Fn: c.Fn, TypeArgs: c.TypeArgs, Spread: c.Spread,
		Args: append(c.Args[:len(c.Args):len(c.Args)], &Arg{Loc: w.Loc, Value: lambda})}
	lambda.Loc = w.Loc
	return w
}

// constructed returns the name of the type or variant that a call builds.
func constructed(c *Call) (string, bool) {
	if c == nil {
		return "", false
	}
	id, ok := c.Fn.(*Ident)
	if !ok || !id.Name.IsUpper() {
		return "", false
	}
	return id.Name.Name, true
}

// afterWith answers what other languages write after the call of a "with", and
// reports whether it did: a name for the value, and braces around the rest.
func (p *parser) afterWith(w *withStmt) bool {
	t := p.cur()
	if t.Span.Start.Line != p.prevEnd.Line {
		return false
	}
	from := p.prevEnd
	switch {
	case t.Kind == KwAs && p.peek(1).Kind == LowerIdent && len(w.lambda.Params) == 0:
		p.advance()
		name := p.advance()
		end := name.Span.End
		if p.colonBefore() {
			end = p.cur().Span.Start
			for end.Offset > name.Span.End.Offset && p.src[end.Offset-1] != ':' {
				end.Offset--
				end.Col--
			}
		}
		at := w.call.Fn.Span().Start
		p.lesson(foreign(name.Span, "\"with\" has the name before the call: with %s = %s", name.Text, p.textOf(p.textRange(at, from))).
			WithFix("move the name", p.insert(at, name.Text+" = "), p.replace(from, end, "")), t.Span.Start, p.cur().Span.End)
		w.lambda.Params = append(w.lambda.Params, &LambdaParam{Loc: Loc{name.Span}, Pattern: &VarPat{Loc: Loc{name.Span}, Name: name.Text}})
		w.Range.End = name.Span.End
		w.call.Loc, w.lambda.Loc, w.call.Args[len(w.call.Args)-1].Loc = w.Loc, w.Loc, w.Loc
	case t.Kind == LBrace:
		p.parseBlock()
		p.lesson(diag.Errorf(CodeWith, t.Span, "\"with\" has no braces: it gets what follows, up to the end of the block that it stands in"), t.Span.Start, p.prevEnd)
	default:
		return false
	}
	w.bad = true
	return true
}
