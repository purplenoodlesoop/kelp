package driver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"kelp/internal/check"
	"kelp/internal/diag"
	"kelp/internal/syntax"
)

// The check step gets a project's modules as nix/sources.nix writes them, and
// must say exactly what kelp check does of the directory: the same errors, in
// the same order, with the same text and places.

// nixSources gives what nix/sources.nix makes of each directory.
func nixSources(t *testing.T, dirs []string) []string {
	t.Helper()
	nix, err := filepath.Abs("../../nix")
	if err != nil {
		t.Fatal(err)
	}
	// Read here too, so that go test knows that the result depends on it.
	if _, err := os.ReadFile(filepath.Join(nix, "sources.nix")); err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(t.TempDir(), "dirs.json")
	data, _ := json.Marshal(dirs)
	writeFile(t, input, string(data))
	eval := func(args ...string) []byte {
		cmd := exec.Command("nix-instantiate", append([]string{"--store", "dummy://", "--eval", "--strict",
			"--argstr", "library", os.Getenv(nixLib), "--argstr", "nix", nix, "--argstr", "input", input}, args...)...)
		var errs bytes.Buffer
		cmd.Stderr = &errs
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("nix-instantiate: %v\n%s", err, errs.String())
		}
		return out
	}
	// A text that is not UTF-8 has no JSON, so all are one text with their lengths.
	const expr = `{ library, nix, input }:
let
  lib = import (/. + library);
  sources = import (/. + nix + "/sources.nix") { inherit lib; };
in
lib.concatMapStrings (dir: let s = sources (/. + dir); in "${toString (builtins.stringLength s)}\n${s}") (lib.importJSON (/. + input))
`
	all := string(eval("--raw", "--expr", expr))
	var out []string
	for range dirs {
		line, rest, _ := strings.Cut(all, "\n")
		var n int
		if _, err := fmt.Sscan(line, &n); err != nil || n > len(rest) {
			t.Fatalf("nix-instantiate wrote %.80q", all)
		}
		out, all = append(out, rest[:n]), rest[n:]
	}
	return out
}

// verdict is what a check says, and the status it ends with.
type verdict struct {
	code        int
	json, human string
}

// checkedWhole is what a check from nothing says of a directory, with the Go
// packages of the program and the modules of the compiler that it uses.
func checkedWhole(t *testing.T, opt Options, dir string) (v verdict, goPaths, shipped []string) {
	t.Helper()
	opt.Dir, opt.NoCache = dir, true
	s, err := newSession(context.Background(), &opt, modeCheck)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.compile([]string{"."}); err != nil {
		t.Fatal(err)
	}
	ds := s.finish()
	noteUnknownToGit(ds)
	switch {
	case s.internal.Load():
		v.code = 2
	case diag.HasErrors(ds):
		v.code = 1
	}
	var lines, human bytes.Buffer
	if err := diag.WriteJSON(&lines, ds); err != nil {
		t.Fatal(err)
	}
	if v.code > 0 { // a step that succeeds says nothing
		if err := diag.WriteHuman(&human, ds, diag.HumanOptions{Source: SourceLoader(s.opt)}); err != nil {
			t.Fatal(err)
		}
	}
	v.json, v.human = lines.String(), human.String()
	if s.g == nil { // a project without modules
		return v, nil, nil
	}
	for _, name := range s.g.order {
		if isShipped(name) {
			shipped = append(shipped, name)
		}
	}
	return v, s.goPaths, shipped
}

