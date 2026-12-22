package rt

import (
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
	"unsafe"
)

// The number types beyond Int, Int32 and Float, and Char (std/Std/Prelude.kelp,
// the section of the same name). Arithmetic wraps at each type's width and
// division truncates toward zero, as in Go.

// Char is one Unicode scalar value. It is a type of its own so that Show and
// Equal can tell it from an Int32.
type Char int32

type integer interface {
	int8 | int16 | int32 | int64 | uint8 | uint16 | uint32 | uint64
}

func cmpNumber[T integer | float32 | Char](a, b T) int64 {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// fromInt converts an Int, stopping the program when it does not fit.
func fromInt[T integer](v int64, name string) T {
	r := T(v)
	if int64(r) != v || v < 0 && r > 0 {
		panic(&RangeError{Value: v, Type: name})
	}
	return r
}

func N_Std_Prelude__int8Eq(a, b int8) bool    { return a == b }
func N_Std_Prelude__int8Cmp(a, b int8) int64  { return cmpNumber(a, b) }
func N_Std_Prelude__int8Show(a int8) string   { return strconv.FormatInt(int64(a), 10) }
func N_Std_Prelude__int8Add(a, b int8) int8   { return a + b }
func N_Std_Prelude__int8Sub(a, b int8) int8   { return a - b }
func N_Std_Prelude__int8Mul(a, b int8) int8   { return a * b }
func N_Std_Prelude__int8Div(a, b int8) int8   { return a / b }
func N_Std_Prelude__int8Mod(a, b int8) int8   { return a % b }
func N_Std_Prelude__int8Negate(a int8) int8   { return -a }
func N_Std_Prelude__int8FromInt(v int64) int8 { return fromInt[int8](v, "Int8") }

func N_Std_Prelude__int16Eq(a, b int16) bool    { return a == b }
func N_Std_Prelude__int16Cmp(a, b int16) int64  { return cmpNumber(a, b) }
func N_Std_Prelude__int16Show(a int16) string   { return strconv.FormatInt(int64(a), 10) }
func N_Std_Prelude__int16Add(a, b int16) int16  { return a + b }
func N_Std_Prelude__int16Sub(a, b int16) int16  { return a - b }
func N_Std_Prelude__int16Mul(a, b int16) int16  { return a * b }
func N_Std_Prelude__int16Div(a, b int16) int16  { return a / b }
func N_Std_Prelude__int16Mod(a, b int16) int16  { return a % b }
func N_Std_Prelude__int16Negate(a int16) int16  { return -a }
func N_Std_Prelude__int16FromInt(v int64) int16 { return fromInt[int16](v, "Int16") }

func N_Std_Prelude__uint8Eq(a, b uint8) bool    { return a == b }
func N_Std_Prelude__uint8Cmp(a, b uint8) int64  { return cmpNumber(a, b) }
func N_Std_Prelude__uint8Show(a uint8) string   { return strconv.FormatUint(uint64(a), 10) }
func N_Std_Prelude__uint8Add(a, b uint8) uint8  { return a + b }
func N_Std_Prelude__uint8Sub(a, b uint8) uint8  { return a - b }
func N_Std_Prelude__uint8Mul(a, b uint8) uint8  { return a * b }
func N_Std_Prelude__uint8Div(a, b uint8) uint8  { return a / b }
func N_Std_Prelude__uint8Mod(a, b uint8) uint8  { return a % b }
func N_Std_Prelude__uint8Negate(a uint8) uint8  { return -a }
func N_Std_Prelude__uint8FromInt(v int64) uint8 { return fromInt[uint8](v, "UInt8") }

func N_Std_Prelude__uint16Eq(a, b uint16) bool    { return a == b }
func N_Std_Prelude__uint16Cmp(a, b uint16) int64  { return cmpNumber(a, b) }
func N_Std_Prelude__uint16Show(a uint16) string   { return strconv.FormatUint(uint64(a), 10) }
func N_Std_Prelude__uint16Add(a, b uint16) uint16 { return a + b }
func N_Std_Prelude__uint16Sub(a, b uint16) uint16 { return a - b }
func N_Std_Prelude__uint16Mul(a, b uint16) uint16 { return a * b }
func N_Std_Prelude__uint16Div(a, b uint16) uint16 { return a / b }
func N_Std_Prelude__uint16Mod(a, b uint16) uint16 { return a % b }
func N_Std_Prelude__uint16Negate(a uint16) uint16 { return -a }
func N_Std_Prelude__uint16FromInt(v int64) uint16 { return fromInt[uint16](v, "UInt16") }

func N_Std_Prelude__uint32Eq(a, b uint32) bool    { return a == b }
func N_Std_Prelude__uint32Cmp(a, b uint32) int64  { return cmpNumber(a, b) }
func N_Std_Prelude__uint32Show(a uint32) string   { return strconv.FormatUint(uint64(a), 10) }
func N_Std_Prelude__uint32Add(a, b uint32) uint32 { return a + b }
func N_Std_Prelude__uint32Sub(a, b uint32) uint32 { return a - b }
func N_Std_Prelude__uint32Mul(a, b uint32) uint32 { return a * b }
func N_Std_Prelude__uint32Div(a, b uint32) uint32 { return a / b }
func N_Std_Prelude__uint32Mod(a, b uint32) uint32 { return a % b }
func N_Std_Prelude__uint32Negate(a uint32) uint32 { return -a }
func N_Std_Prelude__uint32FromInt(v int64) uint32 { return fromInt[uint32](v, "UInt32") }

func N_Std_Prelude__uint64Eq(a, b uint64) bool    { return a == b }
func N_Std_Prelude__uint64Cmp(a, b uint64) int64  { return cmpNumber(a, b) }
func N_Std_Prelude__uint64Show(a uint64) string   { return strconv.FormatUint(uint64(a), 10) }
func N_Std_Prelude__uint64Add(a, b uint64) uint64 { return a + b }
func N_Std_Prelude__uint64Sub(a, b uint64) uint64 { return a - b }
func N_Std_Prelude__uint64Mul(a, b uint64) uint64 { return a * b }
func N_Std_Prelude__uint64Div(a, b uint64) uint64 { return a / b }
func N_Std_Prelude__uint64Mod(a, b uint64) uint64 { return a % b }
func N_Std_Prelude__uint64Negate(a uint64) uint64 { return -a }
func N_Std_Prelude__uint64FromInt(v int64) uint64 { return fromInt[uint64](v, "UInt64") }

// Products are rounded explicitly, as for Float.

func N_Std_Prelude__float32Eq(a, b float32) bool { return a == b }

func N_Std_Prelude__float32Cmp(a, b float32) int64 {
	return N_Std_Prelude__floatCmp(float64(a), float64(b))
}

func N_Std_Prelude__float32Show(a float32) string       { return showFloatBits(float64(a), 32) }
func N_Std_Prelude__float32Add(a, b float32) float32    { return a + b }
func N_Std_Prelude__float32Sub(a, b float32) float32    { return a - b }
func N_Std_Prelude__float32Mul(a, b float32) float32    { return float32(a * b) }
func N_Std_Prelude__float32Div(a, b float32) float32    { return a / b }
func N_Std_Prelude__float32Negate(a float32) float32    { return -a }
func N_Std_Prelude__float32FromInt(v int64) float32     { return float32(v) }
func N_Std_Prelude__float32FromFloat(v float64) float32 { return float32(v) }
func N_Std_Prelude__float32ToFloat(v float32) float64   { return float64(v) }

func N_Std_Prelude__charEq(a, b Char) bool   { return a == b }
func N_Std_Prelude__charCmp(a, b Char) int64 { return cmpNumber(a, b) }
func N_Std_Prelude__charShow(c Char) string  { return QuoteChar(c) }

// QuoteChar renders a character as a Kelp literal.
func QuoteChar(c Char) string {
	if c == '\'' {
		return `'\''`
	}
	if c == '"' {
		return `'"'`
	}
	s := escape(rune(c))
	return "'" + s + "'"
}

// escape writes a character as it stands in a string or character literal,
// apart from the quote that ends it.
func escape(r rune) string {
	switch r {
	case '\\':
		return `\\`
	case '\n':
		return `\n`
	case '\t':
		return `\t`
	case '\r':
		return `\r`
	case 0:
		return `\0`
	}
	if unicode.IsPrint(r) {
		return string(r)
	}
	return `\u{` + strconv.FormatUint(uint64(r), 16) + `}`
}

// ToChar converts a rune that Go produced, and stops the program when it is
// no character: -1, or a surrogate.
func ToChar(r rune, what string) Char {
	if !utf8.ValidRune(r) {
		panic(&Error{Msg: fmt.Sprintf("%s produced the rune %d, which is not a character", what, r)})
	}
	return Char(r)
}

// Cast views a Go slice, map or pointer of runes as one of characters, or the
// reverse. The two have the same layout, and what one side changes the other
// sees.
func Cast[To, From any](v From) To { return *(*To)(unsafe.Pointer(&v)) }

// N_Std_Prelude__joinStrings is what string interpolation elaborates to.
func N_Std_Prelude__joinStrings(parts []string) string { return strings.Join(parts, "") }

// Literal evaluates the conversion of the integer literal v whose target type
// is known only at run time and gives a range failure the literal's
// location.
func Literal[T any](at Span, v int64, f func() T) T {
	fits := false
	switch any(*new(T)).(type) {
	case int64, float64, float32:
		fits = true
	case int32:
		fits = v == int64(int32(v))
	case uint64:
		fits = v >= 0
	}
	if fits {
		return f()
	}
	defer func() {
		if r := recover(); r != nil {
			if re, ok := r.(*RangeError); ok {
				panic(literalError(at, strconv.FormatInt(re.Value, 10), re.Type))
			}
			panic(r)
		}
	}()
	return f()
}

// FloatLiteral does the same for a float literal: one that is too large
// becomes an infinity.
func FloatLiteral[T any](at Span, v float64, f func() T) T {
	r := f()
	if x := unwrap(reflect.ValueOf(&r).Elem()); x.IsValid() && x.CanFloat() && math.IsInf(x.Float(), 0) {
		name := "Float32"
		if x.Type().PkgPath() != "" {
			name = x.Type().String()
		}
		panic(literalError(at, showFloatBits(v, 64), name))
	}
	return r
}

func literalError(at Span, literal, name string) *Error {
	return &Error{Msg: "the literal " + literal + " does not fit in " + name, At: at}
}

// A number and a character hash as the Int of the same value; UInt64 as the Int
// of the same bits.
func N_Std_Prelude__int8Hash(a int8, seed int64) int64 {
	return N_Std_Prelude__intHash(int64(a), seed)
}
func N_Std_Prelude__int16Hash(a int16, seed int64) int64 {
	return N_Std_Prelude__intHash(int64(a), seed)
}
func N_Std_Prelude__uint8Hash(a uint8, seed int64) int64 {
	return N_Std_Prelude__intHash(int64(a), seed)
}
func N_Std_Prelude__uint16Hash(a uint16, seed int64) int64 {
	return N_Std_Prelude__intHash(int64(a), seed)
}
func N_Std_Prelude__uint32Hash(a uint32, seed int64) int64 {
	return N_Std_Prelude__intHash(int64(a), seed)
}
func N_Std_Prelude__uint64Hash(a uint64, seed int64) int64 {
	return N_Std_Prelude__intHash(int64(a), seed)
}
func N_Std_Prelude__charHash(a Char, seed int64) int64 {
	return N_Std_Prelude__intHash(int64(a), seed)
}
