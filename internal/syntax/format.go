package syntax

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"kelp/internal/diag"
)

// format prints a module in the canonical layout described in
// doc/decisions-syntax.md, "Formatter". It walks the tree in source order
// and places every comment of m.Comments by its span: a comment on its own
// line goes before the next member, step, arm or declaration; a comment
// after code on the same line stays at the end of that line; comments at
// the end of a body stay before its closing brace. A comment inside an
// expression that has no such slot moves to the next slot of the same box, or
// before what it stands in when a comment of an inner box follows it there.
//
// A comment never leaves its box, the innermost brackets or list of variants
// around it. The parts of an expression are not always printed in the order of
// the source, so each box is given its comments beforehand.
func format(w io.Writer, m *Module) error {
	f := &formatter{outer: &box{open: -1}}
	if len(m.Comments) > 0 {
		if m.src == nil {
			return errors.New("a module with comments and without its source")
		}
		f.brackets(m)
		f.boxes = map[int]*box{}
		f.module(m)
		f.share(m.Comments)
	}
	_, err := io.WriteString(w, f.module(m))
	return err
}

type formatter struct {
	comments []*Comment
	outer    *box         // what is in no brackets
	boxes    map[int]*box // by where they open
	opens    []bracket    // the brackets of the source, in its order
	closes   map[int]int  // from where one closes to where it opens
	shared   bool         // the boxes are known and have their comments
}

// box is what may have comments on lines of its own.
type box struct {
	open, close int
	own         []*Comment
	next        int // index of the first one in own not yet printed
}

type bracket struct {
	kind        Kind
	open, close int
}

// brackets finds the pairs of brackets of m.
func (f *formatter) brackets(m *Module) {
	f.closes = map[int]int{}
	toks, _ := Lex(m.File, m.src)
	var inside []int
	for _, t := range toks {
		switch t.Kind {
		case LParen, LBracket, LBrace:
			inside = append(inside, len(f.opens))
			f.opens = append(f.opens, bracket{kind: t.Kind, open: t.Span.Start.Offset, close: len(m.src)})
		case RParen, RBracket, RBrace:
			if n := len(inside); n > 0 {
				b := &f.opens[inside[n-1]]
				b.close = t.Span.Start.Offset
				f.closes[b.close] = b.open
				inside = inside[:n-1]
			}
		}
	}
}

// at is the box that opens at an offset. The first time the module is walked,
// it is made.
func (f *formatter) at(open, end int) *box {
	if f.boxes == nil {
		return f.outer
	}
	b := f.boxes[open]
	if b == nil {
		b = &box{open: open, close: end}
		f.boxes[open] = b
	}
	return b
}

// within is the box of the first brackets of a kind after an offset.
func (f *formatter) within(kind Kind, from int) *box {
	i := sort.Search(len(f.opens), func(i int) bool { return f.opens[i].open >= from })
	for ; i < len(f.opens); i++ {
		if b := f.opens[i]; b.kind == kind {
			return f.at(b.open, b.close)
		}
	}
	return f.at(from, from)
}

// closing is the box of the braces that close at an offset.
func (f *formatter) closing(end int) *box {
	open, ok := f.closes[end]
	if !ok {
		open = end
	}
	return f.at(open, end)
}

// share gives each comment to the innermost box around it.
func (f *formatter) share(comments []*Comment) {
	f.comments, f.shared = comments, true
	boxes := make([]*box, 0, len(f.boxes))
	for _, b := range f.boxes {
		boxes = append(boxes, b)
	}
	slices.SortFunc(boxes, func(a, b *box) int { return a.open - b.open })
	around := []*box{f.outer}
	for _, c := range comments {
		at := c.Range.Start.Offset
		for len(boxes) > 0 && boxes[0].open <= at {
			around = append(around, boxes[0])
			boxes = boxes[1:]
		}
		for len(around) > 1 && around[len(around)-1].close <= at {
			around = around[:len(around)-1]
		}
		b := around[len(around)-1]
		b.own = append(b.own, c)
	}
}

// before takes the comments of b that start before an offset.
func (b *box) before(offset int) []*Comment {
	start := b.next
	for b.next < len(b.own) && b.own[b.next].Range.Start.Offset < offset {
		b.next++
	}
	return b.own[start:b.next]
}

