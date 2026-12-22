package rt

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
)

// Error is a crash detected by the runtime: unreachable, a nil Go result, a
// literal out of range.
type Error struct {
	Msg string
	// At is where it happened; the zero Span when the stack has to tell.
	At Span
}

func (e *Error) Error() string { return e.Msg }

// RangeError is the failure of a numeric conversion whose value does not
// fit in its target type.
type RangeError struct {
	Value int64
	Type  string
}

func (e *RangeError) Error() string {
	return "the value " + strconv.FormatInt(e.Value, 10) + " does not fit in " + e.Type
}

// Literal evaluates the conversion of an integer literal whose target type
// is known only at run time and gives a range failure the literal's
// location.
func Literal[T any](at Span, f func() T) T {
	defer func() {
		if r := recover(); r != nil {
			if re, ok := r.(*RangeError); ok {
				panic(&Error{Msg: "the literal " + strconv.FormatInt(re.Value, 10) + " does not fit in " + re.Type, At: at})
			}
			panic(r)
		}
	}()
	return f()
}

// Unreachable is the panic at the end of a compiled match. The checker
// proves matches exhaustive, so reaching it is a compiler bug.
func Unreachable[T any](where string) T {
	panic(&Error{Msg: "internal error: no match arm matched at " + where})
}

// NilResult stops the program because a Go function, method, variable or
// field that the checker trusted to be non-nil produced nil.
func NilResult(what string) {
	panic(&Error{Msg: "Go returned nil: " + what + " produced a nil value, which Kelp assumes cannot happen"})
}

// Never is the type without values.
type Never struct{ never }

type never struct{}

// crash describes a recovered panic: the source location, as far as it is
// known, before the message. foreign is set for a panic raised by Go code,
// whose Go stack is worth showing. It must be called by the deferred
// function that recovered.
func crash(r any) (text string, foreign bool) {
	loc := ""
	switch r := r.(type) {
	case *Error:
		text = r.Msg
		if r.At.File != "" {
			loc = r.At.String()
		}
	case *RangeError:
		text = r.Error()
	case interface {
		error
		abortSignal()
	}:
		text = r.Error()
	case runtime.Error:
		text = strings.TrimPrefix(r.Error(), "runtime error: ")
	case error:
		text, foreign = "panic: "+r.Error(), true
	default:
		text, foreign = "panic: "+fmt.Sprint(r), true
	}
	if loc == "" {
		loc = kelpLocation()
	}
	if loc != "" {
		text = loc + ": " + text
	}
	return text, foreign
}

// Main runs a program's entry function. A crash prints "error:", its
// location and its message on stderr, and the program exits with status 1; a
// panic raised by Go code prints its Go stack too.
//
// projectFromGen is the project's directory relative to the generated
// code's, for printing locations.
func Main(projectFromGen string, f func() struct{}) {
	setProject(projectFromGen)
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		text, foreign := crash(r)
		fmt.Fprintln(os.Stderr, "error: "+text)
		if foreign {
			fmt.Fprintf(os.Stderr, "\n%s", debug.Stack())
		}
		os.Exit(1)
	}()
	f()
}

// project is the directory of the project's sources when it was compiled.
var project string

func setProject(fromGen string) {
	if _, file, _, ok := runtime.Caller(0); ok {
		project = filepath.Join(filepath.Dir(filepath.Dir(file)), filepath.FromSlash(fromGen))
	}
}

