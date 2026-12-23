// Package state benchmarks a server that keeps its maps in one State: every
// request looks at them and changes some. See
// internal/emit/testdata/bench/State.kelp for the Kelp program.
package state

type edge struct {
	enrolled map[int64]int64
	attempts map[int64]int64
	rosters  []int64
	events   int64
	name     string
}

// Serve is the idiomatic Go version: a struct with maps that change.
func Serve(requests int64) int64 {
	e := &edge{enrolled: map[int64]int64{}, attempts: map[int64]int64{}, rosters: make([]int64, 16), name: "edge"}
	var answers int64
	for n := requests; n > 0; n-- {
		e.enrolled[n%1000] = n
		e.attempts[n%50]++
		e.rosters[n%16] = n
		if n%8 == 0 {
			delete(e.enrolled, (n+500)%1000)
		}
		e.events++
		answers += e.attempts[n%50] + int64(len(e.enrolled))
	}
	return answers + e.events
}
