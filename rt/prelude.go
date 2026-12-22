package rt

import (
	"math"
	"strconv"
	"strings"
	"unicode"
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
func showFloat(f float64) string {
	switch {
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	}
	s := strconv.FormatFloat(f, 'g', -1, 64)
	if strings.ContainsAny(s, ".eIN") {
		return s
	}
	return s + ".0"
}

func N_Std_Prelude__stringEq(a, b string) bool       { return a == b }
func N_Std_Prelude__stringCmp(a, b string) int64     { return cmp(a, b) }
func N_Std_Prelude__stringQuote(a string) string     { return Quote(a) }
func N_Std_Prelude__stringAppend(a, b string) string { return a + b }

// Quote renders s as a Kelp string literal: \" \\ \n \t are escaped,
// other non-printable characters and invalid bytes become \u{...}.
func Quote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '\\':
			b.WriteString(`\\`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\t':
			b.WriteString(`\t`)
		case r == utf8.RuneError && n == 1:
			b.WriteString(`\u{` + strconv.FormatUint(uint64(s[i]), 16) + `}`)
		case unicode.IsPrint(r):
			b.WriteRune(r)
		default:
			b.WriteString(`\u{` + strconv.FormatUint(uint64(r), 16) + `}`)
		}
		i += n
	}
	b.WriteByte('"')
	return b.String()
}

func N_Std_Prelude_arrayLength[A any](xs []A) int64   { return int64(len(xs)) }
func N_Std_Prelude_arrayGet[A any](xs []A, i int64) A { return xs[i] }

func N_Std_Prelude_arrayAppend[A any](xs, ys []A) []A {
	switch {
	case len(xs) == 0:
		return ys
	case len(ys) == 0:
		return xs
	}
	out := make([]A, 0, len(xs)+len(ys))
	return append(append(out, xs...), ys...)
}

func N_Std_Prelude_arrayMap[A, B any](ctx *Ctx, xs []A, fn func(*Ctx, A) B) []B {
	out := make([]B, len(xs))
	for i, x := range xs {
		out[i] = fn(ctx, x)
	}
	return out
}

func N_Std_Prelude_arrayFold[A, B any](ctx *Ctx, xs []A, init B, fn func(*Ctx, B, A) B) B {
	acc := init
	for _, x := range xs {
		acc = fn(ctx, acc, x)
	}
	return acc
}

func N_Std_Prelude_arrayFlatMap[A, B any](ctx *Ctx, xs []A, fn func(*Ctx, A) []B) []B {
	out := []B{}
	for _, x := range xs {
		out = append(out, fn(ctx, x)...)
	}
	return out
}

// N_Std_Prelude_unreachable stops the program at a point it can never reach.
// The emitter passes the location of the call first.
func N_Std_Prelude_unreachable[A any](at Span, message string) A {
	panic(&Error{Msg: message, At: at})
}
