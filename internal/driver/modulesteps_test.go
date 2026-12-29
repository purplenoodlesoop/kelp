package driver

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"kelp/internal/randprog"
	"kelp/internal/syntax"
)

// These tests build programs with the steps of kelp compile-module, as
// nix/program.nix runs them, in this process, and compare them with what comes of
// the same sources as a whole, from nothing.

// builtWhole builds the program Main of the project in dir and returns its path.
func builtWhole(t *testing.T, dir string, release bool) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "whole")
	ds, err := Build(context.Background(), &Options{Dir: dir, Release: release}, "Main.kelp", bin)
	if err != nil || len(ds) > 0 {
		t.Fatal(err, ds)
	}
	return bin
}

// shippedSteps are the outputs that all programs share.
type shippedSteps struct {
	dir  string
	mu   sync.Mutex
	apis map[string]string
}

var shippedOnce = sync.OnceValues(func() (*shippedSteps, error) {
	dir, err := os.MkdirTemp("", "kelp-steps-")
	if err != nil {
		return nil, err
	}
	s := &shippedSteps{dir: dir, apis: map[string]string{}}
	b := &moduleBuild{ctx: context.Background(), opt: &Options{}, moduleStep: &moduleStep{}, tmp: dir}
	ps, err := b.exportPackages(dir, append(b.stepEnv(false), "GOCACHE="+goCacheDir()), "std")
	if err != nil {
		return nil, err
	}
	cfg := map[string]string{}
	for _, p := range ps {
		if p.Export != "" {
			cfg[p.ImportPath] = p.Export
		}
	}
	return s, writeImportcfg(filepath.Join(dir, importcfgName), cfg)
})

func goCacheDir() string {
	out, _ := exec.Command("go", "env", "GOCACHE").Output()
	return strings.TrimSpace(string(out))
}

func step(t *testing.T, source, modules string, args ...string) {
	t.Helper()
	st, err := parseModuleStep(args)
	if err != nil {
		t.Fatal(err)
	}
	st.source, st.modules = source, modules
	var out bytes.Buffer
	if code := st.run(context.Background(), &Options{Stdout: &out, Stderr: &out}); code != 0 {
		t.Fatalf("compile-module %s: exit %d\n%s", strings.Join(args, " "), code, out.String())
	}
}

// godebugOf is the output of the godebug step for a project.
func godebugOf(t *testing.T, dir string) string {
	t.Helper()
	goMod := filepath.Join(dir, "go.mod")
	data, err := os.ReadFile(goMod)
	if err != nil {
		t.Fatal(err)
	}
	r := runOnce(t, []string{"godebug", string(data)}, "", "", func(out string) []string {
		return []string{"godebug", "--out", out, "--go-mod", goMod}
	})
	if r.code != 0 {
		t.Fatal(r.text)
	}
	return r.dir
}

// reduced leaves out the bodies that nix/reduce.nix may leave out: those of
// functions and constants that are not generic, and those of generic functions
// when it is asked to and no body that is kept may need them. The names of these
// are the second result.
func reduced(t *testing.T, file string, src []byte, generics bool) ([]byte, []string) {
	t.Helper()
	m, ds := syntax.Parse(file, src)
	if len(ds) > 0 {
		t.Fatalf("%s: %v", file, ds)
	}
	for _, d := range m.Decls {
		switch d := d.(type) {
		case *syntax.InstanceDecl, *syntax.ClassDecl:
			generics = false
		case *syntax.ConstDecl:
			generics = generics && !genericDecl(d.Type, nil, nil)
		}
	}
	const absent = `Prelude.unreachable("")`
	var without []string
	var out bytes.Buffer
	at := 0
	cut := func(from, to int, with string) {
		out.Write(src[at:from])
		out.WriteString(with)
		at = to
	}
	for _, d := range m.Decls {
		switch d := d.(type) {
		case *syntax.FuncDecl:
			generic := genericDecl(d.Result, d.Reqs, d.Params)
			if generic && generics && d.Body != nil {
				without = append(without, d.Name.Text)
			}
			if d.Body != nil && (!generic || generics) {
				s := d.Body.Span()
				cut(s.Start.Offset, s.End.Offset, "{ "+absent+" }")
			}
		case *syntax.ConstDecl:
			if d.Value != nil && !mentionsTypeVar(reflect.ValueOf(&d.Type).Elem()) {
				s := d.Value.Span()
				cut(s.Start.Offset, s.End.Offset, absent)
			}
		}
	}
	out.Write(src[at:])
	return out.Bytes(), without
}

