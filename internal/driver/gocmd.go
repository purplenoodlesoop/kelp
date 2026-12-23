package driver

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"kelp/internal/diag"
	"os/signal"
	"syscall"
)

// The go command runs with a clean environment (doc/decisions-driver.md,
// "The go command"): only the variables in goEnvPass are taken from the
// process environment, and goEnvFixed is always set, so that a user's
// GOFLAGS, go.work or cgo setup cannot change what the compiler builds. The
// platform it builds for is the user's to choose, as with Go.
var goEnvPass = []string{
	"PATH", "HOME", "USER", "LOGNAME", "TMPDIR", "XDG_CACHE_HOME",
	"GOROOT", "GOPATH", "GOCACHE", "GOMODCACHE",
	"GOOS", "GOARCH", "GOARM", "GOARM64", "GOAMD64",
}

var goEnvFixed = []string{
	"GOENV=off",  // ignore "go env -w" settings, GOFLAGS among them
	"GOFLAGS=",   // no extra flags
	"GOWORK=off", // the project's go.mod alone decides dependencies
	"GO111MODULE=on",
	"CGO_ENABLED=0",     // withCgo changes it when a package needs C
	"GOPROXY=off",       // SPEC.md: kelp never downloads modules
	"GOTOOLCHAIN=local", // Nix pins the toolchain
}

// cleanGoEnv builds the go command's environment from environ.
func cleanGoEnv(environ []string) []string {
	var env []string
	for _, kv := range environ {
		k, _, ok := strings.Cut(kv, "=")
		if ok && slices.Contains(goEnvPass, k) {
			env = append(env, kv)
		}
	}
	env = append(env, goEnvFixed...)
	slices.Sort(env)
	return env
}

// envValue is the value of a variable in environ, "" when it is not set.
func envValue(environ []string, name string) string {
	v := ""
	for _, kv := range environ {
		if k, x, _ := strings.Cut(kv, "="); k == name {
			v = x
		}
	}
	return v
}

// target is the platform the go command builds for in an environment.
func target(environ []string) (goos, goarch string) {
	if goos = envValue(environ, "GOOS"); goos == "" {
		goos = runtime.GOOS
	}
	if goarch = envValue(environ, "GOARCH"); goarch == "" {
		goarch = runtime.GOARCH
	}
	return goos, goarch
}

// mayUseC reports whether a program that needs C is built with it. As for
// the go command, CGO_ENABLED decides, and without it a program for another
// platform gets C only when CC names a compiler for that.
func mayUseC(environ []string) bool {
	if v := envValue(environ, "CGO_ENABLED"); v != "" {
		return v != "0"
	}
	goos, goarch := target(environ)
	return goos == runtime.GOOS && goarch == runtime.GOARCH || envValue(environ, "CC") != ""
}

// goBuild runs "go build" for gen/<pkg> in the project root.
//
// A release and what only runs tests are linked without the symbol table and the
// data for debuggers, about 30 MB of a large one. A crash names its place all
// the same: the runtime has a table of its own for that. A release also does not
// name the directories it was built in and that of the Go toolchain, which Nix
// would otherwise install along with it.
func (s *session) goBuild(pkg, output string) error {
	s.tm.start("go build")
	defer s.tm.stop()
	if err := os.MkdirAll(filepath.Dir(output), 0o755); err != nil {
		return err
	}
	target := "./" + s.proj.outRel + "/gen/" + pkg
	args := []string{"build", "-buildvcs=false", "-o", output}
	if s.opt.Release {
		args = append(args, "-trimpath")
	}
	if s.opt.Release || s.runner() {
		args = append(args, "-ldflags="+strings.Join(withoutSymbols, " "))
	}
	cmd := exec.CommandContext(s.ctx, "go", append(args, target)...)
	cmd.Dir = s.proj.root
	cmd.Env = s.buildEnv()
	return s.goOutput(cmd)
}

var withoutSymbols = []string{"-s", "-w"}

