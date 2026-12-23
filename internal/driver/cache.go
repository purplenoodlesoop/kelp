package driver

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"kelp/internal/diag"
	"kelp/internal/goimport"
	"kelp/internal/iface"
)

// The incremental cache (doc/decisions-driver.md, "Cache").
//
// One record per module is kept in <out>/cache/index.json. A record is
// valid for a run when both hold:
//
//   - its base is the one computed now (baseKey), a hash of the cache format, the
//     compiler fingerprint, the module path, the span file name, the
//     standard-library flag and the source;
//   - everything the check asked about other modules (iface.Reader) and about
//     Go (goimport.Asked) has the same answer now. The checker is deterministic
//     and learns about them in no other way, so it would give the same result.
//
// So a module is checked again when a declaration changes that it uses, and not
// when another one of the same module does. The second condition need not be
// looked at when no interface below the module changed, which one hash tells
// (unit.beneath).
//
// A record holds what a check produced that later runs
// need without the check: the interface, its fingerprint, the module's
// non-error diagnostics, its tests, and (after an emitting command) the
// generated files with their hashes. The files of a module with derived
// instances also depend on the bodies of the class's instances for the view
// types (internal/derive): the record lists the modules these came from with
// their keys. Modules with errors are never
// recorded, so their diagnostics are recomputed and reported every time.

const cacheFormat = 4

type cacheIndex struct {
	Format    int                     `json:"format"`
	Compiler  string                  `json:"compiler"`
	Exe       exeStamp                `json:"exe"`
	Modules   map[string]*cacheRecord `json:"modules"`
	TestMain  *testMainRecord         `json:"testMain,omitempty"`
	BenchMain *testMainRecord         `json:"benchMain,omitempty"`
	Cgo       *cgoRecord              `json:"cgo,omitempty"`
	// Facts is the Go environment key that kelp.facts was found right with.
	Facts string `json:"facts,omitempty"`
}

type cacheRecord struct {
	Base string `json:"base"`
	// Below is a hash of all interfaces below the module, and Reads the
	// questions about them with hashes of the answers.
	Below string            `json:"below"`
	Reads map[string]string `json:"reads"`
	// Key identifies all that the check depended on (moduleKey).
	Key         string            `json:"key"`
	SrcHash     string            `json:"srcHash"`
	Fingerprint string            `json:"fingerprint"`
	Iface       []byte            `json:"iface"`
	Diags       []diag.Diagnostic `json:"diags,omitempty"`
	Tests       []testInfo        `json:"tests,omitempty"`
	Benches     []testInfo        `json:"benches,omitempty"`
	// EmitKey identifies the emit options the files were generated with;
	// empty when the module has not been emitted.
	EmitKey string    `json:"emitKey,omitempty"`
	Files   []genFile `json:"files,omitempty"`
	// Views maps the modules whose bodies the files depend on to their keys.
	Views map[string]string `json:"views,omitempty"`
	// Go is what was asked about Go while the module was checked and emitted,
	// and GoKey the Go side (goEnvKey) that last gave these answers, "" when it
	// has no key. The record holds only while it gets the same ones.
	Go    goimport.Answers `json:"go,omitzero"`
	GoKey string           `json:"goKey,omitempty"`
}

type testMainRecord struct {
	Key  string  `json:"key"`
	File genFile `json:"file"`
}

// testInfo is what the driver needs of a test to tell whether the test
// binary reported it.
type testInfo struct {
	Name string    `json:"name"`
	Pure bool      `json:"pure"`
	Span diag.Span `json:"span"`
}

// genFile is a generated file, slash-separated relative to <out>/gen.
type genFile struct {
	Path string `json:"path"`
	Hash string `json:"hash"`
}

// exeStamp remembers the hash of the compiler executable by its path,
// size and modification time, so the executable is hashed once per build
// of the compiler.
type exeStamp struct {
	Path  string `json:"path"`
	Size  int64  `json:"size"`
	MTime int64  `json:"mtime"`
	Hash  string `json:"hash"`
}

