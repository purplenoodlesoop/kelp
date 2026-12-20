// Package rel is the release-build Go for the service benchmark.
//
// Rules applied, in order: inline parseLine and try (R3); fail of the
// inlined try becomes a branch (R4); case of known variant and case of
// case remove the Option and the tuple (R5); the pipeline split ->
// flatMap -> join fuses into one loop (R7): stringSplit as a producer
// walks the segments without building the array, a flatMap whose function
// returns array literals of at most one element is a filter-map, and
// stringJoin as the consumer writes into a strings.Builder, flattening the
// ++ chain of each element into WriteString calls.
package rel

import (
	"strconv"
	"strings"
)

func V_respond(body []byte, prices map[string]int32) string {
	T_s := string(body)
	var T_b strings.Builder
	T_first := true
	for T_rest := T_s; ; {
		T_i := strings.Index(T_rest, "\n")
		var l string
		if T_i < 0 {
			l = T_rest
		} else {
			l = T_rest[:T_i]
		}
		u := indexFrom(l, "\"user\":\"", 0)
		if u >= 0 {
			us := u + 8
			ue := indexFrom(l, "\"", us)
			q := indexFrom(l, "\"qty\":", ue)
			qe := indexFrom(l, "}", q)
			T_2, T_3 := strconv.Atoi(l[q+6 : qe])
			if T_3 == nil {
				user := l[us:ue]
				if p, ok := prices[user]; ok {
					if !T_first {
						T_b.WriteString("\n")
					}
					T_first = false
					T_b.WriteString(user)
					T_b.WriteString(":")
					T_b.WriteString(strconv.FormatInt(int64(int32(int64(T_2))*p), 10))
				}
			}
		}
		if T_i < 0 {
			break
		}
		T_rest = T_rest[T_i+1:]
	}
	return T_b.String()
}

// indexFrom is the stringIndexFrom native, small enough for Go to inline.
func indexFrom(s, sub string, from int32) int32 {
	i := strings.Index(s[from:], sub)
	if i < 0 {
		return -1
	}
	return from + int32(i)
}
