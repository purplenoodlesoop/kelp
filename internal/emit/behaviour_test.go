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

// runKelpMain builds mods with the program entry and runs it, as a
// development and as a release build, which must agree.
func runKelpMain(t *testing.T, mods []*core.Module) result {
	t.Helper()
	dev := runKelpMainAs(t, mods, false)
	rel := runKelpMainAs(t, optimize(t, mods, "Main"), true)
	// The stack that follows a panic of Go code names Go functions.
	plain := func(r result) result {
		r.stderr, _, _ = strings.Cut(r.stderr, "\ngoroutine ")
		return r
	}
	if plain(rel) != plain(dev) {
		t.Errorf("a release build: exit %d\nstdout %q\nstderr %s\na development build: exit %d\nstdout %q\nstderr %s", rel.code, rel.stdout, rel.stderr, dev.code, dev.stdout, dev.stderr)
	}
	if one := runKelpMainAs(t, oneBuild(t, mods), false); plain(one) != plain(dev) {
		t.Errorf("with every module optimized: exit %d\nstdout %q\nstderr %s\na development build: exit %d\nstdout %q\nstderr %s", one.code, one.stdout, one.stderr, dev.code, dev.stdout, dev.stderr)
	}
	return dev
}

func runKelpMainAs(t *testing.T, mods []*core.Module, release bool) result {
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
	if release {
		main, err = WholeMain(mods[0], "Main", o)
	}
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
import go "os/exec" as Exec
import go "fmt" as Fmt

main[Go]() {
  attributes = Exec.Command("true").SysProcAttr
  _ = try(() -> Fmt.Println("not reached", attributes.Chroot))
}
`})
	r := runKelpMain(t, mods)
	if r.code != 1 || !strings.Contains(r.stderr, "SysProcAttr") || !strings.Contains(r.stderr, "nil") || strings.Contains(r.stdout, "not reached") {
		t.Fatalf("want exit 1 naming the field, got %d\nstdout %q\nstderr %s", r.code, r.stdout, r.stderr)
	}
}

func TestForeignPanicsPassThrough(t *testing.T) {
	goTool(t)
	t.Parallel()
	mods := compileKelp(t, map[string]string{"Main": `
import go "strings" as Strings

effect Exc {
  a raise(Int code)
}

effect Ask {
  Int ask()
}

main[Go]() {
  n = match (match Strings.Repeat("x", -1) { Ask.ask() -> 0 }) {
    Exc.raise(e) -> abort ""
  }
  unused = n
  ()
}
`})
	r := runKelpMain(t, mods)
	if r.code != 1 || !strings.Contains(r.stderr, "error: Main.kelp:13: panic: strings: negative Repeat count") {
		t.Fatalf("want the Go panic reported, got %d\nstderr %s", r.code, r.stderr)
	}
}

func TestRunnerReports(t *testing.T) {
	goTool(t)
	t.Parallel()
	mods := compileKelp(t, map[string]string{"Main": `
type T = A(Int) | B

type User(String name, Int age)

passes[Test]() {
  Test.assert(1 < 2)
}

failsAssert[Test]() {
  Test.assert(2 < 1)
}

failsEqual[Test]() {
  Test.assertEqual([A(1), B], [A(2), B])
}

failsRecord[Test]() {
  Test.assertEqual((name = "Ann", age = 3), (name = "Bob", age = 3))
}

failsUser[Test]() {
  Test.assertEqual(User(name = "Ann", age = 3), User(name = "Ann", age = 4))
}

crashes[Test]() {
  xs = [1, -1]
  n = 1 / Foldable.sum(xs)
  Test.assertEqual(0, n)
}
`})
	func() {
		res, _ := runKelpTestsBoth(t, mods)
		want := []struct {
			test, status, msg string
			line              int
		}{
			{"passes", "pass", "", 6},
			{"failsAssert", "fail", "assertion failed", 11},
			{"failsEqual", "fail", "assertEqual failed\n  expected: [A(1), B]\n  actual:   [A(2), B]", 15},
			{"failsRecord", "fail", "assertEqual failed\n  expected: (age = 3, name = \"Ann\")\n  actual:   (age = 3, name = \"Bob\")", 19},
			{"failsUser", "fail", "assertEqual failed\n  expected: User(name = \"Ann\", age = 3)\n  actual:   User(name = \"Ann\", age = 4)", 23},
			{"crashes", "fail", "Main.kelp:28: integer divide by zero", 26},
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

// TestLiteralRangeAtRunTime: an integer literal whose type is known only
// at run time stops the program at the literal when it does not fit.
func TestLiteralRangeAtRunTime(t *testing.T) {
	goTool(t)
	t.Parallel()
	mods := compileKelp(t, map[string]string{"Main": `
import go "fmt" as Fmt

a big[Num<a>]() {
  5000000000
}

say[Go](String line) {
  match try(() -> Fmt.Println(line)) {
    Ok(_) -> (),
    Err(_) -> ()
  }
}

main[Go]() {
  Int fits = big()
  say(Show.show(fits))
  Int32 fails = big()
  say(Show.show(fails))
}
`})
	r := runKelpMain(t, mods)
	if r.code != 1 || r.stdout != "5000000000\n" || !strings.Contains(r.stderr, "error: Main.kelp:5:3: the literal 5000000000 does not fit in Int32") {
		t.Fatalf("exit %d\nstdout %q\nstderr %s", r.code, r.stdout, r.stderr)
	}
}

// TestCrashes: a crash prints its location and message and exits with
// status 1 (SPEC.md section 15).
func TestCrashes(t *testing.T) {
	goTool(t)
	cases := []struct{ name, src, want string }{
		{"division", `
Int divide(Int a, Int b) {
  a / b
}

main[Go]() {
  unused = divide(1, 0)
  ()
}
`, "error: Main.kelp:3: integer divide by zero\n"},
		{"remainder of Int32", `
main[Go]() {
  Int32 zero = 0
  Int32 n = 5 % zero
  unused = n
  ()
}
`, "error: Main.kelp:4: integer divide by zero\n"},
		{"inside a statement of several lines", `
Int add(Int a, Int b) {
  a + b
}

main[Go]() {
  zero = Foldable.sum([1, -1])
  unused = add(
    Foldable.fold([1, 2], 0, (a, b) -> a + b),
    add(
      1 / 1,
      7 / zero
    )
  )
  ()
}
`, "error: Main.kelp:12: integer divide by zero\n"},
		{"after a function on the same line", `
Int apply(Int fn(Int) f, Int x) {
  f(x)
}

main[Go]() {
  zero = Foldable.sum([1, -1])
  unused = apply((x) -> if x > 0 { x } else { 0 }, 1 / zero)
  ()
}
`, "error: Main.kelp:8: integer divide by zero\n"},
		{"unreachable", `
Int small(Int n) {
  if n < 10 { n } else {
    unreachable("n is always small")
  }
}

main[Go]() {
  unused = small(3)
  second = small(30)
  ()
}
`, "error: Main.kelp:4:5: n is always small\n"},
		{"unreachable as a value", `
main[Go]() {
  unused = Functor.map(["one"], unreachable) ++ [1]
  ()
}
`, "error: Main.kelp:3:33: one\n"},
		{"under a handler that aborts", `
main[Go]() {
  r = try(() -> {
    n = 1 / Foldable.sum([1, -1])
    if n == 0 { fail("no") } else { n }
  })
  unused = r
  ()
}
`, "error: Main.kelp:4: integer divide by zero\n"},
		{"literal of a type known at run time", `
a big[Num<a>]() {
  300
}

main[Go]() {
  UInt8 n = big()
  unused = n
  ()
}
`, "error: Main.kelp:3:3: the literal 300 does not fit in UInt8\n"},
		{"negative literal of an unsigned type", `
a down[Num<a>](a x) {
  x + -1
}

main[Go]() {
  UInt64 n = down(5)
  unused = n
  ()
}
`, "error: Main.kelp:3:7: the literal -1 does not fit in UInt64\n"},
		{"float literal of a type known at run time", `
a huge[Fractional<a>]() {
  1e300
}

main[Go]() {
  Float fits = huge()
  Float32 n = huge()
  unused = n
  second = fits
  ()
}
`, "error: Main.kelp:3:3: the literal 1e300 does not fit in Float32\n"},
		{"division of a narrow type", `
main[Go]() {
  UInt8 zero = 0
  UInt8 n = 5 / zero
  unused = n
  ()
}
`, "error: Main.kelp:4: integer divide by zero\n"},
		{"division of a Go number type", `
import go "time" as Time

main[Go]() {
  zero = Time.Second - Time.Second
  unused = Time.Second / zero
  ()
}
`, "error: Main.kelp:6: integer divide by zero\n"},
		{"in a guard", `
Int pick(Option<Int> o, Int d) {
  match o {
    None -> 0,
    Some(x) if
      x > 0 && 10 / d > x -> 1,
    Some(1 | 2) -> 2,
    Some(_) -> 3
  }
}

main[Go]() {
  // The guard is not looked at for these.
  unused = pick(None, 0)
  second = pick(Some(0), 0)
  third = pick(Some(1), 0)
  ()
}
`, "error: Main.kelp:6: integer divide by zero\n"},
		{"in an arm reached in two ways", `
Int pick((Option<Int>, Option<Int>) pair, Int d) {
  match pair {
    (Some(x), _) | (_, Some(x)) ->
      x / d,
    else -> 0
  }
}

main[Go]() {
  unused = pick((None, Some(1)), 0)
  ()
}
`, "error: Main.kelp:5: integer divide by zero\n"},
		{"explicit fromInt", `
Int32 narrow(Int n) {
  Num.fromInt(n)
}

main[Go]() {
  unused = narrow(3000000000)
  ()
}
`, "error: Main.kelp:3: the value 3000000000 does not fit in Int32\n"},
		{"what stands before a division crashes first", `
Int stop(Int n) {
  if n == 0 { unreachable("first") } else { n }
}

main[Go]() {
  zero = Foldable.sum([1, -1])
  unused = stop(zero) + 1 / zero
  ()
}
`, "error: Main.kelp:3:15: first\n"},
		{"a division nobody uses, in a function given away", `
main[Go]() {
  Array<UInt8> numbers = [1, 0]
  Foldable.forEach(numbers, (n) -> {
    unused = 100 +
      7 %
        n
    ()
  })
}
`, "error: Main.kelp:6: integer divide by zero\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := runKelpMain(t, compileKelp(t, map[string]string{"Main": c.src}))
			if r.code != 1 || r.stderr != c.want {
				t.Fatalf("exit %d, stderr %q\nwant %q", r.code, r.stderr, c.want)
			}
		})
	}
}

// TestCallbacks: a Kelp function given to Go, and one that Go calls with nil,
// which is caught like a nil that Go returns.
func TestCallbacks(t *testing.T) {
	goTool(t)
	t.Parallel()
	mods := compileKelp(t, map[string]string{"Main": `
import Std.Go
import go "fmt" as Fmt
import go "net/http" as Http
import go "net/http/httptest" as Httptest
import go "go/ast" as Ast
import go "strings" as Strings

serve[Go](Http.ResponseWriter writer, Go.Ptr<Http.Request> request) {
  writer.WriteHeader(204)
}

Go.Ptr<Http.ServeMux> newMux[Go]() {
  mux = Http.NewServeMux()
  mux.HandleFunc("/", serve)
  mux
}

Int status[Go](Go.Ptr<Http.ServeMux> handler) {
  recorder = Httptest.NewRecorder()
  handler.ServeHTTP(recorder, Httptest.NewRequest("GET", "/a/b", Strings.NewReader("")))
  recorder.Code
}

main[Go]() {
  _ = try(() -> Fmt.Println(status(newMux())))
  Ast.Inspect(Ast.NewIdent("x"), (node) -> True)
  ()
}
`})
	r := runKelpMain(t, mods)
	if r.code != 1 || r.stdout != "204\n" || !strings.Contains(r.stderr, "error: Main.kelp:27: Go returned nil: parameter 1 of a callback") {
		t.Fatalf("exit %d\nstdout %q\nstderr %s", r.code, r.stdout, r.stderr)
	}
}
