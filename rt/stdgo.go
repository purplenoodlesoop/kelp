package rt

import (
	"unicode/utf8"
)

// Natives of Std.Go (std/Std/Go.kelp).

func N_Std_Go_errorMessage(e error) string { return e.Error() }

func N_Std_Go_ptr[A any](v A) *A   { return &v }
func N_Std_Go_deref[A any](p *A) A { return *p }

func N_Std_Go_fromInt(v int64) int { return int(v) }
func N_Std_Go_toInt(v int) int64   { return int64(v) }

// N_Std_Go_bytesToString replaces every invalid byte, so that a Kelp String is
// always valid UTF-8.
func N_Std_Go_bytesToString(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	return string([]rune(string(b)))
}

func N_Std_Go_stringToBytes(s string) []byte { return []byte(s) }

// The conversions copy, so that later changes to the slice by Go code cannot
// change the immutable array.
func N_Std_Go_arrayToSlice[A any](xs []A) []A { return append([]A{}, xs...) }
func N_Std_Go_sliceToArray[A any](xs []A) []A { return append([]A{}, xs...) }

func N_Std_Go_sliceLength[A any](xs []A) int64    { return int64(len(xs)) }
func N_Std_Go__sliceAt[A any](xs []A, i int64) A  { return xs[i] }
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
		action(ctx, x)
	}
	return struct{}{}
}