// ahead takes the comments of b inside s that a comment of an inner box
// follows there, when none stands before them.
func (f *formatter) ahead(b *box, s diag.Span) []*Comment {
	i := sort.Search(len(f.comments), func(i int) bool { return f.comments[i].Range.Start.Offset >= s.Start.Offset })
	start := b.next
	for ; i < len(f.comments) && f.comments[i].Range.Start.Offset < s.End.Offset; i++ {
		c := f.comments[i]
		if b.next == len(b.own) || b.own[b.next] != c {
			return b.own[start:b.next]
		}
		b.next++
	}
	b.next = start
	return nil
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
		parts = append(parts, f.lines(f.outer, items, "", 1, end, false))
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
		parts = append(parts, f.lines(f.outer, items, "", first, m.Range.End.Offset, true))
	}
	// Comments after the last declaration (or in an empty file).
	if rest := f.outer.before(m.Range.End.Offset + 1); len(rest) > 0 {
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

// lines prints items one per line, each followed by sep except the last,
// with leading, trailing and dangling comments placed by span and at most
// one blank line kept where the source had one or more. firstLine is the
// source line before the first item (the opening brace); end is the offset
// of the closing brace. With dangling, comments after the last item and
// before end are printed at the end; without, they are left for the next
// list (the import list leaves them to the first declaration).
func (f *formatter) lines(b *box, items []slot, sep string, firstLine, end int, dangling bool) doc {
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
		above := b.before(it.span.Start.Offset)
		// What moves up stands above the documentation, which belongs to the item.
		doc := len(above)
		for doc > 0 && strings.HasPrefix(above[doc-1].Text, "///") {
			doc--
		}
		print := func(c *Comment, line int) {
			newline(line)
			parts = append(parts, text(c.Text))
		}
		for _, c := range above[:doc] {
			print(c, c.Range.Start.Line)
			advance(c.Range.End.Line)
		}
		first := it.span.Start.Line
		if doc < len(above) {
			first = above[doc].Range.Start.Line
		}
		for _, c := range f.ahead(b, it.span) {
			print(c, first)
			advance(first)
		}
		for _, c := range above[doc:] {
			print(c, c.Range.Start.Line)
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
		for b.next < len(b.own) {
			c := b.own[b.next]
			if c.Range.Start.Offset >= limit || c.Range.Start.Line != it.span.End.Line {
				break
			}
			b.next++
			parts = append(parts, docBreakParent{}, text(" "+c.Text))
		}
	}
	if dangling {
		for _, c := range b.before(end) {
			newline(c.Range.Start.Line)
			parts = append(parts, text(c.Text))
			advance(c.Range.End.Line)
		}
	}
	return cat(parts...)
}

// members prints "{", items one per line, "}"; "{}" when empty and without
// comments.
func (f *formatter) members(items []slot, sep string, open, end diag.Span) doc {
	b := f.closing(end.Start.Offset)
	if len(items) == 0 && !f.hasComments(b) {
		return text("{}")
	}
	return cat(text("{"), nest(hardline, f.lines(b, items, sep, open.Start.Line, end.Start.Offset, true)), hardline, text("}"))
}

// list prints a delimited, comma-separated list that is flat when it fits
// and one item per line otherwise. With comments inside, it is always
// broken and the comments are placed by span.
func (f *formatter) list(open, close string, items []slot, span diag.Span) doc {
	if b := f.listBox(open, span); f.hasComments(b) {
		return cat(text(open), nest(hardline, f.lines(b, items, ",", span.Start.Line, b.close, true)), hardline, text(close))
	}
	ds := make([]doc, len(items))
	for i, it := range items {
		ds[i] = it.d()
	}
	return listDoc(open, close, ds)
}

// listBox is the box of a list that begins with these brackets after the start
// of span.
func (f *formatter) listBox(open string, span diag.Span) *box {
	kind := LParen
	if open == "[" {
		kind = LBracket
	}
	return f.within(kind, span.Start.Offset)
}

// hasComments reports whether a comment stands in b or in a box inside it.
func (f *formatter) hasComments(b *box) bool { return f.hasCommentsFrom(b.open, b.close) }

// listDoc is a list without comments: flat when it fits, otherwise one item
// per line.
func listDoc(open, close string, items []doc) doc {
	if len(items) == 0 {
		return text(open + close)
	}
	return group(text(open), nest(softline, join(cat(text(","), line), items)), softline, text(close))
}

// signature prints "Result name[reqs](params)", of a declaration (name) or
// a function type ("fn"). Since a later group breaks first, the parameters
// break before the requirements, and those before the result type.
func (f *formatter) signature(result Type, name string, reqs *Requirements, params []slot, span diag.Span) doc {
	head := text(name)
	if result != nil {
		head = cat(f.typ(result), text(" "+name))
	}
	return cat(head, f.reqs(reqs), f.list("(", ")", params, span))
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
	if im.Export {
		s = "export " + s
	}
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
	return f.list("[", "]", f.typeSlots(r.Items), r.Range)
}

func (f *formatter) decl(d Decl) doc {
	switch d := d.(type) {
	case *TypeDecl:
		return f.typeDecl(d)
	case *ConstDecl:
		out := cat(f.typ(d.Type), text(" "+nameText(d.Name)))
		if d.Value != nil {
			out = cat(out, text(" ="), f.body(d.Value))
		}
		return out
	case *FuncDecl:
		return f.funcDecl(d)
	case *EffectDecl:
		return cat(text("effect "+nameText(d.Name)), f.typeParams(d.Params), text(" "),
			f.members(f.funcSlots(d.Ops), ",", d.Name.Range, endBrace(d.Range)))
	case *ClassDecl:
		param := "a"
		if d.Param != nil {
			param = d.Param.Name
		}
		return cat(text("class "+nameText(d.Name)+"<"+param+">"), f.reqs(d.Reqs), text(" "),
			f.members(f.funcSlots(d.Methods), ",", d.Name.Range, endBrace(d.Range)))
	case *InstanceDecl:
		items := make([]slot, len(d.Methods))
		for i, m := range d.Methods {
			items[i] = slot{m.Range, func() doc { return f.instanceMethod(m) }}
		}
		head := cat(text("instance "), f.qual(d.Class), text("<"), f.typ(d.Type), text(">"), f.reqs(d.Reqs))
		if d.Derived {
			return head
		}
		return cat(head, text(" "), f.members(items, ",", d.Class.Range, endBrace(d.Range)))
	}
	return text("?")
}

func (f *formatter) funcSlots(fs []*FuncDecl) []slot {
	items := make([]slot, len(fs))
	for i, d := range fs {
		items[i] = slot{d.Range, func() doc { return f.funcDecl(d) }}
	}
	return items
}

func (f *formatter) typeDecl(d *TypeDecl) doc {
	head := text("type " + nameText(d.Name))
	if d.Opaque {
		head = cat(text("opaque "), head)
	}
	head = cat(head, f.typeParams(d.Params))
	switch d.Kind {
	case TypeAlias:
		return cat(head, text(" = "), f.typ(d.Alias))
	case TypeRequirements:
		return cat(head, text(" = "), f.reqs(d.Reqs))
	case TypeProduct:
		return cat(head, f.variantFields(d.Variants[0]))
	}
	items := make([]slot, len(d.Variants))
	for i, v := range d.Variants {
		span := v.Range
		if v.Bar.IsValid() {
			span.Start = v.Bar.Start
		}
		items[i] = slot{span, func() doc { return cat(text(nameText(v.Name)), f.variantFields(v), external(v.External)) }}
	}
	if b := f.at(d.Name.Range.End.Offset, d.Range.End.Offset); f.hasComments(b) {
		for i := range items {
			inner := items[i].d
			items[i].d = func() doc { return cat(text("| "), inner()) }
		}
		return cat(head, text(" ="), nest(hardline, f.lines(b, items, "", d.Name.Range.Start.Line, d.Range.End.Offset, true)))
	}
	ds := make([]doc, len(items))
	for i, it := range items {
		ds[i] = it.d()
	}
	return docChoice{
		docFlat{cat(head, text(" = "), join(text(" | "), ds))},
		cat(head, text(" ="), nest(hardline, text("| "), join(cat(hardline, text("| ")), ds))),
	}
}

func (f *formatter) variantFields(v *Variant) doc {
	if v.Fields == nil {
		return nil
	}
	return f.list("(", ")", f.fieldSlots(v.Fields), between(v.Name.Range, v.Range.End))
}

func (f *formatter) fieldSlots(fs []*FieldType) []slot {
	items := make([]slot, len(fs))
	for i, fl := range fs {
		items[i] = slot{fl.Range, func() doc {
			out := f.typ(fl.Type)
			if fl.Name != nil {
				out = cat(out, text(" "+fl.Name.Text))
			}
			return cat(out, external(fl.External))
		}}
	}
	return items
}

// external is the external name after a field or variant.
func external(name *StringLit) doc {
	if name == nil {
		return nil
	}
	return text(" as " + quoteString(name.Value))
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

// between is the span from the end of a to b, used to delimit a list
// (parameters, arguments) for comment placement.
func between(a diag.Span, b diag.Pos) diag.Span {
	return diag.Span{File: a.File, Start: a.End, End: b}
}

func (f *formatter) paramSlots(ps []*Param) []slot {
	items := make([]slot, len(ps))
	for i, pr := range ps {
		items[i] = slot{pr.Range, func() doc {
			if pr.Name == nil {
				return f.typ(pr.Type)
			}
			return cat(f.typ(pr.Type), text(" "+pr.Name.Text))
		}}
	}
	return items
}

func (f *formatter) funcDecl(d *FuncDecl) doc {
	end := d.Range.End
	if d.Body != nil {
		end = d.Body.Range.Start
	}
	span := between(d.Name.Range, end)
	if d.Reqs != nil {
		span.Start = d.Reqs.Range.End
	}
	head := f.signature(d.Result, nameText(d.Name), d.Reqs, f.paramSlots(d.Params), span)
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

func (f *formatter) typeSlots(ts []Type) []slot {
	items := make([]slot, len(ts))
	for i, t := range ts {
		items[i] = slot{t.Span(), func() doc { return f.typ(t) }}
	}
	return items
}

func (f *formatter) typ(t Type) doc {
	switch t := t.(type) {
	case *TypeName:
		return cat(f.qual(t.Name), f.typeArgs(t.Args))
	case *TypeVar:
		return cat(text(t.Name), f.typeArgs(t.Args))
	case *StringType:
		return text(quoteString(t.Value))
	case *RowType:
		return f.list("[", "]", f.typeSlots(t.Items), t.Range)
	case *SizeType:
		return text(strconv.FormatUint(t.Value, 10))
	case *TupleType:
		return f.list("(", ")", f.typeSlots(t.Elems), t.Range)
	case *UnitType:
		return text("()")
	case *ParenType:
		return cat(text("("), f.typ(t.Inner), text(")"))
	case *FuncType:
		span := t.Range
		if t.Reqs != nil {
			span.Start = t.Reqs.Range.End
		} else if t.Result != nil {
			span.Start = t.Result.Span().End
		}
		return f.signature(t.Result, "fn", t.Reqs, f.typeSlots(t.Params), span)
	case *RecordType:
		return f.list("(", ")", f.fieldSlots(t.Fields), t.Range)
	}
	return text("?")
}

// ---------------------------------------------------------------------------
// Expressions

// escapeText writes s as the inside of a string or character literal
// delimited by quote. In a multi-line string, quote is 0: line breaks stand
// for themselves and a quote is escaped only where three would meet.
func escapeText(s string, quote byte) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == rune(quote) && quote != 0, r == '\\':
			b.WriteByte('\\')
			b.WriteByte(s[i])
		case r == '"' && quote == 0 && strings.HasPrefix(s[i:], `"""`):
			b.WriteString(`\"`)
		case r == '$' && quote != '\'' && strings.HasPrefix(s[i:], "${"):
			b.WriteString(`\$`)
		case r == '\n' && quote == 0:
			b.WriteByte('\n')
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\t':
			b.WriteString(`\t`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == 0:
			b.WriteString(`\0`)
		case r == utf8.RuneError && size == 1:
			b.WriteByte(s[i])
		case unseen(s, i, r, size):
			fmt.Fprintf(&b, `\u{%x}`, r)
		default:
			b.WriteString(s[i : i+size])
		}
		i += size
	}
	return b.String()
}

// unseen reports whether the character r at s[i:] would not show in the source,
// such as a space that does not break or a change of the direction of text. It is
// then written as an escape, as Show does. A joiner between two characters that
// are not ASCII belongs to them, in an emoji of several or in Persian.
func unseen(s string, i int, r rune, size int) bool {
	if r == ' ' || !unicode.In(r, unicode.Cc, unicode.Cf, unicode.Z, unicode.Co) {
		return false
	}
	if r == '\u200c' || r == '\u200d' {
		before, _ := utf8.DecodeLastRuneInString(s[:i])
		after, _ := utf8.DecodeRuneInString(s[i+size:])
		joins := func(r rune) bool { return r > 0x7f && r != utf8.RuneError && unicode.IsPrint(r) }
		return !joins(before) || !joins(after)
	}
	return true
}

// quoteString renders s as a one-line Kelp string literal.
func quoteString(s string) string { return `"` + escapeText(s, '"') + `"` }

// str prints a string literal: texts[0], exprs[0], texts[1], ... . A
// multi-line string has its text and its closing quotes one level in from
// the line it starts on. Interpolated expressions are never broken to fit
// the width.
func (f *formatter) str(texts []string, exprs []Expr, multi bool) doc {
	quote := byte('"')
	if multi {
		quote = 0
	}
	var parts []doc
	for i, s := range texts {
		if i > 0 {
			parts = append(parts, text("${"), docFlat{f.expr(exprs[i-1])}, text("}"))
		}
		for j, l := range strings.Split(escapeText(s, quote), "\n") {
			if j > 0 {
				parts = append(parts, hardline)
			}
			parts = append(parts, text(l))
		}
	}
	if !multi {
		return cat(text(`"`), cat(parts...), text(`"`))
	}
	if len(texts) == 1 && texts[0] == "" {
		return cat(text(`"""`), nest(hardline, text(`"""`)))
	}
	return cat(text(`"""`), nest(hardline, cat(parts...), hardline, text(`"""`)))
}

func (f *formatter) exprSlots(xs []Expr) []slot {
	items := make([]slot, len(xs))
	for i, x := range xs {
		x := x
		items[i] = slot{x.Span(), func() doc { return f.expr(x) }}
	}
	return items
}

// unbraced returns what to print for x after "->" or "=": without the braces
// of a block that holds a single expression and no comment. Nothing but such
// a block's value follows "->" and "=" there, so the braces mean nothing.
func (f *formatter) unbraced(x Expr) Expr {
	for {
		b, ok := x.(*Block)
		if !ok || len(b.Stmts) > 0 || b.Result == nil || f.planning() || f.hasCommentsIn(b.Range) {
			return x
		}
		if w, _ := WithStep(b.Result); w != nil {
			return x // a step, which only a block can have
		}
		x = b.Result
	}
}

// planning reports whether this is the walk that finds the boxes.
func (f *formatter) planning() bool { return f.boxes != nil && !f.shared }

// hasCommentsIn reports whether a comment starts inside s.
func (f *formatter) hasCommentsIn(s diag.Span) bool {
	return f.hasCommentsFrom(s.Start.Offset, s.End.Offset)
}

func (f *formatter) hasCommentsFrom(start, end int) bool {
	i := sort.Search(len(f.comments), func(i int) bool { return f.comments[i].Range.Start.Offset >= start })
	return i < len(f.comments) && f.comments[i].Range.Start.Offset < end
}

// body prints the expression after "->" or "=".
func (f *formatter) body(x Expr) doc {
	x = f.unbraced(x)
	d, chain := f.bodyExpr(x)
	stay := false
	switch x.(type) {
	case *Lambda, *Block:
		stay = true
	}
	return docBody{d, stay, chain}
}

// bodyExpr prints an expression that has a line of its own when it is broken.
// The operands of an operator chain then line up.
func (f *formatter) bodyExpr(x Expr) (d doc, chain bool) {
	// A line is never broken after ">", so there is nothing to line up.
	if b, ok := x.(*Binary); ok && b.Op != OpGt {
		first, rest := f.chain(b)
		return group(first, rest), true
	}
	return f.expr(x), false
}

// boundBody prints the value of a local binding. A lambda in braces keeps
// them: only a lambda bound directly to a name may call itself, so in
// "f = { (x) -> f(x) }" the inner f is another one.
func (f *formatter) boundBody(x Expr) doc {
	if _, ok := x.(*Block); ok {
		if _, ok := f.unbraced(x).(*Lambda); ok {
			return docBody{d: f.expr(x)}
		}
	}
	return f.body(x)
}

// opens reports whether x, when it does not fit on a line, is best begun
// there and broken inside its own brackets.
func opens(x Expr) bool {
	if isChain(x) {
		return false // it is broken before its dots
	}
	switch x := x.(type) {
	case *Block, *Match, *If, *Call, *Tuple, *Array, *RecordLit, *Lambda:
		return true
	case *StringLit:
		return x.Multi
	case *InterpString:
		return x.Multi
	}
	return false
}

func (f *formatter) argSlots(spread Expr, args []*Arg) []slot {
	var items []slot
	if spread != nil {
		items = append(items, f.spreadSlot(spread))
	}
	for _, a := range args {
		items = append(items, slot{a.Range, func() doc {
			if a.Name == nil {
				return f.expr(a.Value)
			}
			return cat(text(a.Name.Text+" ="), f.body(a.Value))
		}})
	}
	return items
}

func (f *formatter) spreadSlot(x Expr) slot {
	return slot{x.Span(), func() doc { return cat(text("..."), f.expr(x)) }}
}

func (f *formatter) args(c *Call, span diag.Span) doc {
	items := f.argSlots(c.Spread, c.Args)
	n := len(items)
	if len(c.Args) == 0 {
		return f.list("(", ")", items, span)
	}
	last := c.Args[len(c.Args)-1]
	value := f.unbracedArg(last)
	// Comments inside the last argument are placed there; one anywhere else
	// in the list needs a line of its own.
	inner := value.Span()
	lambda, _ := value.(*Lambda)
	if lambda != nil {
		x := lambda
		for {
			b := f.unbraced(x.Body)
			inner = b.Span()
			y, ok := b.(*Lambda)
			if !ok {
				break
			}
			x = y
		}
	}
	b := f.listBox("(", span)
	if len(b.own) > 0 && b != f.outer || f.hasCommentsFrom(b.open, last.Range.Start.Offset) || f.hasCommentsIn(between(inner, span.End)) {
		return f.list("(", ")", items, span)
	}
	out := docArgs{items: make([]doc, n)}
	lambdas := 0
	for i, it := range items[:n-1] {
		out.items[i] = it.d()
	}
	for _, a := range c.Args {
		if _, ok := a.Value.(*Lambda); ok {
			lambdas++
		}
	}
	switch {
	case n > 1 && last.Name != nil:
		// Fields: each has its line, whatever the last one holds.
		out.items[n-1] = items[n-1].d()
	case lambda != nil && lambdas <= 1:
		out.last = argLambda
		heads := docCat{}
		if last.Name != nil {
			heads = append(heads, text(last.Name.Text+" = "))
		}
		x := lambda
		for {
			heads = append(heads, f.lambdaHead(x))
			b := f.unbraced(x.Body)
			y, ok := b.(*Lambda)
			if !ok {
				out.head = heads
				// An "if" starts on its own line, so that its branches do not
				// line up with the call.
				_, isIf := b.(*If)
				body, chain := f.bodyExpr(b)
				out.body, out.opens = body, opens(b) && !isIf
				_, out.block = b.(*Block)
				out.items[n-1] = cat(out.head, docBody{d: body, fresh: chain})
				break
			}
			heads = append(heads, text(" "))
			x = y
		}
	case lambda == nil && opens(value) && (n == 1 || !isCall(value)):
		out.last = argOpen
		out.body = f.expr(value)
		if last.Name != nil {
			out.head = text(last.Name.Text + " = ")
			out.items[n-1] = cat(text(last.Name.Text+" ="), docBody{d: out.body})
		} else {
			out.items[n-1] = out.body
		}
	default:
		out.items[n-1] = items[n-1].d()
	}
	return out
}

func isCall(x Expr) bool {
	_, ok := x.(*Call)
	return ok
}

// unbracedArg is the value of an argument as it is printed: only after
// "name =" do its braces go, since C({ x }) is not C(x) when x could be the
// short form of a field.
func (f *formatter) unbracedArg(a *Arg) Expr {
	if a.Name == nil {
		return a.Value
	}
	return f.unbraced(a.Value)
}

// lambdaHead prints "(a, b) ->".
func (f *formatter) lambdaHead(e *Lambda) doc {
	items := make([]slot, len(e.Params))
	for i, p := range e.Params {
		items[i] = slot{p.Range, func() doc {
			if p.Type == nil {
				return f.pat(p.Pattern)
			}
			return cat(f.typ(p.Type), text(" "), f.pat(p.Pattern))
		}}
	}
	span := e.Range
	span.End = e.Body.Span().Start
	return cat(f.list("(", ")", items, span), text(" ->"))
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
		return f.str([]string{e.Value}, nil, e.Multi)
	case *InterpString:
		return f.str(e.Texts, e.Exprs, e.Multi)
	case *CharLit:
		return text("'" + escapeText(string(e.Value), '\'') + "'")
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
		if isChain(e) {
			return f.dots(e)
		}
		return cat(f.expr(e.Fn), f.called(e))
	case *Lambda:
		return cat(f.lambdaHead(e), f.body(e.Body))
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
		return cat(text("match "), docHead{f.expr(e.Scrutinee)}, text(" "), f.members(items, ",", e.Scrutinee.Span(), endBrace(e.Range)))
	case *RecordLit:
		var items []slot
		if e.Spread != nil {
			items = append(items, f.spreadSlot(e.Spread))
		}
		for _, fl := range e.Fields {
			items = append(items, slot{fl.Range, func() doc { return cat(text(nameText(fl.Name)+" ="), f.body(fl.Value)) }})
		}
		return f.list("(", ")", items, e.Range)
	case *Select:
		if isChain(e) {
			return f.dots(e)
		}
		return cat(f.expr(e.X), text("."+e.Name))
	case *Tuple:
		return f.list("(", ")", f.exprSlots(e.Elems), e.Range)
	case *Array:
		return f.array(e)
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
		first, rest := f.chain(e)
		return group(first, nest(rest))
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

// called prints what stands after the function in a call.
func (f *formatter) called(e *Call) doc {
	as := e.Range
	as.Start = e.Fn.Span().End
	if n := len(e.TypeArgs); n > 0 {
		as.Start = e.TypeArgs[n-1].Span().End
	}
	return cat(f.typeArgs(e.TypeArgs), f.args(e, as))
}

// beforeDot returns what x, a call or a selection, is written after with a dot, and
// whether x is a call: users.map(f) is written after users. It is nil for any
// other expression.
func beforeDot(x Expr) (before *Select, isCall bool) {
	c, isCall := x.(*Call)
	if isCall {
		x = c.Fn
	}
	sel, _ := x.(*Select)
	return sel, isCall
}

// isChain reports whether x has two calls with a dot or more, one on the result
// of the other: users.filter(isNew).map(nameOf). When they do not fit on a
// line, each has its own.
func isChain(x Expr) bool {
	calls := 0
	for {
		sel, isCall := beforeDot(x)
		if sel == nil {
			return false
		}
		if isCall {
			if calls++; calls == 2 {
				return true
			}
		}
		x = sel.X
	}
}

// dots prints a chain. The fields read before the first call stay with what they
// are read of, and those read after a call with that call.
func (f *formatter) dots(e Expr) doc {
	type link struct {
		sel  *Select
		call *Call // nil for a field
	}
	var links []link
	x := e
	for {
		sel, isCall := beforeDot(x)
		if sel == nil {
			break
		}
		l := link{sel: sel}
		if isCall {
			l.call = x.(*Call)
		}
		links = append(links, l)
		x = sel.X
	}
	slices.Reverse(links)
	head := docCat{f.expr(x)}
	for links[0].call == nil {
		head = append(head, text("."+links[0].sel.Name))
		links = links[1:]
	}
	var steps docCat
	for _, l := range links {
		if l.call == nil {
			steps = append(steps, text("."+l.sel.Name))
		} else {
			steps = append(steps, softline, text("."+l.sel.Name), f.called(l.call))
		}
	}
	return group(head, nest(steps))
}

// chain prints a chain of operators of one level: its first operand, and the
// others with their operators.
func (f *formatter) chain(e *Binary) (first, others doc) {
	// Flatten a chain of one precedence level: left-nested for the
	// left-associative operators, right-nested for "++".
	prec := precOf(e)
	type link struct {
		op string
		x  Expr
	}
	var head Expr
	var rest []link
	if e.Op == OpAppend {
		head = e.Left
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
				head = x
				break
			}
			rest = append(rest, link{b.Op.String(), b.Right})
			x = b.Left
		}
		slices.Reverse(rest)
	}
	parts := []doc{}
	for _, l := range rest {
		if l.op == ">" {
			// A line that ends in ">" does not continue.
			parts = append(parts, text(" > "), f.expr(l.x))
			continue
		}
		parts = append(parts, text(" "+l.op), line, f.expr(l.x))
	}
	return f.expr(head), cat(parts...)
}

