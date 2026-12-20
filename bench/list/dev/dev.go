// Package dev is the development-build Go for the list benchmark.
//
//	type List { Cons(Int, List), Nil }
//	build(Int n, List acc) -> List { if n == 0 { acc } else { build(n - 1, Cons(n, acc)) } }
//	sum(List xs, Int acc) -> Int { match xs { Nil -> acc, Cons(x, rest) -> sum(rest, acc + x) } }
//	listBench(Int n) -> Int { sum(build(n, Nil), 0) }
//
// Rules applied: List is recursive (layout L4: pointer to a struct; its
// single variant without fields is nil; one variant with fields needs no
// tag); operators at Int are methods of statically known instances, so
// they are direct calls of the instance's method functions (rule D2); self
// tail calls are loops (rule D5).
package dev

import "kelpbench/std"

type List struct {
	Cons_0 int32
	Cons_1 *List
}

func V_build(n int32, acc *List) *List {
	for {
		if std.Eq_Int_eq(n, 0) {
			return acc
		}
		n, acc = std.Num_Int_sub(n, 1), &List{Cons_0: n, Cons_1: acc}
	}
}

func V_sum(xs *List, acc int32) int32 {
	for {
		if xs == nil {
			return acc
		}
		x, rest := xs.Cons_0, xs.Cons_1
		xs, acc = rest, std.Num_Int_add(acc, x)
	}
}

func V_listBench(n int32) int32 { return V_sum(V_build(n, nil), 0) }
