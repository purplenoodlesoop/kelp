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

// N_Std_Prelude_runState is the native State<s> handler: it runs action
// with a State handler whose get and put read and write a cell, and
// returns the tuple (result, final state).
func N_Std_Prelude_runState[S, A any](ctx *Ctx, initial S, action func(*Ctx) A) struct {
	F0 A
	F1 S
} {
	cell := initial
	h := &H_State[S]{
		O_get: func() S { return cell },
		O_put: func(s S) struct{} { cell = s; return struct{}{} },
	}
	r := action(Push(ctx, "Std.Prelude.State", h))
	return struct {
		F0 A
		F1 S
	}{r, cell}
}

func cmp[T int32 | int64 | float64 | string](a, b T) int32 {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func N_Std_Prelude_intEq(a, b int32) bool   { return a == b }
func N_Std_Prelude_intCmp(a, b int32) int32 { return cmp(a, b) }
func N_Std_Prelude_intShow(a int32) string  { return strconv.FormatInt(int64(a), 10) }
func N_Std_Prelude_intAdd(a, b int32) int32 { return a + b }
func N_Std_Prelude_intSub(a, b int32) int32 { return a - b }
func N_Std_Prelude_intMul(a, b int32) int32 { return a * b }
func N_Std_Prelude_intDiv(a, b int32) int32 { return a / b }
func N_Std_Prelude_intMod(a, b int32) int32 { return a % b }
func N_Std_Prelude_intNegate(a int32) int32 { return -a }

// N_Std_Prelude_intFromInt64 is Num<Int>.fromInt: it stops the program
// when the value does not fit in 32 bits (SPEC.md section 6: a literal too
// large for a type known only at run time stops the program).
func N_Std_Prelude_intFromInt64(a int64) int32 {
	if a < math.MinInt32 || a > math.MaxInt32 {
		panic(&RangeError{Value: a, Type: "Int"})
	}
	return int32(a)
}

func N_Std_Prelude_int64Eq(a, b int64) bool   { return a == b }
func N_Std_Prelude_int64Cmp(a, b int64) int32 { return cmp(a, b) }
func N_Std_Prelude_int64Show(a int64) string  { return strconv.FormatInt(a, 10) }
func N_Std_Prelude_int64Add(a, b int64) int64 { return a + b }
func N_Std_Prelude_int64Sub(a, b int64) int64 { return a - b }
func N_Std_Prelude_int64Mul(a, b int64) int64 { return a * b }
func N_Std_Prelude_int64Div(a, b int64) int64 { return a / b }
func N_Std_Prelude_int64Mod(a, b int64) int64 { return a % b }
func N_Std_Prelude_int64Negate(a int64) int64 { return -a }

func N_Std_Prelude_floatEq(a, b float64) bool     { return a == b }
func N_Std_Prelude_floatShow(a float64) string    { return showFloat(a) }
func N_Std_Prelude_floatAdd(a, b float64) float64 { return a + b }
func N_Std_Prelude_floatSub(a, b float64) float64 { return a - b }

// N_Std_Prelude_floatMul rounds its product explicitly, so that Go never
// fuses it with an addition into an FMA instruction: development and
// release builds must round identically.
func N_Std_Prelude_floatMul(a, b float64) float64  { return float64(a * b) }
func N_Std_Prelude_floatDiv(a, b float64) float64  { return a / b }
func N_Std_Prelude_floatMod(a, b float64) float64  { return math.Mod(a, b) }
func N_Std_Prelude_floatNegate(a float64) float64  { return -a }
func N_Std_Prelude_floatFromInt64(a int64) float64 { return float64(a) }

// N_Std_Prelude_floatCmp is a total order: NaN after every other value
// and equal to itself, -0.0 equal to 0.0 (floatEq stays IEEE ==).
func N_Std_Prelude_floatCmp(a, b float64) int32 {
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

func N_Std_Prelude_stringEq(a, b string) bool       { return a == b }
func N_Std_Prelude_stringCmp(a, b string) int32     { return cmp(a, b) }
func N_Std_Prelude_stringQuote(a string) string     { return Quote(a) }
func N_Std_Prelude_stringAppend(a, b string) string { return a + b }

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

func N_Std_Prelude_arrayLength[A any](xs []A) int32   { return int32(len(xs)) }
func N_Std_Prelude_arrayGet[A any](xs []A, i int32) A { return xs[i] }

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