// array prints an array: on one line, or one element per line, or, when all
// elements are numbers or characters, as many per line as fit.
func (f *formatter) array(e *Array) doc {
	table := len(e.Elems) > 0 && !f.hasComments(f.listBox("[", e.Range))
	for _, x := range e.Elems {
		switch x.(type) {
		case *IntLit, *FloatLit, *CharLit:
		default:
			table = false
		}
	}
	if !table {
		return f.list("[", "]", f.exprSlots(e.Elems), e.Range)
	}
	fill := make(docFill, len(e.Elems))
	for i, x := range e.Elems {
		fill[i] = f.expr(x)
		if i < len(e.Elems)-1 {
			fill[i] = cat(fill[i], text(","))
		}
	}
	return group(text("["), nest(softline, fill), softline, text("]"))
}

func (f *formatter) arm(a Arm) doc {
	switch a := a.(type) {
	case *PatternArm:
		head := f.pat(a.Pattern)
		if a.Guard != nil {
			guard := cat(text("if "), f.expr(a.Guard))
			switch a.Guard.(type) {
			case *Match, *Block:
				head = cat(head, text(" "), guard)
			default:
				head = cat(head, group(nest(nest(line, guard))))
			}
		}
		return cat(head, text(" ->"), f.body(a.Body))
	case *OpArm:
		items := f.patSlots(a.Params)
		ps := a.Range
		ps.End = a.Body.Span().Start
		return cat(f.qual(a.Effect), text("."+nameText(a.Op)), f.list("(", ")", items, ps), text(" ->"), f.body(a.Body))
	case *ElseArm:
		head := "else"
		if a.Name != nil {
			head += " " + a.Name.Text
		}
		return cat(text(head+" ->"), f.body(a.Body))
	}
	return text("?")
}

