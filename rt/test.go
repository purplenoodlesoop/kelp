package rt

import (
	"math"
	"math/bits"
	"math/rand/v2"
	"strconv"
	"unicode/utf8"
)

// Natives of Std.Test (std/Std/Test.kelp). The random numbers are computed
// here from the seed with integer arithmetic alone (splitmix64), so that a
// seed gives the same values on every platform and with every Go version.

// seed is the seed of the run: the one the test plan gives, or a random one.
var seed = rand.Int64N(1 << 32)

// PropertyFailure is what a failed property adds to a test result.
type PropertyFailure struct {
	// Input is the smallest failing input found.
	Input string `json:"input"`
	Seed  int64  `json:"seed"`
	// Cases is how many inputs were tried, the failing one included.
	Cases   int64 `json:"cases"`
	Shrinks int64 `json:"shrinks"`
}

func N_Std_Test__seed() int64 { return seed }

func scramble(z uint64) uint64 {
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

// stream is a sequence of random numbers that starts from a seed.
type stream uint64

func (s *stream) next() uint64 {
	*s += 0x9e3779b97f4a7c15
	return scramble(uint64(*s))
}

// below returns a number from 0 up to but not including n, which is positive.
// The bias of the multiplication is below n in 2^64.
func (s *stream) below(n uint64) uint64 {
	hi, _ := bits.Mul64(s.next(), n)
	return hi
}

func N_Std_Test__mix(a, b int64) int64 {
	return int64(scramble(scramble(uint64(a)+0x9e3779b97f4a7c15) + uint64(b)))
}

func N_Std_Test__turn(place int64) int64 {
	for round := int64(1); ; round++ {
		if place <= round {
			return place - 1
		}
		place -= round
	}
}

func N_Std_Test__between(seed, start, end int64) int64 {
	if end <= start {
		return start
	}
	s := stream(seed)
	return int64(uint64(start) + s.below(uint64(end)-uint64(start)))
}

// within returns a number at most size away from 0, and one time in ten one
// of the edges: 0, 1, -1, the smallest and the largest.
func within(seed, size, smallest, largest int64) int64 {
	s := stream(seed)
	if s.below(10) == 0 {
		return [...]int64{0, 1, -1, smallest, largest}[s.below(5)]
	}
	size = max(size, 0)
	return int64(s.below(2*uint64(size)+1)) - size
}

func N_Std_Test__int(seed, size int64) int64 {
	return within(seed, size, math.MinInt64, math.MaxInt64)
}

func N_Std_Test__int32(seed, size int64) int32 {
	return int32(within(seed, size, math.MinInt32, math.MaxInt32))
}

// N_Std_Test__float returns a number at most size away from 0, and one time
// in ten one of the edges, NaN and the infinities included.
func N_Std_Test__float(seed, size int64) float64 {
	s := stream(seed)
	if s.below(10) == 0 {
		return [...]float64{0, math.Copysign(0, -1), 1, -1, math.NaN(), math.Inf(1), math.Inf(-1),
			math.MaxFloat64, math.SmallestNonzeroFloat64}[s.below(9)]
	}
	// The conversions keep Go from fusing the operations into one, which
	// would round differently on some processors.
	unit := float64(float64(s.next()>>11) / (1 << 53))
	return float64(float64(float64(unit*2)-1) * float64(max(size, 0)))
}

// characters are those of generated strings: letters and digits mostly, and
// the ones that often break code.
var characters = []string{
	"a", "b", "c", "d", "e", "x", "y", "z", "A", "Z", "0", "1", "9",
	" ", " ", "\n", "\t", "\"", "'", "\\", ",", ".", "-", "_", "/", "{", "}", "%",
	"\x00", "é", "ß", "Ω", "中", "\u0301", "🌿",
}

func N_Std_Test__string(seed, size int64) string {
	s := stream(seed)
	var b []byte
	for range s.below(uint64(max(size, 0)) + 1) {
		b = append(b, characters[s.below(uint64(len(characters)))]...)
	}
	return string(b)
}

// N_Std_Test__fingerprint is the FNV-1a hash.
func N_Std_Test__fingerprint(text string) int64 {
	h := uint64(14695981039346656037)
	for i := range len(text) {
		h = (h ^ uint64(text[i])) * 1099511628211
	}
	return int64(h)
}

func N_Std_Test__int8(seed, size int64) int8 {
	return int8(within(seed, size, math.MinInt8, math.MaxInt8))
}

func N_Std_Test__shrinkInt8(x int8) []int8 { return towards(x) }

func N_Std_Test__int16(seed, size int64) int16 {
	return int16(within(seed, size, math.MinInt16, math.MaxInt16))
}

func N_Std_Test__shrinkInt16(x int16) []int16 { return towards(x) }

func N_Std_Test__uint8(seed, size int64) uint8 { return unsigned[uint8](seed, size, math.MaxUint8) }

func N_Std_Test__shrinkUInt8(x uint8) []uint8 { return towards(x) }

func N_Std_Test__uint16(seed, size int64) uint16 { return unsigned[uint16](seed, size, math.MaxUint16) }

func N_Std_Test__shrinkUInt16(x uint16) []uint16 { return towards(x) }

func N_Std_Test__uint32(seed, size int64) uint32 { return unsigned[uint32](seed, size, math.MaxUint32) }

func N_Std_Test__shrinkUInt32(x uint32) []uint32 { return towards(x) }

func N_Std_Test__uint64(seed, size int64) uint64 { return unsigned[uint64](seed, size, math.MaxUint64) }

func N_Std_Test__shrinkUInt64(x uint64) []uint64 { return towards(x) }

// unsigned returns a number up to size, and one time in ten one of the edges:
// 0, 1 and the largest.
func unsigned[I uint8 | uint16 | uint32 | uint64](seed, size int64, largest I) I {
	s := stream(seed)
	if s.below(10) == 0 {
		return [...]I{0, 1, largest}[s.below(3)]
	}
	return I(s.below(uint64(max(size, 0)) + 1))
}

func N_Std_Test__float32(seed, size int64) float32 {
	switch x := N_Std_Test__float(seed, size); x {
	case math.MaxFloat64:
		return math.MaxFloat32
	case math.SmallestNonzeroFloat64:
		return math.SmallestNonzeroFloat32
	default:
		return float32(x)
	}
}

func N_Std_Test__shrinkFloat32(x float32) []float32 {
	out := []float32{}
	for _, y := range N_Std_Test__shrinkFloat(float64(x)) {
		// The largest Float is the largest Float32 here.
		switch narrow := float32(y); {
		case y == math.MaxFloat64:
			out = append(out, math.MaxFloat32)
		case y == -math.MaxFloat64:
			out = append(out, -math.MaxFloat32)
		case narrow != x:
			out = append(out, narrow)
		}
	}
	return out
}

// N_Std_Test__char returns one of the characters of generated strings, or one
// time in ten any character.
func N_Std_Test__char(seed, size int64) Char {
	s := stream(seed)
	if s.below(10) == 0 {
		// The surrogates, 0xd800 to 0xdfff, are not characters.
		c := Char(s.below(0x110000 - 0x800))
		if c >= 0xd800 {
			c += 0x800
		}
		return c
	}
	r, _ := utf8.DecodeRuneInString(characters[s.below(uint64(len(characters)))])
	return Char(r)
}

func N_Std_Test__shrinkChar(c Char) []Char {
	if c == 'a' {
		return []Char{}
	}
	return []Char{'a'}
}

// towards lists simpler integers: 0, the positive one of a negative number,
// and then numbers ever closer to x.
func towards[I integer](x I) []I {
	out := []I{}
	if x == 0 {
		return out
	}
	out = append(out, 0)
	if x < 0 && -x > 0 {
		out = append(out, -x)
	}
	for d := x / 2; d != 0; d /= 2 {
		out = append(out, x-d)
	}
	return out
}

func N_Std_Test__shrinkInt(x int64) []int64   { return towards(x) }
func N_Std_Test__shrinkInt32(x int32) []int32 { return towards(x) }

// N_Std_Test__shrinkFloat lists simpler numbers. Each has a smaller distance
// from 0, or as many and no fraction, so that shrinking ends.
func N_Std_Test__shrinkFloat(x float64) []float64 {
	switch {
	case x == 0:
		return []float64{}
	case math.IsNaN(x):
		return []float64{0}
	case math.IsInf(x, 0):
		return []float64{0, math.Copysign(math.MaxFloat64, x)}
	}
	out := []float64{0}
	if x < 0 {
		out = append(out, -x)
	}
	if whole := math.Trunc(x); whole != x && whole != 0 {
		out = append(out, whole)
	}
	if half := math.Trunc(x / 2); half != 0 && half != x {
		out = append(out, half)
	}
	if next := x - math.Copysign(1, x); math.Trunc(x) == x && next != 0 && math.Abs(next) < math.Abs(x) {
		out = append(out, next)
	}
	return out
}

func N_Std_Test__characters(text string) []string {
	out := []string{}
	for _, r := range text {
		out = append(out, string(r))
	}
	return out
}

func N_Std_Test__describe[A any](x A) string { return Show(x) }

func counted(n int64, what string) string {
	if n != 1 {
		what += "s"
	}
	return strconv.FormatInt(n, 10) + " " + what
}

// caught runs the action and returns its failure: a failed assertion, or a
// crash with its location. An abort and a cancellation are neither and pass
// through.
func caught(action func()) (failure *AssertError) {
	defer func() {
		switch x := recover().(type) {
		case nil:
		case abortSignal, *cancellation:
			panic(x)
		case *AssertError:
			failure = x
		default:
			failure = &AssertError{Msg: crash(x).Error()}
		}
	}()
	action()
	return nil
}

func N_Std_Test__passes(ctx *Ctx, action func(*Ctx) struct{}) bool {
	return caught(func() { action(ctx) }) == nil
}

func N_Std_Test__report(ctx *Ctx, input string, seed, cases, shrinks int64, action func(*Ctx) struct{}) struct{} {
	failure := caught(func() { action(ctx) })
	if failure == nil {
		failure = &AssertError{Msg: "the property failed, and passed when tried again on the same input"}
	}
	msg := failure.Msg + "\nproperty failed for the input: " + input +
		"\nafter " + counted(cases, "case") + " and " + counted(shrinks, "shrinking step") +
		"; replay with --seed " + strconv.FormatInt(seed, 10)
	panic(&AssertError{Msg: msg, Span: failure.Span,
		Property: &PropertyFailure{Input: input, Seed: seed, Cases: cases, Shrinks: shrinks}})
}

func N_Std_Test__close[A, B any](ctx *Ctx, f func(*Ctx, A) B) func(A) B {
	return func(a A) B { return f(ctx, a) }
}

func N_Std_Test__closeEach[A, B any](ctx *Ctx, generate func(int64, int64) func(*Ctx, A) B) func(int64, int64) func(A) B {
	return func(seed, size int64) func(A) B { return N_Std_Test__close(ctx, generate(seed, size)) }
}
