package tests

import (
	"errors"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

var libraryBench = flag.Bool("librarybench", false, "measure a Kelp filter on the packets of a tunnel")

// TestLibrary builds the libraries of tests/library and has a Go program and a
// C program call them, in both kinds of build.
func TestLibrary(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	t.Setenv("KELP_VERIFY", "1")
	checkFormatting(t, "library", false)
	for _, release := range []bool{false, true} {
		name := "development"
		if release {
			name = "release"
		}
		t.Run(name, func(t *testing.T) {
			proj := t.TempDir()
			copyTree(t, "library", proj, nil)
			tested(t, proj, release)
			for module, c := range map[string]string{"Filter": "wg", "Early": "edge", "Silent": "", "Double": "", "Own": "", "Stopping": ""} {
				if !hasC() {
					c = ""
				}
				library(t, proj, 0, module, strings.ToLower(module), c, release)
			}
			goRun(t, proj, "test", "-count=1", "./use")
			if *libraryBench {
				t.Log(goRun(t, proj, "test", "-run=^$", "-bench=.", "-benchtime=200ms", "-count=7", "./use"))
			}
			if !hasC() {
				t.Skip("no C compiler on PATH")
			}
			goRun(t, proj, "test", "-race", "-count=1", "-run=Goroutines|Guard|Without", "./use")
			for _, mode := range []string{"c-archive", "c-shared"} {
				lib := "lib" + mode + map[string]string{"c-archive": ".a", "c-shared": ".so"}[mode]
				goRun(t, proj, "build", "-buildmode="+mode, "-o", lib, "./c")
				args := append([]string{"-Wall", "-Werror", "-o", mode, "use.c", "./" + lib}, systemLibraries()...)
				command(t, proj, "cc", args...)
				const want = `1 0
network: 192.168
1 0
4
error: NULL
error: no number divides by zero
error: no word
error: C gave NULL as the parameter word of wgCheck, which takes a text
error: the library Early is not running: Early.kelp:12:13: no configuration
`
				if got := command(t, proj, "./"+mode); got != want {
					t.Errorf("%s:\n%s\nwant\n%s", mode, got, want)
				}
			}
		})
	}
}

// TestLibraryExample runs what examples/filter says about itself.
func TestLibraryExample(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	if !hasC() {
		t.Skip("no C compiler on PATH")
	}
	checkFormatting(t, "../examples/filter", true)
	proj := t.TempDir()
	copyTree(t, "../examples/filter", proj, nil)
	tested(t, proj, false)
	library(t, proj, 0, "Filter", "filter", "filter", true)
	if got := goRun(t, proj, "run", "./cmd/filter"); got != "10.20 [20 0]\n192.168 [0 20]\n" {
		t.Errorf("the Go program printed %q", got)
	}
	goRun(t, proj, "build", "-buildmode=c-archive", "-o", "libfilter.a", "./cmd/filter")
	command(t, proj, "cc", append([]string{"-o", "use", "use.c", "libfilter.a"}, systemLibraries()...)...)
	if got := command(t, proj, "./use"); got != "1\n0\n192.168\n" {
		t.Errorf("the C program printed %q", got)
	}
}

// systemLibraries are what a C program needs besides a library made by Go.
func systemLibraries() []string {
	if runtime.GOOS == "darwin" {
		return []string{"-framework", "CoreFoundation", "-lresolv"}
	}
	return []string{"-lpthread"}
}

func hasC() bool {
	_, err := exec.LookPath("cc")
	return err == nil || os.Getenv("KELP_E2E_CC") == "required"
}

// library runs the step that makes a library, whose entry module is module, with
// its place in the project as the output, and returns what it prints.
func library(t *testing.T, proj string, status int, module, name, c string, release bool) string {
	t.Helper()
	out := t.TempDir()
	args := []string{"library", "--source", sourcesOf(t, proj), "--project", proj, "--main", module, "--name", name, "--c", c, "--out", out}
	if release {
		args = append(args, "--release")
	}
	r := moduleStep(args...)
	if r.exit != status {
		t.Fatalf("the library %s of %s: status %d\n%s%s", name, module, r.exit, r.stdout, r.stderr)
	}
	if r.exit == 0 {
		at := filepath.Join(proj, name)
		if err := errors.Join(os.RemoveAll(at), os.CopyFS(at, os.DirFS(out))); err != nil {
			t.Fatal(err)
		}
	}
	return r.stderr
}

func goRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	return command(t, dir, "go", args...)
}

