package rt

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func catch(f func()) (r any) {
	defer func() { r = recover() }()
	f()
	return nil
}

func TestPerformFindsInnermostFrameAndRunsClauseOutside(t *testing.T) {
	outer := NewFrame(nil).On("E", func(*Ctx) any { return "outer" })
	var seen *Ctx
	inner := NewFrame(outer).On("E", func(c *Ctx) any { seen = c; return "inner" })
	other := NewFrame(inner).On("F", func(*Ctx) any { return "f" })
	if got := Perform0(other, "E", 0); got != "inner" {
		t.Fatalf("got %v", got)
	}
	if seen != outer {
		t.Fatalf("clause ran in %p, want the frame's outer context %p", seen, outer)
	}
	if got := Perform0(outer, "E", 0); got != "outer" {
		t.Fatalf("got %v", got)
	}
	multi := NewFrame(nil).On("A", func(*Ctx, any) any { return 1 }).On("B", func(_ *Ctx, x, y any) any { return x.(int) + y.(int) })
	if got := Perform2(multi, "B", 0, 2, 3); got != 5 {
		t.Fatalf("second effect of a frame: got %v", got)
	}
	r := catch(func() { Perform0(other, "Missing", 0) })
	if e, ok := r.(*Error); !ok || !strings.Contains(e.Msg, "unhandled effect Missing") {
		t.Fatalf("unhandled effect: %v", r)
	}
}

func TestHandleReturnClause(t *testing.T) {
	f := NewFrame(nil).On("E", func(*Ctx) any { return 20 })
	got := f.Handle(func(c *Ctx) any { return Perform0(c, "E", 0).(int) + 1 },
		func(_ *Ctx, x any) any { return x.(int) * 2 })
	if got != 42 {
		t.Fatalf("got %v", got)
	}
}

func TestAbortTargetsItsOwnFrame(t *testing.T) {
	// Nested handlers of the same effect: the inner clause re-raises to the
	// outer one, which aborts; the inner Handle must not catch it.
	var outer *Ctx
	outer = NewFrame(nil).On("E", func(_ *Ctx, v any) any { return Abort(outer, "outer:"+v.(string)) })
	got := outer.Handle(func(c *Ctx) any {
		inner := NewFrame(c)
		inner.On("E", func(c *Ctx, v any) any { return Perform1(c, "E", 0, v.(string)+"!") })
		r := inner.Handle(func(c *Ctx) any { return Perform1(c, "E", 0, "x") }, nil)
		return "inner returned " + r.(string)
	}, func(_ *Ctx, x any) any { return "return clause skipped by abort: " + x.(string) })
	if got != "outer:x!" {
		t.Fatalf("got %v", got)
	}

	// Recursive handlers: frames of the same handle expression at
	// different depths are distinct.
	var depth func(c *Ctx, n int) any
	depth = func(c *Ctx, n int) any {
		var f *Ctx
		f = NewFrame(c).On("E", func(c *Ctx, v any) any {
			if n == 2 {
				return Abort(f, v.(int)+100)
			}
			return Perform1(c, "E", 0, v.(int)+1)
		})
		return f.Handle(func(c *Ctx) any {
			if n == 0 {
				return Perform1(c, "E", 0, 0)
			}
			return depth(c, n-1).(int) + 1
		}, nil)
	}
	if got := depth(nil, 4); got != 104 {
		t.Fatalf("recursive handlers: got %v", got)
	}
}

func TestForeignPanicsPassThrough(t *testing.T) {
	sentinel := errors.New("foreign")
	f := NewFrame(nil).On("E", func(*Ctx) any { return nil })
	r := catch(func() {
		f.Handle(func(c *Ctx) any {
			g := NewFrame(c).On("E", func(*Ctx) any { return nil })
			return g.Handle(func(*Ctx) any { panic(sentinel) }, nil)
		}, nil)
	})
	if r != sentinel {
		t.Fatalf("got %#v, want the original panic value", r)
	}
	r = catch(func() {
		f.Handle(func(*Ctx) any { return []int{}[0] }, nil)
	})
	if _, ok := r.(interface{ RuntimeError() }); !ok {
		t.Fatalf("runtime error changed: %#v", r)
	}
}

