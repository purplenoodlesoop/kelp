package emit

import (
	"cmp"
	"flag"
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
// The emitted form is a release build, or with KELP_BENCH_DEV=1 a development
// build. KELP_BENCH selects some of the benchmarks, as -bench does, and
// KELP_BENCH_ROUNDS is how often each runs. KELP_BENCH_HASKELL is the program of
// bench/haskell, which then takes its turn too; `nix run .#bench` builds it.
func TestEmittedBenchmarks(t *testing.T) {
	if !*emitBench {
		t.Skip("pass -emitbench to run the benchmarks")
	}
	goTool(t)
	mods, dir := compileBench(t)
	src, err := os.ReadFile(filepath.Join("testdata", "bench", "harness.go.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("KELP_BENCH_DEV") == "" {
		src, mods = releaseBench(t, src, mods)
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
	run := func(name string, args ...string) string {
		cmd := exec.Command(name, args...)
		cmd.Dir = filepath.Join(dir, "harness")
		cmd.Env = goEnv()
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s\n%s", name, args, err, out, dump(dir))
		}
		return string(out)
	}
	bin := filepath.Join(dir, "harness.test")
	run(goTool(t), "test", "-c", "-o", bin, ".")
	run(bin, "-test.run", ".")
	if os.Getenv("KELP_BENCH_QUICK") != "" {
		run(bin, "-test.run", "^$", "-test.bench", ".", "-test.benchtime", "1x")
		return
	}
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

var (
	benchImport = regexp.MustCompile("\tL(\\w+) \"" + genPath + "/(.*)\"\n")
	benchName   = regexp.MustCompile(`\bL(\w+)\.([VA])_(\w+)`)
)

// releaseBench optimizes the benchmark programs as one and makes the harness
// use the names of its package.
func releaseBench(t *testing.T, src []byte, mods []*core.Module) ([]byte, []*core.Module) {
	cfg := opt.Config{Verify: true}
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
