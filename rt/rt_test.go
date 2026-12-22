package rt

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func catch(f func()) (r any) {
	defer func() { r = recover() }()
	f()
	return nil
}

type hAsk struct{ O_ask func() int64 }

type hFail[E any] struct{ O_raise func(E) any }

func TestCtxPushGet(t *testing.T) {
	inner, outer := &hAsk{func() int64 { return 1 }}, &hAsk{func() int64 { return 2 }}
	c := Push(Push(Push(nil, "Ask", "", outer), "Other", "", 7), "Ask", "", inner)
	if Get[*hAsk](c, "Ask", "") != inner || Get[int](c, "Other", "") != 7 {
		t.Fatal("lookup")
	}
	// Labels of one effect for different Kelp types, in either order, also
	// when both are one Go type.
	fi, fs := &hFail[[]string]{}, &hFail[[]string]{}
	for _, c := range []*Ctx{Push(Push(nil, "Fail", "a", fi), "Fail", "b", fs), Push(Push(nil, "Fail", "b", fs), "Fail", "a", fi)} {
		if Get[*hFail[[]string]](c, "Fail", "a") != fi || Get[*hFail[[]string]](c, "Fail", "b") != fs {
			t.Fatal("labels with different types")
		}
	}
	// Among identical labels the innermost wins.
	fi2 := &hFail[[]string]{}
	if Get[*hFail[[]string]](Push(Push(nil, "Fail", "a", fi), "Fail", "a", fi2), "Fail", "a") != fi2 {
		t.Fatal("innermost")
	}
	// A handler pushed in a boxed form.
	boxed := &hFail[any]{func(e any) any { return e }}
	if got := Get[*hFail[int64]](Push(nil, "Fail", "i", boxed), "Fail", "i").O_raise(3); got != int64(3) {
		t.Fatalf("boxed: %v", got)
	}
	r := catch(func() { Get[*hAsk](c, "Missing", "x") })
	if e, ok := r.(*Error); !ok || e.Msg != "unhandled effect Missing<x>" {
		t.Fatalf("unhandled: %v", r)
	}
}

func TestRowKey(t *testing.T) {
	cases := []struct {
		parts []string
		want  string
	}{
		{nil, ""}, {[]string{"b", "a"}, "a,b"}, {[]string{"b,a(x,y)", "", "a(x,y)"}, "a(x,y),a(x,y),b"},
		{[]string{"Std.Prelude.Go", "f,Std.Prelude.Go"}, "Std.Prelude.Go,f"},
	}
	for _, c := range cases {
		if got := RowKey(c.parts...); got != c.want {
			t.Errorf("RowKey(%q) = %q, want %q", c.parts, got, c.want)
		}
	}
}

func TestAbortTargetsItsFrame(t *testing.T) {
	// Recursive handlers: frames of one match at different depths are
	// distinct; the one at depth 2 aborts.
	var depth func(n int, raise func(int) int) int
	depth = func(n int, raise func(int) int) int {
		f := &Frame[int]{}
		here := func(e int) int {
			if n == 2 {
				return Abort[int](f, e+100)
			}
			return raise(e + 1)
		}
		v, ok := Handle(f, func() int {
			if n == 0 {
				return here(0)
			}
			return depth(n-1, here) + 1
		})
		if !ok {
			return f.Value
		}
		return v
	}
	if got := depth(4, func(int) int { panic("escaped") }); got != 104 {
		t.Fatalf("got %d", got)
	}
}

func TestForeignPanicsPassThrough(t *testing.T) {
	sentinel := errors.New("foreign")
	f, g := &Frame[int]{}, &Frame[string]{}
	r := catch(func() {
		Handle(f, func() int { Handle(g, func() int { panic(sentinel) }); return 0 })
	})
	if r != sentinel {
		t.Fatalf("got %#v", r)
	}
	r = catch(func() { Handle(f, func() int { return []int{}[0] }) })
	if _, ok := r.(interface{ RuntimeError() }); !ok {
		t.Fatalf("runtime error changed: %#v", r)
	}
	// A crash while an abort unwinds is not swallowed, and keeps the stack it
	// was raised on.
	r = catch(func() {
		Handle(f, func() int {
			defer func() { panic(sentinel) }()
			return Abort[int](f, 1)
		})
	})
	if c, ok := r.(*Crashed); !ok || c.Value != any(sentinel) || !errors.Is(c, sentinel) || !strings.Contains(string(c.Stack), "TestForeignPanicsPassThrough") {
		t.Fatalf("got %#v", r)
	}
	// An abort that escaped its match reports itself.
	h := &Frame[int]{}
	Handle(h, func() int { return 0 })
	r = catch(func() { Abort[int](h, 1) })
	if c := crash(r); c.Stack != nil || !strings.Contains(c.Msg, "abort") {
		t.Fatalf("escaped abort: %#v", r)
	}
}

