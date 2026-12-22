package rt

import "strconv"

// Natives of Std.Float (std/Std/Float.kelp).

// N_Std_Float__parse takes decimal numbers only, where Go's ParseFloat also
// takes "+1", ".5", "1.", "inf", "nan", hexadecimal and underscores. A number
// too large for a Float is refused.
func N_Std_Float__parse(s string) struct {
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
