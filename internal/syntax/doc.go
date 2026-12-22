package syntax

import (
	"strings"
)

// A small Wadler-style pretty-printing document algebra used by the
// formatter. A group is printed flat (its lines as spaces or nothing) when
// it fits in the remaining width up to the next line break of the
// surrounding layout, and broken (every line a newline) otherwise. A hard
// line or a breakParent inside a group forces it, and every group around
// it, to break.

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
	// docChoice prints a when its first line (up to its first hard line)
	// fits or no optional line may break, and b otherwise. Printed flat, the
	// two are the same text.
	docChoice struct{ a, b doc }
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

type renderItem struct {
	ind  int
	flat bool
	d    doc
}

// render lays out d within formatWidth columns.
func render(d doc) string {
	var b strings.Builder
	col := 0
	stack := []renderItem{{0, false, d}}
	pendingIndent := -1 // indentation owed by the last newline, written lazily so blank lines carry no spaces
	for len(stack) > 0 {
		it := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch x := it.d.(type) {
		case nil, docBreakParent:
		case docText:
			if x == "" {
				continue
			}
			if pendingIndent >= 0 {
				b.WriteString(strings.Repeat(formatIndent, pendingIndent))
				col = len(formatIndent) * pendingIndent
				pendingIndent = -1
			}
			b.WriteString(string(x))
			col += len(x)
		case docCat:
			for i := len(x) - 1; i >= 0; i-- {
				stack = append(stack, renderItem{it.ind, it.flat, x[i]})
			}
		case docNest:
			stack = append(stack, renderItem{it.ind + 1, it.flat, x.d})
		case docFlat:
			stack = append(stack, renderItem{it.ind, true, x.d})
		case docGroup:
			flat := it.flat || fits(formatWidth-col, x.d, stack, false)
			stack = append(stack, renderItem{it.ind, flat, x.d})
		case docChoice:
			if it.flat || fits(formatWidth-col, x.a, stack, true) {
				stack = append(stack, renderItem{it.ind, it.flat, x.a})
			} else {
				stack = append(stack, renderItem{it.ind, it.flat, x.b})
			}
		case docLine:
			if it.flat && !x.hard {
				if !x.soft {
					if pendingIndent >= 0 {
						b.WriteString(strings.Repeat(formatIndent, pendingIndent))
						pendingIndent = -1
					}
					b.WriteByte(' ')
					col++
				}
				continue
			}
			b.WriteByte('\n')
			pendingIndent = it.ind
			col = len(formatIndent) * it.ind
		}
	}
	return b.String()
}

// fits reports whether d, printed flat, followed by the rest of the
// layout up to its next line break, fits in w columns. Groups in the rest
// are measured flat, as they would be printed if they fit; a hard line in
// the rest ends the measurement, while one inside d means d cannot be flat
// (unless firstLine, which measures only d's first line).
func fits(w int, d doc, rest []renderItem, firstLine bool) bool {
	type fitItem struct {
		flat, fromRest bool
		d              doc
	}
	stack := []fitItem{{true, false, d}}
	ri := len(rest) - 1
	for w >= 0 {
		if len(stack) == 0 {
			if ri < 0 {
				return true
			}
			stack = append(stack, fitItem{rest[ri].flat, true, rest[ri].d})
			ri--
			continue
		}
		it := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch x := it.d.(type) {
		case nil:
		case docBreakParent:
			// Only a trailing comment follows on this line; breaking what
			// comes before it would not make the comment any shorter.
			return it.fromRest || firstLine
		case docChoice:
			stack = append(stack, fitItem{it.flat, it.fromRest, x.a})
		case docText:
			w -= len(x)
		case docCat:
			for i := len(x) - 1; i >= 0; i-- {
				stack = append(stack, fitItem{it.flat, it.fromRest, x[i]})
			}
		case docNest:
			stack = append(stack, fitItem{it.flat, it.fromRest, x.d})
		case docFlat:
			stack = append(stack, fitItem{true, it.fromRest, x.d})
		case docGroup:
			stack = append(stack, fitItem{true, it.fromRest, x.d})
		case docLine:
			switch {
			case x.hard:
				return it.fromRest || firstLine
			case !it.flat:
				return true
			case !x.soft:
				w--
			}
		}
	}
	return false
}
