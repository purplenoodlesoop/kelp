package driver

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// The pure-test cache (SPEC.md "Tests") is <out>/cache/tests.json: for each
// test module, a key and the results of its pure tests under that key. The
// key covers everything a pure test's result can depend on: the compiler
// (which embeds the runtime, the standard library and the wrapper
// libraries), the sources of the module and of everything it imports, and
// the Go code they call. It differs from the module cache's keys, which
// cover only the interfaces of imports, because a test runs their bodies.

const testCacheFormat = 1

type testCache struct {
	Format  int                     `json:"format"`
	Modules map[string]*testRecords `json:"modules"`

	keys  map[string]string // the keys of this run's test modules
	dirty bool
}

type testRecords struct {
	Key     string                `json:"key"`
	Results map[string]TestResult `json:"results"`
}

func testCachePath(out string) string { return filepath.Join(out, "cache", "tests.json") }

// loadTestCache reads the cache and computes this run's keys; a missing or
// unreadable file is an empty cache.
func (s *session) loadTestCache() *testCache {
	c := &testCache{keys: map[string]string{}}
	if data, err := os.ReadFile(testCachePath(s.proj.out)); err != nil || json.Unmarshal(data, c) != nil || c.Format != testCacheFormat {
		c.Format, c.Modules = testCacheFormat, nil
	}
	if c.Modules == nil {
		c.Modules = map[string]*testRecords{}
	}
	if s.compiler == "" {
		return c
	}
	var tool, local string
	for _, m := range s.testModules() {
		h, sum := newHasher()
		h.add("kelp-test", strconv.Itoa(testCacheFormat), s.compiler)
		var goImports, external, localImports bool
		for _, name := range append([]string{m}, s.g.closure[m]...) {
			u := s.units[name]
			h.add(name, u.srcHash)
			for _, p := range u.goPaths {
				goImports = true
				external = external || !u.std
				localImports = localImports || s.proj.isLocalGo(p)
			}
		}
		if goImports {
			if tool == "" {
				tool = goToolKey(s.goEnv)
			}
			h.add("go", tool, string(s.proj.goMod))
		}
		if external {
			if s.goKey == "" {
				continue // a local "replace": its contents are not tracked
			}
			h.add("modules", s.goKey)
		}
		if localImports {
			if local == "" {
				local = s.proj.localGoHash()
			}
			h.add("local", local)
		}
		c.keys[m] = sum()
	}
	return c
}

// lookup returns the cached result of a pure test.
func (c *testCache) lookup(t selected) (TestResult, bool) {
	rs := c.Modules[t.module]
	if !t.Pure || rs == nil || c.keys[t.module] == "" || rs.Key != c.keys[t.module] {
		return TestResult{}, false
	}
	r, ok := rs.Results[t.Name]
	return r, ok
}

// record stores the result of a pure test of this run.
func (c *testCache) record(r TestResult) {
	key := c.keys[r.Module]
	if !r.Pure || key == "" {
		return
	}
	rs := c.Modules[r.Module]
	if rs == nil || rs.Key != key {
		rs = &testRecords{Key: key, Results: map[string]TestResult{}}
		c.Modules[r.Module] = rs
	}
	rs.Results[r.Test] = r
	c.dirty = true
}

func (c *testCache) save(out string) error {
	if !c.dirty {
		return nil
	}
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return writeAtomic(testCachePath(out), data)
}

// isLocalGo reports whether a Go import path names a package of the
// project's own module.
func (p *project) isLocalGo(path string) bool {
	return path == p.modPath || strings.HasPrefix(path, p.modPath+"/")
}

// cSource are the files that cgo compiles with a package.
var cSource = map[string]bool{".c": true, ".h": true, ".s": true, ".cc": true, ".cpp": true, ".hpp": true, ".m": true}

// localGoHash hashes the project's own Go code, which no go.sum covers:
// every .go file under the root and every file a //go:embed line of one of
// them names.
func (p *project) localGoHash() string {
	files := map[string]bool{}
	_ = filepath.WalkDir(p.root, func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
		case d.IsDir():
			if path != p.root && (path == p.out || path == p.library || skipDir(path, d.Name())) {
				return filepath.SkipDir
			}
		case cSource[filepath.Ext(path)]:
			files[path] = true // for cgo
		case strings.HasSuffix(d.Name(), ".go"):
			files[path] = true
			data, _ := os.ReadFile(path)
			for _, pattern := range embedPatterns(string(data)) {
				matches, _ := filepath.Glob(filepath.Join(filepath.Dir(path), filepath.FromSlash(pattern)))
				for _, m := range matches {
					_ = filepath.WalkDir(m, func(f string, d fs.DirEntry, err error) error {
						if err == nil && !d.IsDir() {
							files[f] = true
						}
						return nil
					})
				}
			}
		}
		return nil
	})
	names := make([]string, 0, len(files))
	for f := range files {
		names = append(names, f)
	}
	slices.Sort(names)
	h, sum := newHasher()
	for _, f := range names {
		data, err := os.ReadFile(f)
		rel, _ := filepath.Rel(p.root, f)
		h.add(filepath.ToSlash(rel), strconv.FormatBool(err == nil), string(data))
	}
	return sum()
}

// embedPatterns returns the patterns of the //go:embed lines of a Go file.
func embedPatterns(src string) []string {
	var ps []string
	for _, l := range strings.Split(src, "\n") {
		rest, ok := strings.CutPrefix(strings.TrimSpace(l), "//go:embed ")
		if !ok {
			continue
		}
		// Patterns are separated by spaces; one with a space is quoted.
		for rest = strings.TrimSpace(rest); rest != ""; rest = strings.TrimSpace(rest) {
			var p string
			if q, err := strconv.QuotedPrefix(rest); err == nil {
				p, _ = strconv.Unquote(q)
				rest = rest[len(q):]
			} else {
				end := strings.IndexAny(rest, " \t")
				if end < 0 {
					end = len(rest)
				}
				p, rest = rest[:end], rest[end:]
			}
			ps = append(ps, strings.TrimPrefix(p, "all:"))
		}
	}
	return ps
}