func TestAbortOutsideItsHandler(t *testing.T) {
	var escaped func(*Ctx, any) any
	f := NewFrame(nil)
	f.On("E", func(_ *Ctx, v any) any { return Abort(f, v) })
	escaped = f.clauses[0].(func(*Ctx, any) any)
	f.Handle(func(*Ctx) any { return nil }, nil)
	r := catch(func() { escaped(nil, 1) })
	if e, ok := r.(error); !ok || !strings.Contains(e.Error(), "abort") || !kelpFailure(r) {
		t.Fatalf("got %#v", r)
	}
	// The frame's aborting flag is set, yet a later normal return through
	// an unrelated Handle is unaffected.
	if got := f.Handle(func(*Ctx) any { return 7 }, nil); got != 7 {
		t.Fatalf("got %v", got)
	}
}

func TestRunState(t *testing.T) {
	action := func(c *Ctx) any {
		n := Perform0(c, "Std.Prelude.State", 0).(int32)
		Perform1(c, "Std.Prelude.State", 1, n+5)
		return "done"
	}
	got := N_Std_Prelude_runState(nil, int32(10), action).(Tuple)
	if got[0] != "done" || got[1] != int32(15) {
		t.Fatalf("got %v", got)
	}
}

func TestRecords(t *testing.T) {
	labels := []string{"age", "name"}
	r := &Record{Labels: labels, Values: []any{int32(41), "Ann"}}
	if r.Get("name") != "Ann" {
		t.Fatal("Get")
	}
	c := r.Copy()
	c.Set("age", int32(42))
	if r.Values[0] != int32(41) || c.Get("age") != int32(42) {
		t.Fatal("Copy must not share values")
	}
	if e, ok := catch(func() { r.Get("x") }).(*Error); !ok || !strings.Contains(e.Msg, `"x"`) {
		t.Fatal("missing field")
	}
}

func TestLazy(t *testing.T) {
	var l Lazy
	n := 0
	init := func(c *Ctx) any {
		if c != nil {
			t.Error("constants are computed with the root context")
		}
		n++
		return n
	}
	if l.Get(init) != 1 || l.Get(init) != 1 || n != 1 {
		t.Fatalf("computed %d times", n)
	}
}

func TestCall(t *testing.T) {
	f5 := func(_ *Ctx, a, b, c, d, e any) any { return a.(int) + b.(int) + c.(int) + d.(int) + e.(int) }
	if Call(nil, f5, 1, 2, 3, 4, 5) != 15 {
		t.Fatal("reflective call")
	}
	if Call(nil, func(_ *Ctx, a any) any { return a }, nil) != nil {
		t.Fatal("nil argument")
	}
}