// checkedByStep is what the check step says of the sources that Nix gives it.
// goDir has the rest of the project.
func checkedByStep(t *testing.T, opt Options, sources, goDir string, goPaths, used []string) verdict {
	t.Helper()
	shipped, err := shippedOnce()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "sources")
	writeFile(t, file, sources)
	args := []string{"check", "--source", file, "--project", goDir}
	known := []string{"known", "--project", goDir}
	inputs := append([]string{"go-packages"}, goPaths...)
	if len(goPaths) > 0 {
		err := filepath.WalkDir(goDir, func(path string, e fs.DirEntry, err error) error {
			if err != nil || e.IsDir() {
				return err
			}
			data, err := os.ReadFile(path)
			rel, _ := filepath.Rel(goDir, path)
			inputs = append(inputs, rel, string(data))
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		g := runOnce(t, inputs, "", "", func(out string) []string {
			return append([]string{"go-packages", "--out", out, "--std", shipped.dir, "--project", goDir, "--"}, goPaths...)
		})
		if g.code != 0 {
			t.Fatalf("the go-packages step ends with %d and says\n%s", g.code, g.text)
		}
		args = append(args, "--go-packages", g.dir)
		known = append(known, "--go-packages", g.dir)
	}
	k := &stepResult{dir: filepath.Join(dir, "known")}
	knownArgs := func(out string) []string { return append(append(slices.Clone(known), "--out", out), used...) }
	if opt.fe == nil {
		k = runOnce(t, append(append(inputs, "known"), used...), "", "", knownArgs)
	} else if st, err := parseModuleStep(knownArgs(k.dir)); err != nil {
		t.Fatal(err)
	} else {
		k.code = st.run(context.Background(), &opt)
	}
	if k.code != 0 {
		t.Fatal(k.text)
	}
	args = append(args, "--known", k.dir)
	run := func(more ...string) (int, string, string) {
		out := filepath.Join(dir, fmt.Sprint("out", len(more)))
		st, err := parseModuleStep(append(append(slices.Clone(args), "--out", out), more...))
		if err != nil {
			t.Fatal(err)
		}
		var said bytes.Buffer
		opt := opt
		opt.Stdout, opt.Stderr = &said, &said
		code := st.run(context.Background(), &opt)
		data, err := os.ReadFile(filepath.Join(out, errorsFile))
		if err != nil {
			t.Fatal(err, said.String())
		}
		return code, string(data), said.String()
	}
	v := verdict{}
	v.code, v.json, v.human = run()
	if code, lines, said := run("--report"); code != 0 || said != "" || lines != v.json {
		t.Errorf("with --report the step ends with %d, says %q and writes\n%s\nand without it\n%s", code, said, lines, v.json)
	}
	return v
}

// goSideOf copies what is no module, as goProjectFor of nix/program.nix does.
func goSideOf(t *testing.T, dir string) string {
	t.Helper()
	to := t.TempDir()
	err := filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case e.IsDir() && path != dir && strings.HasPrefix(e.Name(), "_"):
			return filepath.SkipDir
		case !e.Type().IsRegular() || strings.HasSuffix(path, ".kelp"):
			return nil
		}
		data, err := os.ReadFile(path)
		if err == nil {
			rel, _ := filepath.Rel(dir, path)
			writeFile(t, filepath.Join(to, rel), string(data))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return to
}

func compareChecks(t *testing.T, opt Options, what, dir, sources, goDir string) verdict {
	t.Helper()
	want, goPaths, used := checkedWhole(t, opt, dir)
	got := checkedByStep(t, opt, sources, goDir, goPaths, used)
	if got != want {
		t.Errorf("%s: the step ends with %d and says\n%s%s\nkelp check ends with %d and says\n%s%s", what,
			got.code, got.human, got.json, want.code, want.human, want.json)
	}
	return want
}

// restructure adds, removes or breaks a module as a whole.
func restructure(r *rand.Rand, files map[string]string) (map[string]string, string) {
	out := maps.Clone(files)
	names := slices.Sorted(maps.Keys(files))
	name := names[r.Intn(len(names))]
	other := strings.TrimSuffix(names[r.Intn(len(names))], ".kelp")
	switch r.Intn(6) {
	case 0:
		delete(out, name)
		return out, "remove " + name
	case 1:
		out["New.kelp"] = fmt.Sprintf("import %s\n\nInt fresh(Int n) {\n  n + %d\n}\n", other, r.Intn(9))
		return out, "add New.kelp, which imports " + other
	case 2: // often a cycle
		out[name] = "import " + other + "\n" + out[name]
		return out, name + " imports " + other
	case 3:
		out[name] = "import Nowhere.AtAll\n" + out[name]
		return out, name + " imports what is not there"
	case 4:
		at := r.Intn(len(out[name]))
		out[name] = out[name][:at]
		return out, "cut " + name
	}
	// An effect that is missing at the end of a way through modules.
	out["WayA.kelp"] = "effect Ask {\n  Int ask()\n}\n\nInt first[Ask]() {\n  Ask.ask()\n}\n"
	out["WayB.kelp"] = "import WayA\n\nInt second() {\n  WayA.first()\n}\n"
	out["WayC.kelp"] = "import WayB\n\nInt third() {\n  WayB.second()\n}\n"
	return out, "an effect that nobody handles"
}

func TestNixStepsCheckAfterEdits(t *testing.T) {
	needNix(t)
	seeds, edits := 3, 40
	if s := os.Getenv("KELP_FUZZ_EDITS"); s != "" {
		fmt.Sscan(s, &seeds, &edits)
	}
	for seed := range seeds {
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			t.Parallel()
			r := rand.New(rand.NewSource(int64(seed)))
			root := t.TempDir()
			now, good, version := nixProject(), nixProject(), 0
			var dirs, log []string
			var versions []func(dir string)
			// The next edit depends on whether the last was right, which only a
			// check tells, so kelp check runs here with a cache first.
			kept := t.TempDir()
			for i := range edits {
				what := "nothing"
				switch n := r.Intn(10); {
				case i == 0:
				case n == 0:
					version = 1 - version
					what = fmt.Sprintf("the Go file becomes version %d", version)
				case n < 4:
					now, what = restructure(r, now)
				default:
					now, what = mutate(r, now)
				}
				log = append(log, what)
				dir := filepath.Join(root, fmt.Sprint(i))
				files, v := now, version
				write := func(dir string) {
					writeFile(t, filepath.Join(dir, "other", "other.go"), goVerdicts[v])
					writeProject(t, dir, files)
				}
				write(kept)
				write(dir)
				dirs, versions = append(dirs, dir), append(versions, write)
				ds, err := Check(context.Background(), &Options{Dir: kept, exeFP: "test"}, []string{"."})
				if err != nil {
					t.Fatal(err)
				}
				if !diag.HasErrors(ds) {
					good = now
				} else if r.Intn(3) > 0 {
					now = good // it is mended
				}
			}
			right, many := 0, 0
			whole := t.TempDir() // keeps what is known of Go's packages, and no more
			for i, sources := range nixSources(t, dirs) {
				versions[i](whole)
				want := compareChecks(t, Options{}, fmt.Sprintf("edit %d, %s", i, log[i]), whole, sources, goSideOf(t, dirs[i]))
				if want.code == 0 {
					right++
				}
				if strings.Count(want.json, "\n") > 1 {
					many++
				}
				if t.Failed() {
					return
				}
			}
			t.Logf("%d edits, %d of them right, %d with several errors", edits, right, many)
			if right < edits/10 || right > edits*9/10 {
				t.Errorf("the edits test little: %d of %d are right", right, edits)
			}
		})
	}
}

