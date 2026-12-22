package emit

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"kelp/internal/core"
)

const genPath = "example.org/t/_kelp/gen"

// The entry and test packages go to gen/_main and gen/_test, as the driver
// writes them: on a case-insensitive file system gen/main is gen/Main.
const (
	entryPkg  = "_kelp/gen/_main"
	entryFile = entryPkg + "/main.go"
	testPkg   = "_kelp/gen/_test"
	testFile  = testPkg + "/main.go"
)

func opts() Options { return Options{GenImportPath: genPath, ProjectFromGen: "../.."} }

var (
	goOnce sync.Once
	goPath string
	goWhy  string
)

// goTool returns the go command, or skips the test when emitted programs
// cannot be built here.
func goTool(t testing.TB) string {
	t.Helper()
	goOnce.Do(func() {
		p, err := exec.LookPath("go")
		if err != nil {
			goWhy = "the go command is not on PATH, so emitted programs cannot be built (run inside `nix develop`)"
			return
		}
		cmd := exec.Command(p, "version")
		cmd.Env = goEnv()
		if out, err := cmd.CombinedOutput(); err != nil {
			goWhy = "the go command cannot run here: " + err.Error() + ": " + string(out)
			return
		}
		goPath = p
	})
	if goPath == "" {
		t.Skip(goWhy)
	}
	return goPath
}

func goEnv() []string {
	env := append(os.Environ(), "GOFLAGS=-mod=mod", "GOPROXY=off", "GOTOOLCHAIN=local", "GOWORK=off", "CGO_ENABLED=0")
	if os.Getenv("GOCACHE") == "" {
		if home, err := os.UserHomeDir(); err != nil || home == "" || !writable(home) {
			env = append(env, "GOCACHE="+filepath.Join(os.TempDir(), "kelp-emit-test-gocache"))
		}
	}
	return env
}

func writable(dir string) bool {
	f, err := os.CreateTemp(dir, ".kelp-probe-*")
	if err != nil {
		return false
	}
	name := f.Name()
	f.Close()
	os.Remove(name)
	return true
}

// project writes a Go module holding the runtime, the emitted modules and
// the given extra files (paths relative to the project root), and returns
// its directory.
func project(t testing.TB, mods []*core.Module, extra map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	write := func(rel string, data []byte) {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", []byte("module example.org/t\n\ngo 1.23\n"))
	for _, f := range Runtime() {
		write("_kelp/gen/"+f.Path, f.Content)
	}
	for _, m := range mods {
		files, err := Module(m, opts())
		if err != nil {
			t.Fatalf("emit: %v", err)
		}
		for _, f := range files {
			write("_kelp/gen/"+f.Path, f.Content)
		}
	}
	for rel, src := range extra {
		write(rel, []byte(src))
	}
	return dir
}

// build builds the main package at pkg (relative to the project) and
// returns the binary.
func build(t testing.TB, dir, pkg string) string {
	t.Helper()
	bin := filepath.Join(dir, "prog")
	cmd := exec.Command(goTool(t), "build", "-o", bin, "./"+pkg)
	cmd.Dir = dir
	cmd.Env = goEnv()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build ./%s: %v\n%s\n%s", pkg, err, out, dump(dir))
	}
	return bin
}

// dump returns the emitted sources of a project, for failure messages.
func dump(dir string) string {
	var b strings.Builder
	filepath.WalkDir(filepath.Join(dir, "_kelp", "gen"), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.Contains(p, string(filepath.Separator)+"rt"+string(filepath.Separator)) {
			return nil
		}
		data, _ := os.ReadFile(p)
		rel, _ := filepath.Rel(dir, p)
		b.WriteString("==== " + rel + "\n" + numbered(data))
		return nil
	})
	return b.String()
}

type result struct {
	stdout, stderr string
	code           int
}

// run runs an emitted program. One that does not end is made to print its
// goroutines and killed, well before go test gives up and leaves it behind.
func run(t testing.TB, bin string, args ...string) result {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGQUIT) }
	cmd.WaitDelay = 5 * time.Second
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	r := result{stdout: out.String(), stderr: errb.String()}
	if ctx.Err() != nil {
		t.Fatalf("%s did not end\nstdout %.2000s\nstderr %.8000s", bin, r.stdout, r.stderr)
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		r.code = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("running %s: %v", bin, err)
	}
	return r
}

// runMain emits the modules with a hand-written Go main package and runs
// it.
func runMain(t testing.TB, mods []*core.Module, mainSrc string) result {
	t.Helper()
	goTool(t)
	dir := project(t, mods, map[string]string{entryFile: mainSrc})
	return run(t, build(t, dir, entryPkg))
}
