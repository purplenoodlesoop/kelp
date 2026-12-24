package driver

import (
	"bufio"
	"bytes"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"kelp/internal/diag"
)

// The go command runs with a clean environment (doc/decisions-driver.md,
// "The go command"): only the variables in goEnvPass are taken from the
// process environment, and goEnvFixed is always set, so that a user's
// GOFLAGS, go.work or cgo setup cannot change what the compiler builds. The
// platform it builds for is the user's to choose, as with Go.
var goEnvPass = []string{
	"PATH", "HOME", "USER", "LOGNAME", "TMPDIR", "XDG_CACHE_HOME",
	"GOROOT", "GOPATH", "GOCACHE", "GOCACHEPROG", "GOMODCACHE",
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

// goBuild runs "go build" for the generated package pkg in the project root and
// writes the binary to the file to.
//
// A release and what only runs tests are linked without the symbol table and the
// data for debuggers, about 30 MB of a large one. A crash names its place all
// the same: the runtime has a table of its own for that. A release also does not
// name the directories it was built in and that of the Go toolchain, which Nix
// would otherwise install along with it.
func (s *session) goBuild(pkg, to string) error {
	args := []string{"build", "-buildvcs=false", "-o", to}
	if s.opt.Release {
		args = append(args, "-trimpath")
	}
	if s.opt.Release || s.runner() {
		args = append(args, "-ldflags="+strings.Join(withoutSymbols, " "))
	}
	cmd := s.stoppable("go", append(args, "./"+genRel+"/"+pkg)...)
	cmd.Dir, cmd.Env = s.proj.root, s.buildEnv()
	return s.goOutput(cmd)
}

// stoppable is a command that is asked to stop when the run is cancelled, and
// killed when it does not. The go command then stops its compilers and deletes
// its temporary files, and a test binary the programs that it started.
func (s *session) stoppable(name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(s.ctx, name, args...)
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 5 * time.Second
	return cmd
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
		s.diags.Add(diag.Errorf(CodeGoCommand, diag.Span{}, "cannot run the go command: %v", err))
		return nil
	}
	ds, bug := goBuildDiags(outb.String(), s.generated(), s.knownFiles())
	if bug {
		s.internal.Store(true)
	}
	s.diags.Add(ds...)
	return nil
}

// generatedCode is where the generated files are for goBuildDiags: below rel, a
// slash-separated path that ends in one, relative to dir, where the go command ran.
type generatedCode struct{ rel, dir string }

func (s *session) generated() generatedCode {
	rel, _ := filepath.Rel(s.proj.root, s.genDir())
	return generatedCode{filepath.ToSlash(rel) + "/", s.proj.root}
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
// is reported once with go's full output (CodeGoCommand).
func goBuildDiags(output string, gen generatedCode, kelpFiles map[string]bool) ([]diag.Diagnostic, bool) {
	var ds []diag.Diagnostic
	idx := &lineIndex{generatedCode: gen, cache: map[string][]lineMap{}}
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
			f, ok := strings.CutPrefix(rel, gen.rel)
			if !ok {
				continue
			}
			goSpan = spanAt(gen.rel+f, ln, col)
			kelpSpan = idx.toKelp(f, ln, col, kelpFiles)
		case strings.HasSuffix(file, ".kelp"):
			kelpSpan = spanAt(matchKelpFile(file, kelpFiles), ln, col)
			if g, ok := idx.toGo(kelpSpan); ok {
				goSpan = spanAt(gen.rel+g.file, g.line, col)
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
		d = d.WithNote("kelp downloads no modules: run \"nix run .#deps\" after a new import")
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
	generatedCode
	cache map[string][]lineMap
}

var lineDirective = regexp.MustCompile(`^\s*//line (.+?):(\d+)(?::\d+)?\s*$`)

func (x *lineIndex) maps(rel string) []lineMap {
	if ms, ok := x.cache[rel]; ok {
		return ms
	}
	var ms []lineMap
	data, err := os.ReadFile(filepath.Join(x.dir, filepath.FromSlash(x.rel+rel)))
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
	best, found, dist := goPos{}, false, 0
	gen := filepath.Join(x.dir, filepath.FromSlash(x.rel))
	_ = filepath.WalkDir(gen, func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() || filepath.Ext(p) != ".go" {
			return nil
		}
		f, _ := filepath.Rel(gen, p)
		f = filepath.ToSlash(f)
		for _, m := range x.maps(f) {
			d := s.Start.Line - m.line
			if d < 0 || found && d >= dist || matchKelpFile(m.file, map[string]bool{s.File: true}) != s.File {
				continue
			}
			best, found, dist = goPos{file: f, line: m.gen + 1 + d}, true, d
		}
		return nil
	})
	return best, found
}
