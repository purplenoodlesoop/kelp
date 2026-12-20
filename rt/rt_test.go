package rt

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"
)

func catch(f func()) (r any) {
	defer func() { r = recover() }()
	f()
	return nil
}

type hAsk struct{ O_ask func() int32 }

type hFail[E any] struct{ O_fail func(E) any }

func TestCtxPushGet(t *testing.T) {
	inner, outer := &hAsk{func() int32 { return 1 }}, &hAsk{func() int32 { return 2 }}
	c := Push(Push(Push(nil, "Ask", outer), "Other", 7), "Ask", inner)
	if Get[*hAsk](c, "Ask") != inner || Get[int](c, "Other") != 7 {
		t.Fatal("lookup")
	}
	// Labels of one effect with different type arguments, in either
	// order: the handler's Go type tells them apart.
	fi, fs := &hFail[int32]{}, &hFail[string]{}
	for _, c := range []*Ctx{Push(Push(nil, "Fail", fi), "Fail", fs), Push(Push(nil, "Fail", fs), "Fail", fi)} {
		if Get[*hFail[int32]](c, "Fail") != fi || Get[*hFail[string]](c, "Fail") != fs {
			t.Fatal("labels with different arguments")
		}
	}
	// Among identical labels the innermost wins.
	fi2 := &hFail[int32]{}
	if Get[*hFail[int32]](Push(Push(nil, "Fail", fi), "Fail", fi2), "Fail") != fi2 {
		t.Fatal("innermost")
	}
	r := catch(func() { Get[*hAsk](c, "Missing") })
	if e, ok := r.(*Error); !ok || !strings.Contains(e.Msg, "unhandled effect Missing") {
		t.Fatalf("unhandled: %v", r)
	}
	r = catch(func() { Get[*hFail[float64]](Push(nil, "Fail", fi), "Fail") })
	if e, ok := r.(*Error); !ok || !strings.Contains(e.Msg, "hFail[float64]") {
		t.Fatalf("unhandled label: %v", r)
	}
}

func TestAbortTargetsItsFrame(t *testing.T) {
	// Recursive handlers: frames of one handle at different depths are
	// distinct; the one at depth 2 aborts.
	var depth func(n int, raise func(int) int) int
	depth = func(n int, raise func(int) int) int {
		f := &Frame{}
		here := func(e int) int {
			if n == 2 {
				return Abort[int](f, e+100)
			}
			return raise(e + 1)
		}
		return Handle(f, func() int {
			if n == 0 {
				return here(0)
			}
			return depth(n-1, here) + 1
		})
	}
	if got := depth(4, func(int) int { panic("escaped") }); got != 104 {
		t.Fatalf("got %d", got)
	}
}

func TestForeignPanicsPassThrough(t *testing.T) {
	sentinel := errors.New("foreign")
	f, g := &Frame{}, &Frame{}
	r := catch(func() {
		Handle(f, func() int { return Handle(g, func() int { panic(sentinel) }) })
	})
	if r != sentinel {
		t.Fatalf("got %#v", r)
	}
	r = catch(func() { Handle(f, func() int { return []int{}[0] }) })
	if _, ok := r.(interface{ RuntimeError() }); !ok {
		t.Fatalf("runtime error changed: %#v", r)
	}
	// An abort that escaped its handle reports itself.
	h := &Frame{}
	Handle(h, func() int { return 0 })
	r = catch(func() { Abort[int](h, 1) })
	if e, ok := r.(error); !ok || !strings.Contains(e.Error(), "abort") || !kelpFailure(r) {
		t.Fatalf("escaped abort: %#v", r)
	}
}

func TestRunState(t *testing.T) {
	r := N_Std_Prelude_runState(nil, int32(10), func(c *Ctx) string {
		h := Get[*H_State[int32]](c, "Std.Prelude.State")
		h.O_put(h.O_get() + 5)
		return "done"
	})
	if r.F0 != "done" || r.F1 != 15 {
		t.Fatalf("got %+v", r)
	}
}

func TestLazy(t *testing.T) {
	var l Lazy[int]
	n := 0
	init := func() int { n++; return n }
	if l.Get(init) != 1 || l.Get(init) != 1 || n != 1 {
		t.Fatalf("computed %d times", n)
	}
}

type vOpt struct {
	Tag    uint8
	Some_0 int32
}

func (v vOpt) KelpVariant() (string, []any) {
	if v.Tag == 0 {
		return "Some", []any{v.Some_0}
	}
	return "None", nil
}

type vList struct {
	Cons_0 int32
	Cons_1 *vList
}

func (v *vList) KelpVariant() (string, []any) {
	if v == nil {
		return "Nil", nil
	}
	return "Cons", []any{v.Cons_0, v.Cons_1}
}

type vColor uint8

func (v vColor) KelpVariant() (string, []any) { return []string{"Red", "Green"}[v], nil }

