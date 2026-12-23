package rt

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
)

// The runtime side of "kelp bench". The package testing does the timing, but
// only the benchmark runner that the compiler writes imports it, so that
// programs do not link it.

// H_Bench is the handler of Std.Prelude.Bench.
type H_Bench struct {
	O_measure func(action func(*Ctx) any) struct{}
	S         *Shared
	// Direct is the runner's: an action whose result is not boxed, so that
	// measuring adds no allocation to it. A handler written in Kelp has none.
	Direct func(action func())
}

// Rebind returns the handler for a task or a call from Go (share.go).
func (h *H_Bench) Rebind(a *H_Async) any {
	s, b, ok := Crossing(h, h.S, a)
	if !ok {
		return h
	}
	return &H_Bench{
		O_measure: func(action func(*Ctx) any) struct{} {
			s.Check("Bench")
			return b.O_measure(action)
		},
		S: s,
	}
}

// Measure is the operation Bench.measure for an action that makes no use of
// Async: it is measured as it is.
func Measure[A any](h *H_Bench, action func() A) struct{} {
	if h.Direct == nil {
		return h.O_measure(func(*Ctx) any { return action() })
	}
	h.Direct(func() { keep(action()) })
	return struct{}{}
}

// MeasureAsync is the operation for an action that uses Async. Every run has a
// scope of its own, which ends when its tasks have.
func MeasureAsync[A any](h *H_Bench, action func(*Ctx) A) struct{} {
	if h.Direct == nil {
		return h.O_measure(func(c *Ctx) any { return action(c) })
	}
	h.Direct(func() { keep(run(open(context.Background()), nil, action)) })
	return struct{}{}
}

// keep uses a result in a way the Go compiler cannot see through, so that it
// cannot remove the work that made it.
//
//go:noinline
func keep[A any](A) {}

// Bench is one benchmark of a module: a function without parameters that
// requires the Bench effect.
type Bench struct {
	Module string
	Name   string
	Span   Span
	Fn     func(*H_Bench) struct{}
	// Async is set instead of Fn for a benchmark that requires Async.
	Async func(*H_Bench, *H_Async) struct{}
}

// Measurement is what was measured over N runs of an action.
type Measurement struct {
	N, Nanoseconds, Allocs, Bytes int64
}

// BenchResult is one line of the benchmark binary's output; its fields are
// those of driver.BenchResult.
type BenchResult struct {
	Module string `json:"module"`
	// Bench is the function's name, with " #2" and so on for its later calls
	// of Bench.measure.
	Bench        string  `json:"bench"`
	Status       string  `json:"status"`
	Runs         int64   `json:"runs"`
	NsPerRun     float64 `json:"nsPerRun"`
	BytesPerRun  int64   `json:"bytesPerRun"`
	AllocsPerRun int64   `json:"allocsPerRun"`
	Message      string  `json:"message,omitempty"`
	Span         Span    `json:"span"`
}

const benchPlanEnv = "KELP_BENCH_PLAN"

type benchPlan struct {
	Results string `json:"results"`
	// Time is how long or how often to run, as go test -benchtime takes it;
	// empty is one second.
	Time   string      `json:"time,omitempty"`
	Run    [][2]string `json:"run"`
	Parent int         `json:"parent,omitempty"` // for endWithParent
}

// repeatFailure is the crash that ended Repeat.
var repeatFailure *AssertError

// Repeat runs the action n times and reports whether it never crashed.
func Repeat(n int, action func()) bool {
	if repeatFailure == nil {
		_, failed := attempt(func() struct{} {
			for range n {
				action()
			}
			return struct{}{}
		})
		if a, ok := failed.(*AssertError); ok {
			repeatFailure = a
		} else if failed != nil {
			repeatFailure = &AssertError{Msg: crash(failed).Error()}
		}
	}
	return repeatFailure == nil
}

// RunBenches runs benchmarks as the plan says; without one it runs them all,
// printing one JSON BenchResult per measurement on stdout. setTime sets how
// long a measurement runs and measure makes one, running its action through
// Repeat. It exits with status 1 if a benchmark failed.
func RunBenches(projectFromGen string, setTime func(string) error, measure func(action func()) Measurement, groups ...[]Bench) {
	setProject(projectFromGen)
	for _, g := range groups {
		for _, b := range g {
			Tasks = Tasks || b.Async != nil
		}
	}
	var plan benchPlan
	var out io.Writer = os.Stdout
	file := os.Getenv(benchPlanEnv)
	if file != "" {
		os.Unsetenv(benchPlanEnv)
		data, err := os.ReadFile(file)
		if err == nil {
			err = json.Unmarshal(data, &plan)
		}
		if err == nil && plan.Time != "" {
			err = setTime(plan.Time)
		}
		var f *os.File
		if err == nil {
			f, err = os.Create(plan.Results)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "error: reading the benchmark plan:", err)
			os.Exit(2)
		}
		out = f
		endWithParent(plan.Parent)
	}
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	failed := false
	for _, g := range groups {
		for _, b := range g {
			if file != "" && !slices.Contains(plan.Run, [2]string{b.Module, b.Name}) {
				continue
			}
			RunBench(b, measure, func(r BenchResult) {
				failed = failed || r.Status != "pass"
				if err := enc.Encode(r); err != nil {
					fmt.Fprintln(os.Stderr, "error: writing a benchmark result:", err)
					failed = true
				}
			})
		}
	}
	if failed {
		os.Exit(1)
	}
}

// RunBench runs one benchmark and reports each of its measurements, or why it
// failed.
func RunBench(b Bench, measure func(action func()) Measurement, report func(BenchResult)) {
	calls := 0
	name := func() string {
		if calls < 2 {
			return b.Name
		}
		return b.Name + " #" + strconv.Itoa(calls)
	}
	fail := func(message string) {
		report(BenchResult{Module: b.Module, Bench: name(), Status: "fail", Message: message, Span: b.Span})
	}
	defer func() {
		if x := recover(); x != nil {
			c := crash(x)
			text := c.Error()
			if c.Stack != nil {
				text += "\n" + trimStack(c.Stack)
			}
			fail(text)
		}
	}()
	h := &H_Bench{Direct: func(action func()) {
		calls++
		repeatFailure = nil
		m := measure(action)
		if repeatFailure != nil {
			fail(repeatFailure.Msg)
			return
		}
		n := max(m.N, 1)
		report(BenchResult{
			Module: b.Module, Bench: name(), Status: "pass", Runs: m.N,
			NsPerRun:    float64(m.Nanoseconds) / float64(n),
			BytesPerRun: m.Bytes / n, AllocsPerRun: m.Allocs / n, Span: b.Span,
		})
	}}
	if b.Async != nil {
		s := open(context.Background())
		run(s, nil, func(*Ctx) struct{} { return b.Async(h, s.async) })
	} else {
		b.Fn(h)
	}
	if calls == 0 {
		fail("the benchmark did not call Bench.measure")
	}
}
