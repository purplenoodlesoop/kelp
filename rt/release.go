package rt

import "strconv"

// Natives that only the release optimizer calls (internal/opt/library.go), on
// arrays and cells that nothing else holds yet.

// AppendInt appends the text of an Int, for a string that is made of several parts.
func AppendInt(to []byte, n int64) []byte { return strconv.AppendInt(to, n, 10) }

func N_Std_Prelude__arrayMake[A any](n int64) []A { return make([]A, n) }
func N_Std_Prelude__arrayNone[A any]() []A        { return nil }

func N_Std_Prelude__arraySet[A any](xs []A, i int64, x A) []A {
	xs[i] = x
	return xs
}

func N_Std_Prelude__arrayAdd[A any](xs []A, x A, room int64) []A { return add(xs, x, int(room)) }

// N_Std_Prelude__arrayAddAll adds several items, with room for as many more
// as add makes the first time.
func N_Std_Prelude__arrayAddAll[A any](xs, ys []A, room int64) []A {
	if xs == nil && len(ys) > 0 {
		xs = make([]A, 0, max(int(room), len(ys)))
	}
	return append(xs, ys...)
}

// N_Std_Prelude__arrayAppendOwned appends to an array that nothing else can reach.
func N_Std_Prelude__arrayAppendOwned[A any](xs, ys []A) []A { return append(xs, ys...) }

func N_Std_Prelude__arrayFit[A any](xs []A) []A { return fit(xs) }

func N_Std_Prelude__cellNew[S any](x S) []S { return []S{x} }
func N_Std_Prelude__cellGet[S any](c []S) S { return c[0] }

func N_Std_Prelude__cellSet[S any](c []S, x S) struct{} {
	c[0] = x
	return struct{}{}
}

// Natives that change an array which nothing else can reach (Cells.SetOwned).

func N_Std_Map__setOwned[A any](c *Cells[A], i int64, x A) *Cells[A] { return c.SetOwned(int(i), x) }

func N_Std_Map__occupyOwned(slots *Cells[int64], slot, hash, pos int64) *Cells[int64] {
	return slots.SetOwned(int(slot), packSlot(hash, int(pos)))
}
