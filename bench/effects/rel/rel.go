// Package rel is the release-build Go for the effect benchmark.
//
// The Tick handler of effectBench is statically known at every perform
// once nest and loop are specialized to it (R1 on handler arguments, the
// same as on any known function argument), so tick() is a direct call of
// the clause, inlined to the constant 1 (R4, R2); the Noise handlers are
// never performed and disappear. nest's recursion over k stays, since k
// is not known statically.
//
// The abort form: try, deep and check are inlined into the fold's loop
// (R3); fail(i) is then a perform of the handler entered in the same
// function, so abort becomes a branch to the handler's result (R4), and
// case of known variant removes the Result (R5).
package rel

func V_loop_tick1(n, acc int64) int64 {
	for {
		if n == 0 {
			return acc
		}
		n, acc = n-1, acc+1
	}
}

func V_nest_tick1(k, n int64) int64 {
	if k == 0 {
		return V_loop_tick1(n, 0)
	}
	return V_nest_tick1(k-1, n)
}

func V_effectBench(depth, n int64) int64 { return V_nest_tick1(depth-1, n) }

func V_tryAll(n int64) int64 {
	acc := int64(0)
	for i := int64(0); i < n; i++ {
		if i%8 == 0 {
			continue
		}
		acc = acc + (i + 1)
	}
	return acc
}
