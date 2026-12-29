package emit

// The same programs through the optimizer (internal/opt), which must behave as they
// do when their code is written as it was checked.

import (
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"kelp/internal/core"
	"kelp/internal/opt"
)

// optimize makes every module faster by itself, with what those below it publish.
func optimize(t testing.TB, mods []*core.Module) []*core.Module {
	t.Helper()
	return optimizeWith(t, mods, func(user, m int) bool { return true })
}

// optimizeWith gives each module what those of the modules below it publish that
// takes says: a build by modules gives only what is mentioned.
func optimizeWith(t testing.TB, mods []*core.Module, takes func(user, m int) bool) []*core.Module {
	t.Helper()
	core.KnowAllFields(mods)
	cfg := opt.Config{Large: LargeTypes(mods), Verify: true}
	pub := make([]*core.Module, len(mods))
	for i, m := range mods {
		data, err := opt.Encode(opt.Publish(m))
		if err == nil {
			pub[i], err = opt.Decode(data)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	core.KnowAllFields(append(slices.Clone(pub), mods...))
	out := make([]*core.Module, len(mods))
	for i, m := range mods {
		var below []*core.Module
		for j, p := range pub[:i] {
			if takes(i, j) {
				below = append(below, p)
			}
		}
		var err error
		if out[i], err = opt.Module(m, below, cfg); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

// runKelpTestsBoth runs the tests as they were checked and with every module
// optimized, which must agree.
func runKelpTestsBoth(t *testing.T, mods []*core.Module) ([]corpusResult, string) {
	t.Helper()
	plainly, stderr := runKelpTests(t, mods)
	if len(plainly) == 0 {
		t.Fatalf("no results\n%s", stderr)
	}
	optimized, errs := runKelpTests(t, optimize(t, mods))
	if len(optimized) != len(plainly) {
		t.Fatalf("%d results with every module optimized, %d as they were checked\n%s", len(optimized), len(plainly), errs)
	}
	for i, r := range optimized {
		if r != plainly[i] {
			t.Errorf("with every module optimized %+v\nas they were checked %+v", r, plainly[i])
		}
	}
	return plainly, stderr
}

func TestOptimizedCorpus(t *testing.T) {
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
	mods := optimize(t, compileKelp(t, map[string]string{"Main": `import Std.Array
import Std.Task

effect Counter {
  Int next()
}

(Int, Int) _shared[Async]() {
  runState(0, () -> match Foldable.sum(Task.all([1, 2], 2, (_) -> Counter.next())) {
    Counter.next() -> State.modify((n) -> (n, n + 1))
  })
}

(Int, Int) _alone() {
  runState(1, () -> Foldable.fold([1, 2, 3], 0, (sum, x) -> State.modify((n) -> (sum + n, n * x))))
}

both[Test, Async]() {
  (_, two) = _shared()
  Test.assertEqual((2, (4, 6)), (two, _alone()))
}
`}))
	out, err := Module(mods[len(mods)-1], opts())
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

// TestDumpOptimized prints the optimized Go of a Kelp file or folder, for development:
//
//	KELP_DUMP=path/Main.kelp go test ./internal/emit -run TestDumpOptimized -v
func TestDumpOptimized(t *testing.T) {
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
	o := opts()
	o.NoLineDirectives = true
	for _, m := range optimize(t, mods) {
		if files[m.Name] == "" {
			continue
		}
		out, err := Module(m, o)
		if err != nil {
			t.Fatal(err)
		}
		t.Log("\n" + string(out[0].Content))
	}
}
