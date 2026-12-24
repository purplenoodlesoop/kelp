package driver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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
	for _, c := range []struct {
		args string
		want command
	}{
		{"fmt", command{name: "fmt", paths: []string{"."}}},
		{"fmt A.kelp --check --json Dir", command{name: "fmt", paths: []string{"A.kelp", "Dir"}, check: true, opt: Options{JSON: true}}},
		{"--json -C sub fmt -- --check", command{name: "fmt", paths: []string{"--check"}, opt: Options{JSON: true, Dir: "/p/sub"}}},
		{"highlight -C sub A.kelp", command{name: "highlight", paths: []string{"A.kelp"}, opt: Options{Dir: "/p/sub"}}},
		{"--help", command{name: "help"}},
		{"version", command{name: "version"}},
	} {
		got, err := parseArgs(strings.Fields(c.args), Options{Dir: "/p"})
		if err != nil {
			t.Errorf("%s: %v", c.args, err)
			continue
		}
		if c.want.opt.Dir == "" {
			c.want.opt.Dir = "/p"
		}
		if !reflect.DeepEqual(*got, c.want) {
			t.Errorf("%s: got %+v, want %+v", c.args, *got, c.want)
		}
	}
	for _, bad := range []string{"", "frobnicate", "fmt --bogus", "highlight", "highlight A.kelp B.kelp", "-C"} {
		if _, err := parseArgs(strings.Fields(bad), Options{}); err == nil {
			t.Errorf("%q: no usage error", bad)
		}
	}
}

func TestMainExitCodesAndFormats(t *testing.T) {
	fx := newFixture(t, nil)
	run := func(args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		code := mainWith(context.Background(), args, &Options{Dir: fx.dir, fe: fx.fe, stdFS: fakeStd, Stdout: &out, Stderr: &errb})
		return code, out.String(), errb.String()
	}

	made, sources := t.TempDir(), filepath.Join(t.TempDir(), "sources")
	const text = "sig main\n\nerror\n"
	writeFile(t, sources, fmt.Sprintf("9 %d\nMain.kelp%s", len(text), text))
	code, out, errs := run("compile-module", "check", "--source", sources, "--project", fx.dir, "--out", made)
	if code != 1 || out != "" || !strings.HasPrefix(errs, "Main.kelp:3:1: error[E0300]: fake type error\n3 | error\n") {
		t.Fatalf("human: code %d, stdout %q, stderr %q", code, out, errs)
	}
	lines, err := os.ReadFile(filepath.Join(made, errorsFile))
	if err != nil {
		t.Fatal(err)
	}
	// Exactly one JSON object per line, nothing else.
	for _, l := range strings.Split(strings.TrimSpace(string(lines)), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("not JSON: %q", l)
		}
	}
	ds, _ := diag.ReadJSON(bytes.NewReader(lines))
	if len(ds) != 1 || ds[0].Span.File != "Main.kelp" || ds[0].Span.Start.Line != 3 {
		t.Fatalf("got %v", ds)
	}

	if code, _, errs = run("bogus"); code != 2 || !strings.Contains(errs, "unknown command") {
		t.Fatalf("usage: %d %q", code, errs)
	}
	if code, out, _ = run("version"); code != 0 || !strings.HasPrefix(out, "kelp "+Version) {
		t.Fatalf("version: %d %q", code, out)
	}
	if code, out, _ = run("help"); code != 0 || out != usage {
		t.Fatalf("help: %d %q", code, out)
	}
	// A command that is gone says in one line what does its work now.
	for _, name := range []string{"check", "build", "run", "test", "bench", "emit", "doc"} {
		code, out, errs := run("-C", fx.dir, name, "--release", "Main.kelp")
		if code != 2 || out != "" || strings.Count(errs, "\n") != 1 || !strings.HasPrefix(errs, "kelp "+name+" is gone: \"nix ") {
			t.Errorf("%s: %d %q %q", name, code, out, errs)
		}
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
	WriteTestResults(&b, out)
	want := "PASS M.a (pure)\nFAIL M.b\n    M.kelp:3:3\n    assert x == y\n      left: 1\n      right: 2\n1 passed, 1 failed\n"
	if b.String() != want {
		t.Fatalf("got\n%s\nwant\n%s", b.String(), want)
	}
}

func TestGoBuildErrorsInGeneratedCode(t *testing.T) {
	root := t.TempDir()
	gen := filepath.Join(root, "_kelp", "gen", "Main")
	os.MkdirAll(gen, 0o755)
	os.WriteFile(filepath.Join(gen, "module.go"), []byte("package LMain\n\n//line ../../../Main.kelp:7:3\nfunc V_f() {\n\tx := 1\n}\n"), 0o644)
	known := map[string]bool{"Main.kelp": true}

	code := generatedCode{rel: "_kelp/gen/", dir: root}
	ds, bug := goBuildDiags("# example.org/p/_kelp/gen/Main\n../../../Main.kelp:8:2: declared and not used: x\n", code, known)
	if !bug || len(ds) != 1 || ds[0].Code != CodeGoBuild || ds[0].Span.File != "Main.kelp" || ds[0].Span.Start.Line != 8 {
		t.Fatalf("got %v", ds)
	}
	if len(ds[0].Related) != 1 || ds[0].Related[0].Span.File != "_kelp/gen/Main/module.go" || ds[0].Related[0].Span.Start.Line != 5 {
		t.Errorf("generated location: %+v", ds[0].Related)
	}
	ds, _ = goBuildDiags("_kelp/gen/Main/module.go:5:2: declared and not used: x\n", code, known)
	if len(ds) != 1 || ds[0].Span.File != "Main.kelp" || ds[0].Span.Start.Line != 8 || ds[0].Related[0].Span.Start.Line != 5 {
		t.Fatalf("through //line: %+v", ds)
	}
	ds, bug = goBuildDiags("_kelp/gen/_main/main.go:3:2: no required module provides package github.com/google/uuid\n", code, known)
	if !bug || ds[0].Span.File != "_kelp/gen/_main/main.go" {
		t.Fatalf("generated file without //line: %+v", ds)
	}
	ds, bug = goBuildDiags("go: errors parsing go.mod:\ngo.mod:3: unknown directive: frob\n", code, known)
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
		goos  string
		wrong bool
	}{{"linux", false}, {"windows", true}, {"linux", false}, {"windows", true}} {
		t.Setenv("GOOS", c.goos)
		t.Setenv("GOARCH", "arm64")
		ds, err := Check(context.Background(), &Options{Dir: proj}, []string{"."})
		if err != nil || diag.HasErrors(ds) != c.wrong {
			t.Fatalf("GOOS=%s: want errors: %v, got %v, %v", c.goos, c.wrong, ds, err)
		} else if c.wrong && !strings.Contains(fmt.Sprint(ds), "no exported member Name") {
			t.Fatalf("GOOS=%s: %v", c.goos, ds)
		}
	}
}
