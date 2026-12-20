package syntax

import (
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"kelp/internal/diag"
)

// format prints a module in the canonical layout described in
// doc/decisions-syntax.md, "Formatter". It walks the tree in source order
// and places every comment of m.Comments by its span: a comment on its own
// line goes before the next member, step, arm or declaration; a comment
// after code on the same line stays at the end of that line; comments at
// the end of a body stay before its closing brace. A comment inside an
// expression that has no such slot moves to the next slot.
func format(w io.Writer, m *Module) error {
	f := &formatter{comments: m.Comments}
	_, err := io.WriteString(w, f.module(m))
	return err
}

type formatter struct {
	comments []*Comment
	next     int // index of the first comment not yet printed
}

func (f *formatter) module(m *Module) string {
	var items []slot
	for i := range m.Imports {
		im := &m.Imports[i]
		items = append(items, slot{im.Range, func() doc { return text(importText(im)) }})
	}
	var parts []doc
	if len(items) > 0 {
		// Comments after the last import belong to the first declaration,
		// so the import list has no dangling comments.
		end := m.Range.End.Offset
		if len(m.Decls) > 0 {
			end = m.Decls[0].Span().Start.Offset
		}
		parts = append(parts, f.lines(items, "", 1, end, false))
	}
	items = items[:0]
	for _, d := range m.Decls {
		d := d
		items = append(items, slot{d.Span(), func() doc { return f.decl(d) }})
	}
	if len(items) > 0 {
		if len(parts) > 0 {
			parts = append(parts, hardline, hardline)
		}
		first := 1
		if len(m.Imports) > 0 {
			first = m.Imports[len(m.Imports)-1].Range.End.Line
		}
		parts = append(parts, f.lines(items, "", first, m.Range.End.Offset, true))
	}
	// Comments after the last declaration (or in an empty file).
	if rest := f.commentsBefore(m.Range.End.Offset + 1); len(rest) > 0 {
		last := 0
		if len(parts) > 0 {
			parts = append(parts, hardline)
			last = m.Range.End.Line
			if n := len(m.Decls); n > 0 {
				last = m.Decls[n-1].Span().End.Line
			} else if n := len(m.Imports); n > 0 {
				last = m.Imports[n-1].Range.End.Line
			}
		}
		for i, c := range rest {
			if i > 0 || len(parts) > 0 {
				if last > 0 && c.Range.Start.Line > last+1 {
					parts = append(parts, hardline)
				}
				if i > 0 {
					parts = append(parts, hardline)
				}
			}
			parts = append(parts, text(c.Text))
			last = c.Range.End.Line
		}
	}
	out := render(cat(parts...))
	if out != "" {
		out += "\n"
	}
	return out
}

// slot is one line-level item: a declaration, member, step or arm.
type slot struct {
	span diag.Span
	d    func() doc
}

// commentsBefore takes the comments starting before offset.
func (f *formatter) commentsBefore(offset int) []*Comment {
	start := f.next
	for f.next < len(f.comments) && f.comments[f.next].Range.Start.Offset < offset {
		f.next++
	}
	return f.comments[start:f.next]
}

// hasCommentsBefore reports whether an unprinted comment starts before
// offset.
func (f *formatter) hasCommentsBefore(offset int) bool {
	return f.next < len(f.comments) && f.comments[f.next].Range.Start.Offset < offset
}

// lines prints items one per line, each followed by sep except the last,
// with leading, trailing and dangling comments placed by span and at most
// one blank line kept where the source had one or more. firstLine is the
// source line before the first item (the opening brace); end is the offset
// of the closing brace. With dangling, comments after the last item and
// before end are printed at the end; without, they are left for the next
// list (the import list leaves them to the first declaration).
func (f *formatter) lines(items []slot, sep string, firstLine, end int, dangling bool) doc {
	var parts []doc
	last := firstLine
	started := false
	// A blank line is kept only where the source moves forward by more
	// than one line, so a comment moved out of an expression adds none.
	newline := func(srcLine int) {
		if started {
			parts = append(parts, hardline)
			if srcLine > last+1 {
				parts = append(parts, hardline)
			}
		}
		started = true
	}
	advance := func(line int) {
		if line > last {
			last = line
		}
	}
	for i, it := range items {
		for _, c := range f.commentsBefore(it.span.Start.Offset) {
			newline(c.Range.Start.Line)
			parts = append(parts, text(c.Text))
			advance(c.Range.End.Line)
		}
		newline(it.span.Start.Line)
		parts = append(parts, it.d())
		if i < len(items)-1 {
			parts = append(parts, text(sep))
		}
		advance(it.span.End.Line)
		limit := end
		if i < len(items)-1 {
			limit = items[i+1].span.Start.Offset
		}
		for f.next < len(f.comments) {
			c := f.comments[f.next]
			if c.Range.Start.Offset >= limit || c.Range.Start.Line != it.span.End.Line {
				break
			}
			f.next++
			parts = append(parts, text(" "+c.Text), docBreakParent{})
		}
	}
	if dangling {
		for _, c := range f.commentsBefore(end) {
			newline(c.Range.Start.Line)
			parts = append(parts, text(c.Text))
			advance(c.Range.End.Line)
		}
	}
	return cat(parts...)
}