// Every case and example of the repository, most of which are there for an error.
func TestNixStepsCheckCases(t *testing.T) {
	needNix(t)
	t.Setenv(importCacheEnv, t.TempDir())
	root := t.TempDir()
	var names, dirs []string
	for _, pattern := range []string{"../../tests/*/case.json", "../../examples/*/go.mod"} {
		found, _ := filepath.Glob(pattern)
		if len(found) == 0 {
			t.Fatalf("no file is named %s", pattern)
		}
		for _, f := range found {
			from, dir := filepath.Dir(f), filepath.Join(root, fmt.Sprint(len(dirs)))
			var c struct{ Lib, GoMod string }
			if data, err := os.ReadFile(filepath.Join(from, "case.json")); err == nil {
				if err := json.Unmarshal(data, &c); err != nil {
					t.Fatal(err)
				}
			}
			if c.Lib != "" {
				continue // its library stands in for the one that ships
			}
			if c.GoMod == "" {
				c.GoMod = "module example.org/e2e\n\ngo 1.23\n"
			}
			if err := os.CopyFS(dir, os.DirFS(from)); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(dir, "go.mod")); err != nil {
				writeFile(t, filepath.Join(dir, "go.mod"), c.GoMod)
			}
			names, dirs = append(names, from), append(dirs, dir)
		}
	}
	var wrong atomic.Int32
	all := nixSources(t, dirs)
	parallel(len(dirs), 4, func(i int) {
		if compareChecks(t, Options{}, names[i], dirs[i], all[i], goSideOf(t, dirs[i])).code != 0 {
			wrong.Add(1)
		}
	})
	t.Logf("%d projects, %d of them with errors", len(dirs), wrong.Load())
	if wrong.Load() < 20 {
		t.Errorf("only %d projects have errors", wrong.Load())
	}
}

// panicking is a compiler that fails to check the module Panics.
type panicking struct{ realFrontend }

func (p panicking) Check(cfg *check.Config, m *syntax.Module) (*check.Result, []diag.Diagnostic) {
	if cfg.Module == "Panics" {
		panic("a mistake")
	}
	return p.realFrontend.Check(cfg, m)
}