// kelpLocation returns "file:line" of the innermost frame of the current
// goroutine's stack that the //line directives of emitted code map to a
// Kelp source file of the program (standard library frames only when there
// is no other), named as in the compiler's messages: relative to the
// project.
func kelpLocation() string {
	pcs := make([]uintptr, 128)
	n := runtime.Callers(2, pcs)
	frames := runtime.CallersFrames(pcs[:n])
	std := ""
	for {
		fr, more := frames.Next()
		if strings.HasSuffix(fr.File, ".kelp") {
			if i := max(strings.Index(fr.File, "$std/"), strings.Index(fr.File, "$lib/")); i >= 0 {
				if std == "" {
					std = fr.File[i:] + ":" + strconv.Itoa(fr.Line)
				}
			} else {
				file := fr.File
				if rel, err := filepath.Rel(project, file); err == nil && project != "" {
					file = filepath.ToSlash(rel)
				}
				return file + ":" + strconv.Itoa(fr.Line)
			}
		}
		if !more {
			return std
		}
	}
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

// Sp builds a Span.
func Sp(file string, startOffset, startLine, startCol, endOffset, endLine, endCol int) Span {
	return Span{File: file, Start: Pos{startOffset, startLine, startCol}, End: Pos{endOffset, endLine, endCol}}
}

func (s Span) String() string { return fmt.Sprintf("%s:%d:%d", s.File, s.Start.Line, s.Start.Col) }

// TestEffect is the runtime key of the Test effect.
const TestEffect = "Std.Prelude.Test"

// H_Test is the handler of Std.Prelude.Test. Every operation receives the
// call site as an extra trailing argument, added by the emitter; the
// operation's own type variable (the a of assertEqual) is boxed.
type H_Test struct {
	O_assert         func(cond bool, at Span) struct{}
	O_assertEqual    func(expected, actual any, at Span) struct{}
	O_assertNotEqual func(unexpected, actual any, at Span) struct{}
}

// H_State is the handler of Std.Prelude.State<s>.
type H_State[S any] struct {
	O_get    func() S
	O_update func(change func(S) S) struct{}
	O_modify func(change func(S) struct {
		F0 any
		F1 S
	}) any
}

// Test is one test of a module: a function without parameters that
// requires the Test effect (and possibly Go).
type Test struct {
	Module string
	Name   string
	Pure   bool
	Span   Span
	Fn     func(*H_Test) struct{}
}

// AssertError is the panic of a failed assertion.
type AssertError struct {
	Msg  string
	Span Span
	// Property is set when the assertion failed in a property.
	Property *PropertyFailure
}

func (e *AssertError) Error() string { return e.Msg }

// TestHandler is the root handler of Test that the runner passes to each
// test: a failure panics with an *AssertError at the call site.
var TestHandler = &H_Test{
	O_assert: func(cond bool, at Span) struct{} {
		if !cond {
			panic(&AssertError{Msg: "assertion failed", Span: at})
		}
		return struct{}{}
	},
	O_assertEqual: func(expected, actual any, at Span) struct{} {
		if !Equal(expected, actual) {
			panic(&AssertError{
				Msg:  "assertEqual failed\n  expected: " + Show(expected) + "\n  actual:   " + Show(actual),
				Span: at,
			})
		}
		return struct{}{}
	},
	O_assertNotEqual: func(unexpected, actual any, at Span) struct{} {
		if Equal(unexpected, actual) {
			panic(&AssertError{Msg: "assertNotEqual failed\n  both are: " + Show(actual), Span: at})
		}
		return struct{}{}
	},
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
	// Property describes the failure of a property.
	Property *PropertyFailure `json:"property,omitempty"`
}

// RunTests runs tests, each isolated with recover and given TestHandler, as
// the test plan says (testrun.go); without one it runs them all in order,
// printing one JSON TestResult per test on stdout. It exits with status 1 if
// any test failed. projectFromGen is as in Main.
func RunTests(projectFromGen string, groups ...[]Test) {
	setProject(projectFromGen)
	if plan := os.Getenv(planEnv); plan != "" {
		os.Unsetenv(planEnv)
		os.Exit(runPlan(plan, groups))
	}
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
			r.Message, r.Property = a.Msg, a.Property
			// A crash inside a property has no call site of its own.
			if a.Span.File != "" {
				r.Span = a.Span
			}
			return
		}
		text, foreign := crash(x)
		r.Message = text
		if foreign {
			r.Message += "\n" + trimStack(debug.Stack())
		}
	}()
	t.Fn(TestHandler)
	return r
}

func trimStack(stack []byte) string {
	lines := strings.Split(strings.TrimSpace(string(stack)), "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, "panic(") {
			return strings.Join(lines[i:], "\n")
		}
	}
	return strings.Join(lines, "\n")
}