func TestRunState(t *testing.T) {
	r := N_Std_Prelude_runState(nil, "Int", int64(10), func(c *Ctx) string {
		h := Get[*H_State[int64]](c, "Std.Prelude.State", "Int")
		h.O_update(func(n int64) int64 { return n + 5 })
		return h.O_modify(func(n int64) struct {
			F0 any
			F1 int64
		} {
			return struct {
				F0 any
				F1 int64
			}{Show(n), n * 2}
		}).(string)
	})
	if r.F0 != "15" || r.F1 != 30 {
		t.Fatalf("got %+v", r)
	}
	// A change that crashes leaves the value.
	r2 := N_Std_Prelude_runState(nil, "Int", int64(1), func(c *Ctx) bool {
		h := Get[*H_State[int64]](c, "Std.Prelude.State", "Int")
		return catch(func() { h.O_update(func(n int64) int64 { return n / zero(n) }) }) != nil
	})
	if !r2.F0 || r2.F1 != 1 {
		t.Fatalf("got %+v", r2)
	}
}

func zero(n int64) int64 { return n - n }

// TestUnbox: a value in any form of a type is accepted in any other.
func TestUnbox(t *testing.T) {
	type pairAny = struct{ F0, F1 any }
	type pair = struct {
		F0 int64
		F1 string
	}
	if got := Unbox[pair](pairAny{int64(1), "a"}); got != (pair{1, "a"}) {
		t.Errorf("tuple: %v", got)
	}
	if got := Unbox[pairAny](pair{1, "a"}); got != (pairAny{int64(1), "a"}) {
		t.Errorf("tuple back: %v", got)
	}
	if got := Unbox[[]pair]([]any{pairAny{int64(1), "a"}, pair{2, "b"}}); len(got) != 2 || got[1] != (pair{2, "b"}) || got[0] != (pair{1, "a"}) {
		t.Errorf("array: %v", got)
	}
	if got := Unbox[*vCell[int64]](&vCell[any]{int64(1), &vCell[any]{int64(2), nil}}); got.Head != 1 || got.Rest.Head != 2 || got.Rest.Rest != nil {
		t.Errorf("list: %v", got)
	}
	if got := Unbox[func(*Ctx, any) any](func(n int64) string { return Show(n) }); got(nil, int64(3)) != "3" {
		t.Error("function gaining a context")
	}
	if got := Unbox[func(int64) string](func(c *Ctx, n any) any { return Show(n) }); got(3) != "3" {
		t.Error("function losing a context")
	}
	if got := Unbox[error](nil); got != nil {
		t.Error("nil error")
	}
	if !Equal(pair{1, "a"}, pairAny{int64(1), "a"}) || !Equal([]any{int64(1)}, []int64{1}) || Equal([]any{int64(1)}, []int64{2}) {
		t.Error("Equal must not depend on the form")
	}
	if text := crash(catch(func() { Unbox[int64]("x") })).Msg; !strings.Contains(text, "internal error") {
		t.Errorf("mismatch: %s", text)
	}
}

