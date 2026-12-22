package goimport

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/tools/go/packages"
)

// The on-disk cache stores one translated package description per
// (project fingerprint, import path). The fingerprint covers everything
// outside a package's own directory that can change what the go command
// resolves and type-checks (decisions-goimport.md, "Cache"):
//
//   - this cache's schema version and the identity of the running
//     compiler binary (path, size, modification time), so a rebuilt
//     compiler with different translation rules never reads old entries;
//   - the go binary found on the go command's PATH (resolved path, size,
//     modification time) and GOROOT/VERSION, which fix the standard
//     library (GOROOT is assumed immutable, as it is in the Nix store);
//   - every GO* variable and CGO_ENABLED of the go command's environment,
//     the user's go env file, and the build flags;
//   - the project directory, go.mod, go.sum, vendor/modules.txt, and the
//     go.work and go.work.sum in effect, which fix every module version
//     (module cache contents are immutable and checksummed).
//
// Packages whose source can change without any of these changing -- the
// main module's own packages, directory replacements, workspace modules,
// vendored copies -- are recorded in the entry as validators: their
// directory and a hash of its .go files and go.mod. A hit requires every
// validator of the package and of its transitive dependencies to match.
// Packages that use cgo outside the standard library are never cached
// (their types can depend on C headers anywhere), nor is anything when the
// fingerprint cannot be computed (no go binary, GO111MODULE=off, -overlay
// or -modfile in the flags).

// cacheSchema changes whenever the entry format or the translation rules
// change.
const cacheSchema = "async-goimport-cache-4"

// cacheDir decides where the cache lives: Config.CacheDir, else
// $KELP_GOIMPORT_CACHE, else <user cache dir>/kelp/goimport. "off" (or
// Config.NoCache) disables it.
func cacheDir(cfg Config, env []string) string {
	if cfg.NoCache {
		return ""
	}
	dir := cfg.CacheDir
	if dir == "" {
		dir, _ = lookupEnv(env, "KELP_GOIMPORT_CACHE")
	}
	if dir == "off" {
		return ""
	}
	if dir == "" {
		base, err := os.UserCacheDir()
		if err != nil {
			return ""
		}
		dir = filepath.Join(base, "kelp", "goimport")
	}
	return dir
}

type hasher struct{ h [][]string }

func (h *hasher) add(fields ...string) { h.h = append(h.h, fields) }

func (h *hasher) sum() string {
	s := sha256.New()
	for _, fs := range h.h {
		for _, f := range fs {
			s.Write([]byte(strconv.Itoa(len(f))))
			s.Write([]byte{':'})
			s.Write([]byte(f))
		}
		s.Write([]byte{'\n'})
	}
	return hex.EncodeToString(s.Sum(nil))
}

func fileIdentity(path string) (string, bool) {
	if r, err := filepath.EvalSymlinks(path); err == nil {
		path = r
	}
	st, err := os.Stat(path)
	if err != nil {
		return "", false
	}
	return path + "|" + strconv.FormatInt(st.Size(), 10) + "|" + strconv.FormatInt(st.ModTime().UnixNano(), 10), true
}

func fileContent(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return "-"
	}
	return "+" + string(data)
}

// lookPath finds the go binary on the PATH of env.
func lookPath(env []string) string {
	path, _ := lookupEnv(env, "PATH")
	for _, dir := range filepath.SplitList(path) {
		if dir == "" {
			continue
		}
		p := filepath.Join(dir, "go")
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return p
		}
	}
	return ""
}

func badFlags(flags []string) bool {
	for _, f := range flags {
		f = strings.TrimLeft(f, "-")
		if strings.HasPrefix(f, "overlay") || strings.HasPrefix(f, "modfile") {
			return true
		}
	}
	return false
}

// fingerprint computes the project fingerprint, or "" when the cache is
// off or no sound fingerprint exists.
func (r *Real) fingerprint() string {
	if r.cacheDir == "" {
		return ""
	}
	var h hasher
	h.add("schema", cacheSchema)
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	id, ok := fileIdentity(exe)
	if !ok {
		return ""
	}
	h.add("exe", id)

	gobin := lookPath(r.env)
	if gobin == "" {
		return ""
	}
	id, ok = fileIdentity(gobin)
	if !ok {
		return ""
	}
	h.add("go", id)
	goroot, _ := lookupEnv(r.env, "GOROOT")
	if goroot == "" {
		if resolved, err := filepath.EvalSymlinks(gobin); err == nil {
			goroot = filepath.Dir(filepath.Dir(resolved))
		}
	}
	h.add("goroot", goroot, fileContent(filepath.Join(goroot, "VERSION")))

	var vars []string
	for _, kv := range r.env {
		k, v, _ := strings.Cut(kv, "=")
		if !strings.HasPrefix(k, "GO") && k != "CGO_ENABLED" {
			continue
		}
		if cur, _ := lookupEnv(r.env, k); cur != v {
			continue // a later entry overrides this one
		}
		if k == "GO111MODULE" && v == "off" {
			return ""
		}
		if k == "GOFLAGS" && badFlags(strings.Fields(v)) {
			return ""
		}
		vars = append(vars, kv)
	}
	sort.Strings(vars)
	h.add(vars...)
	if badFlags(r.cfg.BuildFlags) {
		return ""
	}
	h.add(append([]string{"flags"}, r.cfg.BuildFlags...)...)

	goenv, _ := lookupEnv(r.env, "GOENV")
	if goenv == "" {
		if cfgDir, err := os.UserConfigDir(); err == nil {
			goenv = filepath.Join(cfgDir, "go", "env")
		}
	}
	if goenv != "off" && goenv != "" {
		h.add("goenv", goenv, fileContent(goenv))
	}

	h.add("dir", r.dir)
	for _, f := range []string{"go.mod", "go.sum", filepath.Join("vendor", "modules.txt")} {
		h.add(f, fileContent(filepath.Join(r.dir, f)))
	}
	work, _ := lookupEnv(r.env, "GOWORK")
	switch work {
	case "off":
	case "":
		for d := r.dir; ; d = filepath.Dir(d) {
			if _, err := os.Stat(filepath.Join(d, "go.work")); err == nil {
				work = filepath.Join(d, "go.work")
				break
			}
			if filepath.Dir(d) == d {
				break
			}
		}
	}
	if work != "" && work != "off" {
		h.add("go.work", work, fileContent(work), fileContent(work+".sum"))
	}
	return h.sum()
}