// publishable leaves out the bodies of long functions that take nothing to follow.
func publishable(t *testing.T, file string, src []byte) []byte {
	t.Helper()
	m, ds := syntax.Parse(file, src)
	if len(ds) > 0 {
		t.Fatalf("%s: %v", file, ds)
	}
	var out bytes.Buffer
	at := 0
	for _, d := range m.Decls {
		if f, ok := d.(*syntax.FuncDecl); ok && f.Body != nil && f.Reqs == nil && !genericDecl(f.Result, f.Reqs, f.Params) {
			if s := f.Body.Span(); s.End.Offset-s.Start.Offset > 200 {
				out.Write(src[at:s.Start.Offset])
				out.WriteString("{ Prelude.unreachable(\"\") }")
				at = s.End.Offset
			}
		}
	}
	out.Write(src[at:])
	return out.Bytes()
}

// buildInSteps builds the program Main of the project in dir, which imports no
// Go package from outside the standard library, and returns its binary and the
// list of modules that the link steps take.
func buildInSteps(t *testing.T, dir string) (binary, modules string) {
	t.Helper()
	shipped, err := shippedOnce()
	if err != nil {
		t.Fatal(err)
	}
	s, err := newSession(context.Background(), &Options{Dir: dir}, modeCheck)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.compile([]string{"Main.kelp"}); err != nil {
		t.Fatal(err)
	}
	if ds := s.finish(); len(ds) > 0 {
		t.Fatal(ds)
	}
	out := t.TempDir()
	runtimeDir := filepath.Join(shipped.dir, "runtime")
	shipped.mu.Lock()
	if _, err := os.Stat(runtimeDir); err != nil {
		step(t, "", "", "runtime", "--out", runtimeDir, "--std", shipped.dir)
	}
	shipped.mu.Unlock()

	goPkgs := ""
	if len(s.goPaths) > 0 {
		goPkgs = filepath.Join(out, "go")
		step(t, "", "", append([]string{"go-packages", "--out", goPkgs, "--std", shipped.dir, "--project", dir, "--"}, s.goPaths...)...)
	}
	apis, generics, published := map[string]string{}, map[string]string{}, map[string]string{}
	var list strings.Builder
	for _, name := range s.g.order {
		u := s.units[name]
		at := filepath.Join(out, "api", name)
		if u.std {
			at = filepath.Join(shipped.dir, "api", name)
		}
		args := []string{"api", "--out", at, "--archive", at + ".archive", "--runtime", runtimeDir, "--module", name}
		for _, d := range u.deps {
			args = append(args, "--dep", apis[d])
			if generics[d] != "" {
				args = append(args, "--generic", generics[d])
			}
		}
		if u.seesGo && !u.std {
			args = append(args, "--go-packages", goPkgs, "--project", dir)
		}
		apis[name] = at
		list.WriteString("api " + name + " " + at + ".archive\n")
		if u.std {
			shipped.mu.Lock()
			if shipped.apis[name] == "" {
				step(t, "", "", args...)
				shipped.apis[name] = at
			}
			shipped.mu.Unlock()
			continue
		}
		file := filepath.Join(out, name+".kelp")
		whole := filepath.Join(out, name+".whole.kelp")
		bare, without := reduced(t, u.file, u.src, true)
		writeFile(t, file, string(bare))
		writeFile(t, whole, string(u.src))
		var sides []string
		if u.seesGo {
			sides = []string{"--go-packages", goPkgs, "--project", dir}
		}
		for _, w := range without {
			args = append(args, "--without", w)
		}
		step(t, file, "", args...)
		if len(without) > 0 {
			withBodies, _ := reduced(t, u.file, u.src, false)
			writeFile(t, file+".generic", string(withBodies))
			at := filepath.Join(out, "generic", name)
			args = append([]string{"generic", "--out", at, "--archive", at + ".archive", "--api", apis[name]}, sides...)
			for _, d := range u.deps {
				args = append(args, "--dep", apis[d])
				if generics[d] != "" {
					args = append(args, "--generic", generics[d])
				}
			}
			step(t, file+".generic", "", args...)
			generics[name] = at
			list.WriteString("generic " + name + " " + at + ".archive\n")
		}
		open := filepath.Join(out, "published", name)
		args = append([]string{"publish", "--out", open, "--api", apis[name]}, sides...)
		for _, d := range u.deps {
			args = append(args, "--dep", apis[d])
		}
		writeFile(t, file+".published", string(publishable(t, u.file, u.src)))
		step(t, file+".published", "", args...)
		published[name] = open
		impl := filepath.Join(out, "impl", name)
		args = []string{"impl", "--out", impl, "--api", at}
		for _, d := range u.deps {
			args = append(args, "--dep", apis[d])
			if generics[d] != "" {
				args = append(args, "--generic", generics[d])
			}
		}
		if u.seesGo {
			args = append(args, "--go-packages", goPkgs, "--project", dir)
		}
		if name == "Main" {
			args = append(args, "--entry")
		}
		for _, d := range s.g.order {
			if published[d] != "" && s.reaches(u, s.units[d]) {
				args = append(args, "--published", published[d])
			}
		}
		if generics[name] != "" {
			args = append(args, "--own-generic", generics[name])
		}
		step(t, whole, "", args...)
		list.WriteString("impl " + name + " " + impl + "\n")
		ownSymbols(t, name, filepath.Join(impl, archiveName))
	}
	modules = filepath.Join(out, "modules")
	writeFile(t, modules, list.String())
	args := []string{"link", "--out", out, "--name", "main", "--main", "Main", "--runtime", runtimeDir, "--godebug", godebugOf(t, dir)}
	if goPkgs != "" {
		args = append(args, "--go-packages", goPkgs)
	}
	step(t, "", modules, args...)
	return filepath.Join(out, "bin", "main"), modules
}

