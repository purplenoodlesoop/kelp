package emit

// Behaviours of emitted programs that the corpus (tests that must pass)
// cannot show: failures, crashes and the runner's reports.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"kelp/internal/core"
)

// runKelpMain emits mods in the given mode with the program entry, builds
// and runs it.
func runKelpMain(t *testing.T, mods []*core.Module) result {
	t.Helper()
	o := opts()
	dir := t.TempDir()
	write := func(rel string, data []byte) {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", []byte("module example.org/t\n\ngo 1.23\n"))
	for _, f := range Runtime() {
		write("_kelp/gen/"+f.Path, f.Content)
	}
	for _, m := range mods {
		files, err := Module(m, o)
		if err != nil {
			t.Fatalf("emit: %v", err)
		}
		for _, f := range files {
			write("_kelp/gen/"+f.Path, f.Content)
		}
	}
	main, err := Main("Main", o)
	if err != nil {
		t.Fatal(err)
	}
	write(entryFile, main.Content)
	bin := filepath.Join(dir, "prog")
	cmd := exec.Command(goTool(t), "build", "-o", bin, "./"+entryPkg)
	cmd.Dir = dir
	cmd.Env = goEnv()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s\n%s", err, out, dump(dir))
	}
	return run(t, bin)
}

func TestNilCheckFires(t *testing.T) {
	goTool(t)
	t.Parallel()
	mods := compileKelp(t, map[string]string{"Main": `
import Std.Go
import go "net/url" as Url
import go "fmt" as Fmt

export { Go } main() -> Unit {
  match try(() -> Url.Parse("http://example.com/x")) {
    Ok(u) -> {
      info = u.User
      _ = try(() -> Fmt.Println("not reached", info.Username()))
      ()
    },
    Err(_) -> ()
  }
}
`})
	func() {
		r := runKelpMain(t, mods)
		if r.code != 1 || !strings.Contains(r.stderr, "User") || !strings.Contains(r.stderr, "nil") || strings.Contains(r.stdout, "not reached") {
			t.Fatalf("want exit 1 naming the field, got %d\nstdout %q\nstderr %s", r.code, r.stdout, r.stderr)
		}
	}()
}

func TestForeignPanicsPassThrough(t *testing.T) {
	goTool(t)
	t.Parallel()
	mods := compileKelp(t, map[string]string{"Main": `
import go "strings" as Strings

effect Exc {
  raise(Int code) -> a
}

effect Ask {
  ask() -> Int
}

export { Go } main() -> Unit {
  n = match (match Strings.Repeat("x", -1) { ask() -> 0 }) {
    raise(e) -> abort ""
  }
  _ = n
  ()
}
`})
	func() {
		r := runKelpMain(t, mods)
		if r.code != 1 || !strings.Contains(r.stderr, "panic: strings: negative Repeat count") {
			t.Fatalf("want the Go panic reported, got %d\nstderr %s", r.code, r.stderr)
		}
	}()
}

