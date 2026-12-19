package rt

import "reflect"

// Natives of Std.Go (std/Std/Go.kelp): explicit conversions between Kelp
// values and Go values.

func N_Std_Go_errorMessage(_ *Ctx, e any) any  { return e.(error).Error() }
func N_Std_Go_bytesToString(_ *Ctx, b any) any { return string(b.([]byte)) }
func N_Std_Go_stringToBytes(_ *Ctx, s any) any { return []byte(s.(string)) }

// N_Std_Go_sliceToArray copies a Go slice into a Kelp array, converting
// each element as a Go result would be: a Go int becomes an Int64, every
// other element stays as it is.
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
	case []int:
		out := make([]any, len(s))
		for i, x := range s {
			out[i] = int64(x)
		}
		return out
	}
	v := reflect.ValueOf(s)
	out := make([]any, v.Len())
	for i := range out {
		e := v.Index(i)
		if e.Kind() == reflect.Int {
			out[i] = e.Int()
			continue
		}
		out[i] = e.Interface()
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
