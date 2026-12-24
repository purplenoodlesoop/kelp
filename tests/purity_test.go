package tests

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// purityProject has a Go function that is pure as long as no other package
// assigns the variable it reads. First is judged before Second loads the
// package that may, and Third has a value of Go without importing a package.
func purityProject(t *testing.T) (dir string, assign func(bool)) {
	dir = t.TempDir()
	for _, name := range []string{"a", "b"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, text := range map[string]string{
		"go.mod":      "module example.org/m\n\ngo 1.23\n",
		"a/a.go":      "package a\n\nvar Limit = 3\n\ntype Unit struct{ Name string }\n\nfunc (u Unit) Size() int { return Limit }\n\nfunc Read() int { return Limit }\n",
		"First.kelp":  "import go \"example.org/m/a\" as A\n\nInt limit() {\n  A.Read()\n}\n\ntype Holder(A.Unit unit)\n",
		"Third.kelp":  "import First\n\nInt sizeOf(First.Holder holder) {\n  holder.unit.Size()\n}\n",
		"Second.kelp": "import go \"example.org/m/b\" as B\nimport First\nimport Lib.Ip\nimport Std.Go\n\nString name[Go]() {\n  \"${First.limit()} ${B.Name()} ${Ip.parse(\"192.0.2.1\") == None}\"\n}\n",
	} {
		write(t, filepath.Join(dir, name), text)
	}
	return dir, func(yes bool) {
		do := "a.Read()"
		if yes {
			do = "a.Limit = 4"
		}
		write(t, filepath.Join(dir, "b/b.go"), "package b\n\nimport \"example.org/m/a\"\n\nfunc Name() string { "+do+"; return \"b\" }\n")
	}
}

// TestPurityAfterChange: when only the Go side changes, every module is judged
// again, and by the whole program.
func TestPurityAfterChange(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	dir, assign := purityProject(t)
	assign(false)
	right := func() {
		t.Helper()
		if r := checked(t, dir); r.exit != 0 {
			t.Fatal(r.human)
		}
	}
	right()
	assign(true)
	got := checked(t, dir).human
	for _, at := range []string{"First.kelp:4:3", "Third.kelp:4:3"} {
		if !strings.Contains(got, at+": error[E0400]") {
			t.Errorf("no error at %s for what reads a variable that changes:\n%s", at, got)
		}
	}
	assign(false)
	right()
}

// TestPurityOfReplacedModules: a function of the project that calls one of a
// module that go.mod replaces by a directory, or that is vendored, is judged by
// what the other one is now.
func TestPurityOfReplacedModules(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	const mod = "module example.org/m\n\ngo 1.23\n\nrequire example.org/other v1.0.0\n"
	for name, c := range map[string]struct{ mod, dir, list string }{
		"replaced": {mod + "\nreplace example.org/other => ./other\n", "other", ""},
		"vendored": {mod, "vendor/example.org/other", "# example.org/other v1.0.0\n## explicit; go 1.23\nexample.org/other\n"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			for _, d := range []string{"a", c.dir} {
				if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			for name, text := range map[string]string{
				"go.mod":     c.mod,
				"a/a.go":     "package a\n\nimport \"example.org/other\"\n\ntype Unit struct{ Name string }\n\nfunc (u Unit) Size() int { return other.V() }\n",
				"First.kelp": "import go \"example.org/m/a\" as A\n\ntype Holder(A.Unit unit)\n",
				"Third.kelp": "import First\n\nInt sizeOf(First.Holder holder) {\n  holder.unit.Size()\n}\n",
			} {
				write(t, filepath.Join(dir, name), text)
			}
			if c.list == "" {
				write(t, filepath.Join(dir, c.dir, "go.mod"), "module example.org/other\n\ngo 1.23\n")
			} else {
				write(t, filepath.Join(dir, "vendor/modules.txt"), c.list)
			}
			other := func(body string) {
				write(t, filepath.Join(dir, c.dir, "other.go"), "package other\n\nvar n int\n\nfunc V() int { "+body+" }\n")
			}
			other("return 1")
			if r := checked(t, dir); r.exit != 0 {
				t.Fatal(r.human)
			}
			other("n++; return n")
			if got := checked(t, dir).human; !strings.Contains(got, "Third.kelp:4:3: error[E0400]") {
				t.Errorf("a method that now counts:\n%s", got)
			}
		})
	}
}

// TestDerivedCodeAfterGoChange: a derived instance is written out from bodies in
// the module of its class. One that calls Go is not copied today (derive gives
// up on it), so the module that derives needs nothing when Go changes. This
// fails if such a body is copied one day and the copy is not made again.
func TestDerivedCodeAfterGoChange(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	add := func(number, result string) {
		write(t, filepath.Join(dir, "a/a.go"), "package a\n\nfunc Add(x, y "+number+") "+number+" { return "+result+" }\n")
	}
	write(t, filepath.Join(dir, "go.mod"), "module example.org/m\n\ngo 1.23\n")
	write(t, filepath.Join(dir, "Size.kelp"), `import go "example.org/m/a" as A

class Size<a> {
  Int size(a value)
}

instance Size<Int> {
  size(value) { 1 }
}

instance Size<Record<label, fields>>[Size<fields>] {
  size(value) { Size.size(value.fields) }
}

instance Size<Field<label, t, rest>>[Size<t>, Size<rest>] {
  size(value) { A.Add(Size.size(value.value), Size.size(value.rest)) }
}

instance Size<NoFields> {
  size(value) { 0 }
}
`)
	// Points gets the bodies, and imports no Go itself.
	write(t, filepath.Join(dir, "Points.kelp"), `import Size (Size)

type Point(Int x, Int y)

Int size() {
  Size.size(Point(x = 1, y = 2))
}
`)
	write(t, filepath.Join(dir, "Main.kelp"), `import go "fmt" as Fmt
import Points

main[Go]() {
  _ = try(() -> Fmt.Println(Points.size()))
}
`)
	for _, c := range []struct{ number, result, want string }{
		{"int", "x + y", "2\n"},
		{"int64", "x + y", "2\n"}, // both are Int, and convert in different ways
		{"int64", "x + y + 1", "4\n"},
		{"int", "x + y", "2\n"},
	} {
		add(c.number, c.result)
		if got := command(t, dir, built(t, dir, false)); got != c.want {
			t.Errorf("%s, %s: %q, want %q", c.number, c.result, got, c.want)
		}
	}
}

// buildKelp builds the compiler as a program, for tests that need processes of
// it.
func buildKelp(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "kelp")
	if out, err := exec.Command("go", "build", "-o", bin, "../cmd/kelp").CombinedOutput(); err != nil {
		t.Fatalf("building kelp: %v\n%s", err, out)
	}
	return bin
}

// TestPurityManyProcesses: compilers that run at once on one project and one
// cache, for two platforms, agree.
func TestPurityManyProcesses(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	bin := buildKelp(t)
	dir, assign := purityProject(t)
	assign(false)
	for round := range 3 {
		var wg sync.WaitGroup
		for _, goos := range []string{"linux", "darwin", "linux", "darwin", "linux", "darwin"} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				cmd := exec.Command(bin, "check", ".")
				cmd.Dir, cmd.Env = dir, append(os.Environ(), "GOOS="+goos)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Errorf("round %d, %s: %v\n%s", round, goos, err, out)
				}
			}()
		}
		wg.Wait()
	}
}
