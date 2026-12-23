package syntax

import (
	"strings"
)

// A Wadler-style pretty-printing document algebra used by the formatter. A
// group is printed flat (its lines as spaces or nothing) when that fits, and
// broken (every line a newline) otherwise. A hard line or a breakParent
// inside a group forces it, and every group around it, to break.
//
// "Fits" looks at the text up to the next place where the line can end. For
// what comes after the group that place may be inside a later group, so of
// two groups on one line the later one breaks first: a parameter list or a
// pattern stays whole while the body after it moves.

type doc interface{}

type (
	docText  string
	docLine  struct{ hard, soft bool } // soft prints nothing when flat; hard always breaks
	docNest  struct{ d doc }           // indent by one level
	docGroup struct{ d doc }
	docCat   []doc
	// docBreakParent prints nothing and forces the enclosing groups to
	// break (a trailing line comment needs the line to end).
	docBreakParent struct{}
	// docFlat prints d without optional line breaks, whatever its width.
	docFlat struct{ d doc }
	// docHead is the part of a construct that belongs on the line where it
	// begins: what a "match" or an "if" looks at. It is printed as d, but a
	// place where it has to be broken is no good place to begin.
	docHead struct{ d doc }
	// docChoice prints a when all of it fits on the line, and b otherwise.
	docChoice struct{ a, b doc }
	// docFill prints items separated by spaces, starting a new line where the
	// next item does not fit.
	docFill []doc
	// docBody is what follows "->" or "=", with the space before it. In order:
	// all of it on this line; all of it on the next line, indented; begun on
	// this line and broken inside; begun on the next line, if it can be
	// begun there. With stay it never moves to the next line whole (a lambda,
	// whose own body moves instead, and a block, which is broken here); with fresh it is only ever broken there
	// (an operator chain, whose operands then line up).
	docBody struct {
		d           doc
		stay, fresh bool
	}
	// docArgs is a parenthesized argument list. See renderer.args.
	docArgs struct {
		items []doc
		last  lastArg
		// head and body are the last item in two parts, when last is not
		// argPlain: "(x) ->" and the lambda's body, or "name =" (or nothing)
		// and the value.
		head, body doc
		opens      bool // body ends in a bracket of its own
		block      bool // body is a block, which never begins on the next line
	}
)

// lastArg says how the last argument may share the call's line.
type lastArg uint8

const (
	argPlain  lastArg = iota // it may not
	argLambda                // the only lambda of the arguments
	argOpen                  // a value that ends in a bracket of its own
)

var (
	line     doc = docLine{}
	softline doc = docLine{soft: true}
	hardline doc = docLine{hard: true}
)

const (
	formatWidth  = 100
	formatIndent = "  "
)

func cat(ds ...doc) doc   { return docCat(ds) }
func text(s string) doc   { return docText(s) }
func nest(ds ...doc) doc  { return docNest{docCat(ds)} }
func group(ds ...doc) doc { return docGroup{docCat(ds)} }
func join(sep doc, ds []doc) doc {
	out := make(docCat, 0, 2*len(ds))
	for i, d := range ds {
		if i > 0 {
			out = append(out, sep)
		}
		out = append(out, d)
	}
	return out
}

// start is the call's line up to the last argument's body.
func (x docArgs) start() doc {
	head := docCat{text("(")}
	for _, d := range x.items[:len(x.items)-1] {
		head = append(head, d, text(", "))
	}
	return docFlat{append(head, x.head)}
}

type renderItem struct {
	ind  int
	flat bool
	d    doc
}

type renderer struct {
	b     strings.Builder
	col   int
	stack []renderItem
	owed  int // indentation owed by the last newline, written lazily so blank lines carry no spaces; -1 for none
}

// render lays out d within formatWidth columns.
func render(d doc) string {
	r := &renderer{stack: []renderItem{{0, false, d}}, owed: -1}
	for len(r.stack) > 0 {
		it := r.stack[len(r.stack)-1]
		r.stack = r.stack[:len(r.stack)-1]
		r.item(it)
	}
	return r.b.String()
}

