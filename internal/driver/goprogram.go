package driver

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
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

// goProgram finds out what the program's Go packages need.
func (s *session) goProgram() {
	s.goPaths = s.g.allGoPaths()
	if s.goImportCache != "" {
		return // the go-packages step has found out the rest
	}
	if len(s.goPaths) == 0 || !slices.ContainsFunc(s.goPaths, func(p string) bool { return !s.proj.isStdGo(p) }) {
		return // the standard library works without C
	}
	if !mayUseC(os.Environ()) {
		return
	}
	// The importer reports what is wrong with the packages.
	if needs, ok := s.usingC(); ok && len(needs) > 0 {
		s.goEnv = withCgo(s.goEnv, os.Environ())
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

// checkFacts reports what is wrong in the project's kelp.facts.
func (s *session) checkFacts() {
	if _, err := os.Stat(filepath.Join(s.proj.root, goimport.FactsFileName)); err != nil {
		return
	}
	if s.factsChecked {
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
