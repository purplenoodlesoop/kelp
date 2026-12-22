// Package tests holds the end-to-end tests: each directory under tests/
// with a case.json is one case, run as its own subtest through the real
// command line (driver.Main) in a temporary copy of the case's project.
//
// case.json:
//
//	{
//	  "project": "examples/hello",     // optional: sources from this directory
//	                                   // (relative to the repository root)
//	                                   // instead of the case directory
//	  "command": "check" | "build" | "run" | "test" | "bench" | "doc" | "deps",
//	  "args": ["Main.kelp"],             // default: Main.kelp for build/run, "." otherwise
//	  "flags": ["--filter", "add"],    // optional, flags of the command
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
//	    "json": [...],                 // doc, deps: the --json lines that are
//	                                   // not diagnostics, exactly
//	    "files": {"go.mod": "..."},    // files of the project after the command
//	    "diagnostics": [...]           // code, file, line, col and a message substring
//	  },
//	  "steps": [                       // optional: edits, each followed by a re-run
//	    {"files": "steps/1", "checked": ["Lib"], "want": {...}}
//	  ]
//	}
//
// Diagnostics are compared in both output formats: the command runs once
// with --json and once with the human format, and both must match "want".
// Cases that run a program or tests do so a second time as a release build,
// with the same expectations.
//
// "go test ./tests/... -update" rewrites every "want" from the actual
// output (review the diff: the expectations are the specification).
//
// A case that reaches a part of the compiler that is not implemented yet
// (an internal-error diagnostic "not implemented: <package>.<function>") is
// skipped with "blocked on <package>: not implemented"; any other
// mismatch fails.
package tests

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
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
	Cached  bool   `json:"cached,omitempty"`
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
	// Files holds the expected contents of files after the command.
	Files map[string]string `json:"files,omitempty"`
}

type serve struct {
	Path       string            `json:"path"`
	Status     int               `json:"status"`
	BodyRegexp string            `json:"bodyRegexp"`
	Headers    map[string]string `json:"headers,omitempty"` // header -> regexp
}

