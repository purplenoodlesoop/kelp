// Package rel is the release-build Go for the list benchmark: the same
// layout, with the known instance methods inlined by Kelp (rule R2) so
// operators are Go operators.
package rel

type List struct {
	Cons_0 int32
	Cons_1 *List
}

func V_build(n int32, acc *List) *List {
	for {
		if n == 0 {
			return acc
		}
		n, acc = n-1, &List{Cons_0: n, Cons_1: acc}
	}
}

func V_sum(xs *List, acc int32) int32 {
	for {
		if xs == nil {
			return acc
		}
		xs, acc = xs.Cons_1, acc+xs.Cons_0
	}
}

func V_listBench(n int32) int32 { return V_sum(V_build(n, nil), 0) }
