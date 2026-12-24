package check

import (
	"strings"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// The pipe x |> f(y) of earlier versions and of other languages is no part of
// Kelp. It is still read, and checked as the call f(x, y) that it stood for, so
// that one error can say how all of it is written now.

// pipeName says what a pipe is written as: the name after a dot, or "" for an
// ordinary call.
type pipeName struct {
	call *syntax.Call
	name string
}

// inferPipe checks a pipe as the call it stands for.
func (c *checker) inferPipe(x *ctx, p *syntax.Pipe) (core.Expr, types.Type) {
	left := &syntax.Arg{Loc: syntax.Loc{Range: p.Left.Span()}, Value: p.Left}
	e := &syntax.Call{Loc: p.Loc, Fn: p.Right, Args: []*syntax.Arg{left}}
	if call, ok := p.Right.(*syntax.Call); ok {
		e = &syntax.Call{Loc: p.Loc, Fn: call.Fn, TypeArgs: call.TypeArgs, Spread: call.Spread, Args: append([]*syntax.Arg{left}, call.Args...)}
	}
	if c.pipes == nil {
		c.pipes = map[*syntax.Pipe]*pipeName{}
	}
	n := &pipeName{call: e}
	c.pipes[p] = n
	if id, ok := e.Fn.(*syntax.Ident); ok && !id.Name.IsUpper() && c.quals[id.Name.Qualifier] == nil && stdIndex()[id.Name.Qualifier].first[id.Name.Name] {
		// After a dot it needs no import.
		n.name = id.Name.Name
		sel := &syntax.Select{Loc: syntax.Loc{Range: p.Left.Span()}, X: p.Left, Name: id.Name.Name, NameSpan: id.Name.NameSpan}
		return c.inferCall(x, &syntax.Call{Loc: p.Loc, Fn: sel, Args: e.Args[1:]})
	}
	return c.inferCall(x, e)
}

// pipeCalled notes the function that a pipe turned out to call, for the time
// when all types are known.
func (c *checker) pipeCalled(x *ctx, e *syntax.Call, ent *valueEnt, out core.Expr) {
	for _, p := range c.pipes {
		if p.call != e {
			continue
		}
		call, ok := out.(*core.Call)
		if !ok {
			return
		}
		name, at, t := ent.q.Name, *x, core.TypeOf(call.Args[0])
		if ent.kind == valMethod {
			name = ent.method.Name
		}
		x.b.late = append(x.b.late, func() {
			if found := c.meanings(&at, types.Zonk(t), name); len(found) == 1 && found[0].ent != nil && found[0].ent.key() == ent.key() {
				p.name = name
			}
		})
	}
}

// noPipes reports the pipes of the module, each chain once.
func (c *checker) noPipes() {
	for _, p := range c.outerPipes(c.mod.Span()) {
		text, whole := c.pipeText(p)
		if AllowPipes {
			if OnPipe != nil {
				OnPipe(c.name, p, text, whole)
			}
			continue
		}
		d := diag.Errorf(syntax.CodeOldSyntax, p.Range, "Kelp has no |>: a function of a value is called after a dot, x.f(y), and any other in parentheses, f(x, y)")
		if len(text) <= 80 && !strings.Contains(text, "\n") {
			d = d.WithNote("write %s", text)
		}
		if whole {
			d = d.WithFix("write it without |>", diag.TextEdit{Span: p.Range, NewText: text})
		}
		c.add(d)
	}
}

// outerPipes are the pipes inside a span that are in no other one there.
func (c *checker) outerPipes(s diag.Span) []*syntax.Pipe {
	var out []*syntax.Pipe
	for _, p := range c.mod.Pipes {
		if c.pipes[p] == nil || !within(p.Range, s) {
			continue
		}
		inside := false
		for _, o := range c.mod.Pipes {
			inside = inside || o != p && c.pipes[o] != nil && within(o.Range, s) && within(p.Range, o.Range)
		}
		if !inside {
			out = append(out, p)
		}
	}
	return out
}

// textWithout is the source at a span with its pipes written as calls. whole is
// false when a comment would be lost.
func (c *checker) textWithout(s diag.Span) (text string, whole bool) {
	var b strings.Builder
	at, whole := s.Start, true
	for _, p := range c.outerPipes(s) {
		b.WriteString(c.mod.Text(diag.Span{Start: at, End: p.Range.Start}))
		inner, ok := c.pipeText(p)
		b.WriteString(inner)
		at, whole = p.Range.End, whole && ok
	}
	b.WriteString(c.mod.Text(diag.Span{Start: at, End: s.End}))
	return b.String(), whole
}

func (c *checker) pipeText(p *syntax.Pipe) (text string, whole bool) {
	left, ok := c.textWithout(p.Left.Span())
	between := c.mod.Text(diag.Span{Start: p.Left.Span().End, End: p.Right.Span().Start})
	fn, args := p.Right, ""
	argsOK := true
	call, isCall := p.Right.(*syntax.Call)
	if isCall {
		fn = call.Fn
		args, argsOK = c.textWithout(diag.Span{File: call.Span().File, Start: call.Fn.Span().End, End: call.Span().End})
	}
	n := c.pipes[p]
	if n != nil && n.name != "" && beforeDot(p.Left) {
		if args == "" {
			args = "()"
		}
		if !strings.Contains(between, "//") {
			between = "|>"
		}
		return left + strings.Replace(between, "|>", ".", 1) + n.name + args, ok && argsOK
	}
	f, fOK := c.textWithout(fn.Span())
	if _, ok := fn.(*syntax.Lambda); ok {
		f = "(" + f + ")"
	}
	whole = ok && argsOK && fOK && !strings.Contains(between, "//")
	if inner := stripParens(p.Left); inner != p.Left {
		left, _ = c.textWithout(inner.Span())
	}
	if !isCall || len(call.Args) == 0 {
		return f + "(" + left + ")", whole
	}
	rest, _ := strings.CutPrefix(args, "(")
	return f + "(" + left + ", " + strings.TrimLeft(rest, " \n"), whole
}

// beforeDot reports whether x reads well in front of a dot: a name, a field, a
// call, a text or an array.
func beforeDot(x syntax.Expr) bool {
	switch x := x.(type) {
	case *syntax.Ident:
		return !x.Name.IsUpper()
	case *syntax.Select:
		return beforeDot(x.X)
	case *syntax.Call, *syntax.Pipe, *syntax.StringLit, *syntax.InterpString, *syntax.Array:
		return true
	}
	return false
}