type step struct {
	Files string `json:"files,omitempty"`
	// Flags replaces the case's flags for this step.
	Flags   []string `json:"flags,omitempty"`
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
	changed := run(t, proj, lib, &c, c.Flags, c.Checked, &c.Want)
	if c.Command == "run" || c.Command == "test" || c.Command == "build" {
		// A release build behaves the same.
		t.Run("release", func(t *testing.T) {
			if !*update {
				run(t, proj, lib, &c, append(slices.Clone(c.Flags), "--release"), nil, &c.Want)
			}
		})
	}
	for i := range c.Steps {
		s := &c.Steps[i]
		if s.Files != "" {
			copyTree(t, filepath.Join(dir, filepath.FromSlash(s.Files)), proj, nil)
		}
		flags := s.Flags
		if flags == nil {
			flags = c.Flags
		}
		changed = run(t, proj, lib, &c, flags, s.Checked, &s.Want) || changed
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
	pass := func(args ...string) []string {
		t.Helper()
		r := line(nil, dir, append([]string{"fmt", "--json"}, args...)...)
		if why := blockedOn(r.stdout, r.stderr); why != "" {
			t.Skipf("blocked on %s", why)
		}
		var files []string
		for _, l := range strings.Split(strings.TrimSpace(r.stdout), "\n") {
			if l == "" {
				continue
			}
			var m map[string]any
			if err := json.Unmarshal([]byte(l), &m); err != nil {
				t.Fatalf("fmt --json printed %q", l)
			}
			if f, ok := m["file"].(string); ok && m["code"] == nil {
				files = append(files, f)
			} else if m["code"] == "E0009" {
				t.Errorf("formatter bug: %s", l)
			}
		}
		return files
	}
	if canonical {
		if files := pass("--check", "."); len(files) > 0 {
			t.Errorf("not in canonical layout (run kelp fmt): %v", files)
		}
	}
	pass(".")
	if files := pass("--check", "."); len(files) > 0 {
		t.Errorf("formatting is not idempotent on %v", files)
	}
}

// result is the output of one command.
type result struct {
	exit           int
	stdout, stderr string
}

func line(lib fs.FS, dir string, args ...string) result {
	var out, errb bytes.Buffer
	args = append([]string{"-C", dir}, args...)
	var code int
	if lib != nil {
		code = driver.MainLib(lib, args, &out, &errb)
	} else {
		code = driver.Main(args, &out, &errb)
	}
	return result{code, out.String(), errb.String()}
}

var notImplemented = regexp.MustCompile(`not implemented: ([a-z]+)\.(\w+)`)

// blockedOn returns the package an unimplemented function belongs to, if
// the compiler hit one.
func blockedOn(outputs ...string) string {
	for _, o := range outputs {
		if m := notImplemented.FindStringSubmatch(o); m != nil {
			return m[1] + ": not implemented (" + m[1] + "." + m[2] + ")"
		}
	}
	return ""
}

// skipBlocked skips a case that hit an unimplemented function, but first
// fails it if it already produced a diagnostic the case does not expect:
// being blocked never hides a wrong diagnostic.
func skipBlocked(t *testing.T, why string, w, g *want) {
	t.Helper()
	for _, d := range g.Diagnostics {
		if d.Code == "E0009" && notImplemented.MatchString(d.Message) {
			continue
		}
		ok := false
		for _, x := range w.Diagnostics {
			ok = ok || d.Code == x.Code && d.File == x.File && d.Line == x.Line && d.Col == x.Col && strings.Contains(d.Message, x.Message)
		}
		if !ok {
			t.Errorf("unexpected diagnostic before reaching unimplemented code: %+v", d)
		}
	}
	t.Skipf("blocked on %s", why)
}

// run executes one command of a case and compares it with w; with
// -update it rewrites w and reports whether it changed.
func run(t *testing.T, proj string, lib fs.FS, c *testCase, extra, checked []string, w *want) bool {
	t.Helper()
	command, args := c.Command, c.Args
	if len(args) == 0 && command != "deps" {
		args = []string{"."}
		if command == "run" || command == "build" {
			args = []string{"Main.kelp"}
		}
	}
	timed := checked != nil
	flags := append([]string{command}, extra...)
	if timed {
		flags = append(flags, "--timings")
	}
	var g want
	var outputs []string
	switch command {
	case "check", "build", "test":
		js := line(lib, proj, append(append(slices.Clone(flags), "--json"), args...)...)
		human := line(lib, proj, append(slices.Clone(flags), args...)...)
		outputs = append(outputs, js.stdout, js.stderr, human.stderr, human.stdout)
		ds, results := splitJSON(t, js.stdout)
		g.Exit = js.exit
		g.Diagnostics = toWant(ds)
		if why := blockedOn(outputs...); why != "" {
			skipBlocked(t, why, w, &g)
		}
		hd := parseHuman(human.stderr)
		if !*update && !slices.Equal(hd, g.Diagnostics) {
			t.Errorf("human and JSON diagnostics differ:\nhuman: %v\njson:  %v\n%s", hd, g.Diagnostics, human.stderr)
		}
		if human.exit != js.exit {
			t.Errorf("exit status %d with --json, %d without", js.exit, human.exit)
		}
		if command == "test" {
			for _, r := range results {
				at := 0
				if r.Status != "pass" {
					at = r.Span.Start.Line
				}
				g.Tests = append(g.Tests, wantTest{r.Module, r.Test, r.Pure, r.Status, at, r.Message, r.Cached})
			}
			for _, r := range results {
				status := "PASS"
				if r.Status != "pass" {
					status = "FAIL"
				}
				l := fmt.Sprintf("%s %s.%s", status, r.Module, r.Test)
				// A result the first run already had from the cache, the
				// second has too.
				if r.Cached {
					l += " (pure, cached)"
				}
				if !strings.Contains(human.stdout, l) {
					t.Errorf("human test output lacks %q:\n%s", l, human.stdout)
				}
			}
		}
		if timed {
			if got := checkedModules(js.stderr); !slices.Equal(got, checked) && !*update {
				t.Errorf("checked modules: got %v, want %v\n%s", got, checked, js.stderr)
			}
		}
		if command == "build" && c.Serve != nil && g.Exit == 0 {
			serveAndProbe(t, proj, c.Serve)
		}
	case "run":
		var r result
		if c.Stdin == nil && c.Env == nil {
			r = line(lib, proj, append(flags, args...)...)
		} else {
			r = buildAndExec(t, proj, lib, c, args)
		}
		outputs = append(outputs, r.stdout, r.stderr)
		g.Exit = r.exit
		g.Stdout, g.Stderr = &r.stdout, &r.stderr
		g.Diagnostics = toWant(parseHumanFull(r.stderr))
		if why := blockedOn(outputs...); why != "" {
			skipBlocked(t, why, w, &g)
		}
	case "doc", "deps":
		// deps edits the project, so the --json run works on a copy.
		other := proj
		if command == "deps" {
			other = t.TempDir()
			copyTree(t, proj, other, nil)
		}
		js := line(lib, other, append(append(slices.Clone(flags), "--json"), args...)...)
		human := line(lib, proj, append(slices.Clone(flags), args...)...)
		outputs = append(outputs, js.stdout, js.stderr, human.stdout, human.stderr)
		var ds []diag.Diagnostic
		for _, l := range strings.Split(strings.TrimSpace(js.stdout), "\n") {
			if l == "" {
				continue
			}
			var probe map[string]any
			if err := json.Unmarshal([]byte(l), &probe); err != nil {
				t.Errorf("--json printed a line that is not a JSON object: %q", l)
			}
			if probe["code"] != nil {
				var d diag.Diagnostic
				if err := json.Unmarshal([]byte(l), &d); err != nil {
					t.Errorf("bad diagnostic %q: %v", l, err)
				}
				ds = append(ds, d)
				continue
			}
			g.JSON = append(g.JSON, l)
		}
		g.Exit = js.exit
		g.Diagnostics = toWant(ds)
		g.Stdout = &human.stdout
		if hd := parseHuman(human.stderr); !*update && !slices.Equal(hd, g.Diagnostics) {
			t.Errorf("human and JSON diagnostics differ:\nhuman: %v\njson:  %v\n%s", hd, g.Diagnostics, human.stderr)
		}
		if human.exit != js.exit {
			t.Errorf("exit status %d with --json, %d without", js.exit, human.exit)
		}
	case "bench":
		js := line(lib, proj, append(append(slices.Clone(flags), "--json"), args...)...)
		human := line(lib, proj, append(slices.Clone(flags), args...)...)
		outputs = append(outputs, js.stdout, js.stderr, human.stdout, human.stderr)
		var ds []diag.Diagnostic
		for _, l := range strings.Split(strings.TrimSpace(js.stdout), "\n") {
			if l == "" {
				continue
			}
			var r driver.BenchResult
			var d diag.Diagnostic
			err := json.Unmarshal([]byte(l), &r)
			if err == nil && r.Bench != "" {
				if r.Status == "pass" && (r.Runs <= 0 || r.NsPerRun <= 0) {
					t.Errorf("%s.%s measured nothing: %s", r.Module, r.Bench, l)
				}
				g.Benches = append(g.Benches, wantBench{r.Module, r.Bench, r.Status, r.AllocsPerRun, r.Message})
				if !strings.Contains(human.stdout, r.Module+"."+r.Bench) {
					t.Errorf("human bench output lacks %s.%s:\n%s", r.Module, r.Bench, human.stdout)
				}
				continue
			}
			if err := json.Unmarshal([]byte(l), &d); err != nil {
				t.Errorf("bad line %q: %v", l, err)
			}
			ds = append(ds, d)
		}
		g.Exit = js.exit
		g.Diagnostics = toWant(ds)
		if human.exit != js.exit {
			t.Errorf("exit status %d with --json, %d without", js.exit, human.exit)
		}
	default:
		t.Fatalf("unknown command %q", command)
	}
	for name := range w.Files {
		data, err := os.ReadFile(filepath.Join(proj, filepath.FromSlash(name)))
		if err != nil {
			t.Errorf("after %s: %v", command, err)
		}
		if g.Files == nil {
			g.Files = map[string]string{}
		}
		g.Files[name] = string(data)
	}
	if *update {
		if !matches(w, &g) {
			if g.Stdout != nil {
				w.Stdout = g.Stdout
			}
			if w.Stderr != nil {
				w.Stderr = g.Stderr
			}
			w.Exit, w.Diagnostics, w.Tests, w.Benches, w.JSON, w.Files = g.Exit, g.Diagnostics, g.Tests, g.Benches, g.JSON, g.Files
			return true
		}
		return false
	}
	if !matches(w, &g) {
		gj, _ := json.MarshalIndent(g, "", "  ")
		wj, _ := json.MarshalIndent(w, "", "  ")
		t.Errorf("%s %v:\ngot  %s\nwant %s\noutput:\n%s", command, args, gj, wj, strings.Join(outputs, "\n"))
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
	if !slices.Equal(w.JSON, g.JSON) || !maps.Equal(w.Files, g.Files) {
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
			r.Line != 0 && r.Line != x.Line || r.Cached != x.Cached || !strings.Contains(x.Message, r.Message) {
			return false
		}
	}
	return true
}

// splitJSON separates diagnostics from test results in --json output and
// checks that every line is one JSON object.
func splitJSON(t *testing.T, out string) ([]diag.Diagnostic, []driver.TestResult) {
	t.Helper()
	var ds []diag.Diagnostic
	var rs []driver.TestResult
	sc := bufio.NewScanner(strings.NewReader(out))
	sc.Buffer(nil, 1<<24)
	for sc.Scan() {
		l := sc.Bytes()
		var probe map[string]json.RawMessage
		if err := json.Unmarshal(l, &probe); err != nil {
			t.Errorf("--json printed a line that is not a JSON object: %q", l)
			continue
		}
		if _, ok := probe["test"]; ok {
			var r driver.TestResult
			if err := json.Unmarshal(l, &r); err != nil {
				t.Errorf("bad test result %q: %v", l, err)
			}
			rs = append(rs, r)
			continue
		}
		var d diag.Diagnostic
		if err := json.Unmarshal(l, &d); err != nil {
			t.Errorf("bad diagnostic %q: %v", l, err)
		}
		ds = append(ds, d)
	}
	return ds, rs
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

func checkedModules(timings string) []string {
	for _, l := range strings.Split(timings, "\n") {
		if rest, ok := strings.CutPrefix(l, "checked:"); ok {
			return strings.Fields(rest)
		}
	}
	return nil
}

// buildAndExec is "run" for a case that states the program's input or
// environment, which driver.Main takes from the test process: it builds the
// program and starts the binary. args are those of "run": the main file, then
// the program's after "--".
func buildAndExec(t *testing.T, proj string, lib fs.FS, c *testCase, args []string) result {
	t.Helper()
	var programArgs []string
	if i := slices.Index(args, "--"); i >= 0 {
		args, programArgs = args[:i], args[i+1:]
	}
	if r := line(lib, proj, append([]string{"build"}, args...)...); r.exit != 0 {
		return r
	}
	cmd := exec.Command(filepath.Join(proj, "main"), programArgs...)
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

func serveAndProbe(t *testing.T, proj string, s *serve) {
	t.Helper()
	bin := filepath.Join(proj, "main")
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
