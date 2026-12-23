package syntax

import (
	"reflect"
	"testing"

	"kelp/internal/diag"
)

// posChecker validates positions of one source file.
type posChecker struct {
	name   string
	src    []byte
	starts []int
}

func newPosChecker(name string, src []byte) *posChecker {
	starts := []int{0}
	for i, c := range src {
		if c == '\n' {
			starts = append(starts, i+1)
		}
	}
	return &posChecker{name, src, starts}
}

// pos checks that p's offset is in range and its line and column agree
// with the offset.
func (c *posChecker) pos(p diag.Pos) bool {
	if p.Offset < 0 || p.Offset > len(c.src) || p.Line < 1 || p.Line > len(c.starts) {
		return false
	}
	ls := c.starts[p.Line-1]
	next := len(c.src) + 1
	if p.Line < len(c.starts) {
		next = c.starts[p.Line]
	}
	return p.Offset >= ls && p.Offset < next && p.Col == p.Offset-ls+1
}

func (c *posChecker) span(s diag.Span) bool {
	return s.File == c.name && c.pos(s.Start) && c.pos(s.End) && s.Start.Offset <= s.End.Offset
}

// checkSpans asserts that every node and diagnostic span lies within the
// file, is well formed, and that children lie inside their parents.
func checkSpans(t testing.TB, name string, src []byte, m *Module, ds []diag.Diagnostic) {
	t.Helper()
	bad := 0
	pc := newPosChecker(name, src)
	spanOK := func(_ string, _ []byte, s diag.Span) bool { return pc.span(s) }
	var check func(n Node, parent diag.Span)
	check = func(n Node, parent diag.Span) {
		s := n.Span()
		if !spanOK(name, src, s) && bad < 5 {
			bad++
			t.Errorf("%T has bad span %+v", n, s)
		}
		if parent.IsValid() && (s.Start.Offset < parent.Start.Offset || s.End.Offset > parent.End.Offset) && bad < 5 {
			bad++
			t.Errorf("%T span %s is outside its parent %s", n, fmtSpan(s), fmtSpan(parent))
		}
		walkChildren(n, func(c Node) {
			if l, ok := n.(*Lambda); ok && l.With && c == Node(l.Body) {
				check(c, diag.Span{}) // the steps below the line that is l's range
				return
			}
			check(c, s)
		})
	}
	check(m, diag.Span{})
	for _, d := range ds {
		if !spanOK(name, src, d.Span) && bad < 5 {
			bad++
			t.Errorf("diagnostic %s has bad span %+v", d.Code, d.Span)
		}
		for _, r := range d.Related {
			if !spanOK(name, src, r.Span) && bad < 5 {
				bad++
				t.Errorf("related span of %s is bad: %+v", d.Code, r.Span)
			}
		}
		if d.Fix != nil {
			for _, e := range d.Fix.Edits {
				if !spanOK(name, src, e.Span) && bad < 5 {
					bad++
					t.Errorf("fix edit of %s has bad span %+v", d.Code, e.Span)
				}
			}
		}
	}
}

// walkChildren calls f on the direct child nodes of n.
func walkChildren(n Node, f func(Node)) {
	v := reflect.ValueOf(n)
	if v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return
	}
	for i := 0; i < v.NumField(); i++ {
		if !v.Type().Field(i).IsExported() || v.Type().Field(i).Anonymous {
			continue
		}
		childNodes(v.Field(i), f)
	}
}

func childNodes(v reflect.Value, f func(Node)) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if v.IsNil() {
			return
		}
		if n, ok := v.Interface().(Node); ok {
			f(n)
		}
	case reflect.Struct:
		if v.Type() == spanType {
			return
		}
		if v.CanAddr() {
			if n, ok := v.Addr().Interface().(Node); ok {
				f(n)
			}
		}
	case reflect.Slice:
		for i := 0; i < v.Len(); i++ {
			childNodes(v.Index(i), f)
		}
	}
}
