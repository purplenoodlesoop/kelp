// Package rec stands in for the shared package of record shapes. A Kelp
// record type is structural, so every module must use the same Go type for
// the same set of labels: each label set is one generic struct, named by
// its sorted labels and generic over the field types, declared once in
// this package (doc/typed-representation.md, "Records").
package rec

// R_active_id_price_qty is the shape { active, id, price, qty }.
type R_active_id_price_qty[T0, T1, T2, T3 any] struct {
	F_active T0
	F_id     T1
	F_price  T2
	F_qty    T3
}

// R_qty_user is the shape { qty, user }.
type R_qty_user[T0, T1 any] struct {
	F_qty  T0
	F_user T1
}