type vCell[A any] struct {
	Head A
	Rest *vCell[A]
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

func (v vOpt) KelpVariant() (string, []string, []any) {
	if v.Tag == 0 {
		return "Some", nil, []any{v.Some_0}
	}
	return "None", nil, nil
}

type vList struct {
	Cons_0 int32
	Cons_1 *vList
}

func (v *vList) KelpVariant() (string, []string, []any) {
	if v == nil {
		return "Nil", nil, nil
	}
	return "Cons", []string{"head", "tail"}, []any{v.Cons_0, v.Cons_1}
}

type vColor uint8

func (v vColor) KelpVariant() (string, []string, []any) { return []string{"Red", "Green"}[v], nil, nil }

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
		{int32(1), int32(2)}, {int32(1), "1"}, {[]int32{1}, []int32{1, 2}},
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
		{vOpt{0, 4}, "Some(4)"}, {&vList{1, nil}, "Cons(head = 1, tail = Nil)"}, {vColor(0), "Red"},
		{rec{3, "Ann"}, `(age = 3, name = "Ann")`}, {rec2{7}, "(user_id = 7)"},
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
		{N_Std_Prelude__intAdd(math.MaxInt64, 1), int64(math.MinInt64)},
		{N_Std_Prelude__intDiv(math.MinInt64, -1), int64(math.MinInt64)},
		{N_Std_Prelude__int32Add(2147483647, 1), int32(-2147483648)},
		{N_Std_Prelude__intDiv(-7, 2), int64(-3)},
		{N_Std_Prelude__intMod(-7, 3), int64(-1)},
		{N_Std_Prelude__intCmp(1, 2), int64(-1)},
		{N_Std_Prelude__int32FromInt(-1 << 31), int32(-1 << 31)},
		{N_Std_Prelude__floatCmp(math.NaN(), math.NaN()), int64(0)},
		{N_Std_Prelude__floatCmp(math.NaN(), math.Inf(1)), int64(1)},
		{N_Std_Prelude__floatCmp(1, math.NaN()), int64(-1)},
		{N_Std_Prelude__floatCmp(math.Copysign(0, -1), 0), int64(0)},
		{N_Std_Prelude__floatCmp(-1, 2), int64(-1)},
		{N_Std_Prelude__floatEq(math.NaN(), math.NaN()), false},
		{N_Std_Prelude__floatShow(math.Inf(1)), "Infinity"},
		{N_Std_Prelude__floatShow(math.Inf(-1)), "-Infinity"},
		{N_Std_Prelude__floatShow(math.NaN()), "NaN"},
		{N_Std_Prelude__floatShow(1.0), "1.0"},
		{N_Std_Prelude__floatShow(1e21), "1e21"},
		{N_Std_Prelude__stringQuote("a\"b\\\n\t\x01é\xff"), `"a\"b\\\n\t\u{1}é\u{ff}"`},
		{N_Std_Go_errorMessage(errors.New("boom")), "boom"},
		{N_Std_Go_bytesToString([]byte("hi")), "hi"},
		{N_Std_Go_bytesToString([]byte("a\xff\xfeé")), "a\uFFFD\uFFFDé"},
		{N_Std_Prelude__floatShow(1.5e-7), "1.5e-7"},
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
	if e, ok := catch(func() { N_Std_Prelude__int32FromInt(1<<32 + 3) }).(*RangeError); !ok || e.Error() != "the value 4294967299 does not fit in Int32" {
		t.Errorf("_int32FromInt out of range: %v", e)
	}
	at := Sp("Main.kelp", 0, 4, 7, 0, 4, 17)
	r := catch(func() { Literal(at, 5000000000, func() int32 { return N_Std_Prelude__int32FromInt(5000000000) }) })
	if e, ok := r.(*Error); !ok || e.Msg != "the literal 5000000000 does not fit in Int32" || e.At != at {
		t.Errorf("literal out of range: %v", r)
	}
	if Literal(at, 5000000000, func() int64 { return 5000000000 }) != 5000000000 {
		t.Error("Literal changed a value that fits")
	}
	if _, ok := catch(func() { N_Std_Prelude__intDiv(1, 0) }).(interface{ RuntimeError() }); !ok {
		t.Error("integer division by zero must panic as in Go")
	}
}

