package rt

import (
	"sync"
	"time"
)

// Natives of Std.Time (std/Std/Time.kelp) for calendar days, which are counted
// from 1970-01-01. A zone is its name, "Local" for the machine's.

const day = 24 * 60 * 60

func N_Std_Time__parseDate(text string) struct {
	F0 bool
	F1 int64
} {
	var r struct {
		F0 bool
		F1 int64
	}
	// Go takes exactly four digits of year and two of the others, and refuses
	// a day its month does not have.
	if t, err := time.Parse(time.DateOnly, text); err == nil {
		r.F0, r.F1 = true, t.Unix()/day
	}
	return r
}

// midnight is the start of the day in UTC.
func midnight(days int64) time.Time { return time.Unix(days*day, 0).UTC() }

func N_Std_Time__formatDate(days int64) string { return midnight(days).Format(time.DateOnly) }

func N_Std_Time__parts(days int64) struct{ F0, F1, F2 int64 } {
	y, m, d := midnight(days).Date()
	return struct{ F0, F1, F2 int64 }{int64(y), int64(m), int64(d)}
}

var zones sync.Map // name -> *time.Location

func location(name string) (*time.Location, bool) {
	if l, ok := zones.Load(name); ok {
		return l.(*time.Location), true
	}
	l, err := time.LoadLocation(name)
	if err != nil {
		return nil, false
	}
	zones.Store(name, l)
	return l, true
}

// used is the location of a zone made earlier, whose name is therefore known.
func used(name string) *time.Location {
	l, ok := location(name)
	if !ok {
		panic(&Error{Msg: "the time zone " + name + " is no longer in the zone database"})
	}
	return l
}

// N_Std_Time__knownZone refuses the two names Go takes beyond the database's:
// "" for UTC and "Local".
func N_Std_Time__knownZone(name string) bool {
	if name == "" || name == "Local" {
		return false
	}
	_, ok := location(name)
	return ok
}

// N_Std_Time__localName is what Go calls the zone of this machine.
func N_Std_Time__localName() string { return "Local" }

func N_Std_Time__dateIn(instant struct {
	F0 int64
	F1 int64
}, zone string) int64 {
	y, m, d := time.Unix(instant.F0, instant.F1).In(used(zone)).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix() / day
}

// N_Std_Time__formatIn cuts the offset to minutes, the most RFC 3339 can say,
// and writes the time that belongs to it, so the text is the same instant.
func N_Std_Time__formatIn(instant struct {
	F0 int64
	F1 int64
}, zone string) string {
	t := time.Unix(instant.F0, instant.F1).In(used(zone))
	_, offset := t.Zone()
	return t.In(time.FixedZone("", offset-offset%60)).Format(time.RFC3339Nano)
}

// N_Std_Time__at is the second at which clocks in the zone show this many
// minutes after midnight on the day. Go's time.Date does not say which instant
// it gives for a time that daylight saving skips or repeats, so the offsets in
// force around it are tried here.
func N_Std_Time__at(days, minutes int64, zone string) int64 {
	loc := used(zone)
	wall := days*day + minutes*60 // as if the zone were UTC
	offset := func(at int64) int64 {
		_, seconds := time.Unix(at, 0).In(loc).Zone()
		return int64(seconds)
	}
	before, after := offset(wall-2*day), offset(wall+2*day)
	// The instants that show the time, earliest first.
	first, second := wall-max(before, after), wall-min(before, after)
	for _, at := range []int64{first, second} {
		if at+offset(at) == wall {
			return at
		}
	}
	// Skipped: what the clock would have shown without the change.
	return wall - before
}