func TestEqualAndShow(t *testing.T) {
	type rec = struct {
		F_age  int32
		F_name string
	}
	type tup = struct {
		F0 int32
		F1 string
	}
	eq := [][2]any{
		{int32(1), int32(1)}, {"a", "a"}, {struct{}{}, struct{}{}},
		{[]int32{1, 2}, []int32{1, 2}}, {tup{1, "x"}, tup{1, "x"}},
		{rec{3, "Ann"}, rec{3, "Ann"}}, {vOpt{0, 1}, vOpt{0, 1}}, {vOpt{1, 9}, vOpt{1, 0}},
		{&vList{1, &vList{2, nil}}, &vList{1, &vList{2, nil}}}, {vColor(1), vColor(1)},
		{[]vOpt{{0, 1}}, []vOpt{{0, 1}}}, {errors.ErrUnsupported, errors.ErrUnsupported},
	}
	for i, c := range eq {
		if !Equal(c[0], c[1]) {
			t.Errorf("equal case %d: %s != %s", i, Show(c[0]), Show(c[1]))
		}
	}
	ne := [][2]any{
		{int32(1), int32(2)}, {int32(1), int64(1)}, {[]int32{1}, []int32{1, 2}},
		{vOpt{0, 1}, vOpt{0, 2}}, {vOpt{0, 1}, vOpt{1, 0}}, {rec{3, "Ann"}, rec{3, "Bob"}},
		{&vList{1, nil}, (*vList)(nil)}, {func() {}, func() {}},
	}
	for i, c := range ne {
		if Equal(c[0], c[1]) {
			t.Errorf("unequal case %d: %s == %s", i, Show(c[0]), Show(c[1]))
		}
	}
	type rec2 = struct{ F_user__id int32 }
	shows := []struct {
		v    any
		want string
	}{
		{int32(-3), "-3"}, {int64(5), "5"}, {2.0, "2.0"}, {"a\"b", `"a\"b"`}, {false, "False"},
		{struct{}{}, "()"}, {[]int32{}, "[]"}, {tup{1, "x"}, `(1, "x")`},
		{vOpt{0, 4}, "Some(4)"}, {&vList{1, nil}, "Cons(1, Nil)"}, {vColor(0), "Red"},
		{rec{3, "Ann"}, `{ age = 3, name = "Ann" }`}, {rec2{7}, "{ user_id = 7 }"},
		{func() {}, "<function>"}, {errors.New("e"), "e"},
	}
	for _, c := range shows {
		if got := Show(c.v); got != c.want {
			t.Errorf("Show: got %q, want %q", got, c.want)
		}
	}
}

func TestNatives(t *testing.T) {
	cases := []struct{ got, want any }{
		{N_Std_Prelude_intAdd(2147483647, 1), int32(-2147483648)},
		{N_Std_Prelude_intDiv(-7, 2), int32(-3)},
		{N_Std_Prelude_intMod(-7, 3), int32(-1)},
		{N_Std_Prelude_intCmp(1, 2), int32(-1)},
		{N_Std_Prelude_intFromInt64(-1 << 31), int32(-1 << 31)},
		{N_Std_Prelude_floatCmp(math.NaN(), math.NaN()), int32(0)},
		{N_Std_Prelude_floatCmp(math.NaN(), math.Inf(1)), int32(1)},
		{N_Std_Prelude_floatCmp(1, math.NaN()), int32(-1)},
		{N_Std_Prelude_floatCmp(math.Copysign(0, -1), 0), int32(0)},
		{N_Std_Prelude_floatCmp(-1, 2), int32(-1)},
		{N_Std_Prelude_floatEq(math.NaN(), math.NaN()), false},
		{N_Std_Prelude_floatShow(math.Inf(1)), "Infinity"},
		{N_Std_Prelude_floatShow(math.Inf(-1)), "-Infinity"},
		{N_Std_Prelude_floatShow(math.NaN()), "NaN"},
		{N_Std_Prelude_floatShow(1.0), "1.0"},
		{N_Std_Prelude_floatShow(1e21), "1e+21"},
		{N_Std_Prelude_floatMod(7.5, 2), 1.5},
		{N_Std_Prelude_stringQuote("a\"b\\\n\t\x01é\xff"), `"a\"b\\\n\t\u{1}é\u{ff}"`},
		{N_Std_Prelude_arrayLength([]int32{1, 2}), int32(2)},
		{N_Std_Prelude_arrayGet([]string{"x", "y"}, 1), "y"},
		{Show(N_Std_Prelude_arrayAppend([]int32{1}, []int32{2})), "[1, 2]"},
		{Show(N_Std_Prelude_arrayMap(nil, []int32{1, 2}, func(_ *Ctx, x int32) int32 { return x * 10 })), "[10, 20]"},
		{N_Std_Prelude_arrayFold(nil, []int32{1, 2, 3}, int32(0), func(_ *Ctx, a, x int32) int32 { return a + x }), int32(6)},
		{Show(N_Std_Prelude_arrayFlatMap(nil, []int32{}, func(_ *Ctx, x int32) []int32 { return []int32{x} })), "[]"},
		{N_Std_Go_errorMessage(errors.New("boom")), "boom"},
		{N_Std_Go_bytesToString([]byte("hi")), "hi"},
		{N_Std_Go_intToInt64(7), int64(7)},
		{N_Std_Go_int64ToInt(7), 7},
		{N_Std_Go_intsToArray([]int{1, 2})[1], int64(2)},
		{N_Std_Go_arrayToInts([]int64{3})[0], 3},
	}
	for i, c := range cases {
		if c.got != c.want {
			t.Errorf("case %d: got %#v, want %#v", i, c.got, c.want)
		}
	}
	// sliceToArray copies, so later changes to the slice are not seen.
	s := []string{"a"}
	a := N_Std_Go_sliceToArray(s)
	s[0] = "z"
	if a[0] != "a" {
		t.Error("sliceToArray shares the slice")
	}
	if e, ok := catch(func() { N_Std_Prelude_intFromInt64(1<<32 + 3) }).(*RangeError); !ok || e.Error() != "the value 4294967299 does not fit in Int" {
		t.Errorf("intFromInt64 out of range: %v", e)
	}
	at := Sp("Main.kelp", 0, 4, 7, 0, 4, 17)
	r := catch(func() { Literal(at, func() int32 { return N_Std_Prelude_intFromInt64(5000000000) }) })
	if e, ok := r.(*Error); !ok || e.Msg != "Main.kelp:4:7: the literal 5000000000 does not fit in Int" {
		t.Errorf("literal out of range: %v", r)
	}
	if Literal(at, func() int64 { return 5000000000 }) != 5000000000 {
		t.Error("Literal changed a value that fits")
	}
	if _, ok := catch(func() { N_Std_Prelude_intDiv(1, 0) }).(interface{ RuntimeError() }); !ok {
		t.Error("integer division by zero must panic as in Go")
	}
}

