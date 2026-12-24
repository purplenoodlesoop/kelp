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
	"strconv"
	"strings"

	"kelp/internal/core"
	"kelp/internal/diag"
)

// The benchmark binary's side of this protocol is rt/bench.go.
const benchPlanEnv = "KELP_BENCH_PLAN"

type benchPlan struct {
	Results string      `json:"results"`
	Time    string      `json:"time,omitempty"`
	Run     [][2]string `json:"run"`
	Parent  int         `json:"parent"`
}

// bench builds the benchmark binary and runs the selected benchmarks. What
// they print goes to Stderr.
func (s *session) bench() ([]BenchResult, error) {
	todo := s.selectTests()
	if len(todo) == 0 {
		return nil, nil
	}
	bin, err := s.goBuild(benchDir, "bench", s.keptBinary("bench"))
	if err != nil || !s.ok() {
		return nil, err
	}
	s.leave()
	return s.runBenches(bin, todo)
}

// runBenches runs benchmarks of a binary.
func (s *session) runBenches(bin string, todo []selected) ([]BenchResult, error) {
	s.tm.start("run benchmarks")
	defer s.tm.stop()
	dir, err := os.MkdirTemp(s.scratch, "bench-run-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	plan := benchPlan{Results: filepath.Join(dir, "results"), Time: s.opt.BenchTime, Parent: parentFD}
	for _, t := range todo {
		plan.Run = append(plan.Run, [2]string{t.module, t.Name})
	}
	data, err := json.Marshal(plan)
	if err != nil {
		return nil, err
	}
	planFile := filepath.Join(dir, "plan")
	if err := os.WriteFile(planFile, data, 0o644); err != nil {
		return nil, err
	}
	cmd := s.stoppable(bin)
	cmd.Dir = s.dir
	cmd.Env = append(programEnviron(), benchPlanEnv+"="+planFile)
	var stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = s.opt.Stderr, io.MultiWriter(s.opt.Stderr, &stderr)
	runErr := runWithParent(cmd)
	var ee *exec.ExitError
	if runErr != nil && !errors.As(runErr, &ee) {
		return nil, fmt.Errorf("running the benchmarks: %w", runErr)
	}
	if s.ctx.Err() != nil {
		return nil, s.ctx.Err()
	}
	data, err = os.ReadFile(plan.Results)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var results []BenchResult
	for _, line := range bytes.Split(data, []byte("\n")) {
		var r BenchResult
		if len(line) > 0 && json.Unmarshal(line, &r) == nil {
			results = append(results, r)
		}
	}
	// Status 1 says that a benchmark failed, which its result tells.
	if ee != nil && ee.ExitCode() != 1 {
		d := diag.Errorf(CodeTestCrashed, diag.Span{File: core.PackageDir(todo[0].module) + ".kelp"}, "the benchmark binary exited with status %d", ee.ExitCode())
		if e := strings.TrimSpace(stderr.String()); e != "" {
			d = d.WithNote("its error output was:\n%s", lastLines(e, 20))
		}
		s.diags.Add(d)
	}
	return results, nil
}

// writeBenches prints measurements: with --json one object per line, else a
// table with fixed units, so that two runs can be compared line by line.
func writeBenches(opt *Options, results []BenchResult) {
	if opt.JSON {
		enc := json.NewEncoder(opt.Stdout)
		enc.SetEscapeHTML(false)
		for _, r := range results {
			enc.Encode(r)
		}
		return
	}
	rows := make([][5]string, len(results))
	var width [5]int
	for i, r := range results {
		rows[i][0] = r.Module + "." + r.Bench
		if r.Status == "pass" {
			decimals := 0
			if r.NsPerRun < 100 {
				decimals = 2
			}
			rows[i] = [5]string{rows[i][0],
				strconv.FormatInt(r.Runs, 10) + " runs",
				strconv.FormatFloat(r.NsPerRun, 'f', decimals, 64) + " ns/run",
				strconv.FormatInt(r.BytesPerRun, 10) + " B/run",
				strconv.FormatInt(r.AllocsPerRun, 10) + " allocs/run"}
		}
		for j, cell := range rows[i] {
			width[j] = max(width[j], len(cell))
		}
	}
	var b strings.Builder
	for i, r := range results {
		fmt.Fprintf(&b, "%-*s", width[0], rows[i][0])
		if r.Status == "pass" {
			for j := 1; j < 5; j++ {
				fmt.Fprintf(&b, "  %*s", width[j], rows[i][j])
			}
			b.WriteByte('\n')
			continue
		}
		b.WriteString("  FAIL\n")
		for _, l := range strings.Split(r.Message, "\n") {
			fmt.Fprintf(&b, "    %s\n", l)
		}
	}
	io.WriteString(opt.Stdout, b.String())
}
