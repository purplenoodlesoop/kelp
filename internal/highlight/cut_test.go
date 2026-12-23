package highlight

import (
	"kelp/internal/syntax"
)

// cut is a piece of a file, as it stands in a text about Kelp: the parts of
// the file between its offsets, two at a time, with a line "..." between them.
type cut struct {
	what string
	at   []int
}

// cutter takes a file apart into the pieces that people quote.
type cutter struct {
	src  string
	cuts []cut
}

func cutsOf(name string, src []byte) []cut {
	m, _ := syntax.Parse(name, src)
	c := &cutter{src: string(src)}
	for _, d := range m.Decls {
		c.decl(d)
	}
	return c.cuts
}

func (c *cutter) add(what string, at ...int) { c.cuts = append(c.cuts, cut{what, at}) }

func (c *cutter) node(what string, n syntax.Node) {
	s := n.Span()
	c.add(what, s.Start.Offset, s.End.Offset)
}

func (c *cutter) word(what string, t syntax.Type) {
	if _, ok := t.(*syntax.TypeVar); !ok && t != nil {
		c.node(what, t)
	}
}

func (c *cutter) decl(d syntax.Decl) {
	c.node("declaration", d)
	switch d := d.(type) {
	case *syntax.ConstDecl:
		c.expr(d.Value)
	case *syntax.FuncDecl:
		c.function(d, "signature")
	case *syntax.EffectDecl:
		for _, f := range d.Ops {
			c.function(f, "member")
		}
	case *syntax.ClassDecl:
		for _, f := range d.Methods {
			c.function(f, "member")
		}
	case *syntax.InstanceDecl:
		for _, f := range d.Methods {
			c.node("method", f)
			c.block(f.Body, f.Range.Start.Offset, f.Range.End.Offset)
		}
	}
}

func (c *cutter) function(d *syntax.FuncDecl, what string) {
	// The names that a text about a function puts between its words.
	if d.Reqs != nil {
		for _, r := range d.Reqs.Items {
			c.word("requirement", r)
		}
	}
	c.word("type", d.Result)
	for _, p := range d.Params {
		c.word("type", p.Type)
	}
	from, to := d.Range.Start.Offset, d.Range.End.Offset
	if d.Body == nil {
		c.add(what, from, to)
		return
	}
	at := d.Body.Range.Start.Offset
	for c.src[at-1] == ' ' {
		at--
	}
	c.add(what, from, at)
	c.block(d.Body, from, to)
}

// block cuts what is in a block, and the text from..to around it with the
// steps between its first and last left out.
func (c *cutter) block(b *syntax.Block, from, to int) {
	if b == nil {
		return
	}
	var steps []syntax.Node
	for _, s := range b.Stmts {
		steps = append(steps, s)
		switch s := s.(type) {
		case *syntax.BindStmt:
			c.expr(s.Value)
		case *syntax.ExprStmt:
			c.expr(s.X)
		}
	}
	if b.Result != nil {
		steps = append(steps, b.Result)
		c.expr(b.Result)
	}
	if len(steps) < 2 {
		return
	}
	first, last := steps[0].Span(), steps[len(steps)-1].Span()
	c.add("steps", first.Start.Offset, last.End.Offset)
	if len(steps) > 2 {
		c.add("elided", from, first.End.Offset, last.Start.Offset, to)
		c.add("elided steps", first.Start.Offset, first.End.Offset, last.Start.Offset, last.End.Offset)
	}
}

func (c *cutter) exprs(xs ...syntax.Expr) {
	for _, x := range xs {
		c.expr(x)
	}
}

func (c *cutter) expr(x syntax.Expr) {
	switch x := x.(type) {
	case nil, *syntax.Ident, *syntax.IntLit, *syntax.FloatLit, *syntax.CharLit, *syntax.StringLit, *syntax.BoolLit, *syntax.UnitLit:
		return // one word, which tells nothing
	case *syntax.Block:
	case *syntax.Lambda:
		if !x.With { // the step stands for it
			c.node("expression", x)
		}
	default:
		c.node("expression", x)
	}
	switch x := x.(type) {
	case *syntax.InterpString:
		c.exprs(x.Exprs...)
	case *syntax.Call:
		if fn, ok := x.Fn.(*syntax.Select); ok {
			c.expr(fn.X) // "a.b" of a call "a.b()" is nothing that one quotes
		} else {
			c.expr(x.Fn)
		}
		c.expr(x.Spread)
		for _, a := range x.Args {
			c.expr(a.Value)
		}
	case *syntax.Lambda:
		c.expr(x.Body)
	case *syntax.Block:
		c.block(x, x.Range.Start.Offset, x.Range.End.Offset)
	case *syntax.If:
		c.exprs(x.Cond, x.Then, x.Else)
	case *syntax.Match:
		c.expr(x.Scrutinee)
		if n := len(x.Arms); n > 1 {
			c.add("arms", x.Arms[0].Span().Start.Offset, x.Arms[n-1].Span().End.Offset)
		}
		for _, a := range x.Arms {
			c.node("arm", a)
			switch a := a.(type) {
			case *syntax.PatternArm:
				c.exprs(a.Guard, a.Body)
			case *syntax.OpArm:
				c.expr(a.Body)
			case *syntax.ElseArm:
				c.expr(a.Body)
			}
		}
	case *syntax.RecordLit:
		c.expr(x.Spread)
		for _, f := range x.Fields {
			c.expr(f.Value)
		}
	case *syntax.Select:
		c.expr(x.X)
	case *syntax.Tuple:
		c.exprs(x.Elems...)
	case *syntax.Array:
		c.exprs(x.Elems...)
	case *syntax.Paren:
		c.expr(x.Inner)
	case *syntax.Pipe:
		c.exprs(x.Left, x.Right)
	case *syntax.Binary:
		c.exprs(x.Left, x.Right)
	case *syntax.Unary:
		c.expr(x.X)
	case *syntax.Abort:
		c.expr(x.Value)
	}
}