// blockFlat reports whether b may be printed on one line: it holds one thing,
// a result or "_ = e", and no comments.
func (f *formatter) blockFlat(b *Block) bool {
	return len(f.blockItems(b)) == 1 && !f.hasCommentsIn(b.Range)
}

// blockItems lists the steps of b and its result. A "()" after "_ = e" is left
// out, since a block that ends there gives nothing anyway, unless a comment
// stands beside it or before it.
func (f *formatter) blockItems(b *Block) []slot {
	items := make([]slot, 0, len(b.Stmts)+1)
	for _, st := range b.Stmts {
		items = append(items, slot{st.Span(), func() doc { return f.stmt(st) }})
	}
	if c, l := WithStep(b.Result); c != nil {
		// The steps below it are printed as they are written, in the same block.
		rest, _ := l.Body.(*Block)
		return append(append(items, slot{c.Range, func() doc { return f.with(c, l) }}), f.blockItems(rest)...)
	}
	switch b.Result.(type) {
	case nil, *BadExpr:
		return items
	case *UnitLit:
		if n := len(b.Stmts); n > 0 && Discards(b.Stmts[n-1]) && !f.commentsBelow(b.Stmts[n-1].Span().End, b.Range.End.Offset) {
			return items
		}
	}
	return append(items, slot{b.Result.Span(), func() doc { return f.expr(b.Result) }})
}

