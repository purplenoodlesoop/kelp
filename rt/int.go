package rt

import (
	"strconv"
	"strings"
)

// Natives of Std.Int (std/Std/Int.kelp).

// N_Std_Int__parse takes no "+", which Go's ParseInt does.
func N_Std_Int__parse(s string) struct {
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

func N_Std_Int_fromInt32(v int32) int64 { return int64(v) }