func (r *renderer) write(s string) {
	if s == "" {
		return
	}
	if r.owed >= 0 {
		r.b.WriteString(strings.Repeat(formatIndent, r.owed))
		r.owed = -1
	}
	r.b.WriteString(s)
	r.col += len(s)
}

func (r *renderer) push(ind int, flat bool, ds ...doc) {
	for i := len(ds) - 1; i >= 0; i-- {
		r.stack = append(r.stack, renderItem{ind, flat, ds[i]})
	}
}

// width is the room left on the line; below, the room on a line of its own
// one level in.
func (r *renderer) width() int { return formatWidth - r.col }
func below(it renderItem) int  { return formatWidth - len(formatIndent)*(it.ind+1) }
func nextLine(d doc, flat bool) doc {
	if flat {
		d = docFlat{d}
	}
	return nest(hardline, d)
}

func (r *renderer) item(it renderItem) {
	switch x := it.d.(type) {
	case nil, docBreakParent:
	case docText:
		r.write(string(x))
	case docCat:
		r.push(it.ind, it.flat, x...)
	case docNest:
		r.push(it.ind+1, it.flat, x.d)
	case docFlat:
		r.push(it.ind, true, x.d)
	case docHead:
		r.push(it.ind, it.flat, x.d)
	case docGroup:
		r.push(it.ind, it.flat || fits(r.width(), x.d, r.stack), x.d)
	case docChoice:
		if it.flat || fits(r.width(), x.a, r.stack) {
			r.push(it.ind, it.flat, x.a)
		} else {
			r.push(it.ind, it.flat, x.b)
		}
	case docFill:
		if len(x) > 1 {
			// The rest is laid out once the first item's end is known.
			r.push(it.ind, it.flat, x[0], docFillRest(x[1:]))
		} else {
			r.push(it.ind, it.flat, x...)
		}
	case docFillRest:
		sep := text(" ")
		if !it.flat && !fits(r.width()-1, x[0], nil) {
			sep = hardline
		}
		r.push(it.ind, it.flat, sep, docFill(x))
	case docBody:
		r.body(it, x)
	case docArgs:
		r.args(it, x)
	case docLine:
		if it.flat && !x.hard {
			if !x.soft {
				r.write(" ")
			}
			return
		}
		r.b.WriteByte('\n')
		r.owed = it.ind
		r.col = len(formatIndent) * it.ind
	}
}

// docFillRest is the part of a docFill after its first item.
type docFillRest []doc

func (r *renderer) body(it renderItem, x docBody) {
	switch {
	case it.flat || fits(r.width()-1, x.d, r.stack):
		r.push(it.ind, true, text(" "), x.d)
	case !x.stay && fits(below(it), x.d, r.stack):
		r.push(it.ind, false, nextLine(x.d, true))
	case !x.fresh && (x.stay || r.beginsHere(it, 1, nil, x.d, r.stack)):
		r.push(it.ind, false, text(" "), x.d)
	default:
		r.push(it.ind, false, nextLine(x.d, false))
	}
}

// beginsHere decides where d, which has to be broken, begins: on this line
// after start and n more columns, or else on the next. It is this line if d
// begins well here, or no better on the next.
func (r *renderer) beginsHere(it renderItem, n int, start, d doc, rest []renderItem) bool {
	here := func(well bool) bool { return begins(r.width()-n, well, cat(start, d), rest) }
	next := func(well bool) bool { return begins(below(it), well, d, rest) }
	return here(true) || !next(true) && (here(false) || !next(false))
}

