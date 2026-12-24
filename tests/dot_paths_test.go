package tests

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"kelp/internal/driver"
)

// TestDotPaths: whatever makes a program takes the modules that are
// used through a dot only. No module of tests/dot_paths imports one of the
// standard library's for its calls, and only Store imports Item, whose
// function the others call. The case of that directory runs it.
func TestDotPaths(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	t.Setenv("KELP_VERIFY", "1")
	checkFormatting(t, "dot_paths", false)
	const words = "PIE 4; hi; 5\n"
	start := func(t *testing.T) string {
		proj := t.TempDir()
		copyTree(t, "dot_paths", proj, nil)
		return proj
	}
	for name, release := range map[string]bool{"development": false, "release": true} {
		t.Run("build/"+name, func(t *testing.T) {
			proj := start(t)
			if got := command(t, proj, built(t, proj, release)); got != words {
				t.Errorf("the program printed %q", got)
			}
		})
		t.Run("library/"+name, func(t *testing.T) {
			proj := start(t)
			library(t, proj, 0, "Shop", "shop", "", release)
			const use = "package main\n\nimport (\n\t\"fmt\"\n\n\t\"example.org/e2e/dots/shop\"\n)\n\nfunc main() { fmt.Println(shop.Label(1)) }\n"
			if err := os.MkdirAll(filepath.Join(proj, "use"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(proj, "use", "main.go"), []byte(use), 0o644); err != nil {
				t.Fatal(err)
			}
			if got := goRun(t, proj, "run", "./use"); got != "pie 4\n" {
				t.Errorf("the Go program printed %q", got)
			}
		})
	}
	t.Run("emit", func(t *testing.T) {
		proj := start(t)
		opt := whole(nil, proj, false)
		ds, err := driver.Emit(context.Background(), opt, "Main.kelp")
		if r := says(t, opt, ds, err); r.exit != 0 {
			t.Fatal(r.human)
		}
		if got := goRun(t, proj, "run", "./_kelp/gen/_main"); got != words {
			t.Errorf("the emitted program printed %q", got)
		}
	})
	t.Run("bench", func(t *testing.T) {
		proj, made := start(t), t.TempDir()
		for _, args := range [][]string{
			{"bench", "--source", sourcesOf(t, proj), "--project", proj, "--main", "Speed", "--out", made},
			{"run-bench", "--tests", made, "--benchtime", "10x"},
		} {
			if r := moduleStep(args...); r.exit != 0 {
				t.Fatalf("%v: status %d\n%s", args, r.exit, r.stderr)
			}
		}
	})
}
