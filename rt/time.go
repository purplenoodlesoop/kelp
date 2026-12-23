package rt

import (
	"math"
	"math/big"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Natives of Std.Time (std/Std/Time.kelp) for instants; those of durations are
// in duration.go.

func N_Std_Time__now() struct {
	F0 int64
	F1 int64
} {
	now := time.Now()
	return struct {
		F0 int64
		F1 int64
	}{now.Unix(), int64(now.Nanosecond())}
}

func N_Std_Time__sleep[D any](a *H_Async, duration D) struct{} { return N_Std_Task__sleep(a, duration) }

func N_Std_Log__now() string {
	now := time.Now()
	return N_Std_Time__format(now.Unix(), int64(now.Nanosecond()))
}

// N_Std_Time__between is the nanoseconds from start to end, cut to the longest
// duration. It counts exactly: instants may be further apart than Go's
// Time.Sub can subtract.
func N_Std_Time__between(start, end struct {
	F0 int64
	F1 int64
}) int64 {
	d := new(big.Int).Sub(big.NewInt(end.F0), big.NewInt(start.F0))
	d.Mul(d, big.NewInt(int64(time.Second)))
	d.Add(d, big.NewInt(end.F1-start.F1))
	switch {
	case d.IsInt64():
		return d.Int64()
	case d.Sign() > 0:
		return math.MaxInt64
	}
	return math.MinInt64
}

// rfc3339 is the shape of a time in RFC 3339, section 5.6. Go's time.Parse
// checks the values but takes more than the shape, such as an hour of one
// digit or a comma before the fraction.
var rfc3339 = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`^\d{4}-\d\d-\d\d[Tt]\d\d:\d\d:\d\d(\.\d+)?([Zz]|[+-]([01]\d|2[0-3]):[0-5]\d)$`)
})

func N_Std_Time__parse(text string) struct {
	F0 bool
	F1 int64
	F2 int64
} {
	var r struct {
		F0 bool
		F1 int64
		F2 int64
	}
	if !rfc3339().MatchString(text) {
		return r
	}
	t, err := time.Parse(time.RFC3339Nano, strings.ToUpper(text))
	if err != nil {
		return r
	}
	r.F0, r.F1, r.F2 = true, t.Unix(), int64(t.Nanosecond())
	return r
}

func N_Std_Time__format(seconds, nanoseconds int64) string {
	return time.Unix(seconds, nanoseconds).UTC().Format(time.RFC3339Nano)
}
