package rt

import (
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Natives of Std.Prelude (std/Std/Prelude.kelp). Each follows the ordinary
// calling convention: the context, then one any per parameter.
//
// Arithmetic wraps on overflow like Go's; division and remainder truncate
// toward zero and an integer division by zero panics, as in Go.

// N_Std_Prelude_runState is the native State<s> handler: it runs action
// under a frame for Std.Prelude.State whose get and put clauses read and
// write a cell holding the state, and returns the tuple (result, final
// state).
func N_Std_Prelude_runState(ctx *Ctx, s any, action any) any {
	cell := s
	f := NewFrame(ctx).On("Std.Prelude.State",
		func(*Ctx) any { return cell },
		func(_ *Ctx, v any) any { cell = v; return Unit },
	)
	r := action.(func(*Ctx) any)(f)
	return Tuple{r, cell}
}

func cmp[T int32 | int64 | float64 | string](a, b T) any {
	switch {
	case a < b:
		return int32(-1)
	case a > b:
		return int32(1)
	}
	return int32(0)
}

func N_Std_Prelude_intEq(_ *Ctx, a, b any) any     { return a.(int32) == b.(int32) }
func N_Std_Prelude_intCmp(_ *Ctx, a, b any) any    { return cmp(a.(int32), b.(int32)) }
func N_Std_Prelude_intShow(_ *Ctx, a any) any      { return strconv.FormatInt(int64(a.(int32)), 10) }
func N_Std_Prelude_intAdd(_ *Ctx, a, b any) any    { return a.(int32) + b.(int32) }
func N_Std_Prelude_intSub(_ *Ctx, a, b any) any    { return a.(int32) - b.(int32) }
func N_Std_Prelude_intMul(_ *Ctx, a, b any) any    { return a.(int32) * b.(int32) }
func N_Std_Prelude_intDiv(_ *Ctx, a, b any) any    { return a.(int32) / b.(int32) }
func N_Std_Prelude_intMod(_ *Ctx, a, b any) any    { return a.(int32) % b.(int32) }
func N_Std_Prelude_intNegate(_ *Ctx, a any) any    { return -a.(int32) }
func N_Std_Prelude_intFromInt64(_ *Ctx, a any) any { return int32(a.(int64)) }

func N_Std_Prelude_int64Eq(_ *Ctx, a, b any) any  { return a.(int64) == b.(int64) }
func N_Std_Prelude_int64Cmp(_ *Ctx, a, b any) any { return cmp(a.(int64), b.(int64)) }
func N_Std_Prelude_int64Show(_ *Ctx, a any) any   { return strconv.FormatInt(a.(int64), 10) }
func N_Std_Prelude_int64Add(_ *Ctx, a, b any) any { return a.(int64) + b.(int64) }
func N_Std_Prelude_int64Sub(_ *Ctx, a, b any) any { return a.(int64) - b.(int64) }
func N_Std_Prelude_int64Mul(_ *Ctx, a, b any) any { return a.(int64) * b.(int64) }
func N_Std_Prelude_int64Div(_ *Ctx, a, b any) any { return a.(int64) / b.(int64) }
func N_Std_Prelude_int64Mod(_ *Ctx, a, b any) any { return a.(int64) % b.(int64) }
func N_Std_Prelude_int64Negate(_ *Ctx, a any) any { return -a.(int64) }

func N_Std_Prelude_floatEq(_ *Ctx, a, b any) any     { return a.(float64) == b.(float64) }
func N_Std_Prelude_floatCmp(_ *Ctx, a, b any) any    { return cmp(a.(float64), b.(float64)) }
func N_Std_Prelude_floatShow(_ *Ctx, a any) any      { return showFloat(a.(float64)) }
func N_Std_Prelude_floatAdd(_ *Ctx, a, b any) any    { return a.(float64) + b.(float64) }
func N_Std_Prelude_floatSub(_ *Ctx, a, b any) any    { return a.(float64) - b.(float64) }
func N_Std_Prelude_floatMul(_ *Ctx, a, b any) any    { return a.(float64) * b.(float64) }
func N_Std_Prelude_floatDiv(_ *Ctx, a, b any) any    { return a.(float64) / b.(float64) }
func N_Std_Prelude_floatMod(_ *Ctx, a, b any) any    { return math.Mod(a.(float64), b.(float64)) }
func N_Std_Prelude_floatNegate(_ *Ctx, a any) any    { return -a.(float64) }
func N_Std_Prelude_floatFromInt64(_ *Ctx, a any) any { return float64(a.(int64)) }

// showFloat renders the shortest representation that reads back as the
// same Float, with ".0" added when it would otherwise look like an Int.
func showFloat(f float64) string {
	s := strconv.FormatFloat(f, 'g', -1, 64)
	if strings.ContainsAny(s, ".eIN") {
		return s
	}
	return s + ".0"
}

func N_Std_Prelude_stringEq(_ *Ctx, a, b any) any     { return a.(string) == b.(string) }
func N_Std_Prelude_stringCmp(_ *Ctx, a, b any) any    { return cmp(a.(string), b.(string)) }
func N_Std_Prelude_stringQuote(_ *Ctx, a any) any     { return Quote(a.(string)) }
func N_Std_Prelude_stringAppend(_ *Ctx, a, b any) any { return a.(string) + b.(string) }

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

func N_Std_Prelude_arrayLength(_ *Ctx, xs any) any { return int32(len(xs.([]any))) }
func N_Std_Prelude_arrayGet(_ *Ctx, xs, i any) any { return xs.([]any)[i.(int32)] }

func N_Std_Prelude_arrayAppend(_ *Ctx, a, b any) any {
	xs, ys := a.([]any), b.([]any)
	switch {
	case len(xs) == 0:
		return ys
	case len(ys) == 0:
		return xs
	}
	out := make([]any, 0, len(xs)+len(ys))
	return append(append(out, xs...), ys...)
}

func N_Std_Prelude_arrayMap(ctx *Ctx, xs, f any) any {
	fn, in := f.(func(*Ctx, any) any), xs.([]any)
	out := make([]any, len(in))
	for i, x := range in {
		out[i] = fn(ctx, x)
	}
	return out
}

func N_Std_Prelude_arrayFold(ctx *Ctx, xs, init, f any) any {
	fn, acc := f.(func(*Ctx, any, any) any), init
	for _, x := range xs.([]any) {
		acc = fn(ctx, acc, x)
	}
	return acc
}

func N_Std_Prelude_arrayFlatMap(ctx *Ctx, xs, f any) any {
	fn := f.(func(*Ctx, any) any)
	var out []any
	for _, x := range xs.([]any) {
		out = append(out, fn(ctx, x).([]any)...)
	}
	if out == nil {
		out = []any{}
	}
	return out
}
