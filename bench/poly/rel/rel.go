// Package rel is the release-build Go for the polymorphism benchmark: one
// copy per concrete type, dictionaries gone (R1), methods inlined (R2),
// folds and maps as loops (R6), Option<Int> by value (L3).
package rel

import "kelpbench/std"

func V_sumAll_Int(xs []int64) int64 {
	acc := int64(0)
	for _, x := range xs {
		acc = acc + x
	}
	return acc
}

func V_sumAll_Float(xs []float64) float64 {
	acc := float64(0)
	for _, x := range xs {
		acc = acc + x
	}
	return acc
}

func V_incAll_Array(xs []int64) []int64 {
	out := make([]int64, len(xs))
	for i, x := range xs {
		out[i] = x + 1
	}
	return out
}

func V_incAll_Option(o std.Option[int64]) std.Option[int64] {
	if o.Tag == 0 {
		return std.Option[int64]{Tag: 0, Some_0: o.Some_0 + 1}
	}
	return std.Option[int64]{Tag: 1}
}