func TestNatives(t *testing.T) {
	cases := []struct {
		got, want any
	}{
		{N_Std_Prelude_intAdd(nil, int32(2147483647), int32(1)), int32(-2147483648)},
		{N_Std_Prelude_intDiv(nil, int32(-7), int32(2)), int32(-3)},
		{N_Std_Prelude_intMod(nil, int32(-7), int32(3)), int32(-1)},
		{N_Std_Prelude_intCmp(nil, int32(1), int32(2)), int32(-1)},
		{N_Std_Prelude_intShow(nil, int32(-5)), "-5"},
		{N_Std_Prelude_intFromInt64(nil, int64(1<<32+3)), int32(3)},
		{N_Std_Prelude_int64Cmp(nil, int64(3), int64(3)), int32(0)},
		{N_Std_Prelude_floatShow(nil, 1.0), "1.0"},
		{N_Std_Prelude_floatShow(nil, 0.1), "0.1"},
		{N_Std_Prelude_floatShow(nil, 1e21), "1e+21"},
		{N_Std_Prelude_floatMod(nil, 7.5, 2.0), 1.5},
		{N_Std_Prelude_stringCmp(nil, "b", "a"), int32(1)},
		{N_Std_Prelude_stringQuote(nil, "a\"b\\\n\t\x01é\xff"), `"a\"b\\\n\t\u{1}é\u{ff}"`},
		{N_Std_Prelude_arrayLength(nil, []any{1, 2}), int32(2)},
		{N_Std_Prelude_arrayGet(nil, []any{"x", "y"}, int32(1)), "y"},
		{Show(N_Std_Prelude_arrayAppend(nil, []any{int32(1)}, []any{int32(2)})), "[1, 2]"},
		{Show(N_Std_Prelude_arrayMap(nil, []any{int32(1), int32(2)}, func(_ *Ctx, x any) any { return x.(int32) * 10 })), "[10, 20]"},
		{N_Std_Prelude_arrayFold(nil, []any{int32(1), int32(2), int32(3)}, int32(0), func(_ *Ctx, a, x any) any { return a.(int32) + x.(int32) }), int32(6)},
		{Show(N_Std_Prelude_arrayFlatMap(nil, []any{int32(1), int32(2)}, func(_ *Ctx, x any) any { return []any{x, x} })), "[1, 1, 2, 2]"},
		{Show(N_Std_Prelude_arrayFlatMap(nil, []any{}, func(_ *Ctx, x any) any { return []any{x} })), "[]"},
		{N_Std_Go_errorMessage(nil, errors.New("boom")), "boom"},
		{N_Std_Go_bytesToString(nil, []byte("hi")), "hi"},
		{string(N_Std_Go_stringToBytes(nil, "hi").([]byte)), "hi"},
		{Show(N_Std_Go_sliceToArray(nil, []string{"a", "b"})), `["a", "b"]`},
		{Show(N_Std_Go_sliceToArray(nil, []int{7})), `[7]`},
		{N_Std_Go_sliceToArray(nil, []int{7}).([]any)[0], 7},
		{N_Std_Go_intToInt64(nil, 7), int64(7)},
		{N_Std_Go_int64ToInt(nil, int64(7)), 7},
		{N_Std_Go_intsToArray(nil, []int{1, 2}).([]any)[1], int64(2)},
		{N_Std_Go_arrayToInts(nil, []any{int64(3)}).([]int)[0], 3},
		{Show(N_Std_Go_sliceToArray(nil, []float64{0.5})), `[0.5]`},
		{strings.Join(N_Std_Go_stringsToSlice(nil, []any{"a", "b"}).([]string), ","), "a,b"},
	}
	for i, c := range cases {
		if c.got != c.want {
			t.Errorf("case %d: got %#v, want %#v", i, c.got, c.want)
		}
	}
	if _, ok := catch(func() { N_Std_Prelude_intDiv(nil, int32(1), int32(0)) }).(interface{ RuntimeError() }); !ok {
		t.Error("integer division by zero must panic as in Go")
	}
}

type vSome struct{ F0 any }

func (v *vSome) KelpVariant() (string, []any) { return "Some", []any{v.F0} }

type vNone struct{}

func (vNone) KelpVariant() (string, []any) { return "None", nil }

type vOther struct{ F0 any }

func (v *vOther) KelpVariant() (string, []any) { return "Some", []any{v.F0} }

