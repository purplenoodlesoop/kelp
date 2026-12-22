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

func N_Std_Array_filter[A any](ctx *Ctx, xs []A, keep func(*Ctx, A) bool) []A {
	out := []A{}
	for _, x := range xs {
		if keep(ctx, x) {
			out = append(out, x)
		}
	}
	return out
}

func N_Std_Array__filterMap[A, O, B any](ctx *Ctx, xs []A, change func(*Ctx, A) O, keep func(O) bool, value func(O) B) []B {
	out := []B{}
	for _, x := range xs {
		if o := change(ctx, x); keep(o) {
			out = append(out, value(o))
		}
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

func N_Std_Array__sort[A, K any](xs []A, keys []K, compare func(K, K) int64) []A {
	type entry struct {
		key  K
		item A
	}
	es := make([]entry, len(xs))
	for i := range xs {
		es[i] = entry{keys[i], xs[i]}
	}
	slices.SortStableFunc(es, func(a, b entry) int {
		return int(compare(a.key, b.key))
	})
	out := make([]A, len(es))
	for i := range es {
		out[i] = es[i].item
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
