package rt

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"slices"
	"sync"
	"time"
)

// planEnv names the variable through which "kelp test" tells a test binary
// which tests to run and where to report them. Without it the binary runs
// every test in order and prints the results on stdout.
const planEnv = "KELP_TEST_PLAN"

// testPlan is the JSON file named by planEnv.
type testPlan struct {
	// Results is the file the binary appends one JSON line to when a test
	// starts and one when it ends.
	Results string `json:"results"`
	// Timeout is the longest a test may take, in nanoseconds; 0 is no limit.
	Timeout int64 `json:"timeout"`
	// Seed, when given, is the seed of the properties.
	Seed *int64 `json:"seed,omitempty"`
	// Run lists the tests to run, as module and name.
	Run [][2]string `json:"run"`
	// Parent is for endWithParent.
	Parent int `json:"parent,omitempty"`
}

// restartStatus is the exit status of a test binary that stopped after a
// test with effects timed out: Go cannot stop a goroutine, so the tests
// still to run need a process of their own, in which the abandoned test
// cannot act while they do.
const restartStatus = 3

// cleanupTime is how long a test that timed out may take to clean up.
const cleanupTime = 5 * time.Second

// planLine is one line of the results file.
type planLine struct {
	Start   bool `json:"start,omitempty"`
	Timeout bool `json:"timeout,omitempty"`
	TestResult
}

// runPlan runs the tests the plan file selects: pure ones in parallel, the
// others one at a time, both lanes taking tests in the order given.
func runPlan(file string, groups [][]Test) int {
	var plan testPlan
	data, err := os.ReadFile(file)
	if err == nil {
		err = json.Unmarshal(data, &plan)
	}
	var out *os.File
	if err == nil {
		out, err = os.OpenFile(plan.Results, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error: reading the test plan:", err)
		return 2
	}
	endWithParent(plan.Parent)
	if plan.Seed != nil {
		seed = *plan.Seed
	}
	var pure, other []Test
	for _, g := range groups {
		for _, t := range g {
			switch {
			case !slices.Contains(plan.Run, [2]string{t.Module, t.Name}):
			case t.Pure:
				pure = append(pure, t)
			default:
				other = append(other, t)
			}
		}
	}

	var mu sync.Mutex
	failed := false
	report := func(l planLine) {
		data, err := json.Marshal(l)
		mu.Lock()
		defer mu.Unlock()
		if err == nil {
			_, err = out.Write(append(data, '\n'))
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "error: writing test result:", err)
			failed = true
		}
		failed = failed || !l.Start && l.Status != "pass"
	}
	// one runs a test and reports whether it ended in time.
	one := func(t Test) bool {
		report(planLine{Start: true, TestResult: TestResult{Module: t.Module, Test: t.Name}})
		done := make(chan TestResult, 1)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() { done <- RunTest(ctx, t) }()
		var expired <-chan time.Time
		if plan.Timeout > 0 {
			timer := time.NewTimer(time.Duration(plan.Timeout))
			defer timer.Stop()
			expired = timer.C
		}
		select {
		case r := <-done:
			report(planLine{TestResult: r})
			return true
		case <-expired:
			report(planLine{Timeout: true, TestResult: TestResult{
				Module: t.Module, Test: t.Name, Pure: t.Pure, Status: "fail",
				Message: "timed out after " + time.Duration(plan.Timeout).String(), Span: t.Span,
			}})
			if t.Async == nil {
				return false
			}
			// It can be stopped, and gets the time to release what it holds.
			cancel()
			select {
			case <-done:
				return true
			case <-time.After(cleanupTime):
				return false
			}
		}
	}

	var wg sync.WaitGroup
	next := make(chan Test)
	for range min(runtime.GOMAXPROCS(0), len(pure)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for t := range next {
				one(t)
			}
		}()
	}
	restart := false
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i, t := range other {
			if !one(t) && i+1 < len(other) {
				restart = true
				return
			}
		}
	}()
	for _, t := range pure {
		next <- t
	}
	close(next)
	wg.Wait()
	switch {
	case restart:
		return restartStatus
	case failed:
		return 1
	}
	return 0
}
