package diag

import "sort"

// LineIndex converts byte offsets of one file into positions. The lexer
// builds one per file; anything that needs a Pos for an offset (fix edits,
// the test runner quoting assert sources) can build its own.
type LineIndex struct {
	file   string
	starts []int // byte offset at which each line begins
}

// NewLineIndex indexes src, which is named file in spans.
func NewLineIndex(file string, src []byte) *LineIndex {
	starts := []int{0}
	for i, c := range src {
		if c == '\n' {
			starts = append(starts, i+1)
		}
	}
	return &LineIndex{file: file, starts: starts}
}

// Pos returns the position of a byte offset. Offsets past the end clamp to
// the last line.
func (x *LineIndex) Pos(offset int) Pos {
	line := sort.Search(len(x.starts), func(i int) bool { return x.starts[i] > offset }) - 1
	line = max(line, 0)
	return Pos{Offset: offset, Line: line + 1, Col: offset - x.starts[line] + 1}
}

// Span returns the span of the byte range [start, end).
func (x *LineIndex) Span(start, end int) Span {
	return Span{File: x.file, Start: x.Pos(start), End: x.Pos(end)}
}
