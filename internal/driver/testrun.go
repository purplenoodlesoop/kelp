package driver

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"

	"kelp/internal/diag"
)

// runTests runs the test binary and reads its results: one JSON object
// per test on stdout (doc/architecture.md, "Tests"). Other output of the
// binary (tests may perform Go effects that print) goes to Stderr. A
// binary that exits before reporting every test is reported with
// CodeTestCrashed, naming the tests that have no result.
func (s *session) runTests(bin string) ([]TestResult, error) {
	s.tm.start("run tests")
	defer s.tm.stop()
	cmd := exec.CommandContext(s.ctx, bin)
	cmd.Dir = s.dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	var ee *exec.ExitError
	if err != nil && !errors.As(err, &ee) {
		return nil, fmt.Errorf("running the tests: %w", err)
	}
	if s.ctx.Err() != nil {
		return nil, s.ctx.Err()
	}
	results, other := parseTestOutput(stdout.Bytes())
	if len(other) > 0 {
		s.opt.Stderr.Write(other)
	}
	s.opt.Stderr.Write(stderr.Bytes())

	var expected []string
	reported := map[[2]string]bool{}
	for _, r := range results {
		reported[[2]string{r.Module, r.Test}] = true
	}
	var file string
	for _, m := range s.testModules() {
		for _, t := range s.units[m].testsInfo() {
			if !reported[[2]string{m, t.Name}] {
				expected = append(expected, fmt.Sprintf("%s %q", m, t.Name))
				if file == "" {
					file = s.units[m].file
				}
			}
		}
	}
	if len(expected) > 0 {
		status := "0"
		if ee != nil {
			status = fmt.Sprint(ee.ExitCode())
		}
		d := diag.Errorf(CodeTestCrashed, diag.Span{File: file}, "the test binary exited with status %s without reporting %d test(s): %s", status, len(expected), strings.Join(expected, ", "))
		if e := strings.TrimSpace(stderr.String()); e != "" {
			d = d.WithNote("its error output was:\n%s", lastLines(e, 20))
		}
		s.diags.Add(d)
	}
	return results, nil
}

// parseTestOutput separates the result lines (JSON objects with a "test"
// key) from any other output.
func parseTestOutput(out []byte) ([]TestResult, []byte) {
	var results []TestResult
	var other bytes.Buffer
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	for sc.Scan() {
		line := sc.Bytes()
		var probe map[string]json.RawMessage
		if bytes.HasPrefix(bytes.TrimSpace(line), []byte("{")) && json.Unmarshal(line, &probe) == nil {
			if _, ok := probe["test"]; ok {
				var r TestResult
				if json.Unmarshal(line, &r) == nil {
					results = append(results, r)
					continue
				}
			}
		}
		other.Write(line)
		other.WriteByte('\n')
	}
	return results, other.Bytes()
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
		if r.Pure {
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
