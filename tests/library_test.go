package tests

import (
	"bytes"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"kelp/internal/driver"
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
			kelp(t, proj, 0, "test")
			for module, c := range map[string]string{"Filter": "wg", "Early": "edge", "Silent": "", "Double": "", "Stopping": ""} {
				args := []string{"build", "--library", "-o", strings.ToLower(module)}
				if release {
					args = append(args, "--release")
				}
				if c != "" && hasC() {
					args = append(args, "--c", c)
				}
				kelp(t, proj, 0, append(args, module+".kelp")...)
			}
			test := []string{"test", "-count=1", "./use"}
			if *libraryBench {
				test = append(test, "-bench=.", "-v")
			}
			out := goRun(t, proj, test...)
			if *libraryBench {
				t.Log(out)
			}
			if !hasC() {
				t.Skip("no C compiler on PATH")
			}
			goRun(t, proj, "test", "-race", "-count=1", "-run=Goroutines|Guard|Without", "./use")
			for _, mode := range []string{"c-archive", "c-shared"} {
				lib := "lib" + mode + map[string]string{"c-archive": ".a", "c-shared": ".so"}[mode]
				goRun(t, proj, "build", "-buildmode="+mode, "-o", lib, "./c")
				args := []string{"-Wall", "-Werror", "-o", mode, "use.c", "./" + lib, "-lpthread"}
				if runtime.GOOS == "darwin" {
					args = append(args, "-framework", "CoreFoundation", "-lresolv")
				}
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

func hasC() bool {
	_, err := exec.LookPath("cc")
	return err == nil || os.Getenv("KELP_E2E_CC") == "required"
}

func kelp(t *testing.T, dir string, status int, args ...string) string {
	t.Helper()
	var out bytes.Buffer
	if got := driver.Main(append([]string{"-C", dir}, args...), &out, &out); got != status {
		t.Fatalf("kelp %s: status %d\n%s", strings.Join(args, " "), got, out.String())
	}
	return out.String()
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

// TestLibraryDirectory: a library is written where nothing of the user's is
// lost, and a build that fails writes nothing.
func TestLibraryDirectory(t *testing.T) {
	proj := t.TempDir()
	copyTree(t, "library", proj, nil)
	if err := os.Mkdir(filepath.Join(proj, "mine"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(proj, "mine", "notes.txt"), "keep")
	for _, c := range []struct{ out, want string }{
		{"mine", "holds something other than a library made by kelp"},
		{"Upper", "cannot be the name of one"},
		{"../outside", "no go.mod was found"},
		{".", "cannot be the name of one"},
	} {
		if got := kelp(t, proj, 1, "build", "--library", "-o", c.out, "Silent.kelp"); !strings.Contains(got, "E0017") || !strings.Contains(got, c.want) {
			t.Errorf("-o %s: %s", c.out, got)
		}
	}
	write(t, filepath.Join(proj, "Broken.kelp"), "effect Broken {\n  Array<Int> numbers()\n}\n\nlibrary[Go](fn[Broken, Go]() serve) {\n  match serve() { Broken.numbers() -> [] }\n}\n")
	if got := kelp(t, proj, 1, "build", "--library", "-o", "broken", "Broken.kelp"); !strings.Contains(got, "E0223") {
		t.Errorf("%s", got)
	}
	if _, err := os.Stat(filepath.Join(proj, "broken")); !os.IsNotExist(err) {
		t.Errorf("a build that failed left its directory: %v", err)
	}
	if got := kelp(t, proj, 1, "build", "--library", "-o", "main", "Silent.kelp"); !strings.Contains(got, "cannot be the name") {
		t.Errorf("%s", got)
	}
}
