package rt

import (
	"math"
	"math/bits"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Natives of Std.Prelude (std/Std/Prelude.kelp) with their typed
// signatures: the Go types of their Kelp parameters and result, and a
// leading *Ctx when the declaration has an effect row variable (whose
// handlers function arguments may need). Arithmetic wraps on overflow like
// Go's; division and remainder truncate toward zero and an integer
// division by zero panics, as in Go.

// N_Std_Prelude_runState is the native State<s> handler: it runs action with
// a cell and returns its result with the final value. state is the text of S
// (see Push).
//
// Each operation is atomic because nothing else can run between its parts:
// there are no tasks yet, and a function passed to Go cannot require State.
// Once either exists, the cell must become an atomic pointer that update and
// modify replace by compare-and-swap, running change again on a collision
// (SPEC.md section 15, "State").
func N_Std_Prelude_runState[S, A any](ctx *Ctx, state string, initial S, action func(*Ctx) A) struct {
	F0 A
	F1 S
} {
	cell := initial
	h := &H_State[S]{
		O_get:    func() S { return cell },
		O_update: func(change func(S) S) struct{} { cell = change(cell); return struct{}{} },
		O_modify: func(change func(S) struct {
			F0 any
			F1 S
		}) any {
			r := change(cell)
			cell = r.F1
			return r.F0
		},
	}
	r := action(Push(ctx, "Std.Prelude.State", state, h))
	return struct {
		F0 A
		F1 S
	}{r, cell}
}

func cmp[T int32 | int64 | float64 | string](a, b T) int64 {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func N_Std_Prelude__intEq(a, b int64) bool   { return a == b }
func N_Std_Prelude__intCmp(a, b int64) int64 { return cmp(a, b) }
func N_Std_Prelude__intShow(a int64) string  { return strconv.FormatInt(int64(a), 10) }
func N_Std_Prelude__intAdd(a, b int64) int64 { return a + b }
func N_Std_Prelude__intSub(a, b int64) int64 { return a - b }
func N_Std_Prelude__intMul(a, b int64) int64 { return a * b }
func N_Std_Prelude__intDiv(a, b int64) int64 { return a / b }
func N_Std_Prelude__intMod(a, b int64) int64 { return a % b }
func N_Std_Prelude__intNegate(a int64) int64 { return -a }

func N_Std_Prelude__int32Eq(a, b int32) bool   { return a == b }
func N_Std_Prelude__int32Cmp(a, b int32) int64 { return cmp(a, b) }
func N_Std_Prelude__int32Show(a int32) string  { return strconv.FormatInt(int64(a), 10) }
func N_Std_Prelude__int32Add(a, b int32) int32 { return a + b }
func N_Std_Prelude__int32Sub(a, b int32) int32 { return a - b }
func N_Std_Prelude__int32Mul(a, b int32) int32 { return a * b }
func N_Std_Prelude__int32Div(a, b int32) int32 { return a / b }
func N_Std_Prelude__int32Mod(a, b int32) int32 { return a % b }
func N_Std_Prelude__int32Negate(a int32) int32 { return -a }

// N_Std_Prelude__int32FromInt is Num<Int32>.fromInt: it stops the program
// when the value does not fit (SPEC.md section 6, "Numbers").
func N_Std_Prelude__int32FromInt(a int64) int32 {
	if a != int64(int32(a)) {
		panic(&RangeError{Value: a, Type: "Int32"})
	}
	return int32(a)
}

func N_Std_Prelude__floatEq(a, b float64) bool     { return a == b }
func N_Std_Prelude__floatShow(a float64) string    { return showFloat(a) }
func N_Std_Prelude__floatAdd(a, b float64) float64 { return a + b }
func N_Std_Prelude__floatSub(a, b float64) float64 { return a - b }

// N_Std_Prelude__floatMul rounds its product explicitly, so that Go never
// fuses it with an addition into an FMA instruction: development and
// release builds must round identically.
func N_Std_Prelude__floatMul(a, b float64) float64 { return float64(a * b) }
func N_Std_Prelude__floatDiv(a, b float64) float64 { return a / b }
func N_Std_Prelude__floatNegate(a float64) float64 { return -a }
func N_Std_Prelude__floatFromInt(a int64) float64  { return float64(a) }

// N_Std_Prelude__floatCmp is a total order: NaN after every other value
// and equal to itself, -0.0 equal to 0.0 (_floatEq stays IEEE ==).
func N_Std_Prelude__floatCmp(a, b float64) int64 {
	an, bn := a != a, b != b
	switch {
	case an && bn:
		return 0
	case an:
		return 1
	case bn:
		return -1
	}
	return cmp(a, b)
}

// showFloat renders the shortest representation that reads back as the
// same Float, with ".0" added when it would otherwise look like an Int.
func showFloat(f float64) string { return showFloatBits(f, 64) }

func showFloatBits(f float64, bits int) string {
	switch {
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	}
	s := strconv.FormatFloat(f, 'g', -1, bits)
	if !strings.ContainsAny(s, ".eIN") {
		return s + ".0"
	}
	// Go writes 1e+21 and 1e-07; a Kelp literal is 1e21 and 1e-7.
	if m, e, ok := strings.Cut(s, "e"); ok {
		sign := ""
		if e[0] == '-' {
			sign = "-"
		}
		return m + "e" + sign + strings.TrimLeft(e, "+-0")
	}
	return s
}

func N_Std_Prelude__stringEq(a, b string) bool       { return a == b }
func N_Std_Prelude__stringCmp(a, b string) int64     { return cmp(a, b) }
func N_Std_Prelude__stringQuote(a string) string     { return Quote(a) }
func N_Std_Prelude__stringAppend(a, b string) string { return a + b }

// Quote renders s as a Kelp string literal: characters that cannot stand in
// one are escaped, and so are "${", which would begin an interpolation, and
// invalid bytes.
func Quote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '$' && strings.HasPrefix(s[i:], "${"):
			b.WriteString(`\$`)
		case r == utf8.RuneError && n == 1:
			b.WriteString(`\u{` + strconv.FormatUint(uint64(s[i]), 16) + `}`)
		default:
			b.WriteString(escape(r))
		}
		i += n
	}
	b.WriteByte('"')
	return b.String()
}

