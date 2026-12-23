package driver

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"kelp/internal/diag"
)

func TestParseArgs(t *testing.T) {
	type want struct {
		name, output string
		paths, args  []string
		json, timing bool
	}
	cases := []struct {
		args []string
		want want
	}{
		{[]string{"check"}, want{name: "check", paths: []string{"."}}},
		{[]string{"check", "A.kelp", "--json", "Dir"}, want{name: "check", paths: []string{"A.kelp", "Dir"}, json: true}},
		{[]string{"test", "-json", "--timings"}, want{name: "test", paths: []string{"."}, json: true, timing: true}},
		{[]string{"build", "Main.kelp", "-o", "bin/app"}, want{name: "build", paths: []string{"Main.kelp"}, output: "bin/app"}},
		{[]string{"run", "--timings", "Main.kelp", "-v", "x"}, want{name: "run", paths: []string{"Main.kelp"}, args: []string{"-v", "x"}, timing: true}},
		{[]string{"run", "Main.kelp", "--", "--json"}, want{name: "run", paths: []string{"Main.kelp"}, args: []string{"--json"}}},
		{[]string{"emit", "--out", "_kelp", "Main.kelp"}, want{name: "emit", paths: []string{"Main.kelp"}}},
		{[]string{"--help"}, want{name: "help"}},
		{[]string{"version"}, want{name: "version"}},
	}
	for _, c := range cases {
		got, err := parseArgs(c.args, Options{Dir: "/p"})
		if err != nil {
			t.Errorf("%v: %v", c.args, err)
			continue
		}
		g := want{name: got.name, output: got.output, paths: got.paths, args: got.runArgs, json: got.opt.JSON, timing: got.opt.Timings}
		if !reflect.DeepEqual(g, c.want) {
			t.Errorf("%v: got %+v, want %+v", c.args, g, c.want)
		}
	}
	for _, bad := range [][]string{{}, {"frobnicate"}, {"build"}, {"build", "A.kelp", "B.kelp"}, {"run"}, {"check", "--bogus"}, {"build", "-o"}} {
		if _, err := parseArgs(bad, Options{}); err == nil {
			t.Errorf("%v: no usage error", bad)
		}
	}
	if c, err := parseArgs([]string{"--timings", "--json", "--no-cache", "check"}, Options{}); err != nil || !c.opt.Timings || !c.opt.JSON || !c.opt.NoCache {
		t.Errorf("flags before the command: %+v, %v", c, err)
	}
	c, _ := parseArgs([]string{"-C", "sub", "emit", "--out", "o", "M.kelp"}, Options{Dir: "/p"})
	if c.opt.Dir != filepath.Join("/p", "sub") || c.opt.Out != filepath.Join("/p", "sub", "o") {
		t.Errorf("-C/--out: %q %q", c.opt.Dir, c.opt.Out)
	}
}

func TestMainExitCodesAndFormats(t *testing.T) {
	fx := newFixture(t, map[string]string{
		"Main.kelp": "sig main\n\nerror\n",
		"Ok.kelp":   "sig ok\n",
	})
	run := func(args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		code := mainWith(context.Background(), append([]string{"-C", fx.dir}, args...),
			&Options{fe: fx.fe, stdFS: fakeStd, exeFP: fx.fp, Stdout: &out, Stderr: &errb})
		return code, out.String(), errb.String()
	}

	code, out, errs := run("check", "--json", ".")
	if code != 1 || errs != "" {
		t.Fatalf("json: code %d, stderr %q", code, errs)
	}
	// Exactly one JSON object per line on stdout, nothing else.
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("not JSON: %q", l)
		}
	}
	ds, _ := diag.ReadJSON(strings.NewReader(out))
	if len(ds) != 1 || ds[0].Span.File != "Main.kelp" || ds[0].Span.Start.Line != 3 {
		t.Fatalf("got %v", ds)
	}

	code, out, errs = run("check", "Main.kelp")
	if code != 1 || out != "" || !strings.HasPrefix(errs, "Main.kelp:3:1: error[E0300]: fake type error\n3 | error\n") {
		t.Fatalf("human: code %d, stdout %q, stderr %q", code, out, errs)
	}

	code, _, errs = run("check", "--timings", "Ok.kelp")
	if code != 0 || !strings.Contains(errs, "  parse ") || !strings.Contains(errs, "\nchecked: ") {
		t.Fatalf("timings: code %d, %q", code, errs)
	}
	if code, _, errs = run("bogus"); code != 2 || !strings.Contains(errs, "unknown command") {
		t.Fatalf("usage: %d %q", code, errs)
	}
	if code, out, _ = run("version"); code != 0 || !strings.HasPrefix(out, "kelp "+Version) {
		t.Fatalf("version: %d %q", code, out)
	}
}

