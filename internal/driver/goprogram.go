package driver

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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
	s.goKey = goEnvKey(s.proj, s.goEnv, s.goPaths)
	if len(s.goPaths) == 0 || !slices.ContainsFunc(s.goPaths, func(p string) bool { return !s.proj.isStdGo(p) }) {
		return // the standard library works without C
	}
	if !mayUseC(os.Environ()) {
		return
	}
	rec := s.cache.Cgo
	if s.noCache || s.goKey == "" || rec == nil || rec.Key != s.goKey {
		needs, ok := s.needsCgo()
		if !ok {
			return // the importer reports what is wrong
		}
		rec = &cgoRecord{Key: s.goKey, Needs: needs}
		s.cache.Cgo, s.goLearned = rec, true
	}
	if rec.Needs {
		s.goEnv = withCgo(s.goEnv, os.Environ())
		s.goKey = goEnvKey(s.proj, s.goEnv, s.goPaths)
	}
}

// needsCgo asks the go command whether a package outside the standard library
// that the program imports, directly or not, has files that use C.
func (s *session) needsCgo() (needs, ok bool) {
	args := append([]string{"list", "-e", "-deps", "-f", "{{if and .CgoFiles (not .Standard)}}{{.ImportPath}}{{end}}", "--"}, s.goPaths...)
	cmd := exec.CommandContext(s.ctx, "go", args...)
	cmd.Dir = s.proj.root
	cmd.Env = append(withCgo(s.goEnv, nil), "GOPROXY=off")
	out, err := cmd.Output()
	if err != nil {
		return false, false
	}
	return len(bytes.TrimSpace(out)) > 0, true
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
