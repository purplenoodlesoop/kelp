package emit

import (
	"cmp"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"kelp/internal/core"
	"kelp/internal/goimport"
	"kelp/internal/opt"
	"kelp/internal/types"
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
// KELP_BENCH_BUILD says how the emitted form is made: "optimized", as programs
// are, "release" or "checked". KELP_BENCH selects some of the benchmarks, as -bench does, and
// KELP_BENCH_ROUNDS is how often each runs, and KELP_BENCH_LOG how many megabytes
// ChatLog reads. KELP_BENCH_HASKELL is the program of
// bench/haskell, which then takes its turn too; `nix run .#bench` builds it.
func TestEmittedBenchmarks(t *testing.T) {
	if !*emitBench {
		t.Skip("pass -emitbench to run the benchmarks")
	}
	bin, run := buildBench(t, cmp.Or(os.Getenv("KELP_BENCH_BUILD"), optimizedBuild))
	run(bin, "-test.run", ".")
	pattern, rounds := cmp.Or(os.Getenv("KELP_BENCH"), "."), 10
	if n, err := strconv.Atoi(os.Getenv("KELP_BENCH_ROUNDS")); err == nil {
		rounds = n
	}
	// The forms take turns, so that other work on the machine hits all of them.
	for range rounds {
		out := run(bin, "-test.run", "^$", "-test.bench", pattern, "-test.benchmem", "-test.benchtime", "100ms")
		if haskell := os.Getenv("KELP_BENCH_HASKELL"); haskell != "" {
			var names []string
			if pattern != "." {
				names = strings.Split(pattern, "|")
			}
			out += run(haskell, names...)
		}
		for _, l := range strings.Split(out, "\n") {
			if strings.HasPrefix(l, "Benchmark") {
				t.Log(l)
			}
		}
	}
}

// TestBenchmarkAllocations runs the benchmark programs, compares their results
// with those of the Go forms, and their allocations with
// testdata/bench/allocations.txt. More than there is a failure, and so are far
// fewer: then the file is out of date, which -update cures. Unlike times,
// allocations do not depend on what else the machine does.
func TestBenchmarkAllocations(t *testing.T) {
	if _, err := os.Stat(filepath.Join("..", "..", "bench", "go.mod")); err != nil {
		t.Skip("the Go forms in bench/ are not here")
	}
	for _, build := range []string{optimizedBuild, releaseBuild} {
		t.Run(build, func(t *testing.T) { benchmarkAllocations(t, build) })
	}
}

func benchmarkAllocations(t *testing.T, build string) {
	bin, run := buildBench(t, build)
	run(bin, "-test.run", ".")
	out := run(bin, "-test.run", "^$", "-test.bench", ".", "-test.benchmem", "-test.benchtime", "10x")
	line := regexp.MustCompile(`(?m)^Benchmark(\S+?)/emitted(\S*?)(?:-\d+)?\s.*?(\d+) allocs/op$`)
	file := filepath.Join("testdata", "bench", "allocations.txt")
	want := map[string]int{}
	if data, err := os.ReadFile(file); err == nil {
		for _, l := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			name, n, _ := strings.Cut(l, " ")
			want[name], _ = strconv.Atoi(strings.TrimSpace(n))
		}
	}
	var now strings.Builder
	seen := 0
	for _, m := range line.FindAllStringSubmatch(out, -1) {
		name := m[1] + m[2]
		n, _ := strconv.Atoi(m[3])
		fmt.Fprintf(&now, "%s %d\n", name, n)
		seen++
		w, ok := want[name]
		if slack := 1 + w/100; !*update && (!ok || n > w+slack || n < w-slack) {
			t.Errorf("%s: %d allocations, want %d", name, n, w)
		}
	}
	if *update && build == optimizedBuild {
		if err := os.WriteFile(file, []byte(now.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	} else if !*update && seen != len(want) {
		t.Errorf("%d benchmarks, want %d\n%s", seen, len(want), out)
	}
}

// The builds that the benchmark programs are measured as: with every module
// optimized, as a release build, and as they are checked.
const (
	optimizedBuild = "optimized"
	releaseBuild   = "release"
	checkedBuild   = "checked"
)

// buildBench compiles the benchmark programs with their harness and returns the
// test binary and a function that runs programs next to it.
func buildBench(t *testing.T, build string) (bin string, run func(name string, args ...string) string) {
	goTool(t)
	mods, dir := compileBench(t)
	src, err := os.ReadFile(filepath.Join("testdata", "bench", "harness.go.txt"))
	if err != nil {
		t.Fatal(err)
	}
	switch build {
	case optimizedBuild:
		mods = oneBuild(t, mods)
	case releaseBuild:
		src, mods = releaseBench(t, src, mods)
	case checkedBuild:
	default:
		t.Fatalf("no build %q", build)
	}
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
	write("harness/harness_test.go", src)
	run = func(name string, args ...string) string {
		cmd := exec.Command(name, args...)
		cmd.Dir = filepath.Join(dir, "harness")
		cmd.Env = goEnv()
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s\n%s", name, args, err, out, dump(dir))
		}
		return string(out)
	}
	bin = filepath.Join(dir, "harness.test")
	run(goTool(t), "test", "-c", "-o", bin, ".")
	return bin, run
}

var (
	benchImport = regexp.MustCompile("\tL(\\w+) \"" + genPath + "/(.*)\"\n")
	benchName   = regexp.MustCompile(`\bL(\w+)\.([VA])_(\w+)`)
)

// releaseBench optimizes the benchmark programs as one and makes the harness
// use the names of its package.
func releaseBench(t *testing.T, src []byte, mods []*core.Module) ([]byte, []*core.Module) {
	cfg := opt.Config{Large: LargeTypes(mods), Verify: true}
	modules, seen := map[string]string{}, map[types.QName]bool{}
	for _, p := range benchImport.FindAllStringSubmatch(string(src), -1) {
		modules[p[1]] = strings.ReplaceAll(p[2], "/", ".")
	}
	out := benchName.ReplaceAllStringFunc(string(src), func(s string) string {
		p := benchName.FindStringSubmatch(s)
		q := types.QName{Module: modules[p[1]], Name: p[3]}
		if p[2] == "A" {
			return "LProgram." + core.DataIdent(q.String())
		}
		if !seen[q] {
			seen[q] = true
			cfg.Roots = append(cfg.Roots, q)
		}
		return "LProgram." + core.ValueIdent(q.String())
	})
	out = benchImport.ReplaceAllString(out, "")
	out = strings.Replace(out, "import (\n", "import (\n\tLProgram \""+genPath+"/Program\"\n", 1)
	m, err := opt.Program(mods, cfg)
	if err != nil {
		t.Fatal(err)
	}
	return []byte(out), []*core.Module{m}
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
	imp := goimport.New(goimport.Config{Dir: dir, Env: goEnv()})
	return compileKelpWith(t, files, imp), dir
}