func TestTestResultFormats(t *testing.T) {
	// The results file of a test binary; the last line was cut by a crash.
	lines := parseResultLines([]byte(`{"start":true,"module":"M","test":"a"}
{"module":"M","test":"a","pure":true,"status":"pass","span":{"file":"M.kelp","start":{"offset":0,"line":1,"col":1},"end":{"offset":0,"line":1,"col":1}}}
{"start":true,"module":"M","test":"b"}
{"module":"M","test":"b","pure":false,"status":"fail","message":"assert x == y\n  left: 1\n  right: 2","span":{"file":"M.kelp","start":{"offset":0,"line":3,"col":3},"end":{"offset":0,"line":3,"col":9}}}
{"start":true,"modu`))
	var out []TestResult
	for _, l := range lines {
		if !l.Start {
			out = append(out, l.TestResult)
		}
	}
	if len(lines) != 4 || len(out) != 2 {
		t.Fatalf("got %v", lines)
	}
	var b bytes.Buffer
	writeTestResults(&b, out)
	want := "PASS M.a (pure)\nFAIL M.b\n    M.kelp:3:3\n    assert x == y\n      left: 1\n      right: 2\n1 passed, 1 failed\n"
	if b.String() != want {
		t.Fatalf("got\n%s\nwant\n%s", b.String(), want)
	}
	var j bytes.Buffer
	writeResults(&Options{JSON: true, Stdout: &j}, out[:1])
	if !strings.HasPrefix(j.String(), `{"module":"M","test":"a","pure":true,"status":"pass","span":`) {
		t.Fatalf("json result: %s", j.String())
	}
}

func TestGoBuildErrorsInGeneratedCode(t *testing.T) {
	root := t.TempDir()
	p := &project{root: root, out: filepath.Join(root, "_kelp"), outRel: "_kelp"}
	gen := filepath.Join(p.out, "gen", "Main")
	os.MkdirAll(gen, 0o755)
	os.WriteFile(filepath.Join(gen, "module.go"), []byte("package LMain\n\n//line ../../../Main.kelp:7:3\nfunc V_f() {\n\tx := 1\n}\n"), 0o644)
	known := map[string]bool{"Main.kelp": true}

	ds, bug := goBuildDiags("# example.org/p/_kelp/gen/Main\n../../../Main.kelp:8:2: declared and not used: x\n", filepath.Join(p.out, "gen"), "_kelp/gen/", known)
	if !bug || len(ds) != 1 || ds[0].Code != CodeGoBuild || ds[0].Span.File != "Main.kelp" || ds[0].Span.Start.Line != 8 {
		t.Fatalf("got %v", ds)
	}
	if len(ds[0].Related) != 1 || ds[0].Related[0].Span.File != "_kelp/gen/Main/module.go" || ds[0].Related[0].Span.Start.Line != 5 {
		t.Errorf("generated location: %+v", ds[0].Related)
	}
	ds, _ = goBuildDiags("_kelp/gen/Main/module.go:5:2: declared and not used: x\n", filepath.Join(p.out, "gen"), "_kelp/gen/", known)
	if len(ds) != 1 || ds[0].Span.File != "Main.kelp" || ds[0].Span.Start.Line != 8 || ds[0].Related[0].Span.Start.Line != 5 {
		t.Fatalf("through //line: %+v", ds)
	}
	ds, bug = goBuildDiags("_kelp/gen/_main/main.go:3:2: no required module provides package github.com/google/uuid\n", filepath.Join(p.out, "gen"), "_kelp/gen/", known)
	if !bug || ds[0].Span.File != "_kelp/gen/_main/main.go" {
		t.Fatalf("generated file without //line: %+v", ds)
	}
	ds, bug = goBuildDiags("go: errors parsing go.mod:\ngo.mod:3: unknown directive: frob\n", filepath.Join(p.out, "gen"), "_kelp/gen/", known)
	if bug || len(ds) != 1 || ds[0].Code != CodeGoCommand {
		t.Fatalf("environment error: %v", ds)
	}
}

func TestCleanGoEnv(t *testing.T) {
	env := cleanGoEnv([]string{"PATH=/bin", "GOFLAGS=-mod=mod", "GOOS=plan9", "CGO_ENABLED=1", "SECRET=x", "GOCACHE=/c"})
	for _, kv := range []string{"PATH=/bin", "GOCACHE=/c", "GOFLAGS=", "GOENV=off", "CGO_ENABLED=0", "GOWORK=off", "GOTOOLCHAIN=local", "GOOS=plan9"} {
		if !slices.Contains(env, kv) {
			t.Errorf("missing %s in %v", kv, env)
		}
	}
	for _, kv := range env {
		if strings.HasPrefix(kv, "SECRET=") || kv == "CGO_ENABLED=1" || kv == "GOFLAGS=-mod=mod" {
			t.Errorf("leaked %s", kv)
		}
	}
}

