// Package std stands in for the generated Go package of Std.Prelude in a
// development build of the typed representation: classes as typed
// dictionary structs, one top-level function per instance method (so a
// method of a statically known instance is a direct, inlinable call),
// Prelude variants in their layouts, and the Fail and State effects with
// typed handlers.
package std

import "kelpbench/kelprt"

// ---------------------------------------------------------------------------
// Variants

// Ordering has only variants without fields: a small integer (layout L1).
type Ordering uint8

const (
	Less Ordering = iota
	Equal
	Greater
)

// Option<a> is small and not recursive: a tagged struct passed by value
// (layout L3). Tag 0 is Some, 1 is None, as declared.
type Option[A any] struct {
	Tag    uint8
	Some_0 A
}

// Result<e, a>: a tagged struct by value (layout L3). Tag 0 is Err, 1 is Ok.
type Result[E, A any] struct {
	Tag   uint8
	Err_0 E
	Ok_0  A
}

// ---------------------------------------------------------------------------
// Classes: dictionaries with typed method fields (development builds).

type D_Eq[A any] struct {
	Eq, Neq func(A, A) bool
}

type D_Ord[A any] struct {
	S0             *D_Eq[A]
	Compare        func(A, A) Ordering
	Lt, Le, Gt, Ge func(A, A) bool
}

type D_Num[A any] struct {
	Add, Sub, Mul, Div, Mod func(A, A) A
	Negate                  func(A) A
	FromInt                 func(int64) A
}

// D_Functor is the dictionary of a class whose parameter has a higher
// kind. Go generics cannot abstract over a type constructor, so in a
// development build f<a> is boxed (any) at this boundary and so are the
// element types the method sees (doc/typed-representation.md,
// "Higher kinds").
type D_Functor struct {
	Map func(fa any, fn func(any) any) any
}

// ---------------------------------------------------------------------------
// Default methods: generic over the class parameter, taking the dictionary.

func M_Eq_neq[A any](d *D_Eq[A], l, r A) bool { return !d.Eq(l, r) }

func M_Ord_lt[A any](d *D_Ord[A], l, r A) bool {
	switch d.Compare(l, r) {
	case Less:
		return true
	}
	return false
}

func M_Ord_gt[A any](d *D_Ord[A], l, r A) bool {
	switch d.Compare(l, r) {
	case Greater:
		return true
	}
	return false
}

func M_Ord_le[A any](d *D_Ord[A], l, r A) bool { return !M_Ord_gt(d, l, r) }
func M_Ord_ge[A any](d *D_Ord[A], l, r A) bool { return !M_Ord_lt(d, l, r) }

// ---------------------------------------------------------------------------
// Helpers and natives. intCmp and friends are natives; natives on
// primitive types that are a Go operator are emitted as the operator.

func ordering(c int32) Ordering {
	switch c {
	case -1:
		return Less
	case 0:
		return Equal
	}
	return Greater
}

