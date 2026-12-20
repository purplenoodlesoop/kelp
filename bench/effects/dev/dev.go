// Package dev is the development-build Go for the effect benchmark.
//
//	effect Tick { tick() -> Int }
//	effect Noise { noise() -> Unit }
//	{ Tick, Noise } loop(Int n, Int acc) -> Int { if n == 0 { acc } else { loop(n - 1, acc + tick()) } }
//	{ Tick, Noise } nest(Int k, Int n) -> Int {
//	  if k == 0 { loop(n, 0) } else { match nest(k - 1, n) { noise() -> () } }
//	}
//	effectBench(Int depth, Int n) -> Int { match nest(depth - 1, n) { tick() -> 1, noise() -> () } }
//
//	// the same through a row-polymorphic native: the lambda's tick() is
//	// resolved in the dynamic environment on every call
//	{ Tick, Noise } loopFold(Int n) -> Int { intFold(n, 0, (acc, i) -> acc + tick()) }
//
//	// abort: fail inside three calls under try
//	{ Fail<Int> } check(Int i) -> Int { if i % 8 == 0 { fail(i) } else { i } }
//	{ Fail<Int> } deep(Int i) -> Int { check(i) + 1 }
//	tryAll(Int n) -> Int  // sums try(() -> deep(i)) over 0 .. n-1, failures counting 0
//
// Rules applied: each effect of a closed row is a typed handler pointer
// parameter, in row order (rule D4); a perform is a call of the handler's
// clause field; a handling match whose clauses never abort builds the
// handler and calls the body directly, with no frame and no recover (rule
// D9); a function with a row variable (intFold) takes a Ctx holding only
// the innermost handler per label, so a lookup walks the row's labels,
// never the handler depth.
package dev

import (
	"kelpbench/kelprt"
	"kelpbench/std"
)

const keyTick, keyNoise = "Bench.Tick", "Bench.Noise"

type H_Tick struct{ Tick func() int32 }
type H_Noise struct{ Noise func() }

func V_loop(hTick *H_Tick, hNoise *H_Noise, n, acc int32) int32 {
	for {
		if std.Eq_Int_eq(n, 0) {
			return acc
		}
		n, acc = std.Num_Int_sub(n, 1), std.Num_Int_add(acc, hTick.Tick())
	}
}

func V_nest(hTick *H_Tick, hNoise *H_Noise, k, n int32) int32 {
	if std.Eq_Int_eq(k, 0) {
		return V_loop(hTick, hNoise, n, 0)
	}
	T_1 := &H_Noise{Noise: func() {}}
	return V_nest(hTick, T_1, std.Num_Int_sub(k, 1), n)
}

func V_effectBench(depth, n int32) int32 {
	T_1 := &H_Tick{Tick: func() int32 { return 1 }}
	T_2 := &H_Noise{Noise: func() {}}
	return V_nest(T_1, T_2, std.Num_Int_sub(depth, 1), n)
}

// Row-tail form.

func V_loopFold(hTick *H_Tick, hNoise *H_Noise, n int32) int32 {
	T_1 := (*kelprt.Ctx)(nil).Push(keyNoise, hNoise).Push(keyTick, hTick)
	return kelprt.IntFold(T_1, n, int32(0), func(ctx *kelprt.Ctx, acc int32, i int32) int32 {
		return std.Num_Int_add(acc, kelprt.Get[*H_Tick](ctx, keyTick).Tick())
	})
}

func V_nestFold(hTick *H_Tick, hNoise *H_Noise, k, n int32) int32 {
	if std.Eq_Int_eq(k, 0) {
		return V_loopFold(hTick, hNoise, n)
	}
	return V_nestFold(hTick, &H_Noise{Noise: func() {}}, std.Num_Int_sub(k, 1), n)
}

func V_effectBenchFold(depth, n int32) int32 {
	return V_nestFold(&H_Tick{Tick: func() int32 { return 1 }}, &H_Noise{Noise: func() {}}, std.Num_Int_sub(depth, 1), n)
}

// Abort.

func V_check(hFail *std.H_Fail[int32], i int32) int32 {
	if std.Eq_Int_eq(std.Num_Int_mod(i, 8), 0) {
		hFail.Fail(i)
		kelprt.Unreachable()
	}
	return i
}

func V_deep(hFail *std.H_Fail[int32], i int32) int32 {
	return std.Num_Int_add(V_check(hFail, i), 1)
}

func V_tryAll(n int32) int32 {
	return kelprt.IntFold(nil, n, int32(0), func(ctx *kelprt.Ctx, acc int32, i int32) int32 {
		T_1 := std.Try(ctx, func(hFail *std.H_Fail[int32], _ *kelprt.Ctx) int32 { return V_deep(hFail, i) })
		switch T_1.Tag {
		case 1:
			return std.Num_Int_add(acc, T_1.Ok_0)
		default:
			return acc
		}
	})
}