// body prints "{", items one per line, "}"; "{}" when empty and without
// comments.
func (f *formatter) body(items []slot, sep string, open, end diag.Span) doc {
	if len(items) == 0 && !f.hasCommentsBefore(end.Start.Offset) {
		return text("{}")
	}
	return cat(text("{"), nest(hardline, f.lines(items, sep, open.Start.Line, end.Start.Offset, true)), hardline, text("}"))
}

// list prints a delimited, comma-separated list that is flat when it fits
// and one item per line otherwise. With comments inside, it is always
// broken and the comments are placed by span.
func (f *formatter) list(open, close string, items []slot, span diag.Span, spaced bool) doc {
	if len(items) == 0 && !f.hasCommentsBefore(span.End.Offset) {
		if spaced && open == "{" {
			return text("{}")
		}
		return text(open + close)
	}
	if f.hasCommentsBefore(span.End.Offset) {
		return cat(text(open), nest(hardline, f.lines(items, ",", span.Start.Line, span.End.Offset-1, true)), hardline, text(close))
	}
	ds := make([]doc, len(items))
	for i, it := range items {
		ds[i] = it.d()
	}
	brk := softline
	if spaced {
		brk = line
	}
	return group(text(open), nest(brk, join(cat(text(","), line), ds)), brk, text(close))
}

// ---------------------------------------------------------------------------
// Declarations

func importText(im *Import) string {
	switch im.Kind {
	case ImportGo:
		return "import go " + quoteString(im.Path) + " as " + im.Alias
	case ImportJS:
		return "import js " + quoteString(im.Path) + " as " + im.Alias
	}
	s := "import " + im.Path
	if im.Alias != "" {
		s += " as " + im.Alias
	}
	if im.Kind == ImportNames {
		names := make([]string, len(im.Names))
		for i, n := range im.Names {
			names[i] = n.Text
		}
		s += " (" + strings.Join(names, ", ") + ")"
	}
	return s
}

func nameText(n *Name) string {
	if n == nil {
		return "_"
	}
	return n.Text
}

func exportDoc(e bool) doc {
	if e {
		return text("export ")
	}
	return nil
}

func (f *formatter) typeParams(ps []*TypeParam) doc {
	if ps == nil {
		return nil
	}
	names := make([]string, len(ps))
	for i, t := range ps {
		names[i] = t.Name
	}
	return text("<" + strings.Join(names, ", ") + ">")
}

func (f *formatter) reqs(r *Requirements) doc {
	if r == nil {
		return nil
	}
	items := make([]slot, len(r.Items))
	for i, t := range r.Items {
		t := t
		items[i] = slot{t.Span(), func() doc { return f.typ(t) }}
	}
	return f.list("{", "}", items, r.Range, true)
}

func (f *formatter) reqsPrefix(r *Requirements) doc {
	if r == nil {
		return nil
	}
	return cat(f.reqs(r), text(" "))
}