func TestNilCheck(t *testing.T) {
	var p *int
	for _, v := range []any{nil, p, (func())(nil)} {
		if r := catch(func() { NilCheck(v, "pkg.F") }); r == nil || !strings.Contains(r.(error).Error(), "pkg.F") {
			t.Errorf("NilCheck(%#v) did not stop: %v", v, r)
		}
	}
}

func TestRunTests(t *testing.T) {
	sp := func(line int) Span { return Sp("Main.kelp", line*10, line, 3, line*10+5, line, 8) }
	tests := []Test{
		{Module: "Main", Name: "ok", Pure: true, Span: sp(1), Fn: func(h *H_Test) struct{} {
			h.O_assert(true, sp(2))
			return h.O_assertEqual([]int32{1}, []int32{1}, sp(3))
		}},
		{Module: "Main", Name: "bad", Span: sp(4), Fn: func(h *H_Test) struct{} {
			return h.O_assertEqual(vOpt{0, 1}, vOpt{0, 2}, sp(5))
		}},
		{Module: "Main", Name: "assert", Pure: true, Span: sp(6), Fn: func(h *H_Test) struct{} {
			return h.O_assert(false, sp(7))
		}},
		{Module: "Other", Name: "crash", Span: sp(8), Fn: func(*H_Test) struct{} { panic("boom <&>") }},
	}
	var out bytes.Buffer
	if runTests(&out, [][]Test{tests[:2], tests[2:]}) {
		t.Fatal("runTests reported success")
	}
	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	if len(lines) != 4 {
		t.Fatalf("got %d lines:\n%s", len(lines), out.String())
	}
	want0 := `{"module":"Main","test":"ok","pure":true,"status":"pass","span":{"file":"Main.kelp","start":{"offset":10,"line":1,"col":3},"end":{"offset":15,"line":1,"col":8}}}`
	if lines[0] != want0 {
		t.Errorf("got  %s\nwant %s", lines[0], want0)
	}
	var r [4]TestResult
	for i, l := range lines {
		if err := json.Unmarshal([]byte(l), &r[i]); err != nil {
			t.Fatal(err)
		}
	}
	if r[1].Status != "fail" || r[1].Span.Start.Line != 5 || r[1].Message != "assertEqual failed\n  expected: Some(1)\n  actual:   Some(2)" {
		t.Errorf("assertEqual result: %+v", r[1])
	}
	if r[2].Status != "fail" || r[2].Span.Start.Line != 7 || r[2].Message != "assertion failed" {
		t.Errorf("assert result: %+v", r[2])
	}
	if r[3].Status != "fail" || r[3].Span.Start.Line != 8 || !strings.HasPrefix(r[3].Message, "panic: boom <&>") {
		t.Errorf("crash result: %+v", r[3])
	}
}