func TestMayUseC(t *testing.T) {
	other := "GOOS=plan9"
	for _, c := range []struct {
		env  []string
		want bool
	}{
		{nil, true}, {[]string{"CGO_ENABLED=0"}, false}, {[]string{"GOOS=" + runtime.GOOS}, true},
		{[]string{other}, false}, {[]string{other, "CC=9c"}, true}, {[]string{other, "CGO_ENABLED=1"}, true},
		{[]string{other, "CC=9c", "CGO_ENABLED=0"}, false},
	} {
		if got := mayUseC(c.env); got != c.want {
			t.Errorf("%v: %v, want %v", c.env, got, c.want)
		}
	}
}

// TestTarget: Go packages are those of the platform that GOOS and GOARCH name,
// also when the caches hold what another platform has.
func TestTarget(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	t.Setenv("KELP_IMPORT_CACHE", t.TempDir())
	proj := t.TempDir()
	writeFile(t, filepath.Join(proj, "go.mod"), "module example.org/p\n\ngo 1.23\n")
	writeFile(t, filepath.Join(proj, "native", "native_linux.go"), "package native\n\nfunc Name() string { return \"linux\" }\n")
	writeFile(t, filepath.Join(proj, "native", "native_windows.go"), "package native\n\nfunc Handle() int { return 1 }\n")
	writeFile(t, filepath.Join(proj, "Linux.kelp"), "import go \"example.org/p/native\" as Native\nimport go \"syscall\" as Syscall\n\nString name() {\n  Native.Name()\n}\n\nInt events() {\n  Syscall.EPOLLIN\n}\n")
	for _, c := range []struct {
		goos string
		exit int
	}{{"linux", 0}, {"windows", 1}, {"linux", 0}, {"windows", 1}} {
		t.Setenv("GOOS", c.goos)
		t.Setenv("GOARCH", "arm64")
		var out, errb bytes.Buffer
		if code := Main([]string{"-C", proj, "check"}, &out, &errb); code != c.exit {
			t.Fatalf("GOOS=%s: exit %d, want %d\n%s%s", c.goos, code, c.exit, out.String(), errb.String())
		} else if code != 0 && !strings.Contains(out.String()+errb.String(), "no exported member Name") {
			t.Fatalf("GOOS=%s:\n%s%s", c.goos, out.String(), errb.String())
		}
	}
}

func TestStaleFiles(t *testing.T) {
	gen := t.TempDir()
	for _, f := range []string{"rt/old.go", "rt/rt.go", "_main/main.go", "_test/main.go", "A/module.go", "A/old.go", "B/module.go", "Gone/module.go", "junk/x.go"} {
		os.MkdirAll(filepath.Join(gen, filepath.Dir(f)), 0o755)
		os.WriteFile(filepath.Join(gen, f), nil, 0o644)
	}
	keep := map[string]bool{"rt/rt.go": true, "_main/main.go": true, "A/module.go": true}
	got := staleFiles(gen, keep, func(m string) bool { return m == "A" }, func(m string) bool { return m != "Gone" })
	want := []string{"A/old.go", "Gone/module.go", "junk/x.go", "rt/old.go"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	removeFiles(gen, got)
	if _, err := os.Stat(filepath.Join(gen, "Gone")); !os.IsNotExist(err) {
		t.Error("empty directory kept")
	}
}

func TestModuleKeyDependsOnEveryInput(t *testing.T) {
	m := &module{source: &source{module: "M", file: "M.kelp"}}
	g := &module{source: &source{module: "M", file: "M.kelp"}, goPaths: []string{"fmt"}, seesGo: true}
	base := moduleKey("c", m, "s", [][2]string{{"A", "1"}}, "go")
	variants := []string{
		moduleKey("c2", m, "s", [][2]string{{"A", "1"}}, "go"),
		moduleKey("c", m, "s2", [][2]string{{"A", "1"}}, "go"),
		moduleKey("c", m, "s", [][2]string{{"A", "2"}}, "go"),
		moduleKey("c", m, "s", [][2]string{{"A", "1"}, {"B", "1"}}, "go"),
		moduleKey("c", m, "s", nil, "go"),
		moduleKey("c", &module{source: &source{module: "M", file: "M.kelp", std: true}}, "s", [][2]string{{"A", "1"}}, "go"),
		moduleKey("c", g, "s", [][2]string{{"A", "1"}}, "go"),
	}
	seen := map[string]bool{base: true}
	for i, v := range variants {
		if seen[v] {
			t.Errorf("variant %d collides", i)
		}
		seen[v] = true
	}
	if moduleKey("c", m, "s", [][2]string{{"A", "1"}}, "other go") != base {
		t.Error("the Go environment must not affect modules without Go imports")
	}
	if moduleKey("c", g, "s", nil, "go") == moduleKey("c", g, "s", nil, "go2") {
		t.Error("the Go environment must affect modules with Go imports")
	}
}
