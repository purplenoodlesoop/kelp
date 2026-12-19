package syntax

import (
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

// format prints a module in canonical layout: imports, then declarations
// separated by blank lines (a signature and the definition of the same
// name stay together); blocks, effect, class, instance, match and handler
// bodies one item per line with trailing commas; records, data bodies and
// argument lists on one line. Comments are not preserved. Parentheses come
// only from Paren nodes, so the printed text parses back to the same tree.
func format(w io.Writer, m *Module) error {
	pr := &printer{}
	for i := range m.Imports {
		pr.imp(&m.Imports[i])
		pr.nl()
	}
	for i, d := range m.Decls {
		if i > 0 || len(m.Imports) > 0 {
			if !sigThenDef(m.Decls, i) {
				pr.nl()
			}
		}
		pr.decl(d)
		pr.nl()
	}
	_, err := io.WriteString(w, pr.b.String())
	return err
}

func sigThenDef(ds []Decl, i int) bool {
	if i == 0 {
		return false
	}
	s, ok1 := ds[i-1].(*SigDecl)
	d, ok2 := ds[i].(*DefDecl)
	return ok1 && ok2 && s.Name != nil && d.Name != nil && s.Name.Text == d.Name.Text
}

type printer struct {
	b   strings.Builder
	ind int
}

func (p *printer) s(parts ...string) {
	for _, x := range parts {
		p.b.WriteString(x)
	}
}

func (p *printer) nl() {
	p.b.WriteByte('\n')
	for i := 0; i < p.ind; i++ {
		p.b.WriteString("  ")
	}
}

// quoteString renders s as a Kelp string literal.
func quoteString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '\\':
			b.WriteString(`\\`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\t':
			b.WriteString(`\t`)
		case r == utf8.RuneError && size == 1:
			b.WriteByte(s[i])
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\u{%x}`, r)
		default:
			b.WriteString(s[i : i+size])
		}
		i += size
	}
	b.WriteByte('"')
	return b.String()
}

func (p *printer) imp(im *Import) {
	if im.Kind == ImportGo {
		p.s("import go ", quoteString(im.Path), " as ", im.Alias)
		return
	}
	p.s("import ", im.Path)
	if im.Alias != "" {
		p.s(" as ", im.Alias)
	}
	if im.Kind == ImportNames {
		p.s(" (")
		for i, n := range im.Names {
			if i > 0 {
				p.s(", ")
			}
			p.s(n.Text)
		}
		p.s(")")
	}
}

func nameText(n *Name) string {
	if n == nil {
		return "_"
	}
	return n.Text
}

func (p *printer) export(e bool) {
	if e {
		p.s("export ")
	}
}

func (p *printer) params(ps []*TypeParam) {
	if ps == nil {
		return
	}
	p.s("<")
	for i, t := range ps {
		if i > 0 {
			p.s(", ")
		}
		p.s(t.Name)
	}
	p.s(">")
}

func (p *printer) constraints(cs []*Constraint) {
	for i, c := range cs {
		if i > 0 {
			p.s(", ")
		}
		p.qual(c.Class)
		p.s("<")
		p.typ(c.Type)
		p.s(">")
	}
}

func (p *printer) qual(q *QualName) {
	if q == nil {
		p.s("_")
		return
	}
	p.s(q.String())
}

// body prints "{", then each item on its own line followed by a comma,
// then "}"; an empty body is "{}".
func (p *printer) body(n int, item func(i int)) {
	if n == 0 {
		p.s("{}")
		return
	}
	p.s("{")
	p.ind++
	for i := 0; i < n; i++ {
		p.nl()
		item(i)
		p.s(",")
	}
	p.ind--
	p.nl()
	p.s("}")
}

func (p *printer) decl(d Decl) {
	switch d := d.(type) {
	case *TypeAliasDecl:
		p.export(d.Export)
		p.s("type ", nameText(d.Name))
		p.params(d.Params)
		p.s(" = ")
		p.typ(d.Type)
	case *DataDecl:
		p.export(d.Export)
		p.s("data ", nameText(d.Name))
		p.params(d.Params)
		if len(d.Ctors) == 0 {
			p.s(" {}")
		} else {
			p.s(" { ")
			for i, c := range d.Ctors {
				if i > 0 {
					p.s(", ")
				}
				p.s(nameText(c.Name))
				if c.Fields != nil {
					p.typeList(c.Fields)
				}
			}
			p.s(" }")
		}
		if d.Deriving != nil {
			p.s(" deriving (")
			for i, q := range d.Deriving {
				if i > 0 {
					p.s(", ")
				}
				p.qual(q)
			}
			p.s(")")
		}
	case *EffectDecl:
		p.export(d.Export)
		p.s("effect ", nameText(d.Name))
		p.params(d.Params)
		p.s(" ")
		p.body(len(d.Ops), func(i int) {
			p.s(nameText(d.Ops[i].Name), ": ")
			p.typ(d.Ops[i].Type)
		})
	case *ClassDecl:
		p.export(d.Export)
		p.s("class ", nameText(d.Name), "<")
		if d.Param != nil {
			p.s(d.Param.Name)
		}
		p.s(">")
		if len(d.Supers) > 0 {
			p.s(": ")
			p.constraints(d.Supers)
		}
		p.s(" ")
		p.body(len(d.Methods)+len(d.Defaults), func(i int) {
			if i < len(d.Methods) {
				p.decl(d.Methods[i])
			} else {
				p.decl(d.Defaults[i-len(d.Methods)])
			}
		})
	case *InstanceDecl:
		p.s("instance ")
		p.qual(d.Class)
		p.s("<")
		p.typ(d.Type)
		p.s(">")
		if len(d.Context) > 0 {
			p.s(" where ")
			p.constraints(d.Context)
		}
		p.s(" ")
		p.body(len(d.Methods), func(i int) { p.decl(d.Methods[i]) })
	case *SigDecl:
		p.export(d.Export)
		p.s(nameText(d.Name), ": ")
		p.typ(d.Type)
		if len(d.Constraints) > 0 {
			p.s(" where ")
			p.constraints(d.Constraints)
		}
	case *DefDecl:
		p.export(d.Export)
		p.s(nameText(d.Name))
		if d.Params != nil {
			p.patList(d.Params)
		}
		p.s(" = ")
		p.expr(d.Body)
	case *TestDecl:
		p.s("test ", quoteString(d.Name), " ")
		p.block(d.Body)
	}
}

func (p *printer) typeList(ts []Type) {
	p.s("(")
	for i, t := range ts {
		if i > 0 {
			p.s(", ")
		}
		p.typ(t)
	}
	p.s(")")
}

func (p *printer) typeArgs(ts []Type) {
	if ts == nil {
		return
	}
	p.s("<")
	for i, t := range ts {
		if i > 0 {
			p.s(", ")
		}
		p.typ(t)
	}
	p.s(">")
}

func (p *printer) typ(t Type) {
	switch t := t.(type) {
	case *TypeName:
		p.qual(t.Name)
		p.typeArgs(t.Args)
	case *TypeVar:
		p.s(t.Name)
		p.typeArgs(t.Args)
	case *TupleType:
		p.typeList(t.Elems)
	case *UnitType:
		p.s("()")
	case *ParenType:
		p.s("(")
		p.typ(t.Inner)
		p.s(")")
	case *FuncType:
		p.typeList(t.Params)
		p.s(" -> ")
		p.typ(t.Result)
		if t.Effects != nil {
			p.s(" ! ")
			p.typ(t.Effects)
		}
	case *RecordType:
		if len(t.Fields) == 0 && t.Tail == nil {
			p.s("{}")
			return
		}
		p.s("{ ")
		for i, f := range t.Fields {
			if i > 0 {
				p.s(", ")
			}
			p.s(nameText(f.Name), ": ")
			p.typ(f.Type)
		}
		if t.Tail != nil {
			if len(t.Fields) > 0 {
				p.s(" ")
			}
			p.s("| ", t.Tail.Text)
		}
		p.s(" }")
	case *RowType:
		if t.Bare && t.Tail != nil {
			p.s(t.Tail.Text)
			return
		}
		p.s("{")
		for i, e := range t.Effects {
			if i > 0 {
				p.s(", ")
			}
			p.typ(e)
		}
		if t.Tail != nil {
			if len(t.Effects) > 0 {
				p.s(" ")
			}
			p.s("| ", t.Tail.Text)
		}
		p.s("}")
	default:
		p.s("?")
	}
}

func (p *printer) exprList(open, close string, xs []Expr) {
	p.s(open)
	for i, x := range xs {
		if i > 0 {
			p.s(", ")
		}
		p.expr(x)
	}
	p.s(close)
}

func (p *printer) fields(fs []*FieldInit) {
	for i, f := range fs {
		if i > 0 {
			p.s(", ")
		}
		p.s(nameText(f.Name))
		if !f.Punned {
			p.s(": ")
			p.expr(f.Value)
		}
	}
}

func (p *printer) expr(e Expr) {
	switch e := e.(type) {
	case *IntLit:
		p.s(e.Text)
	case *FloatLit:
		p.s(e.Text)
	case *StringLit:
		p.s(quoteString(e.Value))
	case *BoolLit:
		if e.Value {
			p.s("True")
		} else {
			p.s("False")
		}
	case *UnitLit:
		p.s("()")
	case *Ident:
		p.qual(e.Name)
	case *Call:
		p.expr(e.Fn)
		p.exprList("(", ")", e.Args)
	case *Lambda:
		p.patList(e.Params)
		p.s(" => ")
		p.expr(e.Body)
	case *Block:
		p.block(e)
	case *If:
		p.s("if ")
		p.expr(e.Cond)
		p.s(" ")
		p.block(e.Then)
		if e.Else != nil {
			p.s(" else ")
			p.expr(e.Else)
		}
	case *Match:
		p.s("match ")
		p.expr(e.Scrutinee)
		p.s(" ")
		p.body(len(e.Arms), func(i int) {
			p.pat(e.Arms[i].Pattern)
			p.s(" => ")
			p.expr(e.Arms[i].Body)
		})
	case *RecordLit:
		if len(e.Fields) == 0 {
			p.s("{}")
			return
		}
		p.s("{ ")
		p.fields(e.Fields)
		p.s(" }")
	case *RecordUpdate:
		p.s("{ ...")
		p.expr(e.Base)
		if len(e.Fields) > 0 {
			p.s(", ")
			p.fields(e.Fields)
		}
		p.s(" }")
	case *Select:
		p.expr(e.X)
		p.s(".", e.Name)
	case *Tuple:
		p.exprList("(", ")", e.Elems)
	case *Array:
		p.exprList("[", "]", e.Elems)
	case *Paren:
		p.s("(")
		p.expr(e.Inner)
		p.s(")")
	case *Pipe:
		p.expr(e.Left)
		p.s(" |> ")
		p.expr(e.Right)
	case *Binary:
		p.expr(e.Left)
		p.s(" ", e.Op.String(), " ")
		p.expr(e.Right)
	case *Unary:
		if e.Op == OpNeg {
			p.s("-")
		} else {
			p.s("!")
		}
		p.expr(e.X)
	case *Handle:
		p.s("handle ")
		p.expr(e.Action)
		p.s(" ")
		n := len(e.Clauses)
		if e.Return != nil {
			n++
		}
		p.body(n, func(i int) {
			if i < len(e.Clauses) {
				c := e.Clauses[i]
				p.qual(c.Op)
				p.patList(c.Params)
				p.s(" => ")
				p.expr(c.Body)
				return
			}
			p.s("return(")
			p.pat(e.Return.Param)
			p.s(") => ")
			p.expr(e.Return.Body)
		})
	case *Abort:
		p.s("abort ")
		p.expr(e.Value)
	default:
		p.s("?")
	}
}

func (p *printer) block(b *Block) {
	if b == nil {
		p.s("{ () }")
		return
	}
	p.s("{")
	p.ind++
	for _, st := range b.Stmts {
		p.nl()
		switch st := st.(type) {
		case *LetStmt:
			p.s("let ")
			p.pat(st.Pattern)
			p.s(" = ")
			p.expr(st.Value)
		case *AssertStmt:
			p.s("assert ")
			p.expr(st.X)
		case *ExprStmt:
			p.expr(st.X)
		}
	}
	switch r := b.Result.(type) {
	case nil, *BadExpr:
	case *UnitLit:
		// The implicit () after a final assert has a zero-width span.
		if r.Range.Start.Offset != r.Range.End.Offset || len(b.Stmts) == 0 {
			p.nl()
			p.expr(r)
		}
	default:
		p.nl()
		p.expr(r)
	}
	p.ind--
	p.nl()
	p.s("}")
}

func (p *printer) patList(ps []Pattern) {
	p.s("(")
	for i, x := range ps {
		if i > 0 {
			p.s(", ")
		}
		p.pat(x)
	}
	p.s(")")
}

func (p *printer) pat(x Pattern) {
	switch x := x.(type) {
	case *WildcardPat:
		p.s("_")
	case *VarPat:
		p.s(x.Name)
	case *LitPat:
		if x.Neg {
			p.s("-")
		}
		p.expr(x.Lit)
	case *CtorPat:
		p.qual(x.Ctor)
		if x.Args != nil {
			p.patList(x.Args)
		}
	case *TuplePat:
		p.patList(x.Elems)
	case *RecordPat:
		if len(x.Fields) == 0 {
			p.s("{}")
			return
		}
		p.s("{ ")
		for i, f := range x.Fields {
			if i > 0 {
				p.s(", ")
			}
			p.s(nameText(f.Name))
			if !f.Punned {
				p.s(": ")
				p.pat(f.Pattern)
			}
		}
		p.s(" }")
	case *ParenPat:
		p.s("(")
		p.pat(x.Inner)
		p.s(")")
	default:
		p.s("_")
	}
}