func TestRunnerReports(t *testing.T) {
	goTool(t)
	t.Parallel()
	mods := compileKelp(t, map[string]string{"Main": `
type T {
  A(Int),
  B
}

effect Exc {
  raise(Int code) -> a
}

{ Test } passes() -> Unit {
  assert(1 < 2)
}

{ Test } failsAssert() -> Unit {
  assert(2 < 1)
}

{ Test } failsEqual() -> Unit {
  assertEqual([A(1), B], [A(2), B])
}

{ Test } failsRecord() -> Unit {
  assertEqual({ name = "Ann", age = 3 }, { name = "Bob", age = 3 })
}

{ Test } crashes() -> Unit {
  xs = [1]
  n = match arrayGet(xs, 5) { raise(e) -> abort 0 }
  assertEqual(0, n)
}
`})
	func() {
		res, _ := runKelpTests(t, mods)
		want := []struct {
			test, status, msg string
			line              int
		}{
			{"passes", "pass", "", 11},
			{"failsAssert", "fail", "assertion failed", 16},
			{"failsEqual", "fail", "assertEqual failed\n  expected: [A(1), B]\n  actual:   [A(2), B]", 20},
			{"failsRecord", "fail", "assertEqual failed\n  expected: { age = 3, name = \"Ann\" }\n  actual:   { age = 3, name = \"Bob\" }", 24},
			{"crashes", "fail", "index out of range [5] with length 1", 27},
		}
		if len(res) != len(want) {
			t.Fatalf("got %d results: %+v", len(res), res)
		}
		for i, w := range want {
			g := res[i]
			if g.Test != w.test || g.Status != w.status || !strings.Contains(g.Message, w.msg) || g.Span.Start.Line != w.line || !g.Pure {
				t.Errorf("%s: got %+v\nwant status %s line %d message %q", w.test, g, w.status, w.line, w.msg)
			}
		}
	}()
}

// TestOpenQuestionsFailClearly: constructs the typed representation does
// not cover yet (doc/typed-representation.md, open questions) are reported
// by the emitter with a message naming them, never as Go that does not
// build.
func TestOpenQuestionsFailClearly(t *testing.T) {
	cases := map[string]struct{ src, want string }{
		"polymorphic recursion": {`
type Nested<a> {
  Flat(a),
  Deeper(Nested<(a, a)>)
}

depth(Nested<a> n) -> Int {
  match n {
    Flat(_) -> 0,
    Deeper(m) -> 1 + depth(m)
  }
}
`, "polymorphic recursion"},
		"own constraint through a dictionary": {`
class Container<f> {
  { Show<a> } describeAll(f<a> values) -> String
}

{ Container<f> } twice(f<Int> xs) -> String {
  describeAll(xs) ++ describeAll(xs)
}
`, "class constraint on a variable of its own"},
	}
	for name, c := range cases {
		mods := compileKelp(t, map[string]string{"Main": c.src})
		var err error
		for _, m := range mods {
			if m.Name == "Main" {
				_, err = Module(m, opts())
			}
		}
		if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "open question") {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

// TestLiteralRangeAtRunTime: an integer literal whose type is known only
// at run time stops the program at the literal when it does not fit.
func TestLiteralRangeAtRunTime(t *testing.T) {
	goTool(t)
	t.Parallel()
	mods := compileKelp(t, map[string]string{"Main": `
import go "fmt" as Fmt

{ Num<a> } big() -> a {
  5000000000
}

{ Go } say(String line) -> Unit {
  match try(() -> Fmt.Println(line)) {
    Ok(_) -> (),
    Err(_) -> ()
  }
}

export { Go } main() -> Unit {
  Int64 fits = big()
  say(show(fits))
  Int fails = big()
  say(show(fails))
}
`})
	r := runKelpMain(t, mods)
	if r.code != 1 || r.stdout != "5000000000\n" || !strings.Contains(r.stderr, "error: Main.kelp:5:3: the literal 5000000000 does not fit in Int") {
		t.Fatalf("exit %d\nstdout %q\nstderr %s", r.code, r.stdout, r.stderr)
	}
}

// TestRuntimeFailureLocation: a runtime failure prints its message with
// the Kelp location and exits with status 1.
func TestRuntimeFailureLocation(t *testing.T) {
	goTool(t)
	t.Parallel()
	mods := compileKelp(t, map[string]string{"Main": `
divide(Int a, Int b) -> Int {
  a / b
}

export { Go } main() -> Unit {
  _ = divide(1, 0)
  ()
}
`})
	r := runKelpMain(t, mods)
	if r.code != 1 || !strings.Contains(r.stderr, "Main.kelp:3") || !strings.Contains(r.stderr, "integer divide by zero") {
		t.Fatalf("exit %d\nstderr %s", r.code, r.stderr)
	}
}