func (f *formatter) decl(d Decl) doc {
	switch d := d.(type) {
	case *TypeDecl:
		head := cat(exportDoc(d.Export), text("type "+nameText(d.Name)), f.typeParams(d.Params))
		switch d.Kind {
		case TypeAlias:
			return cat(head, text(" = "), f.typ(d.Alias))
		case TypeVariants:
			items := make([]slot, len(d.Variants))
			for i, v := range d.Variants {
				v := v
				items[i] = slot{v.Range, func() doc { return f.variant(v) }}
			}
			return cat(head, text(" "), f.body(items, ",", d.Name.Range, endBrace(d.Range)))
		default:
			items := make([]slot, len(d.Fields))
			for i, fl := range d.Fields {
				fl := fl
				items[i] = slot{fl.Range, func() doc { return cat(f.typ(fl.Type), text(" "+nameText(fl.Name))) }}
			}
			return cat(head, text(" "), f.body(items, ",", d.Name.Range, endBrace(d.Range)))
		}
	case *ConstDecl:
		out := cat(exportDoc(d.Export), f.typ(d.Type), text(" "+nameText(d.Name)))
		if d.Value != nil {
			out = cat(out, text(" = "), f.expr(d.Value))
		}
		return out
	case *FuncDecl:
		return f.funcDecl(d)
	case *EffectDecl:
		items := make([]slot, len(d.Ops))
		for i, op := range d.Ops {
			op := op
			items[i] = slot{op.Range, func() doc { return f.funcDecl(op) }}
		}
		return cat(exportDoc(d.Export), text("effect "+nameText(d.Name)), f.typeParams(d.Params), text(" "),
			f.body(items, ",", d.Name.Range, endBrace(d.Range)))
	case *ClassDecl:
		items := make([]slot, len(d.Methods))
		for i, m := range d.Methods {
			m := m
			items[i] = slot{m.Range, func() doc { return f.funcDecl(m) }}
		}
		param := "a"
		if d.Param != nil {
			param = d.Param.Name
		}
		return cat(exportDoc(d.Export), f.reqsPrefix(d.Reqs), text("class "+nameText(d.Name)+"<"+param+"> "),
			f.body(items, ",", d.Name.Range, endBrace(d.Range)))
	case *InstanceDecl:
		items := make([]slot, len(d.Methods))
		for i, m := range d.Methods {
			m := m
			items[i] = slot{m.Range, func() doc { return f.instanceMethod(m) }}
		}
		head := cat(f.reqsPrefix(d.Reqs), text("instance "), f.qual(d.Class), text("<"), f.typ(d.Type), text("> "))
		return cat(head, f.body(items, ",", d.Class.Range, endBrace(d.Range)))
	}
	return text("?")
}

// endBrace is the zero-width span of the closing brace ending span.
func endBrace(s diag.Span) diag.Span {
	e := s.End
	if e.Offset > 0 {
		e.Offset--
		e.Col--
	}
	return diag.Span{File: s.File, Start: e, End: e}
}

func (f *formatter) variant(v *Variant) doc {
	if v.Fields == nil {
		return text(nameText(v.Name))
	}
	return cat(text(nameText(v.Name)), f.params(v.Fields, between(v.Name.Range, v.Range.End)))
}

// between is the span from the end of a to b, used to delimit a list
// (parameters, arguments) for comment placement.
func between(a diag.Span, b diag.Pos) diag.Span {
	return diag.Span{File: a.File, Start: a.End, End: b}
}

func (f *formatter) params(ps []*Param, span diag.Span) doc {
	items := make([]slot, len(ps))
	for i, pr := range ps {
		pr := pr
		items[i] = slot{pr.Range, func() doc {
			if pr.Name == nil {
				return f.typ(pr.Type)
			}
			return cat(f.typ(pr.Type), text(" "+pr.Name.Text))
		}}
	}
	return f.list("(", ")", items, span, false)
}

func (f *formatter) funcDecl(d *FuncDecl) doc {
	end := d.Range.End
	if d.Result != nil {
		end = d.Result.Span().Start
	}
	head := cat(exportDoc(d.Export), f.reqsPrefix(d.Reqs), text(nameText(d.Name)), f.params(d.Params, between(d.Name.Range, end)))
	if d.Result != nil {
		head = cat(head, text(" -> "), f.typ(d.Result))
	}
	if d.Body == nil {
		return head
	}
	return cat(head, text(" "), f.block(d.Body, true))
}

func (f *formatter) instanceMethod(m *InstanceMethod) doc {
	names := make([]string, len(m.Params))
	for i, n := range m.Params {
		names[i] = n.Text
	}
	return cat(text(nameText(m.Name)+"("+strings.Join(names, ", ")+") "), f.block(m.Body, false))
}

// ---------------------------------------------------------------------------
// Types

func (f *formatter) qual(q *QualName) doc {
	if q == nil {
		return text("_")
	}
	return text(q.String())
}

func (f *formatter) typeArgs(ts []Type) doc {
	if ts == nil {
		return nil
	}
	ds := make([]doc, len(ts))
	for i, t := range ts {
		ds[i] = f.typ(t)
	}
	return cat(text("<"), join(text(", "), ds), text(">"))
}

