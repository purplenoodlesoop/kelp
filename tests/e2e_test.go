// Package tests holds the end-to-end tests: each directory under tests/
// with a case.json is one case, run as its own subtest in a temporary copy of the
// case's project. Programs and tests are made as a whole, in one process; the
// check per-module (nix/program-check.nix) makes the same ones with the steps of
// Nix, and both must do what the case says.
//
// case.json:
//
//	{
//	  "project": "examples/hello",     // optional: sources from this directory
//	                                   // (relative to the repository root)
//	                                   // instead of the case directory
//	  "command": "check" | "build" | "run" | "test" | "bench" | "doc",
//	  "args": ["Main.kelp", "a"],      // run: the program and its arguments;
//	                                   // doc: the module, after "--trusted" for its uses of Go.pure
//	  "flags": ["--seed", "1"],        // optional, those of the steps run-tests and run-bench
//	  "lib": "lib",                    // optional: a fixture directory used as
//	                                   // the root of the Lib.* modules
//	  "gomod": "module ...",           // optional: the project's go.mod
//	  "serve": {...},                  // optional, after build: start the binary
//	  "stdin": "...",                  // optional, run: the program's standard input
//	  "env": {"NAME": "value"},        // optional, run: added to its environment
//	  "want": {
//	    "exit": 0,
//	    "stdout": "...",               // run: the program's exact stdout
//	    "stderr": "...",               // run: its exact stderr, if checked
//	    "tests": [...],                // test: results; "message" is a substring
//	    "benches": [...],              // bench: results; the times are only checked to be positive
//	    "json": [...],                 // doc: the lines for programs, exactly
//	    "diagnostics": [...]           // code, file, line, col and a message substring
//	  },
//	  "steps": [                       // optional: edits, each followed by a re-run
//	    {"files": "steps/1", "checked": ["Lib"], "want": {...}}
//	  ]
//	}
//
// Diagnostics are written in both output formats, and both must match "want".
// Cases that run a program or tests do so a second time as a release build,
// with the same expectations.
//
// "go test ./tests/... -update" rewrites every "want" from the actual
// output (review the diff: the expectations are the specification).
package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"kelp/internal/diag"
	"kelp/internal/driver"
)

func TestMain(m *testing.M) {
	os.Setenv("KELP_IMPORT_CACHE", filepath.Join(os.TempDir(), "kelp-test-imports"))
	// The cases decide for themselves whether they need C: a build of these
	// tests without cgo says nothing about the programs in them.
	os.Unsetenv("CGO_ENABLED")
	os.Exit(m.Run())
}

var update = flag.Bool("update", false, "rewrite the expectations in case.json files from the actual output")

type wantDiag struct {
	Code    string `json:"code"`
	File    string `json:"file"`
	Line    int    `json:"line"`
	Col     int    `json:"col"`
	Message string `json:"message"`
}

type wantTest struct {
	Module string `json:"module"`
	Test   string `json:"test"`
	Pure   bool   `json:"pure"`
	Status string `json:"status"`
	// Line is the line of the reported span (the failing call site), if
	// checked.
	Line    int    `json:"line,omitempty"`
	Message string `json:"message,omitempty"`
}

type wantBench struct {
	Module string `json:"module"`
	Bench  string `json:"bench"`
	Status string `json:"status"`
	// Allocs is the allocations of one run, -1 for any number: with tasks it
	// depends on how they are scheduled.
	Allocs  int64  `json:"allocs"`
	Message string `json:"message,omitempty"`
}

type want struct {
	Exit   int     `json:"exit"`
	Stdout *string `json:"stdout,omitempty"`
	Stderr *string `json:"stderr,omitempty"`
	// StderrRegexp is for a program whose output holds the time.
	StderrRegexp string      `json:"stderrRegexp,omitempty"`
	Tests        []wantTest  `json:"tests,omitempty"`
	Benches      []wantBench `json:"benches,omitempty"`
	JSON         []string    `json:"json,omitempty"`
	Diagnostics  []wantDiag  `json:"diagnostics"`
}

