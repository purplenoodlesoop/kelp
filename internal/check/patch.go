package check

import (
	"slices"

	"kelp/internal/diag"
)

// patch is a text with edits, each made in the text that the ones before it left.
type patch struct {
	old  []byte
	text string
	// cuts are the edits as ones of the old text, in order and apart.
	cuts []cut
}

type cut struct {
	from, to int // of the old text
	text     string
}

// apply replaces a range of the text as it is now. It returns false for a range
// that lies partly in an earlier edit.
func (p *patch) apply(from, to int, text string) bool {
	delta := 0 // from the old text to the new one, before the cut that is looked at
	i := 0
	for ; i < len(p.cuts); i++ {
		c := &p.cuts[i]
		start := c.from + delta
		end := start + len(c.text)
		if to < start {
			break
		}
		if from >= start && to <= end {
			c.text = c.text[:from-start] + text + c.text[to-start:]
			p.text = p.text[:from] + text + p.text[to:]
			return true
		}
		if from < end {
			return false
		}
		delta += len(c.text) - (c.to - c.from)
	}
	p.cuts = slices.Insert(p.cuts, i, cut{from - delta, to - delta, text})
	p.text = p.text[:from] + text + p.text[to:]
	return true
}

// before returns the range of the old text that a span of the new one comes from.
func (p *patch) before(lines *diag.LineIndex, s diag.Span) diag.Span {
	if !s.IsValid() {
		return s
	}
	back := func(at int, end bool) int {
		delta := 0
		for _, c := range p.cuts {
			start := c.from + delta
			if at < start || end && at == start {
				break
			}
			// What begins where something was removed stood after it.
			if at < start+len(c.text) {
				if end {
					return c.to
				}
				return c.from
			}
			delta += len(c.text) - (c.to - c.from)
		}
		return at - delta
	}
	return lines.Span(back(s.Start.Offset, false), back(s.End.Offset, true))
}

// edits are the changes as edits of the file.
func (p *patch) edits(file string) []diag.TextEdit {
	lines := diag.NewLineIndex(file, p.old)
	var out []diag.TextEdit
	for _, c := range p.cuts {
		out = append(out, diag.TextEdit{Span: lines.Span(c.from, c.to), NewText: c.text})
	}
	return out
}