// args lays out an argument list:
//
//   - on one line when it fits;
//   - with a last lambda, the call's line ends with the lambda's "->" or runs
//     into its body: the body goes whole on the next line, or is broken where
//     it stands when it has brackets of its own and begins well there, or is
//     broken on the next lines;
//   - with a last value that has brackets of its own, one argument per line
//     when that is enough, and otherwise the brackets open on the call's line;
//   - one argument per line.
func (r *renderer) args(it renderItem, x docArgs) {
	flat := cat(text("("), join(text(", "), x.items), text(")"))
	if len(x.items) == 0 || it.flat || fits(r.width(), flat, r.stack) {
		r.push(it.ind, true, flat)
		return
	}
	broken := cat(text("("), nest(hardline, join(cat(text(","), hardline), x.items)), hardline, text(")"))
	if x.last == argPlain {
		r.push(it.ind, false, broken)
		return
	}
	start := x.start()
	if x.last == argOpen {
		alone := true
		for _, d := range x.items {
			alone = alone && fits(below(it)-1, d, nil)
		}
		if !alone && fits(r.width(), start, nil) && begins(r.width(), false, cat(start, x.body), nil) {
			r.push(it.ind, false, start, x.body, text(")"))
		} else {
			r.push(it.ind, false, broken)
		}
		return
	}
	switch {
	case !fits(r.width(), start, nil):
		r.push(it.ind, false, broken)
	case !x.block && fits(below(it), x.body, nil):
		r.push(it.ind, false, start, nextLine(x.body, true), hardline, text(")"))
	case x.opens && r.beginsHere(it, 1, start, x.body, nil):
		r.push(it.ind, false, start, text(" "), x.body, text(")"))
	case x.block:
		r.push(it.ind, false, broken)
	default:
		r.push(it.ind, false, start, nextLine(x.body, false), hardline, text(")"))
	}
}

// fits reports whether d, printed flat, followed by the rest of the layout up
// to the next place where the line can end, fits in w columns. A hard line
// inside d means that d cannot be flat.
func fits(w int, d doc, rest []renderItem) bool {
	return measure(w, fitItem{true, false, false, d}, rest)
}

// begins reports whether d fits in w columns up to the first place where a
// line can end inside it, or after it. It begins well if, besides, a docHead
// fits and a call whose last argument is a lambda fits up to its "->".
func begins(w int, well bool, d doc, rest []renderItem) bool {
	return measure(w, fitItem{false, true, well, d}, rest)
}

type fitItem struct {
	flat bool
	open bool // the line may end inside: d is measured only up to there
	well bool // see begins
	d    doc
}

func measure(w int, first fitItem, rest []renderItem) bool {
	stack := []fitItem{first}
	ri := len(rest) - 1
	for w >= 0 {
		if len(stack) == 0 {
			if ri < 0 {
				return true
			}
			stack = append(stack, fitItem{rest[ri].flat, true, false, rest[ri].d})
			ri--
			continue
		}
		it := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		push := func(flat bool, ds ...doc) {
			for i := len(ds) - 1; i >= 0; i-- {
				stack = append(stack, fitItem{flat, it.open, it.well, ds[i]})
			}
		}
		switch x := it.d.(type) {
		case nil:
		case docBreakParent:
			// Only a trailing comment follows on this line; breaking what
			// comes before it would not make the comment any shorter.
			return it.open
		case docText:
			w -= len(x)
		case docCat:
			push(it.flat, x...)
		case docNest:
			push(it.flat, x.d)
		case docFlat:
			push(true, x.d)
		case docHead:
			push(it.flat || it.well, x.d)
		case docGroup:
			push(it.flat, x.d)
		case docChoice:
			push(it.flat, x.a)
		case docFill:
			if len(x) > 1 {
				push(it.flat, x[0], docFillRest(x[1:]))
			} else {
				push(it.flat, x...)
			}
		case docFillRest:
			push(it.flat, line, docFill(x))
		case docBody:
			if !it.flat && !x.stay {
				return true // it can move to the next line
			}
			push(it.flat, text(" "), x.d)
		case docArgs:
			if len(x.items) > 0 && !it.flat {
				if it.well && x.last == argLambda {
					return fits(w, x.start(), nil)
				}
				return w >= 1
			}
			push(it.flat, text("("), join(text(", "), x.items), text(")"))
		case docLine:
			switch {
			case x.hard:
				return it.open
			case !it.flat:
				return true
			case !x.soft:
				w--
			}
		}
	}
	return false
}
