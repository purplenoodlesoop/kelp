package emit

// The random programs of internal/randprog in both kinds of build.
//
// go test ./internal/emit -run TestRandomPrograms (KELP_FUZZ_PROGRAMS and
// KELP_FUZZ_SEED widen or move the search).

import (
	"fmt"
	"maps"
	"math/rand"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"kelp/internal/randprog"
)

func TestRandomPrograms(t *testing.T) {
	goTool(t)
	programs, seed := 6, int64(1)
	if s := os.Getenv("KELP_FUZZ_PROGRAMS"); s != "" {
		programs, _ = strconv.Atoi(s)
	}
	if s := os.Getenv("KELP_FUZZ_SEED"); s != "" {
		seed, _ = strconv.ParseInt(s, 10, 64)
	}
	for i := 0; i < programs; i++ {
		s := seed + int64(i)
		t.Run(fmt.Sprintf("seed%d", s), func(t *testing.T) {
			t.Parallel()
			src := randprog.Tests(s, 25)
			mods := compileKelp(t, map[string]string{"Main": src})
			res, stderr := runKelpTestsBoth(t, mods)
			if len(res) != 25 {
				t.Fatalf("got %d results\n%s\n%s", len(res), stderr, src)
			}
			for _, r := range res {
				if r.Status != "pass" {
					t.Errorf("%s: %s\nprogram:\n%s", r.Test, r.Message, src)
					return
				}
			}
		})
	}
}

// TestRandomModules is TestRandomPrograms for programs of several modules, where
// one module handles what the functions of another require.
func TestRandomModules(t *testing.T) {
	goTool(t)
	programs, seed := 6, int64(1)
	if s := os.Getenv("KELP_FUZZ_PROGRAMS"); s != "" {
		programs, _ = strconv.Atoi(s)
	}
	if s := os.Getenv("KELP_FUZZ_SEED"); s != "" {
		seed, _ = strconv.ParseInt(s, 10, 64)
	}
	for i := range programs {
		s := seed + int64(i)
		t.Run(fmt.Sprintf("seed%d", s), func(t *testing.T) {
			t.Parallel()
			files := randprog.Modules(s, 12)
			var program strings.Builder
			for _, name := range slices.Sorted(maps.Keys(files)) {
				program.WriteString("// " + name + ".kelp\n" + files[name])
			}
			mods := compileKelp(t, files)
			res, stderr := runKelpTestsBoth(t, mods)
			if len(res) < 12 {
				t.Fatalf("got %d results\n%s\n%s", len(res), stderr, program.String())
			}
			// Whatever a module takes from others, it does the same.
			r := rand.New(rand.NewSource(s))
			some, stderr := runKelpTests(t, oneBuildWith(t, mods, func(user, m int) bool { return r.Intn(2) == 0 }))
			if !slices.Equal(some, res) {
				t.Errorf("with code of some modules: %+v, with that of all: %+v\n%s\n%s", some, res, stderr, program.String())
			}
			for _, r := range res {
				if r.Status != "pass" {
					t.Errorf("%s: %s\nprogram:\n%s", r.Test, r.Message, program.String())
					return
				}
			}
		})
	}
}

// TestPrintRandomProgram prints one generated program, for inspection:
// KELP_FUZZ_PRINT=seed go test ./internal/emit -run TestPrintRandomProgram -v
func TestPrintRandomProgram(t *testing.T) {
	s := os.Getenv("KELP_FUZZ_PRINT")
	if s == "" {
		t.Skip("set KELP_FUZZ_PRINT to a seed")
	}
	seed, _ := strconv.ParseInt(s, 10, 64)
	t.Log("\n" + randprog.Tests(seed, 6))
}