func (f *formatter) typeList(ts []Type, span diag.Span) doc {
	items := make([]slot, len(ts))
	for i, t := range ts {
		t := t
		items[i] = slot{t.Span(), func() doc { return f.typ(t) }}
	}
	return f.list("(", ")", items, span, false)
}

func (f *formatter) typ(t Type) doc {
	switch t := t.(type) {
	case *TypeName:
		return cat(f.qual(t.Name), f.typeArgs(t.Args))
	case *TypeVar:
		return cat(text(t.Name), f.typeArgs(t.Args))
	case *TupleType:
		return f.typeList(t.Elems, t.Range)
	case *UnitType:
		return text("()")
	case *ParenType:
		return cat(text("("), f.typ(t.Inner), text(")"))
	case *FuncType:
		ps := t.Range
		if t.Reqs != nil {
			ps.Start = t.Reqs.Range.End
		}
		ps.End = t.Result.Span().Start
		return cat(f.reqsPrefix(t.Reqs), f.typeList(t.Params, ps), text(" -> "), f.typ(t.Result))
	case *RecordType:
		items := make([]slot, len(t.Fields))
		for i, fl := range t.Fields {
			fl := fl
			items[i] = slot{fl.Range, func() doc { return cat(f.typ(fl.Type), text(" "+nameText(fl.Name))) }}
		}
		if t.Tail == nil {
			return f.list("{", "}", items, t.Range, true)
		}
		ds := make([]doc, len(items))
		for i, it := range items {
			ds[i] = it.d()
		}
		tail := text("| " + t.Tail.Text)
		if len(ds) == 0 {
			return cat(text("{ "), tail, text(" }"))
		}
		return group(text("{"), nest(line, join(cat(text(","), line), ds), text(" "), tail), line, text("}"))
	case *Requirements:
		return f.reqs(t)
	}
	return text("?")
}

// ---------------------------------------------------------------------------
// Expressions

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

func (f *formatter) exprSlots(xs []Expr) []slot {
	items := make([]slot, len(xs))
	for i, x := range xs {
		x := x
		items[i] = slot{x.Span(), func() doc { return f.expr(x) }}
	}
	return items
}

// huggable reports whether x, as the last argument of a call, may start
// on the call's line and keep its own multi-line layout:
// "f(a, (x) -> {" ... "})".
func huggable(x Expr) bool {
	switch x := x.(type) {
	case *Lambda:
		switch x.Body.(type) {
		case *Block, *Match:
			return true
		}
	case *Match:
		return true
	}
	return false
}

func (f *formatter) args(xs []Expr, span diag.Span) doc {
	if n := len(xs); n > 0 && huggable(xs[n-1]) && !f.hasCommentsBefore(span.End.Offset) {
		// Hug the last argument when the line up to its body fits;
		// otherwise break the arguments one per line. Both layouts are
		// built from the same nodes, so comments cannot be printed twice
		// (there are none inside, checked above).
		ds := make([]doc, n)
		for i, x := range xs {
			ds[i] = f.expr(x)
		}
		hug := cat(text("("), join(text(", "), ds), text(")"))
		broken := group(text("("), nest(softline, join(cat(text(","), line), ds)), softline, text(")"))
		return docChoice{hug, broken}
	}
	return f.list("(", ")", f.exprSlots(xs), span, false)
}

func (f *formatter) fields(fs []*FieldInit) []slot {
	items := make([]slot, len(fs))
	for i, fl := range fs {
		fl := fl
		items[i] = slot{fl.Range, func() doc {
			if fl.Punned {
				return text(nameText(fl.Name))
			}
			return cat(text(nameText(fl.Name)+" = "), f.expr(fl.Value))
		}}
	}
	return items
}

// precOf returns the precedence of a binary node (as binPrec numbers).
func precOf(x Expr) int {
	switch x := x.(type) {
	case *Pipe:
		return 1
	case *Binary:
		switch x.Op {
		case OpOr:
			return 2
		case OpAnd:
			return 3
		case OpEq, OpNe, OpLt, OpLe, OpGt, OpGe:
			return 4
		case OpAppend:
			return 5
		case OpAdd, OpSub:
			return 6
		}
		return 7
	}
	return 0
}

