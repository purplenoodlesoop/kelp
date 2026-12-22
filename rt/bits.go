package rt

import "math/bits"

// Natives of Std.Bits (std/Std/Bits.kelp). Go gives a shift by the width or
// more the result the API asks for, but panics on a negative count.

func N_Std_Bits__and(a, b int64) int64        { return a & b }
func N_Std_Bits__or(a, b int64) int64         { return a | b }
func N_Std_Bits__xor(a, b int64) int64        { return a ^ b }
func N_Std_Bits__not(a int64) int64           { return ^a }
func N_Std_Bits__shiftLeft(a, n int64) int64  { return a << max(n, 0) }
func N_Std_Bits__shiftRight(a, n int64) int64 { return a >> max(n, 0) }
func N_Std_Bits__countOnes(a int64) int64     { return int64(bits.OnesCount64(uint64(a))) }
func N_Std_Bits__fromInt32(v int32) int64     { return int64(v) }
func N_Std_Bits__toInt32(v int64) int32       { return int32(v) }
