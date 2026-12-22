package rt

import (
	"strconv"
	"strings"
)

// Natives of Std.Int (std/Std/Int.kelp).

// N_Std_Prelude__parseInt takes no "+", which Go's ParseInt does.
func N_Std_Prelude__parseInt(s string) struct {
	F0 int64
	F1 bool
} {
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil || strings.HasPrefix(s, "+") {
		v = 0
	}
	return struct {
		F0 int64
		F1 bool
	}{v, err == nil && !strings.HasPrefix(s, "+")}
}

func N_Std_Int_fromInt8(v int8) int64      { return int64(v) }
func N_Std_Int_fromInt16(v int16) int64    { return int64(v) }
func N_Std_Int_fromInt32(v int32) int64    { return int64(v) }
func N_Std_Int_fromUInt8(v uint8) int64    { return int64(v) }
func N_Std_Int_fromUInt16(v uint16) int64  { return int64(v) }
func N_Std_Int_fromUInt32(v uint32) int64  { return int64(v) }
func N_Std_Int__fromUInt64(v uint64) int64 { return int64(v) }
func N_Std_Int_fromChar(c Char) int64      { return int64(c) }

// Natives of Std.UInt64 (std/Std/UInt64.kelp).

func N_Std_Prelude__parseUInt64(s string) struct {
	F0 uint64
	F1 bool
} {
	v, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		v = 0
	}
	return struct {
		F0 uint64
		F1 bool
	}{v, err == nil}
}