// ownSymbols checks that what a module's implementation defines cannot be taken
// for another module's: a symbol without a package names the module. The linker
// is no help, not even with -strictdups: it compares the bytes of symbols, and
// those of two closures are equal but for the relocation that says whose code
// they mean.
func ownSymbols(t *testing.T, module, archive string) {
	t.Helper()
	out, err := exec.Command("go", "tool", "nm", archive).Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range strings.Split(string(out), "\n") {
		if _, name, ok := strings.Cut(l, " _."); ok && !strings.HasPrefix(name, "X_"+strings.ReplaceAll(strings.ReplaceAll(module, "_", "__"), ".", "_")+"_0") {
			t.Errorf("%s defines %s, which another module can define too", module, name)
		}
	}
}

// sameInSteps checks that a program behaves the same however it is built.
func sameInSteps(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "go.mod"), "module example.org/p\n\ngo 1.23\n")
	for name, src := range files {
		writeFile(t, filepath.Join(dir, filepath.FromSlash(name)), src)
	}
	run := func(bin string) string {
		out, err := exec.Command(bin).CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return string(out)
	}
	want := run(builtWhole(t, dir, false))
	bin, modules := buildInSteps(t, dir)
	if got := run(bin); got != want {
		t.Errorf("built in steps the program prints\n%s\nand built as a whole\n%s", got, want)
	}
	shipped, _ := shippedOnce()
	for name := range files {
		module := strings.ReplaceAll(strings.TrimSuffix(name, ".kelp"), "/", ".")
		if !strings.Contains(files[name], "[Test]") {
			continue
		}
		tests := filepath.Join(filepath.Dir(modules), "tests", module)
		step(t, "", modules, "test", "--out", tests+".at-once", "--name", "tests", "--main", module, "--runtime", filepath.Join(shipped.dir, "runtime"), "--godebug", godebugOf(t, dir))
		step(t, "", modules, "link-tests", "--out", tests, "--name", "tests", "--main", module, "--runtime", filepath.Join(shipped.dir, "runtime"), "--godebug", godebugOf(t, dir))
		step(t, "", "", "run-tests", "--out", tests+".ran", "--tests", tests, "--except")
	}
	return want
}

// Modules that use the same names for different things.
func TestStepsKeepModulesApart(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	module := func(imports, number string) string {
		return strings.ReplaceAll(imports+twin, "11", number)
	}
	want := sameInSteps(t, map[string]string{
		"One.kelp":        module("", "101"),
		"Two.kelp":        module("import One\n", "202") + "\nString below() {\n  One.report()\n}\n",
		"Deep/One.kelp":   module("import Two\n", "303") + "\nString below() {\n  Two.report() ++ Two.below()\n}\n",
		"Deep_One.kelp":   module("", "404"),
		"Deep/Under.kelp": "import Deep.One\n\nString report() {\n  One.report()\n}\n",
		"Main.kelp":       "import One\nimport Two\nimport Deep.One as Third\nimport Deep_One as Fourth\nimport Deep.Under\nimport Std.Process\n\nmain[Go]() {\n  Process.print(One.report())\n  Process.print(Two.report())\n  Process.print(Third.report())\n  Process.print(Fourth.report())\n  Process.print(Under.report())\n  Process.print(Two.below())\n  Process.print(Third.below())\n}\n",
	})
	for _, n := range []string{"101", "202", "303", "404"} {
		if !slices.ContainsFunc(strings.Split(want, "\n"), func(l string) bool { return strings.Contains(l, n) }) {
			t.Errorf("no module reports %s:\n%s", n, want)
		}
	}
}

