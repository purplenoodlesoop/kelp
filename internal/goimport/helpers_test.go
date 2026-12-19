package goimport

import (
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

var (
	update       = flag.Bool("update", false, "rewrite golden files in testdata")
	describeFlag = flag.String("describe", "", "comma-separated Go packages for TestDescribe to print")
	describeDir  = flag.String("describe.dir", "", "project directory for -describe (default: the fixture module)")
	timings      = flag.Bool("timings", false, "run TestTimings, which measures cold and warm loads")
)

// needGo skips tests that run the go command when it is unavailable.
func needGo(t testing.TB) {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skipf("go command not available (%v): skipping a test that loads real Go packages; run it in the flake's dev shell", err)
	}
}

// testEnv runs the go command offline, with the local toolchain, and lets
// it use the module cache without go.sum entries for the fixture.
func testEnv() []string {
	return append(os.Environ(), "GOFLAGS=-mod=mod", "GOPROXY=off", "GOTOOLCHAIN=local")
}

func fixtureDir(t testing.TB) string {
	t.Helper()
	d, err := filepath.Abs(filepath.Join("testdata", "fixture"))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// newReal returns a real importer for dir; cache "" disables the on-disk
// cache.
func newReal(t testing.TB, dir, cache string) *Real {
	t.Helper()
	needGo(t)
	return NewReal(Config{Dir: dir, Env: testEnv(), CacheDir: cache, NoCache: cache == ""})
}

const shapes = "example.com/fixture/shapes"

// golden compares got with testdata/name, or rewrites it with -update.
func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update to create it)", err)
	}
	if string(want) != got {
		t.Errorf("%s differs (run with -update to accept):\n%s", path, diff(string(want), got))
	}
}

// diff shows the first differing lines.
func diff(want, got string) string {
	w, g := strings.Split(want, "\n"), strings.Split(got, "\n")
	var b strings.Builder
	shown := 0
	for i := 0; i < len(w) || i < len(g); i++ {
		var wl, gl string
		if i < len(w) {
			wl = w[i]
		}
		if i < len(g) {
			gl = g[i]
		}
		if wl != gl {
			b.WriteString("line " + strconv.Itoa(i+1) + ":\n  want: " + wl + "\n  got:  " + gl + "\n")
			if shown++; shown == 10 {
				break
			}
		}
	}
	return b.String()
}