func command(t *testing.T, dir, name string, args ...string) string {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod", "GOPROXY=off", "GOTOOLCHAIN=local", "GOWORK=off", "LD_LIBRARY_PATH="+dir, "DYLD_LIBRARY_PATH="+dir)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, out)
	}
	return string(out)
}

// TestLibraryOldModule: a library compiles in a Go module whose go line names a
// version of the language without type parameters.
func TestLibraryOldModule(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	for _, release := range []bool{false, true} {
		proj := t.TempDir()
		write(t, filepath.Join(proj, "go.mod"), "module example.org/old\n\ngo 1.17\n")
		write(t, filepath.Join(proj, "Words.kelp"), words)
		write(t, filepath.Join(proj, "main.go"), "package main\n\nimport (\n\t\"fmt\"\n\n\t\"example.org/old/words\"\n)\n\nfunc main() { fmt.Println(words.Count(\"one two three\")) }\n")
		library(t, proj, 0, "Words", "words", "", release)
		if got := goRun(t, proj, "run", "."); got != "3\n" {
			t.Errorf("release %v: the Go program printed %q", release, got)
		}
	}
}

// TestLibraryDirectory: a library has a name that Go can use and that nothing else
// of the project has, and a build that fails writes nothing.
func TestLibraryDirectory(t *testing.T) {
	proj := t.TempDir()
	copyTree(t, "library", proj, nil)
	if err := os.Mkdir(filepath.Join(proj, "mine"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(proj, "mine", "notes.txt"), "keep")
	for _, c := range []struct{ name, c, want string }{
		{"mine", "", "holds something other than a library made by kelp"},
		{"Upper", "", "cannot be the name of one"},
		{"main", "", "cannot be the name of one"},
		{"..", "", "cannot be the name of one"},
		{"fine", "1x", "no name in C begins with \"1x\""},
	} {
		if got := library(t, proj, 1, "Silent", c.name, c.c, false); !strings.Contains(got, "E0017") || !strings.Contains(got, c.want) {
			t.Errorf("%s: %s", c.name, got)
		}
	}
	// One that is there from before is replaced.
	library(t, proj, 0, "Silent", "silent", "", false)
	library(t, proj, 0, "Silent", "silent", "", true)
	write(t, filepath.Join(proj, "Broken.kelp"), "effect Broken {\n  Array<Int> numbers()\n}\n\nlibrary[Go](fn[Broken, Go]() serve) {\n  match serve() { Broken.numbers() -> [] }\n}\n")
	if got := library(t, proj, 1, "Broken", "broken", "", false); !strings.Contains(got, "E0223") {
		t.Errorf("%s", got)
	}
	if left, err := os.ReadDir(filepath.Join(proj, "broken")); len(left) > 0 {
		t.Errorf("a build that failed wrote %v, %v", left, err)
	}
}

// TestLibraryErrors: what a library cannot be, and what its operations cannot
// take or return.
func TestLibraryErrors(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	const serve = "library[Go](fn[L, Go]() serve) {\n  match serve() { L.op() -> unreachable(\"\") }\n}\n"
	for _, c := range []struct{ src, want string }{
		{"Int other() { 1 }\n", "Main.kelp: error[E0007]: module Main has no function library"},
		{"library[Go]() { () }\n", "it takes one parameter, serve"},
		{"Int library = 1\n", "it is no function"},
		{"library[Go](fn[Go]() serve) { serve() }\n", "serve performs no effect of the program"},
		{"effect L { op() }\nlibrary[Go](fn[L, Go](Int) serve) { match serve(1) { L.op() -> () } }\n", "serve is a function without parameters"},
		{"effect L { op() }\neffect M { more() }\nlibrary[Go](fn[L, M, Go]() serve) { match serve() { L.op() -> (), M.more() -> () } }\n", "it handles one effect, and here are L and M"},
		{"effect L { op() }\nlibrary[Go, State<Int>](fn[L, Go]() serve) { match serve() { L.op() -> State.update((n) -> n + 1) } }\n", "it can require only Go and Async, and not State<Int>"},
		{"effect L { a op() }\n" + serve, "Main.kelp:1:14: error[E0223]: Go cannot call op: it is generic"},
		{"effect L { Array<Int> op() }\n" + serve, "Go cannot call op: its result has the type Array<Int>, which is not one of Go's"},
		{"effect L { (Int, Option<Int>) op() }\n" + serve, "Go cannot call op: part 2 of its result has the type Option<Int>"},
		{"effect L { Result<String, Int> op() }\n" + serve, "Go cannot call op: its result has the type Result<String, Int>"},
		{"effect L { op(Int fn[Go](Array<Int>) f) }\nlibrary[Go](fn[L, Go]() serve) { match serve() { L.op(_) -> () } }\n", "its parameter 1 is a function that Go cannot have: its parameter 1 has the type Array<Int>"},
		{"import Std.Go\neffect L { op(Go.Error error) }\nlibrary[Go](fn[L, Go]() serve) { match serve() { L.op(_) -> () } }\n", "its parameter 1 is Go.Error, and Go gives Option<Go.Error>"},
		{"import Std.Go\neffect L { Go.Error op() }\n" + serve, "its result ends in a Go.Error, which in Go says that it failed"},
		{"effect L { _op() }\nlibrary[Go](fn[L, Go]() serve) { match serve() { L._op() -> () } }\n", "a name with a leading _ is private"},
	} {
		proj := t.TempDir()
		write(t, filepath.Join(proj, "go.mod"), "module example.org/m\n\ngo 1.23\n")
		write(t, filepath.Join(proj, "Main.kelp"), c.src)
		if got := library(t, proj, 1, "Main", "made", "", false); !strings.Contains(got, c.want) {
			t.Errorf("%s\ngives\n%s\nand not %q", c.src, got, c.want)
		}
	}
	proj := t.TempDir()
	write(t, filepath.Join(proj, "go.mod"), "module example.org/m\n\ngo 1.23\n")
	write(t, filepath.Join(proj, "Main.kelp"), "effect L { (Int, Int) op() }\n"+serve)
	if got := library(t, proj, 1, "Main", "made", "x", false); !strings.Contains(got, "E0017") || !strings.Contains(got, "there is nothing to export to C") {
		t.Errorf("%s", got)
	}
	library(t, proj, 2, "Main", "", "", false)
}

// TestLibraryElsewhere: a library is a package of another Go module when its
// import path says so. The modules that it uses are then for that one to require.
func TestLibraryElsewhere(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	for _, args := range [][]string{nil, {"--release"}} {
		proj, other := t.TempDir(), t.TempDir()
		write(t, filepath.Join(proj, "go.mod"), "module example.org/words\n\ngo 1.23\n")
		write(t, filepath.Join(proj, "Words.kelp"), words)
		write(t, filepath.Join(other, "go.mod"), "module example.net/other\n\ngo 1.23\n")
		write(t, filepath.Join(other, "main.go"), "package main\n\nimport (\n\t\"fmt\"\n\n\t\"example.net/other/made/words\"\n)\n\nfunc main() { fmt.Println(words.Count(\"one two three\")) }\n")
		step := append([]string{"library", "--source", sourcesOf(t, proj), "--project", proj, "--main", "Words", "--name", "any",
			"--go-path", "example.net/other/made/words", "--out", filepath.Join(other, "made", "words")}, args...)
		if r := moduleStep(step...); r.exit != 0 {
			t.Fatalf("%v: status %d\n%s", args, r.exit, r.stderr)
		}
		if got := goRun(t, other, "run", "."); got != "3\n" {
			t.Errorf("%v: the Go program printed %q", args, got)
		}
	}
}

const words = `import Std.Array
import Std.Go
import Std.String

effect Words {
  Int count(String text)
}

library[Go](fn[Words, Go]() serve) {
  match serve() {
    Words.count(text) -> Array.length(String.split(text, " "))
  }
}
`
