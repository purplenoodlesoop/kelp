// Package devgen is the alternative development form measured against
// dictionaries: the dictionary as a Go type parameter constrained by an
// interface, with zero-size instance types carrying the methods.
package devgen

import "kelpbench/kelprt"

type Num[A any] interface {
	Add(A, A) A
	FromInt(int64) A
}

type NumInt struct{}

func (NumInt) Add(l, r int64) int64  { return l + r }
func (NumInt) FromInt(v int64) int64 { return int64(v) }

type NumFloat struct{}

func (NumFloat) Add(l, r float64) float64 { return l + r }
func (NumFloat) FromInt(v int64) float64  { return float64(v) }

func V_sumAll[A any, D Num[A]](xs []A) A {
	var d D
	return kelprt.ArrayFold(nil, xs, d.FromInt(0), func(_ *kelprt.Ctx, acc A, x A) A { return d.Add(acc, x) })
}

func V_sumInts(xs []int64) int64       { return V_sumAll[int64, NumInt](xs) }
func V_sumFloats(xs []float64) float64 { return V_sumAll[float64, NumFloat](xs) }

// V_sumAllLoop is the same with the fold written as a loop, to separate
// the cost of the dictionary from the cost of the closure.
func V_sumAllLoop[A any, D Num[A]](xs []A) A {
	var d D
	acc := d.FromInt(0)
	for _, x := range xs {
		acc = d.Add(acc, x)
	}
	return acc
}

func V_sumIntsLoop(xs []int64) int64 { return V_sumAllLoop[int64, NumInt](xs) }
