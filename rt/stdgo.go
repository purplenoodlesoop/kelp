package rt

import "reflect"

// Natives of Std.Go (std/Std/Go.kelp): explicit conversions between Kelp
// values and Go values.

func N_Std_Go_errorMessage(_ *Ctx, e any) any  { return e.(error).Error() }
func N_Std_Go_bytesToString(_ *Ctx, b any) any { return string(b.([]byte)) }
func N_Std_Go_stringToBytes(_ *Ctx, s any) any { return []byte(s.(string)) }

// N_Std_Go_sliceToArray copies a Go slice into a Kelp array. Elements
// are kept as they are: a Go int inside a slice is the opaque Go.Int, which
// intsToArray converts.
func N_Std_Go_sliceToArray(_ *Ctx, s any) any {
	switch s := s.(type) {
	case []any:
		return append([]any{}, s...)
	case []string:
		out := make([]any, len(s))
		for i, x := range s {
			out[i] = x
		}
		return out
	}
	v := reflect.ValueOf(s)
	out := make([]any, v.Len())
	for i := range out {
		out[i] = v.Index(i).Interface()
	}
	return out
}

// N_Std_Go_intToInt64 converts a Go.Int (Go's int) to Int64.
func N_Std_Go_intToInt64(_ *Ctx, v any) any { return int64(v.(int)) }

// N_Std_Go_int64ToInt converts an Int64 to a Go.Int.
func N_Std_Go_int64ToInt(_ *Ctx, v any) any { return int(v.(int64)) }

// N_Std_Go_intsToArray copies a Go []int into an Array<Int64>.
func N_Std_Go_intsToArray(_ *Ctx, s any) any {
	xs := s.([]int)
	out := make([]any, len(xs))
	for i, x := range xs {
		out[i] = int64(x)
	}
	return out
}

// N_Std_Go_arrayToInts copies an Array<Int64> into a Go []int.
func N_Std_Go_arrayToInts(_ *Ctx, a any) any {
	xs := a.([]any)
	out := make([]int, len(xs))
	for i, x := range xs {
		out[i] = int(x.(int64))
	}
	return out
}

// N_Std_Go_stringsToSlice copies an Array<String> into a Go []string.
func N_Std_Go_stringsToSlice(_ *Ctx, a any) any {
	xs := a.([]any)
	out := make([]string, len(xs))
	for i, x := range xs {
		out[i] = x.(string)
	}
	return out
}
