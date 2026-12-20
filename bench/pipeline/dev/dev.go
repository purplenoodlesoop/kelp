// Package dev is the development-build Go for the Option/Result pipeline.
//
//	import go "strconv" as Strconv
//	import go "kelpbench/pipeline/acct" as Acct
//
//	{ Go } parse(String s) -> Result<String, Int> {
//	  match try(() -> Strconv.Atoi(s)) {
//	    Ok(n) -> Ok(intFromInt64(n)),
//	    Err(_) -> Err(s)
//	  }
//	}
//	find(Array<Go.Ptr<Acct.Acct>> table, Int id) -> Option<Go.Ptr<Acct.Acct>> {
//	  if id >= 0 && id < arrayLength(table) { Some(arrayGet(table, id)) } else { None }
//	}
//	{ Go } total(Array<String> inputs, Array<Go.Ptr<Acct.Acct>> table) -> Int64 {
//	  arrayFold(inputs, 0, (acc, s) -> match parse(s) {
//	    Ok(id) -> match find(table, id) { Some(a) -> acc + a.Balance, None -> acc },
//	    Err(_) -> acc
//	  })
//	}
//
// Rules applied: Result and Option are tagged structs by value (L3; in a
// development build the Prelude's Option keeps L3 even at a pointer type,
// rule D7); Go has no handler, so Go-only functions take no hidden
// argument; try passes the Fail handler as a typed argument and its row
// tail as a Ctx (rule D4); the Go call's error result calls the Fail
// clause (rule G2); the nil check of a pointer result stays (rule G3);
// operators at known instances are direct calls (rule D2), including the
// default Ord.ge, which goes through the Ord dictionary.
package dev

import (
	"strconv"

	"kelpbench/kelprt"
	"kelpbench/pipeline/acct"
	"kelpbench/std"
)

func V_parse(s string) std.Result[string, int32] {
	T_1 := std.Try(nil, func(hFail *std.H_Fail[error], _ *kelprt.Ctx) int64 {
		T_2, T_3 := strconv.Atoi(s)
		if T_3 != nil {
			hFail.Fail(T_3)
			kelprt.Unreachable()
		}
		return int64(T_2)
	})
	switch T_1.Tag {
	case 1:
		n := T_1.Ok_0
		return std.Result[string, int32]{Tag: 1, Ok_0: std.IntFromInt64(n)}
	default:
		return std.Result[string, int32]{Tag: 0, Err_0: s}
	}
}

func V_find(table []*acct.Acct, id int32) std.Option[*acct.Acct] {
	if std.Ord_Int_ge(id, 0) && std.Ord_Int_lt(id, kelprt.ArrayLength(table)) {
		return std.Option[*acct.Acct]{Tag: 0, Some_0: kelprt.ArrayGet(table, id)}
	}
	return std.Option[*acct.Acct]{Tag: 1}
}

func V_total(inputs []string, table []*acct.Acct) int64 {
	return kelprt.ArrayFold(nil, inputs, int64(0), func(_ *kelprt.Ctx, acc int64, s string) int64 {
		T_1 := V_parse(s)
		switch T_1.Tag {
		case 1:
			id := T_1.Ok_0
			T_2 := V_find(table, id)
			switch T_2.Tag {
			case 0:
				a := T_2.Some_0
				return std.Num_Int64_add(acc, a.Balance)
			default:
				return acc
			}
		default:
			return acc
		}
	})
}
