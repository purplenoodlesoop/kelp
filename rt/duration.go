package rt

import (
	"math"
	"time"
)

// Natives of Std.Time (std/Std/Time.kelp) for Duration.

// N_Std_Time__scale is count units of unit nanoseconds, cut to the longest
// duration.
func N_Std_Time__scale(count, unit int64) int64 {
	switch {
	case count > math.MaxInt64/unit:
		return math.MaxInt64
	case count < math.MinInt64/unit:
		return math.MinInt64
	}
	return count * unit
}

func N_Std_Time__showDuration(nanoseconds int64) string { return time.Duration(nanoseconds).String() }
