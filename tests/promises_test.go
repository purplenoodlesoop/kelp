package tests

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestEveryPromiseIsHeld: each wrapper that promises with Go.pure that some Go
// code is pure is used by the tests that run with KELP_CHECK_PROMISES, which run
// that code twice and compare (rt/promise.go).
func TestEveryPromiseIsHeld(t *testing.T) {
	tests := ""
	for _, pattern := range []string{"wrappers/*.kelp", "corpus/programs/crypto/*.kelp"} {
		files, err := filepath.Glob(pattern)
		if err != nil || len(files) == 0 {
			t.Fatalf("no %s: %v", pattern, err)
		}
		for _, file := range files {
			src, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			tests += string(src)
		}
	}
	files, err := filepath.Glob("../lib/Lib/*.kelp")
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, file := range files {
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(src), "Go.pure(") {
			continue
		}
		found++
		if module := "Lib." + strings.TrimSuffix(filepath.Base(file), ".kelp"); !strings.Contains(tests, "import "+module) {
			t.Errorf("%s uses Go.pure, and no test in tests/wrappers or tests/corpus/programs/crypto uses it", module)
		}
	}
	if found < 10 {
		t.Errorf("only %d wrappers with Go.pure were found", found)
	}
}
