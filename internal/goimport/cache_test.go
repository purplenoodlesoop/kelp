package goimport

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kelp/internal/types"
)

// copyFixture copies the fixture module to a fresh directory, so tests can
// edit it.
func copyFixture(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "fixture")
	if err := os.CopyFS(dir, os.DirFS(fixtureDir(t))); err != nil {
		t.Fatal(err)
	}
	return dir
}

func describeAll(t *testing.T, imp *Real, paths ...string) string {
	t.Helper()
	var b strings.Builder
	for _, p := range paths {
		if err := Describe(&b, imp, p); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
	}
	return b.String()
}

func editFile(t *testing.T, path, old, new string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), old) {
		t.Fatalf("%s does not contain %q", path, old)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(data), old, new, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
}

func wantStats(t *testing.T, step string, imp *Real, want Stats) {
	t.Helper()
	got := imp.Stats()
	got.PurityRuns, got.PurityHits, got.PurityMisses, got.PurityStores = 0, 0, 0, 0
	if got != want {
		t.Errorf("%s: stats %+v, want %+v", step, got, want)
	}
}

func TestCache(t *testing.T) {
	dir := copyFixture(t)
	cache := t.TempDir()
	paths := []string{shapes, "strings"}

	cold := newReal(t, dir, cache)
	if errs := cold.Load(paths); len(errs) > 0 {
		t.Fatal(errs)
	}
	wantStats(t, "cold", cold, Stats{GoRuns: 1, CacheMisses: 2, CacheStores: 2})
	want := describeAll(t, cold, paths...)

	// A warm load does not run the go command and sees the same package.
	warm := newReal(t, dir, cache)
	if errs := warm.Load(paths); len(errs) > 0 {
		t.Fatal(errs)
	}
	wantStats(t, "warm", warm, Stats{CacheHits: 2})
	if got := describeAll(t, warm, paths...); got != want {
		t.Errorf("warm load differs:\n%s", diff(want, got))
	}
	// Selectors and assignability work from cached descriptions, for
	// types of packages that were never loaded themselves.
	if o, err := warm.Selector(Pointer(Named(shapes, "Circle")), "Move"); err != nil || o.Func == nil {
		t.Errorf("selector from cache: %v %v", o, err)
	}
	if !warm.AssignableTo(Pointer(Named(shapes, "Counter")), Named("io", "Writer")) {
		t.Error("assignability from cache")
	}
	wantStats(t, "warm queries", warm, Stats{CacheHits: 2})

	// Editing a local dependency (util) invalidates shapes, not strings.
	editFile(t, filepath.Join(dir, "util", "util.go"), "const Version = 1", "const Version = 2")
	edited := newReal(t, dir, cache)
	edited.Load(paths)
	wantStats(t, "dependency edit", edited, Stats{GoRuns: 1, CacheHits: 1, CacheMisses: 1, CacheStores: 1})
	if o, _ := edited.Member(shapes, "Version"); o == nil || o.Const != "2" {
		t.Errorf("after the edit Version = %v", o)
	}

	// A new file in the package's directory invalidates it.
	os.WriteFile(filepath.Join(dir, "shapes", "extra.go"), []byte("package shapes\n\n// Extra is new.\nfunc Extra() string { return \"\" }\n"), 0o644)
	added := newReal(t, dir, cache)
	added.Load(paths)
	wantStats(t, "file added", added, Stats{GoRuns: 1, CacheHits: 1, CacheMisses: 1, CacheStores: 1})
	if _, err := added.Member(shapes, "Extra"); err != nil {
		t.Errorf("Extra: %v", err)
	}
	again := newReal(t, dir, cache)
	again.Load(paths)
	wantStats(t, "unchanged again", again, Stats{CacheHits: 2})

	// go.mod is part of every key.
	editFile(t, filepath.Join(dir, "go.mod"), "go 1.23", "go 1.23\n\n// edited")
	modEdit := newReal(t, dir, cache)
	modEdit.Load(paths)
	wantStats(t, "go.mod edit", modEdit, Stats{GoRuns: 1, CacheMisses: 2, CacheStores: 2})

	// So is the environment of the go command.
	env := NewReal(Config{Dir: dir, Env: append(testEnv(), "GOFLAGS=-mod=mod -tags=extra"), CacheDir: cache})
	env.Load(paths)
	wantStats(t, "env change", env, Stats{GoRuns: 1, CacheMisses: 2, CacheStores: 2})

	// Failed loads are not cached.
	failed := newReal(t, dir, cache)
	failed.Load([]string{"example.com/fixture/broken"})
	failed2 := newReal(t, dir, cache)
	failed2.Load([]string{"example.com/fixture/broken"})
	wantStats(t, "errors", failed2, Stats{GoRuns: 1, CacheMisses: 1})
}

