// Package rel is the release-build Go for the record benchmark.
//
// Every Float product is wrapped in an explicit float64 conversion, which
// forbids Go from fusing it with an addition into an FMA instruction, so
// release and development builds round identically (rule B2).
//
// V_pipeline: map, filter and fold over one array, all pure, fuse into one
// loop with no intermediate array (rule R7); the record update of a
// value used once becomes a field assignment on the loop's copy. The
// row-polymorphic bump is specialized to Item, so pipelineRow compiles to
// the same code.
//
// V_simulate without uniqueness: step is specialized and inlined, each
// iteration allocates a new array (V_simulateCopy). With the uniqueness
// analysis of rule R8, items is unique at the call of step (it is a
// parameter used once and the caller passed a unique array), so the map
// writes into the same array (V_simulateInPlace).
package rel

import "kelpbench/rec"

type Item = rec.R_active_id_price_qty[bool, int64, float64, int64]

func V_pipeline(items []Item) float64 {
	acc := 0.0
	for _, i := range items {
		i.F_qty = i.F_qty + 1
		if i.F_active {
			acc = acc + float64(float64(i.F_qty)*i.F_price)
		}
	}
	return acc
}

func V_simulateCopy(items []Item, k int64) []Item {
	for k != 0 {
		out := make([]Item, len(items))
		for j, i := range items {
			i.F_qty = i.F_qty + 1
			out[j] = i
		}
		items, k = out, k-1
	}
	return items
}

func V_simulateInPlace(items []Item, k int64) []Item {
	for k != 0 {
		for j := range items {
			items[j].F_qty = items[j].F_qty + 1
		}
		k = k - 1
	}
	return items
}
