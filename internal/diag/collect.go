package diag

import (
	"cmp"
	"slices"
	"sync"
)

// List collects diagnostics. It is safe for concurrent use, so modules
// checked in parallel may share one. The zero List is ready to use.
type List struct {
	mu    sync.Mutex
	diags []Diagnostic
}

// Add appends diagnostics.
func (l *List) Add(ds ...Diagnostic) {
	l.mu.Lock()
	l.diags = append(l.diags, ds...)
	l.mu.Unlock()
}

// Errorf appends an error diagnostic.
func (l *List) Errorf(code Code, span Span, format string, args ...any) {
	l.Add(Errorf(code, span, format, args...))
}

// Warningf appends a warning diagnostic.
func (l *List) Warningf(code Code, span Span, format string, args ...any) {
	l.Add(Warningf(code, span, format, args...))
}

// Len returns the number of collected diagnostics.
func (l *List) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.diags)
}

// HasErrors reports whether an error has been collected.
func (l *List) HasErrors() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return HasErrors(l.diags)
}

// Sorted returns a sorted copy of the collected diagnostics (see Sort).
func (l *List) Sorted() []Diagnostic {
	l.mu.Lock()
	ds := slices.Clone(l.diags)
	l.mu.Unlock()
	Sort(ds)
	return ds
}

// Sort orders diagnostics deterministically: by file, start offset, end
// offset, code, then message, keeping the relative order of equal entries.
// The driver sorts before printing so that parallel checking never changes
// the output.
func Sort(ds []Diagnostic) {
	slices.SortStableFunc(ds, func(a, b Diagnostic) int {
		return cmp.Or(
			cmp.Compare(a.Span.File, b.Span.File),
			cmp.Compare(a.Span.Start.Offset, b.Span.Start.Offset),
			cmp.Compare(a.Span.End.Offset, b.Span.End.Offset),
			cmp.Compare(a.Code, b.Code),
			cmp.Compare(a.Message, b.Message),
		)
	})
}