type serve struct {
	Path       string            `json:"path"`
	Status     int               `json:"status"`
	BodyRegexp string            `json:"bodyRegexp"`
	Headers    map[string]string `json:"headers,omitempty"` // header -> regexp
}

type step struct {
	Files   string   `json:"files,omitempty"`
	Checked []string `json:"checked"`
	Want    want     `json:"want"`
}

type testCase struct {
	Project string   `json:"project,omitempty"`
	Command string   `json:"command"`
	Args    []string `json:"args,omitempty"`
	// NeedsC is set on a case whose Go packages use cgo. It is skipped where
	// there is no C compiler, except in the flake's checks, which have one.
	NeedsC  bool     `json:"needsC,omitempty"`
	Flags   []string `json:"flags,omitempty"`
	Lib     string   `json:"lib,omitempty"`
	GoMod   string   `json:"gomod,omitempty"`
	Serve   *serve   `json:"serve,omitempty"`
	Checked []string `json:"checked,omitempty"`
	Want    want     `json:"want"`
	Steps   []step   `json:"steps,omitempty"`

	Stdin *string           `json:"stdin,omitempty"`
	Env   map[string]string `json:"env,omitempty"`
}

func TestEndToEnd(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	dirs, err := filepath.Glob("*/case.json")
	if err != nil || len(dirs) == 0 {
		t.Fatalf("no cases found: %v", err)
	}
	slices.Sort(dirs)
	os.Setenv("KELP_VERIFY", "1")
	for _, f := range dirs {
		dir := filepath.Dir(f)
		t.Run(dir, func(t *testing.T) {
			t.Parallel()
			runCase(t, dir)
		})
	}
}

