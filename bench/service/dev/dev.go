// Package dev is the development-build Go for the service benchmark.
//
//	import go "strconv" as Strconv
//	type Order { Int qty, String user }
//	{ Go } parseLine(String line) -> Option<Order> {
//	  u = stringIndexFrom(line, "\"user\":\"", 0)
//	  if u < 0 { None } else {
//	    us = u + 8
//	    ue = stringIndexFrom(line, "\"", us)
//	    q = stringIndexFrom(line, "\"qty\":", ue)
//	    qe = stringIndexFrom(line, "}", q)
//	    match try(() -> Strconv.Atoi(stringSlice(line, q + 6, qe))) {
//	      Ok(n) -> Some({ qty = intFromInt64(n), user = stringSlice(line, us, ue) }),
//	      Err(_) -> None
//	    }
//	  }
//	}
//	{ Go } respond(Go.Bytes body, Go.Map<String, Int> prices) -> String {
//	  lines = stringSplit(Go.bytesToString(body), "\n")
//	  out = arrayFlatMap(lines, (l) -> match parseLine(l) {
//	    Some(o) -> match mapGet(prices, o.user) {
//	      (True, p) -> [o.user ++ ":" ++ intShow(o.qty * p)],
//	      else -> []
//	    },
//	    None -> []
//	  })
//	  stringJoin(out, "\n")
//	}
//
// The string natives (stringIndexFrom, stringSlice, stringSplit,
// stringJoin, mapGet) are design-time additions to Std. Rules applied:
// those of the pipeline benchmark, plus records by value (T4) inside an
// Option by value (L3), tuples as structs (T5), ++ on String as Go's +.
package dev

import (
	"strconv"

	"kelpbench/kelprt"
	"kelpbench/rec"
	"kelpbench/std"
)

type Order = rec.R_qty_user[int32, string]

func V_parseLine(line string) std.Option[Order] {
	u := kelprt.StringIndexFrom(line, "\"user\":\"", 0)
	if std.Ord_Int_lt(u, 0) {
		return std.Option[Order]{Tag: 1}
	}
	us := std.Num_Int_add(u, 8)
	ue := kelprt.StringIndexFrom(line, "\"", us)
	q := kelprt.StringIndexFrom(line, "\"qty\":", ue)
	qe := kelprt.StringIndexFrom(line, "}", q)
	T_1 := std.Try(nil, func(hFail *std.H_Fail[error], _ *kelprt.Ctx) int64 {
		T_2, T_3 := strconv.Atoi(kelprt.StringSlice(line, std.Num_Int_add(q, 6), qe))
		if T_3 != nil {
			hFail.Fail(T_3)
			kelprt.Unreachable()
		}
		return int64(T_2)
	})
	switch T_1.Tag {
	case 1:
		n := T_1.Ok_0
		return std.Option[Order]{Tag: 0, Some_0: Order{F_qty: std.IntFromInt64(n), F_user: kelprt.StringSlice(line, us, ue)}}
	default:
		return std.Option[Order]{Tag: 1}
	}
}

func V_respond(body []byte, prices map[string]int32) string {
	lines := kelprt.StringSplit(string(body), "\n")
	out := kelprt.ArrayFlatMap(nil, lines, func(_ *kelprt.Ctx, l string) []string {
		T_1 := V_parseLine(l)
		switch T_1.Tag {
		case 0:
			o := T_1.Some_0
			T_2 := kelprt.MapGet(prices, o.F_user)
			if T_2.F0 {
				p := T_2.F1
				return []string{o.F_user + ":" + kelprt.IntShow(std.Num_Int_mul(o.F_qty, p))}
			}
			return []string{}
		default:
			return []string{}
		}
	})
	return kelprt.StringJoin(out, "\n")
}
