package goimport

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestEviction(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, size int, age time.Duration) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-age)
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
		return p
	}
	exists := func(p string) bool { _, err := os.Stat(p); return err == nil }
	oldest := write("a.json", 400, 72*time.Hour)
	read := write("b.json", 300, 48*time.Hour)
	middle := write("c.json", 300, 24*time.Hour)
	fresh := write("d.json", 300, time.Minute)
	stale := write(".tmp-1", 10, 2*time.Hour)
	writing := write(".tmp-2", 10, 0)
	other := write("README", 5000, 99*time.Hour)

	r := &Real{cacheDir: dir, cfg: Config{CacheMax: 1300}}
	r.evict()
	if !exists(oldest) || exists(stale) || !exists(writing) {
		t.Error("under the cap only abandoned temporary files go")
	}
	r.cfg.CacheMax = 1000
	used(read) // a hit makes the entry the most recent
	r.evict()
	for p, want := range map[string]bool{oldest: false, middle: false, read: true, fresh: true, other: true} {
		if exists(p) != want {
			t.Errorf("%s: kept %v, want %v", filepath.Base(p), exists(p), want)
		}
	}
}
