package rt

// Natives of Std.Go for the numbers that only Go has.

func N_Std_Go_fromUInt64(v uint64) uint { return uint(v) }
func N_Std_Go_toUInt64(v uint) uint64   { return uint64(v) }

func N_Std_Go_complex(r, i float64) complex128 { return complex(r, i) }
func N_Std_Go_complexParts(v complex128) struct {
	F0 float64
	F1 float64
} {
	return struct {
		F0 float64
		F1 float64
	}{real(v), imag(v)}
}