// commentsBelow reports whether a comment starts on a later line than
// from and before the offset end.
func (f *formatter) commentsBelow(from diag.Pos, end int) bool {
	i := sort.Search(len(f.comments), func(i int) bool { return f.comments[i].Range.Start.Offset >= from.Offset })
	for ; i < len(f.comments) && f.comments[i].Range.Start.Offset < end; i++ {
		if f.comments[i].Range.Start.Line > from.Line {
			return true
		}
	}
	return false
}

// block prints a block. Function and class-method bodies (forceBreak) are
// always broken; other blocks are "{ x }" when they hold one thing and it fits
// on the line.
func (f *formatter) block(b *Block, forceBreak bool) doc {
	if b == nil {
		return text("{ () }")
	}
	if !forceBreak && f.blockFlat(b) {
		return group(f.blockInline(b))
	}
	return f.blockBroken(b)
}

// blockInline prints a block that holds one thing.
func (f *formatter) blockInline(b *Block) doc {
	f.at(b.Range.Start.Offset, b.Range.End.Offset-1)
	return cat(text("{"), nest(line, f.blockItems(b)[0].d()), line, text("}"))
}

func (f *formatter) blockBroken(b *Block) doc {
	in := f.at(b.Range.Start.Offset, b.Range.End.Offset-1)
	return cat(text("{"), nest(hardline, f.lines(in, f.blockItems(b), "", b.Range.Start.Line, b.Range.End.Offset-1, true)), hardline, text("}"))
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
			return f.blockInline(b)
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
			parts = append(parts, text("if "), docHead{f.expr(y.Cond)}, text(" "), branch(y.Then))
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

// with prints a step "with x = f(y)", without the rest of the block.
func (f *formatter) with(c *Call, l *Lambda) doc {
	call := *c
	call.Args = c.Args[:len(c.Args)-1]
	if len(l.Params) == 0 {
		return cat(text("with "), f.expr(&call))
	}
	p, head := l.Params[0], doc(nil)
	if p.Type != nil {
		head = cat(f.typ(p.Type), text(" "))
	}
	return cat(text("with "), head, f.pat(p.Pattern), text(" ="), f.body(&call))
}

func (f *formatter) stmt(s Stmt) doc {
	switch s := s.(type) {
	case *BindStmt:
		var head doc
		if s.Type != nil {
			head = cat(f.typ(s.Type), text(" "))
		}
		return cat(head, f.pat(s.Pattern), text(" ="), f.boundBody(s.Value))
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

func (f *formatter) fieldPatSlots(fs []*FieldPat, rest *Rest) []slot {
	items := make([]slot, len(fs))
	for i, fl := range fs {
		items[i] = slot{fl.Range, func() doc {
			if fl.Name == nil {
				return f.pat(fl.Pattern)
			}
			return cat(text(fl.Name.Text+" = "), f.pat(fl.Pattern))
		}}
	}
	return f.withRest(items, rest)
}

func (f *formatter) withRest(items []slot, rest *Rest) []slot {
	if rest == nil {
		return items
	}
	s := "..."
	if rest.Name != nil {
		s += rest.Name.Text
	}
	return append(items, slot{rest.Range, func() doc { return text(s) }})
}

func (f *formatter) pat(x Pattern) doc {
	switch x := x.(type) {
	case *WildcardPat:
		return text("_")
	case *VarPat:
		return text(x.Name)
	case *LitPat:
		return f.expr(x.Lit)
	case *VariantPat:
		if x.Args == nil && x.Rest == nil {
			return f.qual(x.Variant)
		}
		return cat(f.qual(x.Variant), f.list("(", ")", f.fieldPatSlots(x.Args, x.Rest), x.Range))
	case *TuplePat:
		return f.list("(", ")", f.withRest(f.patSlots(x.Elems), x.Rest), x.Range)
	case *RecordPat:
		return f.list("(", ")", f.fieldPatSlots(x.Fields, x.Rest), x.Range)
	case *ArrayPat:
		return f.list("[", "]", f.withRest(f.patSlots(x.Elems), x.Rest), x.Range)
	case *AsPat:
		return cat(f.pat(x.Pattern), text(" as "+nameText(x.Name)))
	case *OrPat:
		ds := []doc{}
		for _, p := range x.Alts[1:] {
			ds = append(ds, line, text("| "), f.pat(p))
		}
		return group(f.pat(x.Alts[0]), nest(ds...))
	case *TypePat:
		return cat(f.typ(x.Type), text(" "+nameText(x.Name)))
	case *ParenPat:
		return cat(text("("), f.pat(x.Inner), text(")"))
	}
	return text("_")
}