// goOutput runs a go command that compiles generated code and reports what it
// says as diagnostics.
func (s *session) goOutput(cmd *exec.Cmd) error {
	var outb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &outb, &outb
	err := cmd.Run()
	if err == nil {
		return nil
	}
	if s.ctx.Err() != nil {
		return s.ctx.Err()
	}
	var ee *exec.ExitError
	if !errors.As(err, &ee) {
		s.diags.Add(diag.Errorf(CodeGoCommand, diag.Span{}, "cannot run the go command: %v", err).
			WithNote("the project's development shell has it: \"nix develop\""))
		return nil
	}
	gen, rel := s.genDir(), s.proj.outRel+"/gen/"
	if s.library != nil {
		r, _ := filepath.Rel(s.library.root, gen)
		rel = filepath.ToSlash(r) + "/"
	}
	ds, bug := goBuildDiags(outb.String(), gen, rel, s.knownFiles())
	if bug {
		s.internal.Store(true)
	}
	s.diags.Add(ds...)
	return nil
}

func (s *session) knownFiles() map[string]bool {
	r := map[string]bool{}
	for _, m := range s.g.mods {
		r[m.file] = true
	}
	return r
}

var goErrLine = regexp.MustCompile(`^(\S+?\.(?:go|kelp)):(\d+)(?::(\d+))?: (.*)$`)

// goBuildDiags turns go build's output into diagnostics. An error located
// in generated code, directly or through a //line directive, means the
// compiler produced invalid Go: it is reported as a compiler bug
// (CodeGoBuild) at the Kelp location, with the generated location as a
// related span. Anything else (a missing Go dependency, a broken go.mod)
// is reported once with go's full output (CodeGoCommand). gen is the directory
// of the generated code, and genRel the same relative to where go ran.
func goBuildDiags(output, gen, genRel string, kelpFiles map[string]bool) ([]diag.Diagnostic, bool) {
	var ds []diag.Diagnostic
	idx := &lineIndex{gen: gen, cache: map[string][]lineMap{}}
	sc := bufio.NewScanner(strings.NewReader(output))
	for sc.Scan() {
		m := goErrLine.FindStringSubmatch(strings.TrimSpace(sc.Text()))
		if m == nil {
			continue
		}
		file, msg := m[1], m[4]
		ln, _ := strconv.Atoi(m[2])
		col, _ := strconv.Atoi(m[3])
		var kelpSpan, goSpan diag.Span
		switch {
		case strings.HasSuffix(file, ".go"):
			rel := cleanRel(file)
			if !strings.HasPrefix(rel, genRel) {
				continue
			}
			goSpan = spanAt(rel, ln, col)
			kelpSpan = idx.toKelp(strings.TrimPrefix(rel, genRel), ln, col, kelpFiles)
		case strings.HasSuffix(file, ".kelp"):
			kelpSpan = spanAt(matchKelpFile(file, kelpFiles), ln, col)
			if g, ok := idx.toGo(kelpSpan); ok {
				goSpan = spanAt(genRel+g.file, g.line, col)
			}
		}
		primary := kelpSpan
		if primary.File == "" {
			primary = goSpan
		}
		d := diag.Errorf(CodeGoBuild, primary, "go build rejected the generated code: %s", msg).
			WithNote("this is a bug in the compiler, not in your program; please report it with this message")
		if goSpan.File != "" && goSpan != primary {
			d = d.WithRelated(goSpan, "generated code")
		}
		ds = append(ds, d)
	}
	if len(ds) > 0 {
		return ds, true
	}
	out := strings.TrimSpace(output)
	d := diag.Errorf(CodeGoCommand, diag.Span{File: "go.mod"}, "go build failed:\n%s", out)
	if strings.Contains(out, "GOPROXY=off") || strings.Contains(out, "go.sum") || strings.Contains(out, "no required module") {
		d = d.WithNote("kelp downloads no modules: run \"nix run .#deps\" after a new import, and \"go mod download\" to fetch what go.sum lists")
	}
	return []diag.Diagnostic{d}, false
}

func spanAt(file string, line, col int) diag.Span {
	if col == 0 {
		col = 1
	}
	p := diag.Pos{Line: line, Col: col}
	return diag.Span{File: file, Start: p, End: p}
}

// cleanRel normalizes a path printed by go ("./_kelp/gen/Main/x.go").
func cleanRel(f string) string { return path.Clean(filepath.ToSlash(f)) }

