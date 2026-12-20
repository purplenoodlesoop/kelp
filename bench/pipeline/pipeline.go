// Package pipeline benchmarks an Option/Result-heavy pipeline: parse
// strings to ints (failures as Result), look each id up (Option of a
// pointer), sum the balances found. See dev/ for the Kelp program.
package pipeline

import (
	"strconv"

	"kelpbench/pipeline/acct"
)

// Total is the idiomatic Go version.
func Total(inputs []string, table []*acct.Acct) int64 {
	var sum int64
	for _, s := range inputs {
		id, err := strconv.Atoi(s)
		if err != nil {
			continue
		}
		if id >= 0 && id < len(table) {
			sum += table[id].Balance
		}
	}
	return sum
}

// Inputs returns n strings: every tenth is not a number, and half of the
// numbers are out of the table's range.
func Inputs(n, tableLen int) []string {
	out := make([]string, n)
	x := uint32(12345)
	for i := range out {
		x = x*1664525 + 1013904223
		id := int(x>>8) % (2 * tableLen)
		if i%10 == 9 {
			out[i] = "x" + strconv.Itoa(id)
		} else {
			out[i] = strconv.Itoa(id)
		}
	}
	return out
}

func Table(n int) []*acct.Acct {
	t := make([]*acct.Acct, n)
	for i := range t {
		t[i] = &acct.Acct{Name: "a" + strconv.Itoa(i), Balance: int64(i)}
	}
	return t
}
