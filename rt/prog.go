package rt

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Error is a crash detected by the runtime: unreachable, a nil Go result, a
// literal out of range.
type Error struct {
	Msg string
	// At is where it happened; the zero Span when the stack has to tell.
	At Span
}

// Error is what Go code sees that recovers the crash.
func (e *Error) Error() string {
	if e.At.File != "" {
		return e.At.String() + ": " + e.Msg
	}
	return e.Msg
}

// RangeError is the failure of a numeric conversion whose value does not
// fit in its target type.
type RangeError struct {
	Value int64
	Type  string
}

func (e *RangeError) Error() string {
	return "the value " + strconv.FormatInt(e.Value, 10) + " does not fit in " + e.Type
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

// Crashed is a crash that was recovered: what it says and where it happened.
// Where it is raised again, it keeps both.
type Crashed struct {
	Msg string
	Loc string // "file:line" or "file:line:col", "" when unknown
	// Stack is the Go stack, for a panic raised by Go code.
	Stack []byte
	// Value is the value of the Go panic.
	Value any
}

func (c *Crashed) Error() string {
	if c.Loc == "" {
		return c.Msg
	}
	return c.Loc + ": " + c.Msg
}

// Unwrap returns the error a Go panic was raised with, if it was one.
func (c *Crashed) Unwrap() error {
	err, _ := c.Value.(error)
	return err
}

// crash describes a panic. It must be called while the stack of the panic
// is there, by the deferred function that recovered it.
func crash(r any) *Crashed {
	c := &Crashed{Value: r}
	switch r := r.(type) {
	case *Crashed:
		return r
	case *Error:
		c.Msg = r.Msg
		if r.At.File != "" {
			c.Loc = r.At.String()
		}
	case *RangeError:
		c.Msg = r.Error()
	case abortSignal:
		c.Msg = r.Error()
	case *cancellation:
		c.Msg = r.Error()
	case runtime.Error:
		c.Msg = strings.TrimPrefix(r.Error(), "runtime error: ")
	case error:
		c.Msg, c.Stack = "panic: "+r.Error(), debug.Stack()
	default:
		c.Msg, c.Stack = "panic: "+fmt.Sprint(r), debug.Stack()
	}
	if c.Loc == "" {
		c.Loc = kelpLocation()
	}
	return c
}

// Main runs a program's entry function. A crash prints "error:", its
// location and its message on stderr, and the program exits with status 1; a
// panic raised by Go code prints its Go stack too.
//
// A main that requires Async runs in a scope. The first SIGINT or SIGTERM
// cancels it, and a second ends the process at once. Either way the process
// dies by the signal, see die.
//
// projectFromGen is the project's directory relative to the generated
// code's, for printing locations.
func Main[F func() struct{} | func(*H_Async) struct{}](projectFromGen string, f F) {
	setProject(projectFromGen)
	defer func() {
		if r := recover(); r != nil {
			fatal(crash(r))
		}
	}()
	switch f := any(f).(type) {
	case func() struct{}:
		f()
	case func(*H_Async) struct{}:
		if x := runAsync(context.Background(), f); x != nil {
			if c, ok := x.(*cancellation); ok {
				if s, ok := c.cause.(*signalled); ok {
					die(s.sig)
				}
			}
			fatal(crash(x))
		}
	}
}

func fatal(c *Crashed) {
	fmt.Fprintln(os.Stderr, "error: "+c.Error())
	if c.Stack != nil {
		fmt.Fprintf(os.Stderr, "\n%s", c.Stack)
	}
	os.Exit(1)
}

// signalled is the cause of the cancellation when a signal arrives.
type signalled struct{ sig os.Signal }

func (s *signalled) Error() string { return "signal: " + s.sig.String() }

// die ends the process by the signal, as if the program had not handled it. A
// shell shows 128 plus its number, and a service manager sees that the
// program was stopped and did not fail. Where the signal does not end the
// process, it exits with the status that the shell would show.
func die(sig os.Signal) {
	// The kernel drops such a signal to process 1, that of a container. Go
	// would then exit with a status of its own.
	if os.Getpid() != 1 {
		signal.Reset(sig)
		if p, err := os.FindProcess(os.Getpid()); err == nil && p.Signal(sig) == nil {
			time.Sleep(time.Second)
		}
	}
	status := 1
	if n, ok := sig.(syscall.Signal); ok {
		status = 128 + int(n)
	}
	os.Exit(status)
}

// runAsync runs main in its scope and returns what it ended with, nil when
// it returned.
func runAsync(ctx context.Context, f func(*H_Async) struct{}) any {
	Tasks = true
	s := open(ctx)
	sigs := make(chan os.Signal, 2)
	for _, sig := range []os.Signal{os.Interrupt, syscall.SIGTERM} {
		// One that was ignored when the program started stays so, as for a
		// job in the background of a script.
		if !signal.Ignored(sig) {
			signal.Notify(sigs, sig)
		}
	}
	go func() {
		s.cancel(&signalled{<-sigs})
		die(<-sigs)
	}()
	_, failed := attempt(func() struct{} {
		return run(s, nil, func(*Ctx) struct{} { return f(s.async) })
	})
	return failed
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
			if i := max(strings.Index(fr.File, "$std/"), strings.Index(fr.File, "$lib/"), strings.Index(fr.File, "$pkg/")); i >= 0 {
				if std == "" {
					std = fr.File[i:] + ":" + strconv.Itoa(fr.Line)
				}
			} else {
				file := fr.File
				if rel, err := filepath.Rel(project, file); err == nil && project != "" {
					file = filepath.ToSlash(rel)
				}
				// As in a program that is installed (LineRoot in internal/emit).
				file = strings.TrimPrefix(file, "/kelp/")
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
	S                *Shared
}

// Rebind returns the handler for a task or a call from Go (share.go).
func (h *H_Test) Rebind(a *H_Async) any {
	s, b, ok := Crossing(h, h.S, a)
	if !ok {
		return h
	}
	return &H_Test{
		O_assert: func(cond bool, at Span) struct{} {
			s.Check("Test")
			return b.O_assert(cond, at)
		},
		O_assertEqual: func(expected, actual any, at Span) struct{} {
			s.Check("Test")
			return b.O_assertEqual(expected, actual, at)
		},
		O_assertNotEqual: func(unexpected, actual any, at Span) struct{} {
			s.Check("Test")
			return b.O_assertNotEqual(unexpected, actual, at)
		},
		S: s,
	}
}

// Test is one test of a module: a function without parameters that
// requires the Test effect (and possibly Go and Async).
type Test struct {
	Module string
	Name   string
	Pure   bool
	Span   Span
	Fn     func(*H_Test) struct{}
	// Async is set instead of Fn for a test that requires Async.
	Async func(*H_Test, *H_Async) struct{}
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
	checkPromises = os.Getenv(promisesEnv) != ""
	for _, g := range groups {
		for _, t := range g {
			Tasks = Tasks || t.Async != nil
		}
	}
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
			r := RunTest(context.Background(), t)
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

// RunTest runs one test and returns its result. ctx cancels one that requires
// Async.
func RunTest(ctx context.Context, t Test) (r TestResult) {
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
		c := crash(x)
		r.Message = c.Error()
		if c.Stack != nil {
			r.Message += "\n" + trimStack(c.Stack)
		}
	}()
	if t.Async != nil {
		s := open(ctx)
		run(s, nil, func(*Ctx) struct{} { return t.Async(TestHandler, s.async) })
		return r
	}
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
