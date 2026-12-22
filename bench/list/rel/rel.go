// Package rel is the release-build Go for the list benchmark: the same
// layout, with the known instance methods inlined by Kelp (rule R2) so
// operators are Go operators.
package rel

type List struct {
	Cons_0 int64
	Cons_1 *List
}

func V_build(n int64, acc *List) *List {
	for {
		if n == 0 {
			return acc
		}
		n, acc = n-1, &List{Cons_0: n, Cons_1: acc}
	}
}

func V_sum(xs *List, acc int64) int64 {
	for {
		if xs == nil {
			return acc
		}
		xs, acc = xs.Cons_1, acc+xs.Cons_0
	}
}

func V_listBench(n int64) int64 { return V_sum(V_build(n, nil), 0) }