// Files that lie or are named as few projects have them.
func TestNixStepsCheckLayouts(t *testing.T) {
	needNix(t)
	const right, wrong = "Int one = 1\n", "Int one = \"\"\n"
	for _, c := range []struct {
		name  string
		files map[string]string
		links map[string]string
		// uses is a package that the project uses.
		uses map[string]string
		fe   frontend
		code int
	}{
		{name: "nothing", code: 0},
		{name: "empty", files: map[string]string{"A.kelp": ""}, code: 0},
		{name: "no line end", files: map[string]string{"A.kelp": "Int one = 1", "B.kelp": "import A"}, code: 0},
		{name: "directories", files: map[string]string{"A.kelp": "import B.C.D\n", "B.kelp": right, "B/C/D.kelp": wrong}, code: 1},
		{name: "the order of a file and a directory", files: map[string]string{"A.kelp": wrong, "A/B.kelp": wrong, "AB.kelp": wrong, "A0/C.kelp": wrong}, code: 1},
		{name: "names of no module", files: map[string]string{"a.kelp": wrong, "lower/B.kelp": wrong, "A-b.kelp": wrong, "Std/Own.kelp": wrong, "Lib/Own.kelp": wrong, "Rt/A.kelp": wrong, ".kelp": wrong, "Ä.kelp": wrong}, code: 1},
		{name: "directories nobody looks into", files: map[string]string{"A.kelp": right, "_kelp/B.kelp": wrong, ".git/C.kelp": wrong, "testdata/D.kelp": wrong, "vendor/x/E.kelp": wrong, "In/vendor/F.kelp": wrong, "In/_x/G.kelp": wrong}, code: 0},
		{name: "another project", files: map[string]string{"A.kelp": right, "Sub/go.mod": "module sub\n", "Sub/B.kelp": wrong, "Sub/In/C.kelp": wrong}, code: 0},
		{name: "another project, imported", files: map[string]string{"A.kelp": "import Sub.In.C\n", "Sub/go.mod": "module sub\n", "Sub/B.kelp": wrong, "Sub/In/C.kelp": wrong}, code: 1},
		{name: "another spelling", files: map[string]string{"A.kelp": "import Users.store\nimport users.Store\nimport Users.STORE\n", "Users/Store.kelp": right}, code: 1},
		{name: "missing", files: map[string]string{"A.kelp": "import B\nimport Std.Nothing\nimport Lib.Nothing\n"}, code: 1},
		{name: "cycle", files: map[string]string{"A.kelp": "import B\n", "B.kelp": "import C\n", "C.kelp": "import A\n", "D.kelp": "import A\n\n" + wrong, "E.kelp": wrong}, code: 1},
		{name: "itself", files: map[string]string{"A.kelp": "import A\n"}, code: 1},
		{name: "not UTF-8", files: map[string]string{"A.kelp": "// \xff\xfe\nString s = \"\xc3\x28\"\n", "B.kelp": wrong}, code: 1},
		{name: "ends of lines", files: map[string]string{"A.kelp": "Int one = 1\r\nInt two = \"\"\r\n"}, code: 1},
		{name: "syntax", files: map[string]string{"A.kelp": "Int one( {\n", "B.kelp": "import A\n\nInt two = A.one\n", "C.kelp": wrong}, code: 1},
		{name: "numbers in a text", files: map[string]string{"A.kelp": "// 6 9\n6 9\nB.kelp" + wrong}, code: 1},
		{name: "a link", files: map[string]string{"A.kelp": "import B\n", "lower/x": wrong}, links: map[string]string{"B.kelp": "lower/x"}, code: 1},
		{name: "a package", files: map[string]string{"A.kelp": "import P\n\nInt two = P.one\n"}, uses: map[string]string{"P.kelp": right}, code: 0},
		{name: "a wrong package", files: map[string]string{"A.kelp": "import P\n\nInt two = \"\"\n"}, uses: map[string]string{"P.kelp": "import A\n\n" + wrong}, code: 1},
		{name: "a name taken twice", files: map[string]string{"A.kelp": right, "P/Q.kelp": right}, uses: map[string]string{"P/Q.kelp": right}, code: 1},
		{name: "a mistake of the compiler", files: map[string]string{"A.kelp": right, "Panics.kelp": right, "Z.kelp": "import Panics\n\n" + wrong}, fe: panicking{}, code: 2},
		{name: "a warning", files: map[string]string{"A.kelp": "import Std.Array\n\nInt f(Int n) {\n  match n {\n    _ -> 1,\n    2 -> 3\n  }\n}\n"}, code: -1},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			writeFile(t, filepath.Join(dir, "go.mod"), "module example.org/p\n\ngo 1.23\n")
			for name, text := range c.files {
				writeFile(t, filepath.Join(dir, filepath.FromSlash(name)), text)
			}
			for name, to := range c.links {
				if err := os.Symlink(to, filepath.Join(dir, name)); err != nil {
					t.Fatal(err)
				}
			}
			// Not nil, which would mean those of the environment.
			opt := Options{fe: c.fe, packages: []string{}}
			if c.uses != nil {
				pkg := t.TempDir()
				writeFile(t, filepath.Join(pkg, "go.mod"), "module example.org/used\n\ngo 1.23\n")
				for name, text := range c.uses {
					writeFile(t, filepath.Join(pkg, filepath.FromSlash(name)), text)
				}
				opt.packages = append(opt.packages, pkg)
			}
			want := compareChecks(t, opt, c.name, dir, nixSources(t, []string{dir})[0], goSideOf(t, dir))
			if c.code >= 0 && want.code != c.code {
				t.Errorf("kelp check ends with %d:\n%s", want.code, want.human)
			}
		})
	}
}

