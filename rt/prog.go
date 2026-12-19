package rt

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"reflect"
	"runtime/debug"
	"strings"
)

// Error is a failure detected by the runtime of a Kelp program: an
// unhandled effect, a match that fell through, a nil Go result, an escaped
// abort.
type Error struct {
	Msg string
}

func (e *Error) Error() string { return e.Msg }

// Unreachable is the panic at the end of a compiled match. The checker
// proves matches exhaustive, so reaching it is a compiler bug. Its result
// type lets emitted code write "return rt.Unreachable(...)".
func Unreachable(where string) any {
	panic(&Error{Msg: "internal error: no match arm matched at " + where})
}

// NilResult stops the program because a Go function, method, variable or
// field that the checker trusted to be non-nil produced nil (SPEC.md,
// "Trusting nil"). Emitted code tests the typed Go value itself, so that a
// nil pointer inside an interface is caught too.
func NilResult(what string) {
	panic(&Error{Msg: "Go returned nil: " + what + " produced a nil value, which Kelp assumes cannot happen"})
}

// NilCheck returns v, or stops the program like NilResult when v is nil or
// holds a nil pointer, map, slice, func, channel or interface.
func NilCheck(v any, what string) any {
	if v == nil {
		NilResult(what)
	}
	switch rv := reflect.ValueOf(v); rv.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Func, reflect.Chan, reflect.Interface, reflect.UnsafePointer:
		if rv.IsNil() {
			NilResult(what)
		}
	}
	return v
}

// message renders a recovered panic value.
func message(r any) string {
	switch r := r.(type) {
	case error:
		return r.Error()
	case string:
		return r
	}
	return fmt.Sprint(r)
}

// kelpFailure reports whether r is a failure raised by this runtime (as
// opposed to a foreign Go panic).
func kelpFailure(r any) bool {
	switch r.(type) {
	case *Error, *abortSignal, *AssertError:
		return true
	}
	return false
}

// Main runs a program's entry function with the root context. A failure
// raised by the runtime prints "error: <message>" on stderr; a foreign Go
// panic prints its value and stack; either way the program exits with
// status 1.
func Main(f func(*Ctx) any) {
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		if kelpFailure(r) {
			fmt.Fprintln(os.Stderr, "error: "+message(r))
		} else {
			fmt.Fprintf(os.Stderr, "panic: %s\n\n%s", message(r), debug.Stack())
		}
		os.Exit(1)
	}()
	f(nil)
}

// Pos is a source position, with the JSON shape of diag.Pos.
type Pos struct {
	Offset int `json:"offset"`
	Line   int `json:"line"`
	Col    int `json:"col"`
}

// Span is a source span, with the JSON shape of diag.Span.
type Span struct {
	File  string `json:"file"`
	Start Pos    `json:"start"`
	End   Pos    `json:"end"`
}

// Sp builds a Span; emitted code uses it to keep span literals short.
func Sp(file string, startOffset, startLine, startCol, endOffset, endLine, endCol int) Span {
	return Span{File: file, Start: Pos{startOffset, startLine, startCol}, End: Pos{endOffset, endLine, endCol}}
}

// String renders "file:line:col".
func (s Span) String() string { return fmt.Sprintf("%s:%d:%d", s.File, s.Start.Line, s.Start.Col) }

// Test is one test of a module: a function without parameters that
// requires the Test effect.
type Test struct {
	Module string
	Name   string
	Pure   bool
	Span   Span
	Fn     func(*Ctx) any
}

// AssertError is the panic of a failed assertion.
type AssertError struct {
	Msg  string
	Span Span
}

func (e *AssertError) Error() string { return e.Msg }

// TestEffect is the runtime key of the Test effect.
const TestEffect = "Std.Prelude.Test"

// TestFrame returns the root context of a test: one frame handling Test.
// Each operation receives the call site as an extra trailing Span argument
// (added by the emitter); a failure panics with an *AssertError there.
func TestFrame() *Ctx {
	return NewFrame(nil).On(TestEffect,
		func(_ *Ctx, cond, span any) any {
			if !cond.(bool) {
				panic(&AssertError{Msg: "assertion failed", Span: span.(Span)})
			}
			return Unit
		},
		func(_ *Ctx, expected, actual, span any) any {
			if !Equal(expected, actual) {
				panic(&AssertError{
					Msg:  "assertEqual failed\n  expected: " + Show(expected) + "\n  actual:   " + Show(actual),
					Span: span.(Span),
				})
			}
			return Unit
		},
	)
}

// TestResult is one line of the test binary's output; its fields and their
// order are those of driver.TestResult.
type TestResult struct {
	Module  string `json:"module"`
	Test    string `json:"test"`
	Pure    bool   `json:"pure"`
	Status  string `json:"status"`
	Message string `json:"message,omitempty"`
	Span    Span   `json:"span"`
}

// RunTests runs the tests in order, each isolated with recover and called
// under TestFrame, printing
// one JSON TestResult per test on stdout. It exits with status 1 if any
// test failed.
func RunTests(groups ...[]Test) {
	if !runTests(os.Stdout, groups) {
		os.Exit(1)
	}
}

func runTests(w io.Writer, groups [][]Test) (ok bool) {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	ok = true
	for _, g := range groups {
		for _, t := range g {
			r := RunTest(t)
			if r.Status != "pass" {
				ok = false
			}
			if err := enc.Encode(r); err != nil {
				fmt.Fprintln(os.Stderr, "error: writing test result:", err)
				return false
			}
		}
	}
	return ok
}

// RunTest runs one test and returns its result.
func RunTest(t Test) (r TestResult) {
	r = TestResult{Module: t.Module, Test: t.Name, Pure: t.Pure, Status: "pass", Span: t.Span}
	defer func() {
		x := recover()
		if x == nil {
			return
		}
		r.Status = "fail"
		if a, ok := x.(*AssertError); ok {
			r.Message, r.Span = a.Msg, a.Span
			return
		}
		r.Message = message(x)
		if !kelpFailure(x) {
			r.Message = "panic: " + r.Message + "\n" + trimStack(debug.Stack())
		}
	}()
	t.Fn(TestFrame())
	return r
}

// trimStack keeps the frames of a panic stack that are useful to a user:
// it drops the runtime's own frames at the top.
func trimStack(stack []byte) string {
	lines := strings.Split(strings.TrimSpace(string(stack)), "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, "panic(") {
			return strings.Join(lines[i:], "\n")
		}
	}
	return strings.Join(lines, "\n")
}