func (f *formatter) expr(e Expr) doc {
	switch e := e.(type) {
	case *IntLit:
		if e.Neg {
			return text("-" + e.Text)
		}
		return text(e.Text)
	case *FloatLit:
		if e.Neg {
			return text("-" + e.Text)
		}
		return text(e.Text)
	case *StringLit:
		return text(quoteString(e.Value))
	case *BoolLit:
		if e.Value {
			return text("True")
		}
		return text("False")
	case *UnitLit:
		return text("()")
	case *Ident:
		return f.qual(e.Name)
	case *Call:
		fn := f.expr(e.Fn)
		as := e.Range
		as.Start = e.Fn.Span().End
		return cat(fn, f.args(e.Args, as))
	case *Lambda:
		items := make([]slot, len(e.Params))
		for i, p := range e.Params {
			p := p
			items[i] = slot{p.Span(), func() doc { return f.pat(p) }}
		}
		ps := e.Range
		ps.End = e.Body.Span().Start
		return cat(f.list("(", ")", items, ps, false), text(" -> "), f.expr(e.Body))
	case *Block:
		return f.block(e, false)
	case *If:
		return f.ifExpr(e)
	case *Match:
		items := make([]slot, len(e.Arms))
		for i, a := range e.Arms {
			a := a
			items[i] = slot{a.Span(), func() doc { return f.arm(a) }}
		}
		return cat(text("match "), f.expr(e.Scrutinee), text(" "), f.body(items, ",", e.Scrutinee.Span(), endBrace(e.Range)))
	case *RecordLit:
		return f.list("{", "}", f.fields(e.Fields), e.Range, true)
	case *RecordUpdate:
		items := append([]slot{{e.Base.Span(), func() doc { return cat(text("..."), f.expr(e.Base)) }}}, f.fields(e.Fields)...)
		return f.list("{", "}", items, e.Range, true)
	case *Select:
		return cat(f.expr(e.X), text("."+e.Name))
	case *Tuple:
		return f.list("(", ")", f.exprSlots(e.Elems), e.Range, false)
	case *Array:
		return f.list("[", "]", f.exprSlots(e.Elems), e.Range, false)
	case *Paren:
		return cat(text("("), f.expr(e.Inner), text(")"))
	case *Pipe:
		var chain []Expr
		x := Expr(e)
		for {
			pp, ok := x.(*Pipe)
			if !ok {
				break
			}
			chain = append(chain, pp.Right)
			x = pp.Left
		}
		parts := []doc{}
		for i := len(chain) - 1; i >= 0; i-- {
			parts = append(parts, line, text("|> "), f.expr(chain[i]))
		}
		return group(f.expr(x), nest(parts...))
	case *Binary:
		// Flatten a chain of one precedence level: left-nested for the
		// left-associative operators, right-nested for "++".
		prec := precOf(e)
		type link struct {
			op string
			x  Expr
		}
		var first Expr
		var rest []link
		if e.Op == OpAppend {
			first = e.Left
			x := e.Right
			rest = append(rest, link{"++", nil})
			for {
				b, ok := x.(*Binary)
				if !ok || b.Op != OpAppend {
					rest[len(rest)-1].x = x
					break
				}
				rest[len(rest)-1].x = b.Left
				rest = append(rest, link{"++", nil})
				x = b.Right
			}
		} else {
			x := Expr(e)
			for {
				b, ok := x.(*Binary)
				if !ok || precOf(b) != prec || prec == 4 && b != e {
					first = x
					break
				}
				rest = append([]link{{b.Op.String(), b.Right}}, rest...)
				x = b.Left
			}
		}
		parts := []doc{}
		for _, l := range rest {
			parts = append(parts, text(" "+l.op), line, f.expr(l.x))
		}
		return group(f.expr(first), nest(parts...))
	case *Unary:
		op := "-"
		if e.Op == OpNot {
			op = "!"
		}
		return cat(text(op), f.expr(e.X))
	case *Abort:
		return cat(text("abort "), f.expr(e.Value))
	}
	return text("?")
}

func (f *formatter) arm(a Arm) doc {
	switch a := a.(type) {
	case *PatternArm:
		return cat(f.pat(a.Pattern), text(" -> "), f.expr(a.Body))
	case *OpArm:
		items := make([]slot, len(a.Params))
		for i, p := range a.Params {
			p := p
			items[i] = slot{p.Span(), func() doc { return f.pat(p) }}
		}
		ps := a.Range
		ps.End = a.Body.Span().Start
		return cat(f.qual(a.Op), f.list("(", ")", items, ps, false), text(" -> "), f.expr(a.Body))
	case *ElseArm:
		head := "else"
		if a.Name != nil {
			head += " " + a.Name.Text
		}
		return cat(text(head+" -> "), f.expr(a.Body))
	}
	return text("?")
}