func IntCmp(a, b int32) int32 {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// ---------------------------------------------------------------------------
// Instances: each method is a top-level function, and the dictionary is
// built from them. Omitted methods call the class default with the
// instance's own dictionary.

func Eq_Int_eq(l, r int32) bool  { return l == r }
func Eq_Int_neq(l, r int32) bool { return M_Eq_neq(I_Eq_Int, l, r) }

var I_Eq_Int = &D_Eq[int32]{}

func Ord_Int_compare(l, r int32) Ordering { return ordering(IntCmp(l, r)) }
func Ord_Int_lt(l, r int32) bool          { return M_Ord_lt(I_Ord_Int, l, r) }
func Ord_Int_gt(l, r int32) bool          { return M_Ord_gt(I_Ord_Int, l, r) }
func Ord_Int_le(l, r int32) bool          { return M_Ord_le(I_Ord_Int, l, r) }
func Ord_Int_ge(l, r int32) bool          { return M_Ord_ge(I_Ord_Int, l, r) }

var I_Ord_Int = &D_Ord[int32]{}

func Num_Int_add(l, r int32) int32       { return l + r }
func Num_Int_sub(l, r int32) int32       { return l - r }
func Num_Int_mul(l, r int32) int32       { return l * r }
func Num_Int_div(l, r int32) int32       { return l / r }
func Num_Int_mod(l, r int32) int32       { return l % r }
func Num_Int_negate(v int32) int32       { return -v }
func Num_Int_fromInt(v int64) int32      { return int32(v) }
func Num_Float_add(l, r float64) float64 { return l + r }
func Num_Float_sub(l, r float64) float64 { return l - r }
func Num_Float_mul(l, r float64) float64 { return float64(l * r) }
func Num_Float_div(l, r float64) float64 { return l / r }
func Num_Float_mod(l, r float64) float64 { return l - r*float64(int64(l/r)) }
func Num_Float_negate(v float64) float64 { return -v }
func Num_Float_fromInt(v int64) float64  { return float64(v) }

var I_Num_Int = &D_Num[int32]{
	Add: Num_Int_add, Sub: Num_Int_sub, Mul: Num_Int_mul, Div: Num_Int_div, Mod: Num_Int_mod,
	Negate: Num_Int_negate, FromInt: Num_Int_fromInt,
}

var I_Num_Float = &D_Num[float64]{
	Add: Num_Float_add, Sub: Num_Float_sub, Mul: Num_Float_mul, Div: Num_Float_div, Mod: Num_Float_mod,
	Negate: Num_Float_negate, FromInt: Num_Float_fromInt,
}

// Functor<Option> and Functor<Array> on boxed values.
var I_Functor_Option = &D_Functor{Map: func(fa any, fn func(any) any) any {
	o := fa.(Option[any])
	if o.Tag == 0 {
		return Option[any]{Tag: 0, Some_0: fn(o.Some_0)}
	}
	return Option[any]{Tag: 1}
}}

var I_Functor_Array = &D_Functor{Map: func(fa any, fn func(any) any) any {
	xs := fa.([]any)
	out := make([]any, len(xs))
	for i, x := range xs {
		out[i] = fn(x)
	}
	return out
}}

func init() {
	*I_Eq_Int = D_Eq[int32]{Eq: Eq_Int_eq, Neq: Eq_Int_neq}
	*I_Ord_Int = D_Ord[int32]{S0: I_Eq_Int, Compare: Ord_Int_compare, Lt: Ord_Int_lt, Le: Ord_Int_le, Gt: Ord_Int_gt, Ge: Ord_Int_ge}
}

// ---------------------------------------------------------------------------
// Effects with typed handlers.

// H_Fail is the handler of Fail<e>. fail(e) -> a cannot return normally
// (its result type is a variable the clause cannot produce), so the clause
// has no result.
type H_Fail[E any] struct {
	Fail func(E)
}

// H_State is the handler of State<s>.
type H_State[S any] struct {
	Get func() S
	Put func(S)
}

// Try is try({ Fail<e>, r } () -> a action) -> Result<e, a>: the action
// gets the Fail handler as a typed hidden argument and the row tail r as
// the dynamic environment.
func Try[E, A any](ctx *kelprt.Ctx, action func(*H_Fail[E], *kelprt.Ctx) A) Result[E, A] {
	fr := &kelprt.Frame{}
	h := &H_Fail[E]{Fail: func(e E) { kelprt.Abort(fr, Result[E, A]{Tag: 0, Err_0: e}) }}
	return kelprt.Handle(fr, func() Result[E, A] {
		return Result[E, A]{Tag: 1, Ok_0: action(h, ctx)}
	})
}

// RunState is the native State handler.
func RunState[S, A any](ctx *kelprt.Ctx, initial S, action func(*H_State[S], *kelprt.Ctx) A) kelprt.T2[A, S] {
	cell := initial
	h := &H_State[S]{Get: func() S { return cell }, Put: func(s S) { cell = s }}
	r := action(h, ctx)
	return kelprt.T2[A, S]{F0: r, F1: cell}
}

func Eq_Int64_eq(l, r int64) bool { return l == r }

func Num_Int64_add(l, r int64) int64 { return l + r }
func Num_Int64_mul(l, r int64) int64 { return l * r }

// Natives on Int: intFromInt64 and the conversion to Float.
func IntFromInt64(v int64) int32 { return int32(v) }
func IntToFloat(v int32) float64 { return float64(v) }
