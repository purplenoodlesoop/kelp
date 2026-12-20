// Package dev is the development-build Go for the record benchmark.
//
//	type Item { Bool active, Int id, Float price, Int qty }
//	bump({ Int qty | r } x) -> { Int qty | r } { { ...x, qty = x.qty + 1 } }
//	pipeline(Array<Item> items) -> Float {
//	  items
//	    |> arrayMap((i) -> { ...i, qty = i.qty + 1 })
//	    |> arrayFilter((i) -> i.active)
//	    |> arrayFold(0.0, (acc, i) -> acc + intToFloat(i.qty) * i.price)
//	}
//	pipelineRow(Array<Item> items) -> Float      // the same, mapping with bump
//	step(Array<Item> items) -> Array<Item> { arrayMap(items, (i) -> { ...i, qty = i.qty + 1 }) }
//	simulate(Array<Item> items, Int k) -> Array<Item> {
//	  if k == 0 { items } else { simulate(step(items), k - 1) }
//	}
//
// Rules applied: a closed record is the shared generic struct of its label
// set, passed by value (rule T4); update copies the struct and assigns the
// field; array natives are generic Go functions taking the lambda (rule
// D3); a function over an open row takes one Field evidence value per
// label it uses (rule D6).
package dev

import (
	"kelpbench/kelprt"
	"kelpbench/rec"
	"kelpbench/std"
)

type Item = rec.R_active_id_price_qty[bool, int32, float64, int32]

func V_pipeline(items []Item) float64 {
	T_1 := kelprt.ArrayMap(nil, items, func(_ *kelprt.Ctx, i Item) Item {
		T_2 := i
		T_2.F_qty = std.Num_Int_add(i.F_qty, 1)
		return T_2
	})
	T_3 := kelprt.ArrayFilter(nil, T_1, func(_ *kelprt.Ctx, i Item) bool { return i.F_active })
	return kelprt.ArrayFold(nil, T_3, 0.0, func(_ *kelprt.Ctx, acc float64, i Item) float64 {
		return std.Num_Float_add(acc, std.Num_Float_mul(std.IntToFloat(i.F_qty), i.F_price))
	})
}

// V_bump is polymorphic over the row r: it receives the evidence for qty.
func V_bump[R any](ev_qty kelprt.Field[R, int32], x R) R {
	return ev_qty.Set(x, std.Num_Int_add(ev_qty.Get(x), 1))
}

// Item_qty is the evidence for qty in Item, emitted once per (record
// shape, label) where a row-polymorphic function is called.
var Item_qty = kelprt.Field[Item, int32]{
	Get: func(r Item) int32 { return r.F_qty },
	Set: func(r Item, v int32) Item { r.F_qty = v; return r },
}

func V_pipelineRow(items []Item) float64 {
	T_1 := kelprt.ArrayMap(nil, items, func(_ *kelprt.Ctx, i Item) Item { return V_bump(Item_qty, i) })
	T_3 := kelprt.ArrayFilter(nil, T_1, func(_ *kelprt.Ctx, i Item) bool { return i.F_active })
	return kelprt.ArrayFold(nil, T_3, 0.0, func(_ *kelprt.Ctx, acc float64, i Item) float64 {
		return std.Num_Float_add(acc, std.Num_Float_mul(std.IntToFloat(i.F_qty), i.F_price))
	})
}

func V_step(items []Item) []Item {
	return kelprt.ArrayMap(nil, items, func(_ *kelprt.Ctx, i Item) Item {
		T_2 := i
		T_2.F_qty = std.Num_Int_add(i.F_qty, 1)
		return T_2
	})
}

func V_simulate(items []Item, k int32) []Item {
	for {
		if std.Eq_Int_eq(k, 0) {
			return items
		}
		items, k = V_step(items), std.Num_Int_sub(k, 1)
	}
}
