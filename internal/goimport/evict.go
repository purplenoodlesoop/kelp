package goimport

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// The cache directory is shared by every project and every version of the
// compiler, and entries of old ones are never asked for again. When it has
// grown past its cap, the entries that were not used for the longest time go.
// An entry's modification time says when it was last used.

// defaultCacheMax is the cap when Config.CacheMax is zero: some hundred
// projects' worth.
const defaultCacheMax = 256 << 20

// touchAfter is how old an entry's time must be before a hit renews it, so
// that most hits write nothing.
const touchAfter = time.Hour

// used notes that an entry was read.
func used(path string) {
	if st, err := os.Stat(path); err == nil && time.Since(st.ModTime()) > touchAfter {
		now := time.Now()
		_ = os.Chtimes(path, now, now)
	}
}

// evict removes the least recently used entries until the cache is at most
// four fifths of its cap, when it is over it. Another compiler may use the
// directory at the same time: an entry it finds missing is a miss.
func (r *Real) evict() {
	limit := r.cfg.CacheMax
	if limit == 0 {
		limit = defaultCacheMax
	}
	files, err := os.ReadDir(r.cacheDir)
	if err != nil {
		return
	}
	type entry struct {
		path string
		size int64
		time time.Time
	}
	var entries []entry
	var total int64
	for _, f := range files {
		st, err := f.Info()
		if err != nil || !st.Mode().IsRegular() {
			continue
		}
		path := filepath.Join(r.cacheDir, f.Name())
		switch {
		case strings.HasSuffix(f.Name(), ".json"):
			entries = append(entries, entry{path, st.Size(), st.ModTime()})
			total += st.Size()
		case strings.HasPrefix(f.Name(), ".tmp-") && time.Since(st.ModTime()) > touchAfter:
			_ = os.Remove(path) // left by a compiler that was stopped
		}
	}
	if total <= limit {
		return
	}
	slices.SortFunc(entries, func(a, b entry) int { return a.time.Compare(b.time) })
	for _, e := range entries {
		if total <= limit/5*4 {
			return
		}
		if os.Remove(e.path) == nil {
			total -= e.size
		}
	}
}