func TestNilResult(t *testing.T) {
	r := catch(func() { NilResult("pkg.F") })
	if c := crash(r); c.Stack != nil || !strings.Contains(c.Msg, "pkg.F produced a nil value") {
		t.Errorf("NilResult: %v", r)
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

func TestChars(t *testing.T) {
	for _, r := range []rune{-1, 0xd800, 0x110000} {
		text := crash(catch(func() { ToChar(r, "pkg.F") })).Msg
		if !strings.Contains(text, "pkg.F produced the rune") {
			t.Errorf("ToChar(%d): %s", r, text)
		}
	}
	if ToChar('é', "pkg.F") != 'é' {
		t.Error("ToChar changed a character")
	}
	// A slice of runes seen as one of characters is the same slice.
	rs := []rune{'a', 'b'}
	cs := Cast[[]Char](rs)
	cs[1] = 'c'
	if rs[1] != 'c' || len(cs) != 2 {
		t.Errorf("Cast copied: %v %v", rs, cs)
	}
	if Equal(Char('a'), int32('a')) || Show([]Char{'a', '\''}) != `['a', '\'']` {
		t.Error("a character is no number")
	}
	if got := Quote("a${b}$\r\x00\u200b"); got != `"a\${b}$\r\0\u{200b}"` {
		t.Errorf("Quote: %s", got)
	}
}

func TestNumberConversions(t *testing.T) {
	bad := []func(){
		func() { N_Std_Prelude__int8FromInt(128) }, func() { N_Std_Prelude__int8FromInt(-129) },
		func() { N_Std_Prelude__uint8FromInt(-1) }, func() { N_Std_Prelude__uint8FromInt(256) },
		func() { N_Std_Prelude__uint32FromInt(1 << 32) }, func() { N_Std_Prelude__uint64FromInt(-1) },
	}
	for i, f := range bad {
		if _, ok := catch(f).(*RangeError); !ok {
			t.Errorf("case %d: no range error", i)
		}
	}
	if N_Std_Prelude__int8FromInt(-128) != -128 || N_Std_Prelude__uint64FromInt(math.MaxInt64) != math.MaxInt64 {
		t.Error("a value that fits was changed")
	}
	if N_Std_Prelude__float32Show(float32(math.Inf(-1))) != "-Infinity" || N_Std_Prelude__float32Cmp(float32(math.NaN()), 1) != 1 {
		t.Error("Float32")
	}
}

// A slice of an array shares its storage, so appending to it must not write
// into the rest of the array.
func TestSliceIsClosed(t *testing.T) {
	xs := []int64{1, 2, 3, 4}
	part := N_Std_Array_slice(xs, 1, 2)
	_ = append(part, 9)
	if Show(xs) != "[1, 2, 3, 4]" || Show(part) != "[2]" {
		t.Errorf("xs = %s, part = %s", Show(xs), Show(part))
	}
}

func TestStringHash(t *testing.T) {
	seen := map[int64]string{}
	add := func(s string) {
		h := N_Std_Prelude__stringHash(s, 1)
		if o, ok := seen[h]; ok && o != s {
			t.Fatalf("%q and %q have the same hash", s, o)
		}
		seen[h] = s
	}
	// Strings that differ in length only, in one byte, or in where a byte is.
	long := strings.Repeat("a", 40)
	for i := range 41 {
		add(long[:i])
		add(strings.Repeat("\x00", i))
	}
	for i := range 40 {
		for c := range 256 {
			add(long[:i] + string([]byte{byte(c)}) + long[i+1:])
		}
	}
	for i := range 100000 {
		add("key" + strconv.Itoa(i))
	}
	// The low bits, which a hash table uses, are spread evenly.
	var buckets [64]int
	for i := range 64000 {
		buckets[uint64(N_Std_Prelude__intHash(int64(i), 1))%64]++
		buckets[uint64(N_Std_Prelude__stringHash(strconv.Itoa(i), 1))%64]++
	}
	for i, n := range buckets {
		if n < 1700 || n > 2300 {
			t.Errorf("bucket %d has %d of about 2000", i, n)
		}
	}
}

// Several goroutines force one lazy value: it is computed once. A
// computation that crashes is run again.
func TestOnce(t *testing.T) {
	var runs atomic.Int64
	force := N_Std_Prelude__once(func() int64 { return runs.Add(1) })
	var wg sync.WaitGroup
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if force() != 1 {
				t.Error("computed again")
			}
		}()
	}
	wg.Wait()
	tries := 0
	flaky := N_Std_Prelude__once(func() int64 {
		tries++
		if tries == 1 {
			panic(&Error{Msg: "first"})
		}
		return 7
	})
	if catch(func() { flaky() }) == nil || flaky() != 7 || flaky() != 7 || tries != 2 {
		t.Errorf("%d tries", tries)
	}
}