func runCase(t *testing.T, dir string) {
	path := filepath.Join(dir, "case.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var c testCase
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	if c.NeedsC && os.Getenv("KELP_E2E_CC") != "required" {
		if _, err := exec.LookPath("cc"); err != nil {
			t.Skip("no C compiler on PATH")
		}
	}
	src := dir
	if c.Project != "" {
		src = filepath.Join("..", filepath.FromSlash(c.Project))
	}
	t.Run("fmt", func(t *testing.T) { checkFormatting(t, src, c.Project != "") })
	proj := t.TempDir()
	if c.Project != "" {
		copyTree(t, filepath.Join("..", filepath.FromSlash(c.Project)), proj, nil)
	} else {
		copyTree(t, dir, proj, func(rel string) bool {
			return rel != "case.json" && !strings.HasPrefix(rel, "steps") && (c.Lib == "" || rel != c.Lib)
		})
		gomod := c.GoMod
		if gomod == "" {
			gomod = "module example.org/e2e/" + dir + "\n\ngo 1.23\n"
		}
		write(t, filepath.Join(proj, "go.mod"), gomod)
	}
	var lib fs.FS
	if c.Lib != "" {
		lib = os.DirFS(filepath.Join(dir, c.Lib))
	}
	changed := run(t, proj, lib, &c, false, c.Checked, &c.Want)
	if c.Command == "run" || c.Command == "test" || c.Command == "build" {
		// A release build behaves the same.
		t.Run("release", func(t *testing.T) {
			if !*update {
				run(t, proj, lib, &c, true, nil, &c.Want)
			}
		})
	}
	for i := range c.Steps {
		s := &c.Steps[i]
		if s.Files != "" {
			copyTree(t, filepath.Join(dir, filepath.FromSlash(s.Files)), proj, nil)
		}
		changed = run(t, proj, lib, &c, false, s.Checked, &s.Want) || changed
	}
	if strings.HasPrefix(dir, "std_") && c.Command == "test" {
		// -update must not turn a broken library into an expectation.
		failed := slices.ContainsFunc(c.Want.Tests, func(w wantTest) bool { return w.Status != "pass" })
		if c.Want.Exit != 0 || len(c.Want.Tests) == 0 || failed {
			t.Fatalf("%s expects a failure, but the tests of a library module all pass", path)
		}
	}
	if *update && changed {
		out, _ := json.MarshalIndent(c, "", "  ")
		if err := os.WriteFile(path, append(out, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// checkFormatting formats a copy of every .kelp file of a case twice: the
// second pass must change nothing (acceptance item 7), and the formatter
// must never report an internal error. Examples must already be in the
// canonical layout. Files with syntax errors are skipped by the formatter.
func checkFormatting(t *testing.T, src string, canonical bool) {
	dir := t.TempDir()
	copyTree(t, src, dir, func(rel string) bool { return rel != "vendor" })
	pass := func(check bool) []string {
		t.Helper()
		opt := whole(nil, dir, false)
		changed, ds, err := driver.Fmt(context.Background(), opt, []string{"."}, check)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range ds {
			if d.Code == driver.CodeInternal {
				t.Errorf("formatter bug: %s", d.Message)
			}
		}
		return changed
	}
	if canonical {
		if files := pass(true); len(files) > 0 {
			t.Errorf("not in canonical layout (run kelp fmt): %v", files)
		}
	}
	pass(false)
	if files := pass(true); len(files) > 0 {
		t.Errorf("formatting is not idempotent on %v", files)
	}
}

// whole are the options of a run that makes a program from nothing, all its
// modules in one session of the compiler. No step of Nix works like that, so it
// is what the steps are held to. lib is the root of the Lib.* modules, or nil.
func whole(lib fs.FS, dir string, release bool) *driver.Options {
	return &driver.Options{Dir: dir, LibFS: lib, Release: release, NoCache: true, Stats: &driver.Stats{}}
}

// said is what the compiler says of a project.
type said struct {
	exit  int // 0, 1 for errors, 2 for a bug of the compiler
	ds    []diag.Diagnostic
	human string
}

// says writes diagnostics in both formats, which must say the same.
func says(t *testing.T, opt *driver.Options, ds []diag.Diagnostic, err error) said {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	var lines, human bytes.Buffer
	if err := errors.Join(diag.WriteJSON(&lines, ds), diag.WriteHuman(&human, ds, diag.HumanOptions{Source: driver.SourceLoader(opt)})); err != nil {
		t.Fatal(err)
	}
	r := said{human: human.String()}
	if r.ds, err = diag.ReadJSON(&lines); err != nil {
		t.Fatal(err)
	}
	if hd := parseHuman(r.human); !slices.Equal(hd, toWant(r.ds)) {
		t.Errorf("human and JSON diagnostics differ:\nhuman: %v\njson:  %v\n%s", hd, toWant(r.ds), r.human)
	}
	switch {
	case opt.Stats.Internal:
		r.exit = 2
	case diag.HasErrors(ds):
		r.exit = 1
	}
	return r
}

// checked is what the compiler says of all modules of a project.
func checked(t *testing.T, dir string) said {
	t.Helper()
	opt := whole(nil, dir, false)
	ds, err := driver.Check(context.Background(), opt, []string{"."})
	return says(t, opt, ds, err)
}

// tested runs all tests of a project, which must pass.
func tested(t *testing.T, dir string, release bool) {
	t.Helper()
	opt := whole(nil, dir, release)
	results, ds, err := driver.Test(context.Background(), opt, []string{"."})
	if r := says(t, opt, ds, err); r.exit != 0 {
		t.Fatal(r.human)
	}
	var out bytes.Buffer
	driver.WriteTestResults(&out, results)
	if slices.ContainsFunc(results, func(r driver.TestResult) bool { return r.Status != "pass" }) {
		t.Fatal(out.String())
	}
}

// built makes the program Main of a project and returns its path.
func built(t *testing.T, dir string, release bool) string {
	t.Helper()
	opt, bin := whole(nil, dir, release), filepath.Join(t.TempDir(), "main")
	ds, err := driver.Build(context.Background(), opt, "Main.kelp", bin)
	if r := says(t, opt, ds, err); r.exit != 0 {
		t.Fatal(r.human)
	}
	return bin
}

// moduleStep runs a step of kelp compile-module, as Nix does.
func moduleStep(args ...string) result {
	return moduleStepWith(nil, args...)
}

func moduleStepWith(lib fs.FS, args ...string) result {
	var out, errs bytes.Buffer
	args = append([]string{"compile-module"}, args...)
	code := 0
	if lib == nil {
		code = driver.Main(args, &out, &errs)
	} else {
		code = driver.MainLib(lib, args, &out, &errs)
	}
	return result{code, out.String(), errs.String()}
}

// result is the output of a process.
type result struct {
	exit           int
	stdout, stderr string
}

// run does what a case asks for and compares it with w; with -update it rewrites
// w and reports whether it changed.
func run(t *testing.T, proj string, lib fs.FS, c *testCase, release bool, modules []string, w *want) bool {
	t.Helper()
	opt := whole(lib, proj, release)
	opt.NoCache = modules == nil // the case is about what is checked again
	var g want
	var output string
	of := func(ds []diag.Diagnostic, err error) {
		t.Helper()
		r := says(t, opt, ds, err)
		g.Exit, g.Diagnostics, output = r.exit, toWant(r.ds), r.human
	}
	switch c.Command {
	case "check":
		of(driver.Check(context.Background(), opt, []string{"."}))
	case "build":
		bin := filepath.Join(t.TempDir(), "main")
		of(driver.Build(context.Background(), opt, "Main.kelp", bin))
		if c.Serve != nil && g.Exit == 0 {
			serveAndProbe(t, bin, c.Serve)
		}
	case "run":
		bin := filepath.Join(t.TempDir(), "main")
		if of(driver.Build(context.Background(), opt, "Main.kelp", bin)); g.Exit == 0 {
			r := execute(t, proj, bin, c)
			g.Exit, g.Stdout, g.Stderr = r.exit, &r.stdout, &r.stderr
			g.Diagnostics, output = toWant(parseHumanFull(r.stderr)), r.stdout+"\n"+r.stderr
		} else {
			none := ""
			g.Stdout, g.Stderr = &none, &output
		}
	case "test":
		flags := flag.NewFlagSet("run-tests", flag.ContinueOnError)
		flags.DurationVar(&opt.Timeout, "timeout", driver.DefaultTimeout, "")
		flags.Func("seed", "", func(v string) error {
			n, err := strconv.ParseInt(v, 10, 64)
			opt.Seed = &n
			return err
		})
		if err := flags.Parse(c.Flags); err != nil {
			t.Fatal(err)
		}
		if opt.Timeout == 0 {
			opt.Timeout = -1
		}
		results, ds, err := driver.Test(context.Background(), opt, []string{"."})
		of(ds, err)
		var human bytes.Buffer
		driver.WriteTestResults(&human, results)
		output += human.String()
		for _, r := range results {
			at, status := 0, "PASS"
			if r.Status != "pass" {
				at, status = r.Span.Start.Line, "FAIL"
				g.Exit = max(g.Exit, 1)
			}
			g.Tests = append(g.Tests, wantTest{r.Module, r.Test, r.Pure, r.Status, at, r.Message})
			if l := fmt.Sprintf("%s %s.%s", status, r.Module, r.Test); !strings.Contains(human.String(), l) {
				t.Errorf("human test output lacks %q:\n%s", l, human.String())
			}
		}
	case "doc":
		module := c.Args[len(c.Args)-1]
		var human, lines bytes.Buffer
		if c.Args[0] == "--trusted" {
			uses, ds, err := driver.Trusted(context.Background(), opt, module)
			of(ds, err)
			driver.WriteTrusted(&human, uses, false)
			driver.WriteTrusted(&lines, uses, true)
		} else {
			items, ds, err := driver.Doc(context.Background(), opt, module)
			of(ds, err)
			driver.WriteDoc(&human, items, false)
			driver.WriteDoc(&lines, items, true)
		}
		text := human.String()
		g.Stdout = &text
		if lines.Len() > 0 {
			g.JSON = strings.Split(strings.TrimSpace(lines.String()), "\n")
		}
	case "bench":
		made := t.TempDir()
		if r := moduleStepWith(lib, "bench", "--source", sourcesOf(t, proj), "--project", proj, "--main", "Main", "--out", made); r.exit != 0 {
			t.Fatal(r.stderr)
		}
		js := moduleStep(append([]string{"run-bench", "--tests", made, "--json"}, c.Flags...)...)
		human := moduleStep(append([]string{"run-bench", "--tests", made}, c.Flags...)...)
		g.Exit, g.Diagnostics, output = js.exit, toWant(parseHumanFull(js.stderr)), js.stdout+js.stderr+human.stdout
		for _, l := range strings.Split(strings.TrimSpace(js.stdout), "\n") {
			var r driver.BenchResult
			if err := json.Unmarshal([]byte(l), &r); err != nil {
				t.Fatalf("bad line %q: %v", l, err)
			}
			if r.Status == "pass" && (r.Runs <= 0 || r.NsPerRun <= 0) {
				t.Errorf("%s.%s measured nothing: %s", r.Module, r.Bench, l)
			}
			g.Benches = append(g.Benches, wantBench{r.Module, r.Bench, r.Status, r.AllocsPerRun, r.Message})
			if !strings.Contains(human.stdout, r.Module+"."+r.Bench) {
				t.Errorf("human bench output lacks %s.%s:\n%s", r.Module, r.Bench, human.stdout)
			}
		}
		if human.exit != js.exit {
			t.Errorf("exit status %d with --json, %d without", js.exit, human.exit)
		}
	default:
		t.Fatalf("unknown command %q", c.Command)
	}
	if modules != nil && c.Command == "check" && !*update && !slices.Equal(opt.Stats.Checked, modules) {
		t.Errorf("checked modules: got %v, want %v", opt.Stats.Checked, modules)
	}
	if *update {
		if !matches(w, &g) {
			if g.Stdout != nil {
				w.Stdout = g.Stdout
			}
			if w.Stderr != nil {
				w.Stderr = g.Stderr
			}
			w.Exit, w.Diagnostics, w.Tests, w.Benches, w.JSON = g.Exit, g.Diagnostics, g.Tests, g.Benches, g.JSON
			return true
		}
		return false
	}
	if !matches(w, &g) {
		gj, _ := json.MarshalIndent(g, "", "  ")
		wj, _ := json.MarshalIndent(w, "", "  ")
		t.Errorf("%s:\ngot  %s\nwant %s\noutput:\n%s", c.Command, gj, wj, output)
	}
	return false
}

func matches(w, g *want) bool {
	if w.Exit != g.Exit || len(w.Diagnostics) != len(g.Diagnostics) || len(w.Tests) != len(g.Tests) {
		return false
	}
	if w.Stdout != nil && (g.Stdout == nil || *w.Stdout != *g.Stdout) {
		return false
	}
	if w.StderrRegexp != "" && (g.Stderr == nil || !regexp.MustCompile(w.StderrRegexp).MatchString(*g.Stderr)) {
		return false
	}
	if w.Stderr != nil && (g.Stderr == nil || *w.Stderr != *g.Stderr) {
		return false
	}
	if !slices.Equal(w.JSON, g.JSON) {
		return false
	}
	if len(w.Benches) != len(g.Benches) {
		return false
	}
	for i, r := range w.Benches {
		x := g.Benches[i]
		if r.Module != x.Module || r.Bench != x.Bench || r.Status != x.Status || r.Allocs >= 0 && r.Allocs != x.Allocs ||
			!strings.Contains(x.Message, r.Message) {
			return false
		}
	}
	for i, d := range w.Diagnostics {
		x := g.Diagnostics[i]
		if d.Code != x.Code || d.File != x.File || d.Line != x.Line || d.Col != x.Col || !strings.Contains(x.Message, d.Message) {
			return false
		}
	}
	for i, r := range w.Tests {
		x := g.Tests[i]
		if r.Module != x.Module || r.Test != x.Test || r.Pure != x.Pure || r.Status != x.Status ||
			r.Line != 0 && r.Line != x.Line || !strings.Contains(x.Message, r.Message) {
			return false
		}
	}
	return true
}

func toWant(ds []diag.Diagnostic) []wantDiag {
	ws := []wantDiag{}
	for _, d := range ds {
		ws = append(ws, wantDiag{string(d.Code), d.Span.File, d.Span.Start.Line, d.Span.Start.Col, d.Message})
	}
	return ws
}

var humanHead = regexp.MustCompile(`^(?:(\S+?)(?::(\d+):(\d+))?: )?(error|warning|note)\[(E\d{4})\]: (.*)$`)

// parseHuman reads the first line of every diagnostic of the human format
// (the line SPEC.md fixes) back into the fields compared by the harness.
func parseHuman(s string) []wantDiag {
	return toWant(parseHumanFull(s))
}

func parseHumanFull(s string) []diag.Diagnostic {
	var ds []diag.Diagnostic
	for _, l := range strings.Split(s, "\n") {
		m := humanHead.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		ln, _ := strconv.Atoi(m[2])
		col, _ := strconv.Atoi(m[3])
		ds = append(ds, diag.Diagnostic{Code: diag.Code(m[5]), Message: m[6],
			Span: diag.Span{File: m[1], Start: diag.Pos{Line: ln, Col: col}}})
	}
	return ds
}

// execute runs the program of a case with the input, the environment and the
// arguments that the case states, which may stand after "--".
func execute(t *testing.T, proj, bin string, c *testCase) result {
	t.Helper()
	var args []string
	if len(c.Args) > 0 {
		args = c.Args[1:]
	}
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}
	cmd := exec.Command(bin, args...)
	cmd.Dir = proj
	cmd.Env = os.Environ()
	for name, value := range c.Env {
		cmd.Env = append(cmd.Env, name+"="+value)
	}
	if c.Stdin != nil {
		cmd.Stdin = strings.NewReader(*c.Stdin)
	}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	var exit *exec.ExitError
	if err := cmd.Run(); err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	return result{cmd.ProcessState.ExitCode(), out.String(), errb.String()}
}

func serveAndProbe(t *testing.T, bin string, s *serve) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
	l.Close()
	cmd := exec.Command(bin)
	cmd.Env = append(os.Environ(), "PORT="+port)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cmd.Process.Kill()
		cmd.Wait()
	}()
	var resp *http.Response
	for i := 0; i < 100; i++ {
		resp, err = http.Get("http://127.0.0.1:" + port + s.Path)
		if err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("the server did not answer: %v\n%s", err, out.String())
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != s.Status {
		t.Errorf("status %d, want %d", resp.StatusCode, s.Status)
	}
	if !regexp.MustCompile(s.BodyRegexp).Match(body) {
		t.Errorf("body %q does not match %q", body, s.BodyRegexp)
	}
	for h, re := range s.Headers {
		if v := resp.Header.Get(h); !regexp.MustCompile(re).MatchString(v) {
			t.Errorf("header %s = %q does not match %q", h, v, re)
		}
	}
}

func copyTree(t *testing.T, from, to string, keep func(rel string) bool) {
	t.Helper()
	err := filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, p)
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return nil // what nix build left there
		}
		if keep != nil && !keep(rel) || d.IsDir() && rel == "_kelp" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(to, rel), 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(to, rel), data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