// N_Std_Prelude_unreachable stops the program at a point it can never reach.
// The emitter passes the location of the call first.
func N_Std_Prelude_unreachable[A any](at Span, message string) A {
	panic(&Error{Msg: message, At: at})
}

// N_Std_Prelude_using releases what it acquired however use ends: a defer
// also runs while an abort or a crash unwinds. An abort or a crash of release
// itself takes the place of the one under way.
func N_Std_Prelude_using[A, B any](ctx *Ctx, acquire func(*Ctx) A, release func(*Ctx, A) struct{}, use func(*Ctx, A) B) B {
	a := acquire(ctx)
	defer release(ctx, a)
	return use(ctx, a)
}

// N_Std_Prelude__once is what a Lazy holds. A computation that crashes is
// run again by the next force. No Kelp program can make a lazy value that
// needs itself, since only functions can refer to themselves, so waiting for
// the lock always ends.
func N_Std_Prelude__once[A any](compute func() A) func() A {
	cell := &Lazy[A]{}
	return func() A {
		return cell.Get(func() A {
			v := compute()
			compute = nil // what it holds is no longer needed
			return v
		})
	}
}

func N_Std_Prelude__floatFloor(a float64) float64      { return math.Floor(a) }
func N_Std_Prelude__floatCeiling(a float64) float64    { return math.Ceil(a) }
func N_Std_Prelude__floatRound(a float64) float64      { return math.Round(a) }
func N_Std_Prelude__floatSquareRoot(a float64) float64 { return math.Sqrt(a) }
func N_Std_Prelude__floatPower(a, b float64) float64   { return math.Pow(a, b) }

// Hashes depend on nothing but the value and the seed, so hashing is pure. The
// collections pass a seed of their own that no program can see (rt/cells.go).

// mix is a bijection that spreads every bit of its input over the result
// (the finalizer of SplitMix64).
func mix(x uint64) uint64 {
	x += 0x9e3779b97f4a7c15
	x = (x ^ x>>30) * 0xbf58476d1ce4e5b9
	x = (x ^ x>>27) * 0x94d049bb133111eb
	return x ^ x>>31
}

func N_Std_Prelude__intHash(a, seed int64) int64 {
	// The product keeps hash(1, 2) and hash(2, 1) apart.
	return int64(mix(uint64(a) ^ uint64(seed)*0xa0761d6478bd642f))
}

func N_Std_Prelude__int32Hash(a int32, seed int64) int64 {
	return N_Std_Prelude__intHash(int64(a), seed)
}

// N_Std_Prelude__stringHash reads eight bytes at a time, folding each into
// the state with a 128-bit product.
func N_Std_Prelude__stringHash(s string, seed int64) int64 {
	const k0, k1 = 0xa0761d6478bd642f, 0xe7037ed1a0b428db
	fold := func(a, b uint64) uint64 {
		hi, lo := bits.Mul64(a, b)
		return hi ^ lo
	}
	h := mix(uint64(seed)) ^ uint64(len(s))
	for len(s) >= 8 {
		w := uint64(s[0]) | uint64(s[1])<<8 | uint64(s[2])<<16 | uint64(s[3])<<24 |
			uint64(s[4])<<32 | uint64(s[5])<<40 | uint64(s[6])<<48 | uint64(s[7])<<56
		h = fold(h^w, k1) + k0
		s = s[8:]
	}
	var w uint64
	for i := range len(s) {
		w |= uint64(s[i]) << (8 * i)
	}
	return int64(mix(fold(h^w, k1)))
}