// A Go package imported for what its init functions do, as a database driver is:
// the program names nothing of it.
func TestStepsKeepImportsThatNothingNames(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	hashes := func(imported string) string {
		return "import go \"crypto\" as Crypto\n" + imported + "\nBool hasMd5[Go]() {\n  Crypto.MD5.Available()\n}\n"
	}
	const main = "import Hashes\nimport Std.Process\n\nmain[Go]() {\n  Process.print(\"${Hashes.hasMd5()}\")\n}\n"
	for want, imported := range map[string]string{"False": "", "True": "import go \"crypto/md5\" as Md5\n"} {
		if got := sameInSteps(t, map[string]string{"Hashes.kelp": hashes(imported), "Main.kelp": main}); strings.TrimSpace(got) != want {
			t.Errorf("with the import %q the program prints %q", imported, got)
		}
	}
}

// Random modules that give the same names other values: no value may come from
// another module.
func TestStepsOfRandomPrograms(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	for seed := int64(1); seed <= 3; seed++ {
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			for name, src := range map[string]string{
				"go.mod":     "module example.org/p\n\ngo 1.23\n",
				"One.kelp":   randprog.Values(100*seed, 48),
				"Two.kelp":   "import One\n\n" + randprog.Values(100*seed+1, 48) + "\nArray<Int> below() {\n  One.wrong()\n}\n",
				"Three.kelp": randprog.Values(100*seed+2, 48),
				"Main.kelp":  "import One\nimport Two\nimport Three\nimport Std.Process\n\nmain[Go]() {\n  Process.print(\"${One.wrong()} ${Two.wrong()} ${Two.below()} ${Three.wrong()}\")\n}\n",
			} {
				writeFile(t, filepath.Join(dir, name), src)
			}
			bin, _ := buildInSteps(t, dir)
			out, err := exec.Command(bin).CombinedOutput()
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if got := strings.TrimSpace(string(out)); got != "[] [] [] []" {
				t.Errorf("wrong values in One, Two, One seen from Two, and Three: %s", got)
			}
		})
	}
}

// Modules that handle what the functions of others require: their code is followed
// from one to the next, and what it calls lies in packages that the module does not
// import.
func TestStepsFollowHandlers(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	for seed := int64(1); seed <= 3; seed++ {
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			t.Parallel()
			files := map[string]string{}
			for name, src := range randprog.Modules(seed, 8) {
				if name == "Main" {
					src = "import Std.Process\n" + src + "main[Go]() {\n  Process.print(\"made\")\n}\n"
				}
				files[name+".kelp"] = src
			}
			sameInSteps(t, files)
		})
	}
}

// An instance that the compiler derived in a module is in no interface, and code
// that others take of the module can name it.
func TestStepsTakeCodeWithDerivedInstances(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	got := sameInSteps(t, map[string]string{
		"Task.kelp": "type Task(String title, Option<Int> due)\n",
		"Store.kelp": `import Task (Task)
import Std.Json
import Std.Map (Map)

type _Kept(Array<Task> tasks, Map<String, Int> counts)

effect Store {
  save(Array<Task> tasks)
}

a inText[r](a fn[Store, r]() action) {
  (result, _) = runState("", () -> match action() {
    Store.save(tasks) -> State.update((_) -> Json.encode(_Kept(tasks, counts = Map.fromArray([("all", tasks.length())]))))
  })
  result
}

String written(Array<Task> tasks) {
  Json.encode(_Kept(tasks, counts = Empty.empty()))
}
`,
		"Main.kelp": `import Store (Store)
import Task (Task)
import Std.Process

main[Go]() {
  tasks = [Task(title = "one", due = Some(3))]
  Process.print(Store.inText(() -> {
    Store.save(tasks)
    "saved"
  }))
  Process.print(Store.written(tasks))
}
`,
	})
	if want := "saved\n{\"tasks\":[{\"title\":\"one\",\"due\":3}],\"counts\":{}}\n"; got != want {
		t.Errorf("%q, want %q", got, want)
	}
}

