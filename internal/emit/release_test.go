package emit

// Release builds: the same programs through the optimizer (internal/opt),
// which must behave as in development builds.

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"kelp/internal/core"
	"kelp/internal/opt"
)

// optimize makes the whole program of the tests in mods.
func optimize(t testing.TB, mods []*core.Module, entry string) []*core.Module {
	t.Helper()
	cfg := opt.Config{Entry: entry, Large: LargeTypes(mods), Verify: true}
	if entry == "" {
		for _, m := range mods {
			if len(m.Tests) > 0 {
				cfg.Tests = append(cfg.Tests, m.Name)
			}
		}
	}
	m, err := opt.Program(mods, cfg)
	if err != nil {
		t.Fatal(err)
	}
	return []*core.Module{m}
}

// runKelpTestsBoth runs the tests as a development and as a release build,
// which must agree.
func runKelpTestsBoth(t *testing.T, mods []*core.Module) ([]corpusResult, string) {
	t.Helper()
	dev, stderr := runKelpTests(t, mods)
	if len(dev) == 0 {
		t.Fatalf("no results\n%s", stderr)
	}
	res, relerr := runKelpTests(t, optimize(t, mods, ""))
	if len(res) != len(dev) {
		t.Fatalf("%d results in a release build, %d in a development build\n%s", len(res), len(dev), relerr)
	}
	for i, r := range res {
		if r != dev[i] {
			t.Errorf("a release build gives %+v\na development build %+v", r, dev[i])
		}
	}
	return dev, stderr
}

func TestReleaseCorpus(t *testing.T) {
	goTool(t)
	progs := corpusPrograms(t)
	var names []string
	for n := range progs {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			runKelpTestsBoth(t, compileKelp(t, progs[name]))
		})
	}
}

// TestStateInCells: a State that other goroutines reach is the runtime's, and
// another one of the same type in the program is still a plain variable.
func TestStateInCells(t *testing.T) {
	m := optimize(t, compileKelp(t, map[string]string{"Main": `import Std.Array
import Std.Task

effect Counter {
  Int next()
}

(Int, Int) shared[Async]() {
  runState(0, () -> match Foldable.sum(Task.all([1, 2], 2, (_) -> Counter.next())) {
    Counter.next() -> State.modify((n) -> (n, n + 1))
  })
}

(Int, Int) alone() {
  runState(1, () -> Foldable.fold([1, 2, 3], 0, (sum, x) -> State.modify((n) -> (sum + n, n * x))))
}

both[Test, Async]() {
  (_, two) = shared()
  Test.assertEqual((2, (4, 6)), (two, alone()))
}
`}), "")[0]
	out, err := Module(m, opts())
	if err != nil {
		t.Fatal(err)
	}
	src := string(out[0].Content)
	if n := strings.Count(src, "rt.N_Std_Prelude_runState["); n != 1 {
		t.Errorf("%d States of the runtime, want 1", n)
	}
	if n := strings.Count(src, "rt.N_Std_Prelude__cellNew["); n != 1 {
		t.Errorf("%d States in cells, want 1", n)
	}
	if t.Failed() {
		t.Log(src)
	}
}

// TestDumpRelease prints the optimized Go of a Kelp file or folder, for development:
//
//	KELP_DUMP=path/Main.kelp go test ./internal/emit -run TestDumpRelease -v
func TestDumpRelease(t *testing.T) {
	path := os.Getenv("KELP_DUMP")
	if path == "" {
		t.Skip("set KELP_DUMP to a Kelp file")
	}
	files := map[string]string{}
	srcs, _ := filepath.Glob(filepath.Join(path, "*.kelp"))
	if len(srcs) == 0 {
		srcs = []string{path}
	}
	for _, p := range srcs {
		src, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		name := "Main"
		if len(srcs) > 1 {
			name = strings.TrimSuffix(filepath.Base(p), ".kelp")
		}
		files[name] = string(src)
	}
	mods := compileKelp(t, files)
	entry := "Main"
	for _, m := range mods {
		if len(m.Tests) > 0 {
			entry = ""
		}
	}
	o := opts()
	o.NoLineDirectives = true
	out, err := Module(optimize(t, mods, entry)[0], o)
	if err != nil {
		t.Fatal(err)
	}
	t.Log("\n" + string(out[0].Content))
}
