package corpus

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"kelp/internal/driver"
)

// TestPrograms runs the small programs of programs/: each is a wrapper of a
// widely used Go module, in the style of the libraries in lib/, and an
// application on it, written as somebody new to Kelp would write them.
func TestPrograms(t *testing.T) {
	load(t) // skips without the modules
	// Every Go.pure they reach is held to its promise (rt/promise.go).
	t.Setenv("KELP_CHECK_PROMISES", "1")
	dirs, err := filepath.Glob(filepath.Join("programs", "*"))
	if err != nil || len(dirs) == 0 {
		t.Fatalf("no programs: %v", err)
	}
	for _, src := range dirs {
		t.Run(filepath.Base(src), func(t *testing.T) {
			dir := programDir(t, filepath.Base(src))
			if err := os.CopyFS(dir, os.DirFS(src)); err != nil {
				t.Fatal(err)
			}
			useModules(t, dir)
			var out bytes.Buffer
			opt := &driver.Options{Dir: dir, Stdout: &out, Stderr: &out}
			results, diags, err := driver.Test(context.Background(), opt, []string{"."})
			if err != nil {
				t.Fatal(err)
			}
			for _, d := range diags {
				t.Errorf("%s: %s: %s", d.Span, d.Code, d.Message)
			}
			if len(diags) == 0 && len(results) == 0 {
				t.Errorf("no tests ran\n%s", out.String())
			}
			for _, r := range results {
				if r.Status != "pass" {
					t.Errorf("%s.%s: %s", r.Module, r.Test, r.Message)
				}
			}
		})
	}
}

// programDir is where a program is built. Go's cache knows a package by its
// directory, so the flake's check, which brings SQLite compiled, states one.
func programDir(t *testing.T, name string) string {
	base := os.Getenv("KELP_CORPUS_DIR")
	if base == "" {
		return t.TempDir()
	}
	dir := filepath.Join(base, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}
