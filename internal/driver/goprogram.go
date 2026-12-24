package driver

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"kelp/internal/diag"
	"kelp/internal/goimport"
	"kelp/internal/types"
)

// What the driver knows about the Go side of a program as a whole: every Go
// package it imports, whether one of them needs C, and the project's facts.

// allGoPaths lists the Go packages the modules of the graph import. Kelp looks
// at them together: a package variable counts as constant only when none of
// them writes it.
func (g *graph) allGoPaths() []string {
	var out []string
	for _, m := range g.mods {
		out = append(out, m.goPaths...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// ownGoFiles adds the project's own Go files, and the facts it states about
// Go packages, to a key. They can change without go.mod changing.
func (p *project) ownGoFiles(h *hasher, paths []string) {
	facts, err := os.ReadFile(filepath.Join(p.root, goimport.FactsFileName))
	if err != nil {
		h.add("no facts")
	} else {
		h.add("facts", string(facts))
	}
	if slices.ContainsFunc(paths, p.isLocalGo) {
		h.add("local", p.localGoHash())
	}
}

// isStdGo reports whether a Go import path is one of the standard library:
// its first element has no dot. The project's own module may have such a
// path too.
func (p *project) isStdGo(path string) bool {
	first, _, _ := strings.Cut(path, "/")
	return !strings.Contains(first, ".") && !p.isLocalGo(path)
}

// cgoEnvPass are the variables a C compiler is found and set up with. They
// reach the go command only when a package needs C. Under Nix the compiler
// and the libraries of cgoInputs arrive in variables named NIX_*.
var cgoEnvPass = []string{
	"CC", "CXX", "AR", "PKG_CONFIG", "PKG_CONFIG_PATH",
	"CGO_CFLAGS", "CGO_CPPFLAGS", "CGO_CXXFLAGS", "CGO_LDFLAGS",
	"NIX_CFLAGS_COMPILE", "NIX_LDFLAGS",
	"SDKROOT", "DEVELOPER_DIR", "MACOSX_DEPLOYMENT_TARGET", "C_INCLUDE_PATH", "LIBRARY_PATH", "CPATH",
}

// withCgo turns cgo on in the go command's environment.
func withCgo(env, environ []string) []string {
	out := slices.DeleteFunc(slices.Clone(env), func(kv string) bool { return strings.HasPrefix(kv, "CGO_ENABLED=") })
	for _, kv := range environ {
		if k, _, ok := strings.Cut(kv, "="); ok && (slices.Contains(cgoEnvPass, k) || strings.HasPrefix(k, "NIX_")) {
			out = append(out, kv)
		}
	}
	out = append(out, "CGO_ENABLED=1")
	slices.Sort(out)
	return out
}

// cgoRecord remembers whether the Go packages of a program need cgo.
type cgoRecord struct {
	Key   string `json:"key"`
	Needs bool   `json:"needs"`
}

// goProgram finds out what the program's Go packages need, and computes the
// key of the Go environment.
func (s *session) goProgram() {
	s.goPaths = s.g.allGoPaths()
	if s.goImportCache != "" {
		return // the go-packages step has found out the rest
	}
	s.goKey = goEnvKey(s.proj, s.goEnv, s.goPaths)
	if len(s.goPaths) == 0 || !slices.ContainsFunc(s.goPaths, func(p string) bool { return !s.proj.isStdGo(p) }) {
		return // the standard library works without C
	}
	if !mayUseC(os.Environ()) {
		return
	}
	rec := s.cache.Cgo
	if s.noCache || s.goKey == "" || rec == nil || rec.Key != s.goKey {
		needs, ok := s.usingC()
		if !ok {
			return // the importer reports what is wrong
		}
		rec = &cgoRecord{Key: s.goKey, Needs: len(needs) > 0}
		s.cache.Cgo, s.goLearned = rec, true
	}
	if rec.Needs {
		s.goEnv = withCgo(s.goEnv, os.Environ())
		s.goKey = goEnvKey(s.proj, s.goEnv, s.goPaths)
	}
}

// usingC asks the go command which packages outside the standard library
// that the program imports, directly or not, has files that use C.
func (s *session) usingC() (packages []string, ok bool) {
	args := append([]string{"list", "-e", "-deps", "-f", "{{if and .CgoFiles (not .Standard)}}{{.ImportPath}}{{end}}", "--"}, s.goPaths...)
	cmd := s.stoppable("go", args...)
	cmd.Dir = s.proj.root
	cmd.Env = append(withCgo(s.goEnv, nil), "GOPROXY=off")
	out, err := cmd.Output()
	if err != nil {
		return nil, false
	}
	return strings.Fields(string(out)), true
}

// needsItsSystem reports a program that is built for another platform than this one
// though a Go package of it needs C: only a machine of that platform has the
// compiler and the libraries.
func (s *session) needsItsSystem() bool {
	goos, goarch := target(os.Environ())
	if !s.program() || goos == runtime.GOOS && goarch == runtime.GOARCH || mayUseC(os.Environ()) || len(s.goPaths) == 0 {
		return false
	}
	packages, _ := s.usingC()
	if len(packages) == 0 {
		return false
	}
	s.diags.Add(diag.Errorf(CodeNeedsSystem, diag.Span{}, "this program can only be built on a machine of %s/%s, because its Go package %s needs C", goos, goarch, packages[0]))
	return true
}

// checkFacts reports what is wrong in the project's kelp.facts. A file that
// was right is not looked at again until it, or the Go side, changes.
func (s *session) checkFacts() {
	if _, err := os.Stat(filepath.Join(s.proj.root, goimport.FactsFileName)); err != nil {
		return
	}
	if !s.noCache && s.goKey != "" && s.cache.Facts == s.goKey {
		return
	}
	if s.modules != nil && s.goImportCache != "" {
		s.diags.Add(s.factsErrors...)
		return
	}
	imp, ok := s.goImporter().(interface{ CheckFacts() []diag.Diagnostic })
	if !ok {
		return
	}
	var ds []diag.Diagnostic
	if d := guard("go facts", "", "", func() { ds = imp.CheckFacts() }); d != nil {
		s.bug(*d)
		return
	}
	s.diags.Add(ds...)
	if len(ds) == 0 {
		s.cache.Facts, s.goLearned = s.goKey, true
	}
}

// eraseEnv turns on the experiment of Go that Go.erasing needs.
const eraseEnv = "GOEXPERIMENT=runtimesecret"

// buildEnv is the environment of the go command that builds the program. It
// differs from that of the importer, for which a Go experiment would change
// nothing but the keys of its cache.
func (s *session) buildEnv() []string {
	if canErase(target(s.goEnv)) && s.g.erases() {
		return append(slices.Clone(s.goEnv), eraseEnv)
	}
	return s.goEnv
}

// canErase reports whether runtime/secret erases on a platform. Elsewhere it
// only runs the function it is given.
func canErase(goos, goarch string) bool {
	return goos == "linux" && (goarch == "amd64" || goarch == "arm64")
}

// erases reports whether a module of the program uses Go.erasing. Only
// wrappers can, and always as a member of Std.Go, so their text tells: a
// comment that mentions it costs a build with the experiment. nix/program.nix
// decides the same way.
func (g *graph) erases() bool {
	for _, m := range g.mods {
		if (m.std || m.lib) && m.module != types.GoModule && bytes.Contains(m.src, []byte(".erasing")) {
			return true
		}
	}
	return false
}

// isLocalGo reports whether a Go import path names a package of the
// project's own module.
func (p *project) isLocalGo(path string) bool {
	return inModule(path, p.modPath)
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
