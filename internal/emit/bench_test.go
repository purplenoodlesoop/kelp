package emit

import (
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"kelp/internal/core"
	"kelp/internal/goimport"
)

var emitBench = flag.Bool("emitbench", false, "compile the benchmark programs and run their Go benchmarks (slow)")

// benchGoMod is the go.mod of the benchmark project: the measurement
// prototype in bench/ supplies the hand-written development forms and the
// idiomatic Go versions.
func benchGoMod(t testing.TB) string {
	abs, err := filepath.Abs(filepath.Join("..", "..", "bench"))
	if err != nil {
		t.Fatal(err)
	}
	return "module example.org/t\n\ngo 1.23\n\nrequire kelpbench v0.0.0\n\nreplace kelpbench => " + abs + "\n"
}

// TestEmittedBenchmarks compiles the seven benchmark programs of
// testdata/bench through the checker and the emitter and runs Go
// benchmarks comparing them with the hand-written development forms and
// the idiomatic Go of bench/:
//
//	go test ./internal/emit -run TestEmittedBenchmarks -emitbench -v
//
// KELP_BENCH selects some of them, as -bench does.
func TestEmittedBenchmarks(t *testing.T) {
	if !*emitBench {
		t.Skip("pass -emitbench to run the benchmarks")
	}
	goTool(t)
	mods, dir := compileBench(t)
	write := func(rel string, data []byte) {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	o := opts()
	for _, f := range Runtime() {
		write("_kelp/gen/"+f.Path, f.Content)
	}
	for _, m := range mods {
		files, err := Module(m, o)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			write("_kelp/gen/"+f.Path, f.Content)
		}
	}
	src, err := os.ReadFile(filepath.Join("testdata", "bench", "harness.go.txt"))
	if err != nil {
		t.Fatal(err)
	}
	write("harness/harness_test.go", src)
	pattern := os.Getenv("KELP_BENCH")
	if pattern == "" {
		pattern = "."
	}
	args := []string{"test", "-run", "^$", "-bench", pattern, "-benchmem", "-count", "5", "-timeout", "30m", "./harness"}
	if os.Getenv("KELP_BENCH_QUICK") != "" {
		args = []string{"test", "-run", ".", "-bench", ".", "-benchtime", "1x", "./harness"}
	}
	cmd := exec.Command(goTool(t), args...)
	cmd.Dir = dir
	cmd.Env = goEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go test -bench: %v\n%s\n%s", err, out, dump(dir))
	}
	for _, l := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(l, "Benchmark") || strings.HasPrefix(l, "cpu:") || strings.HasPrefix(l, "goos") {
			t.Log(l)
		}
	}
}

// compileBench checks the benchmark programs with an importer rooted in a
// project that can see bench/, and returns their core and the project.
func compileBench(t *testing.T) (mods []*core.Module, dir string) {
	dir = t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(benchGoMod(t)), 0o644); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	ents, err := os.ReadDir(filepath.Join("testdata", "bench"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), ".kelp") {
			data, _ := os.ReadFile(filepath.Join("testdata", "bench", e.Name()))
			files[strings.TrimSuffix(e.Name(), ".kelp")] = string(data)
		}
	}
	imp := goimport.New(goimport.Config{Dir: dir, Env: goEnv(), CacheDir: "off"})
	return compileKelpWith(t, files, imp), dir
}