// What is wrong with a Go package stands with the other errors, at its import.
func TestNixStepsCheckGoErrors(t *testing.T) {
	needNix(t)
	if _, err := exec.LookPath("cc"); err != nil {
		t.Skip("no C compiler")
	}
	t.Setenv("CGO_ENABLED", "1")
	t.Setenv(importCacheEnv, t.TempDir())
	const inBody = "package bad\n\nfunc F() int {\n\treturn \"x\"\n}\n"
	for _, c := range []struct {
		name string
		path string // the package imported, example.org/p/bad unless it is another
		mod  string // more of go.mod
		go_  map[string]string
		// extra is what only a compilation finds, so the check from nothing does not.
		extra string
		// stops says whether a build of a program ends before its modules.
		stops bool
	}{
		{name: "right", go_: map[string]string{"bad/a.go": "package bad\n\nfunc F() int { return 1 }\n"}},
		{name: "a declaration", go_: map[string]string{"bad/a.go": "package bad\n\nfunc F() Nope { return 1 }\n"}, stops: true},
		{name: "a body", go_: map[string]string{"bad/a.go": inBody}, stops: true,
			extra: `Go package "example.org/p/bad" does not compile: bad/a.go:4:9: cannot use "x" (untyped string constant) as int value in return statement`},
		{name: "a body below", go_: map[string]string{"low/a.go": strings.Replace(inBody, "bad", "low", 1), "bad/a.go": "package bad\n\nimport \"example.org/p/low\"\n\nfunc F() int { return low.F() }\n"}, stops: true,
			extra: `Go package "example.org/p/bad" does not compile: dependency example.org/p/low: low/a.go:4:9: cannot use "x" (untyped string constant) as int value in return statement`},
		{name: "syntax", go_: map[string]string{"bad/a.go": "package bad\n\nfunc F( {\n"}, stops: true},
		{name: "two packages", go_: map[string]string{"bad/a.go": "package bad\n", "bad/b.go": "package other\n"}, stops: true},
		{name: "a program", go_: map[string]string{"bad/a.go": "package main\n\nfunc main() {}\n"}},
		{name: "not there", stops: true},
		{name: "not in the standard library", path: "stringz", stops: true},
		{name: "not in go.mod", path: "example.net/other/x", stops: true},
		{name: "not in go.mod, below", go_: map[string]string{"bad/a.go": "package bad\n\nimport \"example.net/other/x\"\n\nfunc F() int { return x.Y }\n"}, stops: true},
		{name: "not in vendor", path: "example.net/other/x", mod: "\nrequire example.net/other v1.0.0\n",
			go_: map[string]string{"vendor/modules.txt": "# example.net/other v1.0.0\n## explicit\n"}, stops: true},
		{name: "a vendor directory of another go.mod", path: "example.net/other/x", mod: "\nrequire example.net/other v1.0.0\n",
			go_: map[string]string{"vendor/modules.txt": "# example.net/more v1.0.0\n## explicit\n"}, stops: true},
		{name: "no go.sum", path: "example.net/other/x", mod: "\nrequire example.net/other v1.0.0\n", stops: true},
		{name: "a header", go_: map[string]string{"bad/a.go": "package bad\n\n// #include <nothere.h>\nimport \"C\"\n\nfunc F() int { return int(C.zork()) }\n"}, stops: true},
		{name: "a name of C", go_: map[string]string{"bad/a.go": "package bad\n\n// int one(void);\nimport \"C\"\n\nfunc F() int { return int(C.two()) }\n"}, stops: true},
		{name: "C code", go_: map[string]string{"bad/a.go": "package bad\n\n// int one(void);\nimport \"C\"\n\nfunc F() int { return int(C.one()) }\n", "bad/b.c": "int one(void) { return nothere; }\n"}, stops: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			path := c.path
			if path == "" {
				path = "example.org/p/bad"
			}
			files := map[string]string{
				"go.mod":     "module example.org/p\n\ngo 1.23\n" + c.mod,
				"Uses.kelp":  "import go \"strings\" as Strings\nimport go \"" + path + "\" as Bad\n\nInt used[Go]() {\n  Bad.F()\n}\n\nString upper(String s) {\n  Strings.ToUpper(s)\n}\n",
				"Also.kelp":  "import go \"" + path + "\" as Bad\n\nInt one = 1\n",
				"Wrong.kelp": "import Uses\n\nInt one = \"\"\n",
			}
			maps.Copy(files, c.go_)
			for name, text := range files {
				writeFile(t, filepath.Join(dir, filepath.FromSlash(name)), text)
			}
			opt := Options{packages: []string{}}
			want, goPaths, used := checkedWhole(t, opt, dir)
			goDir := goSideOf(t, dir)
			got := checkedByStep(t, opt, nixSources(t, []string{dir})[0], goDir, goPaths, used)
			// The project lies elsewhere for the steps, and some messages say where.
			places := strings.NewReplacer(goDir, "PROJECT", dir, "PROJECT")
			read := func(v verdict) []string {
				return strings.Split(strings.TrimSpace(places.Replace(v.json)), "\n")
			}
			extra := 0
			rest := slices.DeleteFunc(read(got), func(line string) bool {
				quoted, _ := json.Marshal(c.extra)
				if c.extra == "" || !strings.Contains(line, strings.Trim(string(quoted), `"`)) {
					return false
				}
				extra++
				for _, at := range []string{`"file":"Uses.kelp","start":{"offset":41,"line":2,`, `"file":"Also.kelp","start":{"offset":10,"line":1,`} {
					if strings.Contains(line, at) {
						return true
					}
				}
				t.Errorf("not at an import: %s", line)
				return true
			})
			if whole := read(want); !slices.Equal(rest, whole) {
				t.Errorf("the step says\n%s\na check from nothing\n%s", strings.Join(rest, "\n"), strings.Join(whole, "\n"))
			}
			if c.extra != "" && extra != 2 {
				t.Errorf("%d of 2 errors of the compilation:\n%s", extra, got.json)
			}
			if got.code != 1 {
				t.Errorf("the check ends with %d", got.code)
			}

			packages := filepath.Join(t.TempDir(), "found")
			shipped, err := shippedOnce()
			if err != nil {
				t.Fatal(err)
			}
			step(t, "", "", append([]string{"go-packages", "--out", packages, "--std", shipped.dir, "--project", goDir, "--"}, goPaths...)...)
			var said bytes.Buffer
			code := Main([]string{"compile-module", "go-checked", "--out", filepath.Join(t.TempDir(), "out"), "--go-packages", packages, "--project", goDir}, &said, &said)
			if stops := code != 0; stops != c.stops {
				t.Errorf("the go-checked step ends with %d:\n%s", code, said.String())
			}
		})
	}
}

// What the machine is to blame for is no property of the project, and is not
// written down as one.
func TestGoErrorsOfTheMachine(t *testing.T) {
	for text, want := range map[string]bool{
		"# p\nwrite $WORK/b001/_pkg_.a: no space left on device":        true,
		"# p\ncompile: signal: killed":                                  true,
		"fork/exec /bin/compile: resource temporarily unavailable":      true,
		"# p\np/a.go:3:1: internal compiler error: bad":                 true,
		"# p\np/a.go:2:1: undefined: signal":                            false,
		"# p\np/a.go:3:11: fatal error: 'nothere.h' file not found":     false,
		"no required module provides package example.net/x; to add it:": false,
	} {
		if got := machineFault.MatchString(text); got != want {
			t.Errorf("%q: the machine's fault: %v", text, got)
		}
	}
}
