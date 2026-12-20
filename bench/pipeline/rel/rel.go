// Package rel is the release-build Go for the Option/Result pipeline.
//
// Rules applied, in optimizer order: specialization of arrayFold and try
// (R1); inlining of parse, find and try (R3); the Fail clause of the
// inlined try is statically known and aborts to the handler just
// entered, so fail(err) becomes a branch to the handler's result (R4);
// case of known variant and case of case remove every Result value (R5);
// Option<Go.Ptr<T>> is a nil-able pointer (L2); fold over an array becomes
// a loop (R6). The nil check of the pointer result disappears because
// Go.Ptr values in arrays are already checked where they entered Kelp.
package rel

import (
	"strconv"

	"kelpbench/pipeline/acct"
)

func V_total(inputs []string, table []*acct.Acct) int64 {
	acc := int64(0)
	for _, s := range inputs {
		T_2, T_3 := strconv.Atoi(s)
		if T_3 != nil {
			continue
		}
		id := int32(int64(T_2))
		var a *acct.Acct
		if id >= 0 && id < int32(len(table)) {
			a = table[id]
		}
		if a != nil {
			acc = acc + a.Balance
		}
	}
	return acc
}
