package driver

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"kelp/internal/diag"
)

// selected is one test chosen by the command, in module then source order.
type selected struct {
	module string
	testInfo
}

// selectTests lists the tests of the root modules that the filter selects.
func (s *session) selectTests() []selected {
	var ts []selected
	for _, m := range s.testModules() {
		for _, t := range s.runnable(s.units[m]) {
			if strings.Contains(m+"."+t.Name, s.opt.Filter) {
				ts = append(ts, selected{m, t})
			}
		}
	}
	return ts
}

// test builds the test binary and runs the selected tests. No result is kept:
// each pure test is a check of its own under Nix, which runs it again only when
// something it depends on changed.
func (s *session) test() ([]TestResult, error) {
	tests := s.selectTests()
	done := map[[2]string]TestResult{}
	var todo [][2]string
	for _, t := range tests {
		todo = append(todo, [2]string{t.module, t.Name})
	}
	var err error
	if len(todo) > 0 {
		var bin string
		if bin, err = s.goBuild(testDir, "test", s.keptBinary("test")); err == nil && s.ok() {
			s.leave()
			var gone func()
			s.scratch, gone = testScratch(scratchBase())
			err = s.runTests(bin, todo, done)
			gone()
		}
	}
	var results []TestResult
	for _, t := range tests {
		if r, ok := done[[2]string{t.module, t.Name}]; ok {
			results = append(results, r)
		}
	}
	return results, err
}

// The test binary's side of this protocol is rt/testrun.go.
const (
	planEnv       = "KELP_TEST_PLAN"
	restartStatus = 3
)

type testPlan struct {
	Results string      `json:"results"`
	Timeout int64       `json:"timeout"`
	Seed    *int64      `json:"seed,omitempty"`
	Run     [][2]string `json:"run"`
	Parent  int         `json:"parent"`
}

// runTests runs the tests named by todo and adds their results to done.
// What the binary prints (tests may perform Go effects that print) goes to
// Stderr. A binary that stops after a test with effects timed out is run
// again for the rest; one that exits before reporting every test for any
// other reason is reported with CodeTestCrashed.
func (s *session) runTests(bin string, todo [][2]string, done map[[2]string]TestResult) error {
	s.tm.start("run tests")
	defer s.tm.stop()
	dir, err := os.MkdirTemp(filepath.Dir(bin), "test-run-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	timeout := s.opt.Timeout
	if timeout == 0 {
		timeout = DefaultTimeout
	}
	for round := 0; len(todo) > 0; round++ {
		results := filepath.Join(dir, fmt.Sprintf("results-%d", round))
		plan, err := json.Marshal(testPlan{Results: results, Timeout: max(int64(timeout), 0), Seed: s.opt.Seed, Run: todo, Parent: parentFD})
		if err != nil {
			return err
		}
		planFile := filepath.Join(dir, "plan")
		if err := os.WriteFile(planFile, plan, 0o644); err != nil {
			return err
		}
		cmd := s.stoppable(bin)
		cmd.Dir = s.dir
		cmd.Env = append(programEnviron(), planEnv+"="+planFile)
		if s.testPath != "" {
			cmd.Env = append(cmd.Env, "PATH="+s.testPath)
		}
		if s.scratch != "" {
			cmd.Env = append(cmd.Env, "TMPDIR="+s.scratch)
		}
		var out, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &stderr
		err = runWithParent(cmd)
		var ee *exec.ExitError
		if err != nil && !errors.As(err, &ee) {
			return fmt.Errorf("running the tests: %w", err)
		}
		if s.ctx.Err() != nil {
			return s.ctx.Err()
		}
		s.opt.Stderr.Write(out.Bytes())
		s.opt.Stderr.Write(stderr.Bytes())

		data, err := os.ReadFile(results)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		var running [][2]string
		for _, l := range parseResultLines(data) {
			name := [2]string{l.Module, l.Test}
			switch {
			case l.Start:
				running = append(running, name)
			default:
				done[name] = l.TestResult
			}
		}
		var rest, unfinished [][2]string
		for _, t := range todo {
			if _, ok := done[t]; ok {
				continue
			}
			rest = append(rest, t)
			if slices.Contains(running, t) {
				unfinished = append(unfinished, t)
			}
		}
		status := 0
		if ee != nil {
			status = ee.ExitCode()
		}
		if status == restartStatus && len(rest) < len(todo) {
			todo = rest
			continue
		}
		if len(rest) > 0 {
			d := diag.Errorf(CodeTestCrashed, diag.Span{File: s.units[rest[0][0]].file}, "the test binary exited with status %d without reporting %d test(s): %s", status, len(rest), testNames(rest))
			if len(unfinished) > 0 {
				d = d.WithNote("running at that moment: %s", testNames(unfinished))
			}
			if e := strings.TrimSpace(stderr.String()); e != "" {
				d = d.WithNote("its error output was:\n%s", lastLines(e, 20))
			}
			s.diags.Add(d)
		}
		break
	}
	return nil
}

// parentFD is the first of exec.Cmd.ExtraFiles.
const parentFD = 3

// runWithParent runs a binary that ends when this process does (endWithParent
// in rt/parent_unix.go), also when this one is killed and can stop nothing.
func runWithParent(cmd *exec.Cmd) error {
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	defer w.Close()
	cmd.ExtraFiles = []*os.File{r}
	err = cmd.Start()
	r.Close()
	if err != nil {
		return err
	}
	return cmd.Wait()
}

func testNames(ts [][2]string) string {
	names := make([]string, len(ts))
	for i, t := range ts {
		names[i] = fmt.Sprintf("%s %q", t[0], t[1])
	}
	return strings.Join(names, ", ")
}

// resultLine is one line of a test binary's results file: a test starting,
// or its result.
type resultLine struct {
	Start bool `json:"start"`
	TestResult
}

// parseResultLines reads a results file; a line cut short by a crash is
// dropped.
func parseResultLines(data []byte) []resultLine {
	var ls []resultLine
	for _, line := range bytes.Split(data, []byte("\n")) {
		var l resultLine
		if len(line) > 0 && json.Unmarshal(line, &l) == nil {
			ls = append(ls, l)
		}
	}
	return ls
}

func lastLines(s string, n int) string {
	ls := strings.Split(s, "\n")
	if len(ls) > n {
		ls = append([]string{"..."}, ls[len(ls)-n:]...)
	}
	return strings.Join(ls, "\n")
}

// writeTestResults prints results in the human format
// (doc/architecture.md, "Tests"):
//
//	PASS Module.name (pure)
//	FAIL Module.name
//	    file:line:col
//	    message
func writeTestResults(w io.Writer, results []TestResult) {
	var b strings.Builder
	pass, fail := 0, 0
	for _, r := range results {
		status := "PASS"
		if r.Status != "pass" {
			status = "FAIL"
			fail++
		} else {
			pass++
		}
		fmt.Fprintf(&b, "%s %s.%s", status, r.Module, r.Test)
		switch {
		case r.Pure:
			b.WriteString(" (pure)")
		}
		b.WriteByte('\n')
		if r.Status != "pass" {
			if r.Span.File != "" {
				fmt.Fprintf(&b, "    %s\n", r.Span.String())
			}
			for _, l := range strings.Split(r.Message, "\n") {
				fmt.Fprintf(&b, "    %s\n", l)
			}
		}
	}
	fmt.Fprintf(&b, "%d passed, %d failed\n", pass, fail)
	io.WriteString(w, b.String())
}
