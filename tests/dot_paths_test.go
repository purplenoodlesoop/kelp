package tests

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestDotPaths: every command that makes a program takes the modules that are
// used through a dot only. No module of tests/dot_paths imports one of the
// standard library's for its calls, and only Store imports Item, whose
// function the others call. The case of that directory is kelp run.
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
	for name, flags := range map[string][]string{"development": nil, "release": {"--release"}} {
		t.Run("build/"+name, func(t *testing.T) {
			proj := start(t)
			kelp(t, proj, 0, append(append([]string{"build", "-o", "words"}, flags...), "Main.kelp")...)
			if got := command(t, proj, "./words"); got != words {
				t.Errorf("the program printed %q", got)
			}
		})
		t.Run("library/"+name, func(t *testing.T) {
			proj := start(t)
			kelp(t, proj, 0, append(append([]string{"build", "--library", "-o", "shop"}, flags...), "Shop.kelp")...)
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
		kelp(t, proj, 0, "emit", "--out", "_out", "Main.kelp")
		if got := goRun(t, proj, "run", "./_out/gen/_main"); got != words {
			t.Errorf("the emitted program printed %q", got)
		}
	})
	t.Run("bench", func(t *testing.T) {
		kelp(t, start(t), 0, "bench", "--benchtime", "10x", "Speed.kelp")
	})
}
