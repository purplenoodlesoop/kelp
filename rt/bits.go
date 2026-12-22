package rt

import "math/bits"

// Natives of Std.Bits (std/Std/Bits.kelp). Go gives a shift by the width or
// more the result the API asks for, but panics on a negative count.

func N_Std_Bits__and(a, b int64) int64             { return a & b }
func N_Std_Bits__or(a, b int64) int64              { return a | b }
func N_Std_Bits__xor(a, b int64) int64             { return a ^ b }
func N_Std_Bits__not(a int64) int64                { return ^a }
func N_Std_Bits__shiftLeft(a, n int64) int64       { return a << max(n, 0) }
func N_Std_Bits__shiftRight(a, n int64) int64      { return a >> max(n, 0) }
func N_Std_Bits__countOnes(a int64) int64          { return int64(bits.OnesCount64(uint64(a))) }
func N_Std_Bits__shiftRightZeros(a, n int64) int64 { return int64(uint64(a) >> max(n, 0)) }
func N_Std_Bits__fromUInt64(v uint64) int64        { return int64(v) }
func N_Std_Bits__toInt8(v int64) int8              { return int8(v) }
func N_Std_Bits__toInt16(v int64) int16            { return int16(v) }
func N_Std_Bits__toInt32(v int64) int32            { return int32(v) }
func N_Std_Bits__toUInt8(v int64) uint8            { return uint8(v) }
func N_Std_Bits__toUInt16(v int64) uint16          { return uint16(v) }
func N_Std_Bits__toUInt32(v int64) uint32          { return uint32(v) }
func N_Std_Bits__toUInt64(v int64) uint64          { return uint64(v) }