// twin has the number 11 in everything that can be mixed up.
const twin = `
import Std.String
import Std.Time (Duration)

type Point(Int x, Int y)

type _Secret = _Hidden(Int code) | _Open

class Named<a> {
  String nameOf(a value)
}

instance Named<Point> {
  nameOf(value) { "point 11 " ++ Show.show(value.x) }
}

instance Named<_Secret> {
  nameOf(value) {
    match value {
      _Hidden(code) -> "hidden 11 " ++ Show.show(code),
      _Open -> "open 11"
    }
  }
}

effect Ask {
  Int ask(Int n)
}

Int number = 11

Int _private = 11 + 1

String text = "text 11"

Duration retry = Time.seconds(11)

Point point = Point(x = 11, y = 2)

Array<Int> items = Functor.map([1, 2], (n) -> n * 11)

Int fn(Int) adder = (n) -> n + 11

Int applied() {
  adder(1) + _private
}

Int summed(Int n) {
  Foldable.fold(items, n, (sum, item) -> sum + item * 11)
}

Int nested() {
  outer = (Int a) -> {
    inner = (Int b) -> a * b + 11
    inner(3)
  }
  outer(2)
}

Int _asked[Ask]() {
  Ask.ask(1) + Ask.ask(2)
}

Int handled() {
  match _asked() {
    Ask.ask(n) -> n * 11,
    else value -> value
  }
}

a chosen(a value, a other, Bool fn(a) keep) {
  if keep(value) { value } else { other }
}

Int viaGeneric() {
  chosen(11, 1, (n) -> n > 5)
}

Duration first() {
  retry
}

theValuesAreItsOwn[Test]() {
  Test.assertEqual((11, "text 11", Time.seconds(11)), (number, text, first()))
}

String report() {
  String.join([
    Show.show(number),
    text,
    Show.show(first()),
    Show.show(point),
    Show.show(items),
    Show.show(applied()),
    Show.show(summed(1)),
    Show.show(nested()),
    Show.show(handled()),
    Show.show(viaGeneric()),
    Named.nameOf(point),
    Named.nameOf(_Hidden(code = 4)),
    Named.nameOf(_Open)
  ], ", ")
}
`

// A module whose class every type gets by itself compares values of a type of its own in
// the instances for the parts. Their bodies are written out in the modules whose types
// get the class, with the instance that the compiler derived for that comparison, which
// is in no interface.
func TestStepsShareTheInstancesOfDerivedCode(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	const lists = `
type Style = Short | Long(Int width)

type Plain = Loud | Quiet

type Options(Style style, Plain plain)

class Listed<a> {
  String list(a value, Options options)
}

instance Listed<Int> {
  list(value, options) { if options.plain == Loud { "${value}!" } else { "${value}" } }
}

instance Listed<Record<label, fields>>[Listed<fields>] {
  list(value, options) { value.fields.list(options) }
}

instance Listed<NoFields> {
  list(_, options) { if options.style == Short { "" } else { "." } }
}

instance Listed<Field<label, t, rest>>[Known<label>, Listed<t>, Listed<rest>] {
  list(value, options) {
    Label<label> label = Known.label()
    before = if options.style.max(Short) == Short || options.plain.show() == "Loud" { "" } else { "${options.style} ${label.name}=" }
    before ++ value.value.list(options) ++ " " ++ value.rest.list(options)
  }
}

instance Listed<Variants<label, cases>>[Listed<cases>] {
  list(value, options) {
    same = (style = options.style, by = 1) == (style = Short, by = 1) || [options.style] == [Short] || _isShort(Some(options), 1)
    if same { value.cases.list(options) } else { value.cases.list(options) ++ "long" }
  }
}

Bool _isShort(Option<Options> options, a other) {
  options.map((one) -> (one.plain, one.style)) == Some((Quiet, Short))
}

instance Listed<Case<label, fields, rest>>[Known<label>, Listed<fields>, Listed<rest>] {
  list(value, options) {
    match value {
      IsCase(fields) -> if options == Options(style = Short, plain = Quiet) { "" } else { fields.list(options) },
      OtherCase(rest) -> rest.list(options)
    }
  }
}

instance Listed<NoCases> {
  list(_, _) { "" }
}
`
	got := sameInSteps(t, map[string]string{
		"Lists.kelp": lists[1:],
		"Main.kelp": `import Lists (Listed, Options)
import Std.Process

type Point(Int x, Int y)

type Shape = Dot(Point at) | Line(Point from, Point to)

main[Go]() {
  long = Options(style = Lists.Long(width = 3), plain = Lists.Quiet)
  Process.print(Point(x = 1, y = 2).list(long))
  Process.print(Dot(at = Point(x = 1, y = 2)).list(Options(style = Lists.Short, plain = Lists.Loud)))
  Process.print(Dot(at = Point(x = 1, y = 2)).list(long))
}
`,
	})
	if want := "Long(width = 3) x=1 Long(width = 3) y=2 .\n1! 2!  \nLong(width = 3) at=Long(width = 3) x=1 Long(width = 3) y=2 . .long\n"; got != want {
		t.Errorf("%q, want %q", got, want)
	}
}
