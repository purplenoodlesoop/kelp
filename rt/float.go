package rt

import (
	"math"
	"strconv"
)

// Natives of Std.Float (std/Std/Float.kelp).

// N_Std_Prelude__parseFloat takes decimal numbers only, where Go's ParseFloat also
// takes "+1", ".5", "1.", "inf", "nan", hexadecimal and underscores. A number
// too large for a Float is refused.
func N_Std_Prelude__parseFloat(s string) struct {
	F0 float64
	F1 bool
} {
	var v float64
	ok := isDecimal(s)
	if ok {
		var err error
		if v, err = strconv.ParseFloat(s, 64); err != nil {
			v, ok = 0, false
		}
	}
	return struct {
		F0 float64
		F1 bool
	}{v, ok}
}

// isDecimal reports whether s is -?digits(.digits)?([eE][+-]?digits)?.
func isDecimal(s string) bool {
	i := 0
	one := func(set string) bool {
		if i < len(s) && (s[i] == set[0] || s[i] == set[len(set)-1]) {
			i++
			return true
		}
		return false
	}
	digits := func() bool {
		start := i
		for i < len(s) && '0' <= s[i] && s[i] <= '9' {
			i++
		}
		return i > start
	}
	one("-")
	if !digits() || one(".") && !digits() {
		return false
	}
	if one("eE") {
		one("+-")
		if !digits() {
			return false
		}
	}
	return i == len(s)
}

func N_Std_Float_fromInt(v int64) float64   { return float64(v) }
func N_Std_Float__truncate(v float64) int64 { return int64(v) }

// N_Std_Float_format writes what is not a number as Show does.
func N_Std_Float_format(v float64, decimals int64) string {
	if v != v || v-v != 0 {
		return showFloat(v)
	}
	return strconv.FormatFloat(v, 'f', int(max(decimals, 0)), 64)
}

func N_Std_Float_fromFloat32(v float32) float64 { return float64(v) }

// Natives of Std.Float32 (std/Std/Float32.kelp).

// N_Std_Float32__fromFloat refuses a finite number that rounds to an infinity.
func N_Std_Float32__fromFloat(v float64) struct {
	F0 float32
	F1 bool
} {
	r := float32(v)
	ok := !math.IsInf(float64(r), 0) || math.IsInf(v, 0)
	return struct {
		F0 float32
		F1 bool
	}{r, ok}
}
