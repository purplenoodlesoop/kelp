// Package poly benchmarks polymorphic functions over type classes: sum
// over Num at Int and Float, map over Functor at Array and Option. See
// dev/ for the Kelp program.
package poly

// Sum is what a Go programmer writes: a generic function with a type set.
func Sum[T int64 | float64](xs []T) T {
	var s T
	for _, x := range xs {
		s += x
	}
	return s
}

func IncAll(xs []int64) []int64 {
	out := make([]int64, len(xs))
	for i, x := range xs {
		out[i] = x + 1
	}
	return out
}
