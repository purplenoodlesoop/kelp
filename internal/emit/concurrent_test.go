package emit

// Concurrency: the programs of testdata/concurrent, whose tests must pass in
// development and in release builds, and under Go's race detector as well.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"kelp/internal/core"
	"kelp/internal/goimport"
)

var (
	raceOnce sync.Once
	raceWhy  string
)

// raceEnv returns the environment for a build with the race detector, which
// needs a C compiler on some platforms. Where there is none the test is
// skipped, unless KELP_REQUIRE_RACE is set, as it is in the flake's checks.
func raceEnv(t testing.TB) []string {
	t.Helper()
	env := append(goEnv(), "CGO_ENABLED=1")
	raceOnce.Do(func() {
		dir, err := os.MkdirTemp("", "kelp-race-")
		if err != nil {
			raceWhy = err.Error()
			return
		}
		defer os.RemoveAll(dir)
		os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.org/r\n\ngo 1.23\n"), 0o644)
		os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644)
		cmd := exec.Command(goTool(t), "run", "-race", ".")
		cmd.Dir, cmd.Env = dir, env
		if out, err := cmd.CombinedOutput(); err != nil {
			raceWhy = err.Error() + ": " + string(out)
		}
	})
	if raceWhy != "" {
		if os.Getenv("KELP_REQUIRE_RACE") != "" {
			t.Fatalf("the race detector does not work here: %s", raceWhy)
		}
		t.Skipf("the race detector does not work here: %s", raceWhy)
	}
	return env
}

var helpOnce = sync.OnceValues(func() (goimport.Importer, error) {
	dir, err := os.MkdirTemp("", "kelp-emit-help-")
	if err != nil {
		return nil, err
	}
	src, err := os.ReadFile(filepath.Join("testdata", "concurrent", "help", "help.go.txt"))
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(dir, "help"), 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.org/t\n\ngo 1.23\n"), 0o644); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "help", "help.go"), src, 0o644); err != nil {
		return nil, err
	}
	return goimport.New(goimport.Config{Dir: dir, Env: goEnv()}), nil
})

// concurrentProject emits the files, which may import example.org/t/help.
func concurrentProject(t *testing.T, files map[string]string) (dir string, mods []*core.Module) {
	t.Helper()
	return concurrentBuild(t, files, false)
}

// concurrentBuild is concurrentProject for a development or a release build,
// of which the modules are then the one that the optimizer made.
func concurrentBuild(t *testing.T, files map[string]string, release bool) (dir string, mods []*core.Module) {
	t.Helper()
	goTool(t)
	imp, err := helpOnce()
	if err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile(filepath.Join("testdata", "concurrent", "help", "help.go.txt"))
	if err != nil {
		t.Fatal(err)
	}
	mods = compileKelpWith(t, files, imp)
	if release {
		mods = optimize(t, mods, "")
	}
	return project(t, mods, map[string]string{"help/help.go": string(src)}), mods
}

// buildWith builds a package of the project, with the race detector or not.
func buildWith(t *testing.T, dir, pkg string, race bool) string {
	t.Helper()
	bin := filepath.Join(dir, "prog-"+strconv.FormatBool(race))
	args, env := []string{"build", "-o", bin}, goEnv()
	if race {
		args, env = append(args, "-race"), raceEnv(t)
	}
	cmd := exec.Command(goTool(t), append(args, "./"+pkg)...)
	cmd.Dir, cmd.Env = dir, env
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s\n%s", err, out, dump(dir))
	}
	return bin
}

// bothBuilds runs f with an ordinary build and with one for the race
// detector.
func bothBuilds(t *testing.T, dir, pkg string, f func(t *testing.T, bin string)) {
	for _, race := range []bool{false, true} {
		name := "plain"
		if race {
			name = "race"
		}
		t.Run(name, func(t *testing.T) {
			f(t, buildWith(t, dir, pkg, race))
		})
	}
}

func TestConcurrent(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("testdata", "concurrent", "*.kelp"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no programs: %v", err)
	}
	for _, file := range files {
		for _, release := range []bool{false, true} {
			name := strings.TrimSuffix(filepath.Base(file), ".kelp")
			if release {
				name += "/release"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				testConcurrent(t, file, release)
			})
		}
	}
}

func testConcurrent(t *testing.T, file string, release bool) {
	src, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	dir, mods := concurrentBuild(t, map[string]string{"Main": string(src)}, release)
	var tested []*core.Module
	for _, m := range mods {
		if len(m.Tests) > 0 {
			tested = append(tested, m)
		}
	}
	main, err := TestMain(tested, opts())
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, testFile), main.Content)
	bothBuilds(t, dir, testPkg, func(t *testing.T, bin string) {
		r := run(t, bin)
		res := testResults(t, r)
		if len(res) != len(tested[0].Tests) {
			t.Errorf("%d results for %d tests", len(res), len(tested[0].Tests))
		}
		for _, x := range res {
			if x.Status != "pass" {
				t.Errorf("%s: %s (line %d)", x.Test, x.Message, x.Span.Start.Line)
			}
		}
		if strings.Contains(r.stderr, "DATA RACE") {
			t.Errorf("%s", r.stderr)
		}
		if t.Failed() && r.stderr != "" {
			t.Logf("%.6000s", r.stderr)
		}
	})
}

func writeFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}
