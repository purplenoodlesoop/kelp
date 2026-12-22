// Package records benchmarks map/filter/fold with record update over an
// array of small records, naive and fused, and repeated update with and
// without in-place update. See dev/ for the Kelp program.
package records

import "kelpbench/rec"

type Item = rec.R_active_id_price_qty[bool, int64, float64, int64]

// Pipeline is the idiomatic Go version of the pipeline.
func Pipeline(items []Item) float64 {
	sum := 0.0
	for _, it := range items {
		if it.F_active {
			sum += float64(float64(it.F_qty+1) * it.F_price)
		}
	}
	return sum
}

// Simulate is the idiomatic Go version of the repeated update.
func Simulate(items []Item, k int) []Item {
	for ; k > 0; k-- {
		for i := range items {
			items[i].F_qty++
		}
	}
	return items
}

// Items builds n items.
func Items(n int) []Item {
	out := make([]Item, n)
	for i := range out {
		out[i] = Item{F_active: i%3 != 0, F_id: int64(i), F_price: float64(i%17) + 0.5, F_qty: int64(i % 5)}
	}
	return out
}
