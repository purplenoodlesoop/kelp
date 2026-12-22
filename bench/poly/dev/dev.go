// Package dev is the development-build Go for the polymorphism benchmark,
// in dictionary form (the form the spec prescribes for development
// builds).
//
//	{ Num<a> } sumAll(Array<a> xs) -> a { arrayFold(xs, fromInt(0), (acc, x) -> acc + x) }
//	{ Functor<f> } incAll(f<Int> xs) -> f<Int> { map(xs, (x) -> x + 1) }
//	sumInts(Array<Int> xs) -> Int { sumAll(xs) }
//	sumFloats(Array<Float> xs) -> Float { sumAll(xs) }
//	incArray(Array<Int> xs) -> Array<Int> { incAll(xs) }
//	incOption(Option<Int> o) -> Option<Int> { incAll(o) }
//
// Rules applied: a type variable of kind * is a Go type parameter (rule
// D1); a class constraint is a typed dictionary pointer parameter (rule
// D2), whose method fields are called; a type variable of higher kind
// cannot be a Go type parameter, so f<...> and the element types under it
// are boxed, and the caller converts at the boundary (rule D8).
package dev

import (
	"kelpbench/kelprt"
	"kelpbench/std"
)

func V_sumAll[A any](dNum *std.D_Num[A], xs []A) A {
	return kelprt.ArrayFold(nil, xs, dNum.FromInt(0), func(_ *kelprt.Ctx, acc A, x A) A { return dNum.Add(acc, x) })
}

func V_sumInts(xs []int64) int64       { return V_sumAll(std.I_Num_Int, xs) }
func V_sumFloats(xs []float64) float64 { return V_sumAll(std.I_Num_Float, xs) }

// V_incAll works on boxed values: f<Int> is any, and so is the Int the
// lambda receives.
func V_incAll(dFunctor *std.D_Functor, xs any) any {
	return dFunctor.Map(xs, func(x any) any { return std.Num_Int_add(x.(int64), 1) })
}

// V_incArray converts []int64 to the boxed representation and back.
func V_incArray(xs []int64) []int64 {
	T_1 := make([]any, len(xs))
	for i, x := range xs {
		T_1[i] = x
	}
	T_2 := V_incAll(std.I_Functor_Array, T_1).([]any)
	T_3 := make([]int64, len(T_2))
	for i, x := range T_2 {
		T_3[i] = x.(int64)
	}
	return T_3
}

func V_incOption(o std.Option[int64]) std.Option[int64] {
	T_1 := std.Option[any]{Tag: o.Tag, Some_0: any(o.Some_0)}
	T_2 := V_incAll(std.I_Functor_Option, T_1).(std.Option[any])
	if T_2.Tag == 0 {
		return std.Option[int64]{Tag: 0, Some_0: T_2.Some_0.(int64)}
	}
	return std.Option[int64]{Tag: 1}
}
