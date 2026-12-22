// Package list benchmarks building and folding a 1,000,000-element
// immutable list of Int (see dev/ for the Kelp program).
package list

// SumSlice is the idiomatic Go version: a slice.
func SumSlice(n int64) int64 {
	xs := make([]int64, 0, n)
	for i := n; i > 0; i-- {
		xs = append(xs, i)
	}
	var s int64
	for _, x := range xs {
		s += x
	}
	return s
}

type cell struct {
	head int64
	tail *cell
}

// SumLinked is the same algorithm in Go: a typed immutable linked list.
func SumLinked(n int64) int64 {
	var l *cell
	for i := n; i > 0; i-- {
		l = &cell{i, l}
	}
	var s int64
	for c := l; c != nil; c = c.tail {
		s += c.head
	}
	return s
}