func hashBytes(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// hasher builds a key from length-prefixed fields, so that no two
// different field lists produce the same byte stream.
type hasher struct {
	h interface{ Write([]byte) (int, error) }
}

func newHasher() (*hasher, func() string) {
	h := sha256.New()
	return &hasher{h}, func() string { return hex.EncodeToString(h.Sum(nil)) }
}

func (h *hasher) add(fields ...string) {
	for _, f := range fields {
		h.h.Write([]byte(strconv.Itoa(len(f))))
		h.h.Write([]byte{':'})
		h.h.Write([]byte(f))
	}
}

// baseKey identifies what a module's check depends on besides other modules and
// Go: a record says itself what it takes from those (cacheRecord.Reads and Go).
func baseKey(compiler string, m *module, srcHash string) string {
	h, sum := newHasher()
	h.add("kelp-module", strconv.Itoa(cacheFormat), strconv.Itoa(iface.Version), compiler, m.module, m.file, strconv.FormatBool(m.std), srcHash)
	return sum()
}

// moduleKey identifies everything a module's check depended on: reads is what it
// asked about other modules, and goAnswers identifies what it asked about Go.
func moduleKey(base string, reads map[string]string, goAnswers string) string {
	h, sum := newHasher()
	h.add(base, goAnswers)
	for _, q := range slices.Sorted(maps.Keys(reads)) {
		h.add(q, reads[q])
	}
	return sum()
}

func cachePath(out string) string { return filepath.Join(out, "cache", "index.json") }

// loadCache reads the index; a missing, unreadable or foreign index is an
// empty cache (the safe direction: everything is recomputed).
func loadCache(out, compiler string) *cacheIndex {
	empty := &cacheIndex{Format: cacheFormat, Compiler: compiler, Modules: map[string]*cacheRecord{}}
	data, err := os.ReadFile(cachePath(out))
	if err != nil {
		return empty
	}
	var c cacheIndex
	if json.Unmarshal(data, &c) != nil || c.Format != cacheFormat || c.Compiler != compiler || c.Modules == nil {
		return empty
	}
	return &c
}

// save writes the index atomically, so that a concurrent or interrupted
// run leaves either the old or the new index.
func (c *cacheIndex) save(out string) error {
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return writeAtomic(cachePath(out), data)
}

// compilerFingerprint identifies this build of the compiler: its version
// and the SHA-256 of its executable (which embeds rt/ and std/). The hash
// is remembered in the index by the executable's path, size and
// modification time, so it is computed once per build of the compiler.
func compilerFingerprint(out string) (string, exeStamp) {
	exe, err := os.Executable()
	if err != nil {
		return "", exeStamp{}
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	st, err := os.Stat(exe)
	if err != nil {
		return "", exeStamp{}
	}
	stamp := exeStamp{Path: exe, Size: st.Size(), MTime: st.ModTime().UnixNano()}
	var old cacheIndex
	if data, err := os.ReadFile(cachePath(out)); err == nil && json.Unmarshal(data, &old) == nil {
		if o := old.Exe; o.Path == stamp.Path && o.Size == stamp.Size && o.MTime == stamp.MTime && o.Hash != "" {
			return Version + "+" + o.Hash, o
		}
	}
	f, err := os.Open(exe)
	if err != nil {
		return "", exeStamp{}
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", exeStamp{}
	}
	stamp.Hash = hex.EncodeToString(h.Sum(nil))
	return Version + "+" + stamp.Hash, stamp
}

// goEnvKey identifies everything outside Kelp sources that can change
// what a Go import means: go.mod, go.sum, vendor/modules.txt and the
// variables of goEnvKeyVars, and the toolchain with its version, which can be
// replaced where it is. The key is empty when go.mod replaces a module by a
// local directory, which the key cannot track; what modules asked about Go is
// then asked again in every run.
//
// It also covers the Go packages of the whole program and the project's own
// Go files.
func goEnvKey(p *project, env []string, paths []string) string {
	if p.localReplace {
		return ""
	}
	h, sum := newHasher()
	h.add("go-env", string(p.goMod))
	h.add(goimport.Toolchain(env)...)
	addGoEnv(h, env)
	h.add(paths...)
	p.ownGoFiles(h, paths)
	for _, f := range []string{"go.sum", "vendor/modules.txt"} {
		data, err := os.ReadFile(filepath.Join(p.root, filepath.FromSlash(f)))
		if errors.Is(err, fs.ErrNotExist) {
			h.add(f, "-")
			continue
		}
		h.add(f, string(data))
	}
	addVendored(h, filepath.Join(p.root, "vendor"))
	return sum()
}

// addVendored adds what tells the Go files under vendor/ apart from edited ones.
// One that Nix made is a link into its store and never changes.
func addVendored(h *hasher, dir string) {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return
	}
	h.add("vendor", real)
	if strings.HasPrefix(real, "/nix/store/") {
		return
	}
	_ = filepath.WalkDir(real, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, ".go") {
			if st, err := d.Info(); err == nil {
				h.add(path, strconv.FormatInt(st.Size(), 10), strconv.FormatInt(st.ModTime().UnixNano(), 10))
			}
		}
		return nil
	})
}

// addGoEnv adds the variables of goEnvKeyVars, and those of the C compiler.
func addGoEnv(h *hasher, env []string) {
	for _, kv := range env {
		if k, _, _ := strings.Cut(kv, "="); slices.Contains(goEnvKeyVars, k) || slices.Contains(cgoEnvPass, k) {
			h.add(kv)
		}
	}
}

// goEnvKeyVars are the variables of the go command's environment that can
// change what a Go package's API looks like. Others (PATH, TMPDIR, caches,
// proxies) cannot, and some differ in every shell session.
var goEnvKeyVars = []string{"GOROOT", "CGO_ENABLED", "GOOS", "GOARCH", "GOARM", "GOARM64", "GOAMD64"}

// testMainKey identifies the generated test runner, which depends only on the
// test modules and on the emit options. It is ""
// when the cache does not hold them all.
func (s *session) testMainKey() string {
	h, sum := newHasher()
	h.add("kelp-testmain", strconv.Itoa(cacheFormat), s.compiler, s.emitKey)
	for _, m := range s.roots {
		r := s.cache.Modules[m]
		if r == nil {
			return ""
		}
		h.add(m, r.Key)
	}
	return sum()
}