// blockFlat reports whether b may be printed on one line: no steps and no
// comments inside.
func (f *formatter) blockFlat(b *Block) bool {
	return len(b.Stmts) == 0 && !f.hasCommentsBefore(b.Range.End.Offset)
}

// block prints a block. Function and class-method bodies (forceBreak) are
// always broken; other blocks are "{ x }" when they hold only a result and
// fit on the line.
func (f *formatter) block(b *Block, forceBreak bool) doc {
	if b == nil {
		return text("{ () }")
	}
	if !forceBreak && f.blockFlat(b) {
		return group(text("{"), nest(line, f.expr(b.Result)), line, text("}"))
	}
	return f.blockBroken(b)
}

func (f *formatter) blockBroken(b *Block) doc {
	items := make([]slot, 0, len(b.Stmts)+1)
	for _, st := range b.Stmts {
		st := st
		items = append(items, slot{st.Span(), func() doc { return f.stmt(st) }})
	}
	if b.Result != nil {
		if _, bad := b.Result.(*BadExpr); !bad {
			items = append(items, slot{b.Result.Span(), func() doc { return f.expr(b.Result) }})
		}
	}
	return cat(text("{"), nest(hardline, f.lines(items, "", b.Range.Start.Line, b.Range.End.Offset-1, true)), hardline, text("}"))
}

// ifExpr prints an if/else chain as one group: either every branch on one
// line ("if c { a } else { b }") or every branch broken.
func (f *formatter) ifExpr(e *If) doc {
	flat := true
	for x := Expr(e); x != nil; {
		switch y := x.(type) {
		case *If:
			if !f.blockFlat(y.Then) {
				flat = false
			}
			x = y.Else
		case *Block:
			if !f.blockFlat(y) {
				flat = false
			}
			x = nil
		default:
			x = nil
		}
	}
	branch := func(b *Block) doc {
		if flat {
			return cat(text("{"), nest(line, f.expr(b.Result)), line, text("}"))
		}
		return f.blockBroken(b)
	}
	var parts []doc
	for x := Expr(e); x != nil; {
		switch y := x.(type) {
		case *If:
			if len(parts) > 0 {
				parts = append(parts, text(" else "))
			}
			parts = append(parts, text("if "), f.expr(y.Cond), text(" "), branch(y.Then))
			x = y.Else
		case *Block:
			parts = append(parts, text(" else "), branch(y))
			x = nil
		default:
			x = nil
		}
	}
	if flat {
		return group(parts...)
	}
	return cat(parts...)
}

func (f *formatter) stmt(s Stmt) doc {
	switch s := s.(type) {
	case *BindStmt:
		var head doc
		if s.Type != nil {
			head = cat(f.typ(s.Type), text(" "))
		}
		return cat(head, f.pat(s.Pattern), text(" = "), f.expr(s.Value))
	case *ExprStmt:
		return f.expr(s.X)
	}
	return text("?")
}

// ---------------------------------------------------------------------------
// Patterns

func (f *formatter) patSlots(ps []Pattern) []slot {
	items := make([]slot, len(ps))
	for i, p := range ps {
		p := p
		items[i] = slot{p.Span(), func() doc { return f.pat(p) }}
	}
	return items
}

func (f *formatter) pat(x Pattern) doc {
	switch x := x.(type) {
	case *WildcardPat:
		return text("_")
	case *VarPat:
		return text(x.Name)
	case *LitPat:
		if x.Neg {
			return cat(text("-"), f.expr(x.Lit))
		}
		return f.expr(x.Lit)
	case *VariantPat:
		if x.Args == nil {
			return f.qual(x.Variant)
		}
		return cat(f.qual(x.Variant), f.list("(", ")", f.patSlots(x.Args), x.Range, false))
	case *TuplePat:
		return f.list("(", ")", f.patSlots(x.Elems), x.Range, false)
	case *RecordPat:
		items := make([]slot, len(x.Fields))
		for i, fl := range x.Fields {
			fl := fl
			items[i] = slot{fl.Range, func() doc {
				if fl.Punned {
					return text(nameText(fl.Name))
				}
				return cat(text(nameText(fl.Name)+" = "), f.pat(fl.Pattern))
			}}
		}
		return f.list("{", "}", items, x.Range, true)
	case *ParenPat:
		return cat(text("("), f.pat(x.Inner), text(")"))
	}
	return text("_")
}
