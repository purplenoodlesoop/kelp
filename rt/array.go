package rt

import "slices"

// Natives of Std.Array (std/Std/Array.kelp), and those of the prelude that
// its instances for Array need. A Kelp array never changes, so arrays may
// share their storage; the capacity of a shared part ends with its length, so
// that nothing can be appended into the rest.

func N_Std_Array_length[A any](xs []A) int64          { return int64(len(xs)) }
func N_Std_Array__at[A any](xs []A, i int64) A        { return xs[i] }
func N_Std_Prelude__arrayLength[A any](xs []A) int64  { return int64(len(xs)) }
func N_Std_Prelude__arrayAt[A any](xs []A, i int64) A { return xs[i] }

func N_Std_Array__replace[A any](xs []A, i int64, x A) []A {
	out := slices.Clone(xs)
	out[i] = x
	return out
}

func N_Std_Array_slice[A any](xs []A, start, end int64) []A {
	start, end = max(start, 0), min(end, int64(len(xs)))
	if start >= end {
		return []A{}
	}
	return xs[start:end:end]
}

// N_Std_Array_copy has room for its items alone.
func N_Std_Array_copy[A any](xs []A) []A {
	out := make([]A, len(xs))
	copy(out, xs)
	return out
}

func N_Std_Array_filter[A any](ctx *Ctx, xs []A, keep func(*Ctx, A) bool) []A {
	var out []A
	for i, x := range xs {
		if keep(ctx, x) {
			out = add(out, x, len(xs)-i)
		}
	}
	return fit(out)
}

func N_Std_Array__filterMap[A, O, B any](ctx *Ctx, xs []A, change func(*Ctx, A) O, keep func(O) bool, value func(O) B) []B {
	var out []B
	for i, x := range xs {
		if o := change(ctx, x); keep(o) {
			out = add(out, value(o), len(xs)-i)
		}
	}
	return fit(out)
}

// add appends x, making room for all that may still come the first time, so
// that a filter allocates once and not at every doubling.
func add[A any](out []A, x A, room int) []A {
	if out == nil {
		out = make([]A, 0, room)
	}
	return append(out, x)
}

// fit ends a filter: a result that fills less than half of its storage moves
// to storage of its size, since it may live long.
func fit[A any](out []A) []A {
	switch {
	case out == nil:
		return []A{}
	case len(out) < cap(out)/2:
		return append(make([]A, 0, len(out)), out...)
	}
	return out
}

func N_Std_Array__build[A any](n int64, item func(int64) A) []A {
	out := make([]A, n)
	for i := range out {
		out[i] = item(int64(i))
	}
	return out
}

// N_Std_Array__sort sorts the keys with their positions. Equal keys keep the
// order of their positions, which makes the faster unstable sort stable.
func N_Std_Array__sort[A, K any](xs []A, keys []K, compare func(K, K) int64) []A {
	type entry struct {
		key K
		at  int
	}
	es := make([]entry, len(keys))
	for i, k := range keys {
		es[i] = entry{k, i}
	}
	slices.SortFunc(es, func(a, b entry) int {
		if c := compare(a.key, b.key); c != 0 {
			return int(c)
		}
		return a.at - b.at
	})
	out := make([]A, len(es))
	for i, e := range es {
		out[i] = xs[e.at]
	}
	return out
}

func N_Std_Prelude__arrayAppend[A any](xs, ys []A) []A {
	switch {
	case len(xs) == 0:
		return ys
	case len(ys) == 0:
		return xs
	}
	out := make([]A, 0, len(xs)+len(ys))
	return append(append(out, xs...), ys...)
}

func N_Std_Prelude__arrayMap[A, B any](ctx *Ctx, xs []A, fn func(*Ctx, A) B) []B {
	out := make([]B, len(xs))
	for i, x := range xs {
		out[i] = fn(ctx, x)
	}
	return out
}

func N_Std_Prelude__arrayFold[A, B any](ctx *Ctx, xs []A, init B, fn func(*Ctx, B, A) B) B {
	acc := init
	for _, x := range xs {
		acc = fn(ctx, acc, x)
	}
	return acc
}

func N_Std_Prelude__arrayFlatMap[A, B any](ctx *Ctx, xs []A, fn func(*Ctx, A) []B) []B {
	out := []B{}
	for _, x := range xs {
		out = append(out, fn(ctx, x)...)
	}
	return out
}

func N_Std_Prelude__arrayShow[A any](xs []A, show func(A) string) string {
	b := []byte{'['}
	for i, x := range xs {
		if i > 0 {
			b = append(b, ", "...)
		}
		b = append(b, show(x)...)
	}
	return string(append(b, ']'))
}

// Grow is xs ++ ys where the compiler knows that xs is appended to only once
// (internal/emit/grow.go), so that the room behind its items is free. Go makes
// that room grow with the array, and a long one is copied seldom.
func Grow[A any](xs, ys []A) []A { return append(xs, ys...) }

// Clip is xs without the room behind its items: the next Grow copies it.
func Clip[A any](xs []A) []A { return xs[:len(xs):len(xs)] }