func TestEqualAndShow(t *testing.T) {
	rec := func(a int32, n string) *Record {
		return &Record{Labels: []string{"age", "name"}, Values: []any{a, n}}
	}
	eq := []struct{ a, b any }{
		{int32(1), int32(1)}, {"a", "a"}, {struct{}{}, struct{}{}}, {true, true},
		{[]any{int32(1), Tuple{"x", 1.5}}, []any{int32(1), Tuple{"x", 1.5}}},
		{&vSome{&vSome{vNone{}}}, &vSome{&vSome{vNone{}}}},
		{rec(3, "Ann"), rec(3, "Ann")},
		{errors.ErrUnsupported, errors.ErrUnsupported},
		{[]string{"go"}, []string{"go"}},
	}
	for i, c := range eq {
		if !Equal(c.a, c.b) {
			t.Errorf("equal case %d: %s != %s", i, Show(c.a), Show(c.b))
		}
	}
	ne := []struct{ a, b any }{
		{int32(1), int32(2)}, {int32(1), int64(1)}, {[]any{1}, []any{1, 2}},
		{&vSome{int32(1)}, &vSome{int32(2)}}, {&vSome{int32(1)}, vNone{}},
		{&vSome{int32(1)}, &vOther{int32(1)}}, {rec(3, "Ann"), rec(3, "Bob")},
		{func() {}, func() {}},
	}
	for i, c := range ne {
		if Equal(c.a, c.b) {
			t.Errorf("unequal case %d: %s == %s", i, Show(c.a), Show(c.b))
		}
	}
	shows := []struct {
		v    any
		want string
	}{
		{int32(-3), "-3"}, {int64(5), "5"}, {2.0, "2.0"}, {"a\"b", `"a\"b"`}, {false, "False"},
		{struct{}{}, "()"}, {[]any{}, "[]"}, {Tuple{int32(1), "x"}, `(1, "x")`},
		{&vSome{vNone{}}, "Some(None)"}, {rec(3, "Ann"), `{ age = 3, name = "Ann" }`},
		{&Record{}, "{}"}, {func(*Ctx) any { return nil }, "<function>"}, {nil, "<nil>"},
		{errors.New("e"), "e"},
	}
	for _, c := range shows {
		if got := Show(c.v); got != c.want {
			t.Errorf("Show: got %q, want %q", got, c.want)
		}
	}
}

func TestNilCheck(t *testing.T) {
	var p *int
	for _, v := range []any{nil, p, map[string]int(nil), []int(nil), (func())(nil)} {
		if r := catch(func() { NilCheck(v, "pkg.F") }); r == nil || !strings.Contains(r.(error).Error(), "pkg.F") {
			t.Errorf("NilCheck(%#v) did not stop: %v", v, r)
		}
	}
	x := 1
	if NilCheck(&x, "pkg.F") != &x {
		t.Error("non-nil value changed")
	}
}

func TestRunTests(t *testing.T) {
	sp := func(line int) Span { return Sp("Main.kelp", line*10, line, 3, line*10+5, line, 8) }
	tests := []Test{
		{Module: "Main", Name: "ok", Pure: true, Span: sp(1), Fn: func(c *Ctx) any {
			Perform2(c, TestEffect, 0, true, sp(2))
			Perform3(c, TestEffect, 1, []any{int32(1)}, []any{int32(1)}, sp(3))
			return Unit
		}},
		{Module: "Main", Name: "bad", Span: sp(4), Fn: func(c *Ctx) any {
			Perform3(c, TestEffect, 1, Tuple{int32(1), "a"}, Tuple{int32(2), "a"}, sp(5))
			return Unit
		}},
		{Module: "Main", Name: "assert", Pure: true, Span: sp(6), Fn: func(c *Ctx) any {
			return Perform2(c, TestEffect, 0, false, sp(7))
		}},
		{Module: "Other", Name: "crash", Span: sp(8), Fn: func(c *Ctx) any { panic("boom <&>") }},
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
	if r[1].Status != "fail" || r[1].Span.Start.Line != 5 || r[1].Message != "assertEqual failed\n  expected: (1, \"a\")\n  actual:   (2, \"a\")" {
		t.Errorf("assertEqual result: %+v", r[1])
	}
	if r[2].Status != "fail" || r[2].Span.Start.Line != 7 || r[2].Message != "assertion failed" {
		t.Errorf("assert result: %+v", r[2])
	}
	if r[3].Status != "fail" || r[3].Span.Start.Line != 8 || !strings.HasPrefix(r[3].Message, "panic: boom <&>") || !strings.Contains(lines[3], "<&>") {
		t.Errorf("crash result: %+v", r[3])
	}
}
