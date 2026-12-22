package rt

import (
	"math"
	"math/rand/v2"
	"testing"
)

// The state carried through Kelp gives what one generator of Go's gives.
func TestSeededFollowsPCG(t *testing.T) {
	seed := int64(-7)
	want := rand.NewPCG(uint64(seed), 0)
	state := pcgState{seed, 0}
	for range 100 {
		r := N_Std_Random__seededBetween(state, math.MinInt64, math.MaxInt64)
		n := uint64(math.MaxUint64) // the length of the range
		v := want.Uint64()
		for v < -n%n {
			v = want.Uint64()
		}
		if got := r.F0; got != int64(uint64(1<<63)+v%n) {
			t.Fatalf("got %d from %d", got, v)
		}
		f := N_Std_Random__seededFraction(r.F1)
		if w := float64(want.Uint64()>>11) / (1 << 53); f.F0 != w {
			t.Fatalf("got %v, want %v", f.F0, w)
		}
		state = f.F1
	}
}

func TestBetweenDrawsAgainBelowTheThreshold(t *testing.T) {
	// 2^64 mod 3 is 1: a draw of 0 is thrown away.
	draws := []uint64{0, 5}
	next := func() uint64 {
		v := draws[0]
		draws = draws[1:]
		return v
	}
	if got := between(next, 10, 13); got != 12 || len(draws) != 0 {
		t.Errorf("got %d, %d draws left", got, len(draws))
	}
}

func TestBetweenOfNothingDrawsNothing(t *testing.T) {
	for _, r := range [][2]int64{{3, 3}, {3, -3}, {math.MaxInt64, math.MinInt64}} {
		if got := between(nil, r[0], r[1]); got != r[0] {
			t.Errorf("between(%d, %d) = %d", r[0], r[1], got)
		}
	}
}

func TestFractionStaysBelowOne(t *testing.T) {
	if v := fraction(func() uint64 { return math.MaxUint64 }); v >= 1 || v < 0.999999 {
		t.Errorf("got %v", v)
	}
	if v := fraction(func() uint64 { return 0 }); v != 0 {
		t.Errorf("got %v", v)
	}
}
