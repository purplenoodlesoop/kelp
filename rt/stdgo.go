package rt

import (
	"unicode/utf8"
)

// Natives of Std.Go (std/Std/Go.kelp).

func N_Std_Go_errorMessage(e error) string { return Text(e.Error()) }

func N_Std_Go_ptr[A any](v A) *A   { return &v }
func N_Std_Go_deref[A any](p *A) A { return checked(*p) }

// N_Std_Go_pure only runs the action: the reason is for the compiler and for
// people.
func N_Std_Go_pure[A any](ctx *Ctx, _ string, action func(*Ctx) A) A { return action(ctx) }

func N_Std_Go_fromInt(v int64) int { return int(v) }
func N_Std_Go_toInt(v int) int64   { return int64(v) }

// N_Std_Go_bytesToString replaces every invalid byte, so that a Kelp String is
// always valid UTF-8.
func N_Std_Go_bytesToString(b []byte) string {
	return Text(string(b))
}

// Text returns a string from Go as a Kelp String, which is valid UTF-8: every
// invalid byte becomes U+FFFD. A valid string is not copied.
func Text(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	return string([]rune(s))
}

// checked is Text for a value of any type, in the code of generic functions;
// a value that is no string is returned as it is.
func checked[A any](v A) A {
	if s, ok := any(&v).(*string); ok {
		*s = Text(*s)
	}
	return v
}

// checkedItems does the same in a slice that nobody else has.
func checkedItems[A any](xs []A) []A {
	if ss, ok := any(xs).([]string); ok {
		for i, s := range ss {
			if !utf8.ValidString(s) {
				ss[i] = Text(s)
			}
		}
	}
	return xs
}

func N_Std_Go__bytesToArray(b []byte) []byte { return append([]byte{}, b...) }
func N_Std_Go__arrayToBytes(b []byte) []byte { return append([]byte{}, b...) }

func N_Std_Go_stringToBytes(s string) []byte { return []byte(s) }

// The conversions copy, so that later changes to the slice by Go code cannot
// change the immutable array.
func N_Std_Go_arrayToSlice[A any](xs []A) []A { return append([]A{}, xs...) }
func N_Std_Go_sliceToArray[A any](xs []A) []A { return checkedItems(append([]A{}, xs...)) }

func N_Std_Go_bytesLength(b []byte) int64         { return int64(len(b)) }
func N_Std_Go__byteAt(b []byte, i int64) uint8    { return b[i] }
func N_Std_Go_sliceLength[A any](xs []A) int64    { return int64(len(xs)) }
func N_Std_Go__sliceAt[A any](xs []A, i int64) A  { return checked(xs[i]) }
func N_Std_Go_sliceAppend[A any](xs []A, x A) []A { return append(xs, x) }
func N_Std_Go_sliceSet[A any](xs []A, i int64, x A) bool {
	if i < 0 || i >= int64(len(xs)) {
		return false
	}
	xs[i] = x
	return true
}

// N_Std_Go_sliceForEach reads the length once, as Go's range does.
func N_Std_Go_sliceForEach[A any](ctx *Ctx, xs []A, action func(*Ctx, A) struct{}) struct{} {
	for _, x := range xs {
		action(ctx, checked(x))
	}
	return struct{}{}
}