func TestCacheCorruptEntry(t *testing.T) {
	cache := t.TempDir()
	cold := newReal(t, fixtureDir(t), cache)
	cold.Load([]string{"errors"})
	entries, _ := filepath.Glob(filepath.Join(cache, "*.json"))
	if len(entries) != 1 {
		t.Fatalf("entries: %v", entries)
	}
	os.WriteFile(entries[0], []byte("{not json"), 0o644)
	imp := newReal(t, fixtureDir(t), cache)
	if errs := imp.Load([]string{"errors"}); len(errs) > 0 {
		t.Fatal(errs)
	}
	wantStats(t, "corrupt", imp, Stats{GoRuns: 1, CacheMisses: 1, CacheStores: 1})
}

func TestCacheOff(t *testing.T) {
	needGo(t)
	for _, cfg := range []Config{
		{Dir: fixtureDir(t), Env: testEnv(), NoCache: true},
		{Dir: fixtureDir(t), Env: testEnv(), CacheDir: "off"},
		{Dir: fixtureDir(t), Env: append(testEnv(), "KELP_GOIMPORT_CACHE=off")},
		{Dir: fixtureDir(t), Env: append(testEnv(), "GOFLAGS=-mod=mod -overlay=x.json"), CacheDir: t.TempDir()},
	} {
		imp := NewReal(cfg)
		if fp := imp.fingerprint(); fp != "" {
			t.Errorf("%+v: cache is on", cfg)
		}
	}
}

// TestTimings measures cold and warm loads (run with -timings -v).
func TestTimings(t *testing.T) {
	if !*timings {
		t.Skip("use -timings -v to measure load times")
	}
	needGo(t)
	measure := func(imp *Real, paths []string) time.Duration {
		start := time.Now()
		if errs := imp.Load(paths); len(errs) > 0 {
			t.Fatal(errs)
		}
		for _, p := range paths {
			if _, err := imp.ListMembers(p); err != nil {
				t.Fatal(err)
			}
		}
		return time.Since(start)
	}
	for _, paths := range [][]string{{"fmt"}, {"net/http"}, {"database/sql"}, {"fmt", "net/http", "database/sql"}} {
		cache := t.TempDir()
		// Types only; TestPurityTimings measures the purity analysis.
		typesOnly := func(cache string) *Real {
			return NewReal(Config{Dir: fixtureDir(t), Env: testEnv(), CacheDir: cache, NoCache: cache == "", NoPurity: true})
		}
		noCache := measure(typesOnly(""), paths)
		cold := measure(typesOnly(cache), paths)
		warm := measure(typesOnly(cache), paths)
		var size int64
		files, _ := filepath.Glob(filepath.Join(cache, "*.json"))
		for _, f := range files {
			if st, err := os.Stat(f); err == nil {
				size += st.Size()
			}
		}
		t.Logf("%v: go/packages without cache %v, cold (load and store) %v, warm (cache hit) %v, entries %d KiB",
			paths, noCache.Round(time.Millisecond), cold.Round(time.Millisecond), warm.Round(100*time.Microsecond), size/1024)
	}
	_ = types.Int
}