// matchKelpFile maps a .kelp path printed by go (relative to wherever the
// //line directive pointed, "../../Main.kelp") to a known span file name.
func matchKelpFile(f string, known map[string]bool) string {
	f = filepath.ToSlash(f)
	for strings.HasPrefix(f, "../") || strings.HasPrefix(f, "./") {
		_, f, _ = strings.Cut(f, "/")
	}
	if known[f] {
		return f
	}
	best := ""
	for k := range known {
		if strings.HasSuffix(f, "/"+k) && len(k) > len(best) {
			best = k
		}
	}
	if best != "" {
		return best
	}
	return f
}

// lineMap is one //line directive of a generated file: generated line
// gen+1 is Kelp line ln of file.
type lineMap struct {
	gen  int
	file string
	line int
}

type lineIndex struct {
	gen   string
	cache map[string][]lineMap
}

var lineDirective = regexp.MustCompile(`^\s*//line (.+?):(\d+)(?::\d+)?\s*$`)

func (x *lineIndex) maps(rel string) []lineMap {
	if ms, ok := x.cache[rel]; ok {
		return ms
	}
	var ms []lineMap
	data, err := os.ReadFile(filepath.Join(x.gen, filepath.FromSlash(rel)))
	if err == nil {
		for i, l := range strings.Split(string(data), "\n") {
			if m := lineDirective.FindStringSubmatch(l); m != nil {
				n, _ := strconv.Atoi(m[2])
				ms = append(ms, lineMap{gen: i + 1, file: m[1], line: n})
			}
		}
	}
	x.cache[rel] = ms
	return ms
}

// toKelp maps a generated position to its Kelp position through the
// nearest //line directive above it.
func (x *lineIndex) toKelp(rel string, line, col int, known map[string]bool) diag.Span {
	var last *lineMap
	for i, m := range x.maps(rel) {
		if m.gen < line {
			last = &x.maps(rel)[i]
		}
	}
	if last == nil {
		return diag.Span{}
	}
	return spanAt(matchKelpFile(last.file, known), last.line+(line-last.gen-1), col)
}

type goPos struct {
	file string
	line int
}

// toGo finds the generated line a Kelp position was emitted at.
func (x *lineIndex) toGo(s diag.Span) (goPos, bool) {
	var files []string
	_ = filepath.WalkDir(x.gen, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".go") {
			if rel, err := filepath.Rel(x.gen, p); err == nil {
				files = append(files, filepath.ToSlash(rel))
			}
		}
		return nil
	})
	slices.Sort(files)
	best, found, dist := goPos{}, false, 0
	for _, f := range files {
		for _, m := range x.maps(f) {
			d := s.Start.Line - m.line
			if d < 0 || found && d >= dist || matchKelpFile(m.file, map[string]bool{s.File: true}) != s.File {
				continue
			}
			best, found, dist = goPos{file: f, line: m.gen + 1 + d}, true, d
		}
	}
	return best, found
}

// runProgram runs a built program with the user's own environment and
// standard streams and returns its exit status.
func (s *session) runProgram(bin string, args []string) (int, error) {
	s.tm.start("run")
	defer s.tm.stop()
	// A signal is for the program to handle (SPEC.md section 15, "Stopping a
	// program"). The terminal sends an interrupt to it as well; a request to
	// terminate is passed on.
	cmd := exec.Command(bin, args...)
	cmd.Dir = s.dir
	cmd.Stdin = s.opt.Stdin
	cmd.Stdout, cmd.Stderr = s.opt.Stdout, s.opt.Stderr
	terms := make(chan os.Signal, 4)
	signal.Notify(terms, syscall.SIGTERM)
	defer signal.Stop(terms)
	err := cmd.Start()
	if err == nil {
		ended := make(chan struct{})
		go func() {
			for {
				select {
				case sig := <-terms:
					cmd.Process.Signal(sig)
				case <-ended:
					return
				}
			}
		}()
		err = cmd.Wait()
		close(ended)
	}
	var ee *exec.ExitError
	switch {
	case err == nil:
		return 0, nil
	case errors.As(err, &ee):
		if code := ee.ExitCode(); code >= 0 {
			return code, nil
		}
		// Killed by a signal: the status that a shell shows.
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return 128 + int(ws.Signal()), nil
		}
		return 1, nil
	}
	return -1, fmt.Errorf("running %s: %w", filepath.Base(bin), err)
}