// validator pins the source of a package that the fingerprint does not
// cover.
type validator struct {
	Dir  string `json:"dir"`
	Hash string `json:"hash"`
}

type cacheEntry struct {
	Schema     string      `json:"schema"`
	Path       string      `json:"path"`
	Validators []validator `json:"validators"`
	Desc       *pkgDesc    `json:"desc"`
}

// dirHash hashes the names and contents of a directory's .go files and
// go.mod (added, removed and edited files all change it).
func dirHash(dir string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	var h hasher
	for _, e := range entries { // sorted by name
		name := e.Name()
		if e.IsDir() || !(strings.HasSuffix(name, ".go") || name == "go.mod") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return "", err
		}
		h.add(name, string(data))
	}
	return h.sum(), nil
}

// validators computes the validators of a freshly loaded package, or
// reports that it must not be cached.
func (r *Real) validators(root *packages.Package) ([]validator, bool) {
	var vs []validator
	ok := true
	seen := map[*packages.Package]bool{}
	var visit func(p *packages.Package)
	visit = func(p *packages.Package) {
		if seen[p] || !ok {
			return
		}
		seen[p] = true
		ids := make([]string, 0, len(p.Imports))
		for id := range p.Imports {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			visit(p.Imports[id])
		}
		if p.PkgPath == "unsafe" {
			return
		}
		if p.Module == nil {
			// The standard library (module mode is guaranteed by the
			// fingerprint); anything else without a module is unknown.
			if first, _, _ := strings.Cut(p.PkgPath, "/"); strings.Contains(first, ".") || p.PkgPath == "command-line-arguments" {
				ok = false
			}
			return
		}
		if usesCgo(p) && !r.cfg.CacheCgo {
			ok = false
			return
		}
		m := p.Module
		eff := m
		if m.Replace != nil {
			eff = m.Replace
		}
		if m.Main || eff.Version == "" || within(p.Dir, r.dir) {
			if p.Dir == "" {
				ok = false
				return
			}
			h, err := dirHash(p.Dir)
			if err != nil {
				ok = false
				return
			}
			vs = append(vs, validator{Dir: p.Dir, Hash: h})
		}
	}
	visit(root)
	sort.Slice(vs, func(i, j int) bool { return vs[i].Dir < vs[j].Dir })
	return vs, ok
}

// usesCgo reports whether go list compiled some of the package's files
// through cgo (they then appear as generated files outside GoFiles).
func usesCgo(p *packages.Package) bool {
	src := map[string]bool{}
	for _, f := range p.GoFiles {
		src[f] = true
	}
	for _, f := range p.CompiledGoFiles {
		if !src[f] {
			return true
		}
	}
	return false
}

func within(path, dir string) bool {
	if path == "" {
		return false
	}
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func (r *Real) entryPath(fp, path string) string {
	sum := sha256.Sum256([]byte(fp + "\x00" + path))
	return filepath.Join(r.cacheDir, hex.EncodeToString(sum[:])+".json")
}

// cacheGet returns the cached description of path, or nil.
func (r *Real) cacheGet(fp, path string) *pkgDesc {
	file := r.entryPath(fp, path)
	data, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	var e cacheEntry
	if json.Unmarshal(data, &e) != nil || e.Schema != cacheSchema || e.Path != path || e.Desc == nil {
		return nil
	}
	for _, v := range e.Validators {
		if h, err := dirHash(v.Dir); err != nil || h != v.Hash {
			return nil
		}
	}
	used(file)
	return e.Desc
}

// cachePut stores a description atomically (write and rename), so that
// concurrent compilers never read a partial entry.
func (r *Real) cachePut(fp, path string, vs []validator, d *pkgDesc) error {
	if err := os.MkdirAll(r.cacheDir, 0o755); err != nil {
		return err
	}
	if vs == nil {
		vs = []validator{}
	}
	data, err := json.Marshal(&cacheEntry{Schema: cacheSchema, Path: path, Validators: vs, Desc: d})
	if err != nil {
		return err
	}
	return r.writeEntry(r.entryPath(fp, path), data)
}

// writeEntry writes a cache file atomically (write and rename), so that
// concurrent compilers never read a partial entry.
func (r *Real) writeEntry(dst string, data []byte) error {
	if err := os.MkdirAll(r.cacheDir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(r.cacheDir, ".tmp-*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), dst); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}
