package rt

import (
	crand "crypto/rand"
	"encoding/binary"
	"math/rand/v2"
	"slices"
)

// Natives of Std.Random (std/Std/Random.kelp).
//
// Random.runSeeded gives the same numbers in every version, so everything that
// decides them is fixed here: the generator is math/rand/v2's PCG, seeded with
// (seed, 0), and the two reductions of its output below are Kelp's own, since
// Go does not promise that those of rand.Rand stay as they are.

// between returns a number from start up to but not including end, each as
// likely, and start, drawing nothing, when end is not larger. The draws below
// 2^64 mod n are thrown away, which leaves a whole number of runs of n.
func between(next func() uint64, start, end int64) int64 {
	if end <= start {
		return start
	}
	n := uint64(end) - uint64(start)
	for {
		if v := next(); v >= -n%n {
			return int64(uint64(start) + v%n)
		}
	}
}

// fraction returns a multiple of 2^-53 from 0 up to but not including 1: the
// upper 53 bits of one draw.
func fraction(next func() uint64) float64 {
	return float64(next()>>11) / (1 << 53)
}

// secure draws from the system's secure source. crypto/rand.Read never fails:
// Go ends the program when the system cannot give random bytes.
func secure() uint64 {
	var b [8]byte
	crand.Read(b[:])
	return binary.LittleEndian.Uint64(b[:])
}

func N_Std_Random__secureBetween(start, end int64) int64 { return between(secure, start, end) }
func N_Std_Random__secureFraction() float64              { return fraction(secure) }

// A seeded generator is a value in Kelp: the two halves of PCG's state. They
// go in and out of Go's PCG in its own binary form, "pcg:" and both halves,
// which is also how it is seeded.
type pcgState = struct {
	F0 int64
	F1 int64
}

func resume(s pcgState) *rand.PCG {
	return rand.NewPCG(uint64(s.F0), uint64(s.F1))
}

func stateOf(p *rand.PCG) pcgState {
	b, _ := p.MarshalBinary() // never fails
	return pcgState{int64(binary.BigEndian.Uint64(b[4:])), int64(binary.BigEndian.Uint64(b[12:]))}
}

func N_Std_Random__seededBetween(s pcgState, start, end int64) struct {
	F0 int64
	F1 pcgState
} {
	p := resume(s)
	v := between(p.Uint64, start, end)
	return struct {
		F0 int64
		F1 pcgState
	}{v, stateOf(p)}
}

func N_Std_Random__seededFraction(s pcgState) struct {
	F0 float64
	F1 pcgState
} {
	p := resume(s)
	v := fraction(p.Uint64)
	return struct {
		F0 float64
		F1 pcgState
	}{v, stateOf(p)}
}

func N_Std_Random__secureBytes(count int64) []uint8 {
	b := make([]uint8, max(count, 0))
	crand.Read(b)
	return b
}

// Eight bytes come of one draw, the lowest first, and the rest of the last one is
// thrown away.
func N_Std_Random__seededBytes(s pcgState, count int64) struct {
	F0 []uint8
	F1 pcgState
} {
	p := resume(s)
	b := make([]uint8, 0, max(count, 0)+7)
	for int64(len(b)) < count {
		b = binary.LittleEndian.AppendUint64(b, p.Uint64())
	}
	return struct {
		F0 []uint8
		F1 pcgState
	}{b[:max(count, 0):max(count, 0)], stateOf(p)}
}

func N_Std_Random__swapped[A any](xs []A, positions []int64) []A {
	out := slices.Clone(xs)
	for i, j := range positions {
		out[i], out[j] = out[j], out[i]
	}
	return out
}
