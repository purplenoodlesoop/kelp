package rt

// Natives of Std.Go (std/Std/Go.kelp).

func N_Std_Go_errorMessage(e error) string   { return e.Error() }
func N_Std_Go_bytesToString(b []byte) string { return string(b) }
func N_Std_Go_stringToBytes(s string) []byte { return []byte(s) }

// N_Std_Go_sliceToArray copies a Go slice into a Kelp array, so that later
// changes to the slice by Go code cannot change the immutable array.
func N_Std_Go_sliceToArray[A any](s []A) []A { return append([]A{}, s...) }

// N_Std_Go_stringsToSlice copies an Array<String> into a Go []string.
func N_Std_Go_stringsToSlice(a []string) []string { return append([]string{}, a...) }

func N_Std_Go_intToInt64(v int) int64 { return int64(v) }
func N_Std_Go_int64ToInt(v int64) int { return int(v) }

func N_Std_Go_intsToArray(s []int) []int64 {
	out := make([]int64, len(s))
	for i, x := range s {
		out[i] = int64(x)
	}
	return out
}

func N_Std_Go_arrayToInts(a []int64) []int {
	out := make([]int, len(a))
	for i, x := range a {
		out[i] = int(x)
	}
	return out
}
