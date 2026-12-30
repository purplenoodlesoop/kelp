package check

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"kelp/internal/diag"
	"kelp/internal/goimport"
	"kelp/internal/iface"
	"kelp/internal/stdlist"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// importCache keeps what is known about Go packages between runs of the tests.
var importCache = filepath.Join(os.TempDir(), "kelp-test-imports")

// TestCaseSources checks the sources of the end-to-end cases (tests/) with
// the real Go importer and compares the diagnostics of the parser and the
// checker with those the cases expect. Cases that expect a diagnostic of the
// driver are left to the driver.
func TestCaseSources(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	loadStd()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "tests")); os.IsNotExist(err) {
		t.Skip("no tests/ next to the compiler's sources; the e2e check of nix/go.nix runs this test with them")
	}
	cases, _ := filepath.Glob(filepath.Join(root, "tests", "*", "case.json"))
	if len(cases) == 0 {
		t.Fatal("no cases found")
	}
	importer := goimport.New(goimport.Config{Dir: root, CacheDir: importCache})
	for _, file := range cases {
		dir := filepath.Dir(file)
		t.Run(filepath.Base(dir), func(t *testing.T) {
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			var tc struct {
				Project string
				Command string
				NeedsC  bool
				Lib     string
				Want    struct {
					Diagnostics []struct {
						Code, File, Message string
						Line, Col           int
					}
				}
			}
			if err := json.Unmarshal(data, &tc); err != nil {
				t.Fatal(err)
			}
			for _, d := range tc.Want.Diagnostics {
				if d.File == "kelp.facts" {
					t.Skip("the driver checks kelp.facts")
				}
				if d.Code < "E0100" {
					t.Skipf("expects %s of the driver", d.Code)
				}
			}
			if tc.Lib != "" || tc.Command == "doc" || tc.Command == "deps" {
				t.Skip("needs the driver's source roots; TestEndToEnd checks it")
			}
			if tc.Project == "examples/http" {
				t.Skip("needs a third-party module; TestExamples checks it")
			}
			if tc.Project != "" {
				dir = filepath.Join(root, tc.Project)
			}
			if importsWrapper(t, dir) {
				t.Skip("uses a wrapper of lib/, a source root of the driver; TestEndToEnd checks it")
			}
			importer := importer
			if gos, _ := filepath.Glob(filepath.Join(dir, "*", "*.go")); len(gos) > 0 && tc.Project == "" {
				// The case has Go packages of its own, in the module the
				// end-to-end harness gives it.
				proj := t.TempDir()
				if err := os.CopyFS(proj, os.DirFS(dir)); err != nil {
					t.Fatal(err)
				}
				mod := "module example.org/e2e/" + filepath.Base(dir) + "\n\ngo 1.23\n"
				if err := os.WriteFile(filepath.Join(proj, "go.mod"), []byte(mod), 0o644); err != nil {
					t.Fatal(err)
				}
				env := os.Environ()
				if tc.NeedsC {
					if _, err := exec.LookPath("cc"); err != nil && os.Getenv("KELP_E2E_CC") != "required" {
						t.Skip("no C compiler on PATH")
					}
					env = append(env, "CGO_ENABLED=1")
				}
				importer = goimport.New(goimport.Config{Dir: proj, Env: env, CacheDir: importCache})
			}
			got := checkDir(t, dir, importer, tc.Command != "check" && tc.Command != "test")
			if len(got) != len(tc.Want.Diagnostics) {
				t.Fatalf("got %d diagnostics, want %d:\n%s", len(got), len(tc.Want.Diagnostics), renderDiags(got, nil))
			}
			for i, d := range got {
				w := tc.Want.Diagnostics[i]
				if string(d.Code) != w.Code || d.Span.File != w.File || d.Span.Start.Line != w.Line || d.Span.Start.Col != w.Col || !strings.Contains(d.Message, w.Message) {
					t.Errorf("got %s, want %s:%d:%d %s %q", d.Error(), w.File, w.Line, w.Col, w.Code, w.Message)
				}
			}
		})
	}
}

// TestEverySliceNeedsGo: every call of err_go_slices that needs Go is found, not
// only the first of a function, which is what a message begins with.
func TestEverySliceNeedsGo(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	loadStd()
	root, _ := filepath.Abs(filepath.Join("..", ".."))
	dir := filepath.Join(root, "tests", "err_go_slices")
	if _, err := os.Stat(dir); err != nil {
		t.Skip("no tests/ next to the compiler's sources")
	}
	var got []string
	for _, d := range checkDirRaw(t, dir, goimport.New(goimport.Config{Dir: root, CacheDir: importCache}), false, true) {
		got = append(got, fmt.Sprintf("%d:%d", d.Span.Start.Line, d.Span.Start.Col))
	}
	want := "10:11 11:3 15:11 16:3 20:3 24:3 24:19 29:3 29:23 29:52 34:3 34:16 34:25 34:42"
	if strings.Join(got, " ") != want {
		t.Errorf("got  %s\nwant %s", strings.Join(got, " "), want)
	}
}

// importsWrapper reports whether a module directly in dir imports a Lib.* module.
func importsWrapper(t *testing.T, dir string) bool {
	t.Helper()
	paths, _ := filepath.Glob(filepath.Join(dir, "*.kelp"))
	for _, p := range paths {
		src, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		m, _ := syntax.Parse(filepath.Base(p), src)
		for _, im := range m.Imports {
			if strings.HasPrefix(im.Path, "Lib.") {
				return true
			}
		}
	}
	return false
}

// checkDir checks every module directly in dir, in dependency order.
func checkDir(t *testing.T, dir string, importer goimport.Importer, entry bool) []diag.Diagnostic {
	return checkDirRaw(t, dir, importer, entry, false)
}

// checkDirRaw is checkDir, where raw leaves out Way, which joins the errors of a
// function.
func checkDirRaw(t *testing.T, dir string, importer goimport.Importer, entry, raw bool) []diag.Diagnostic {
	t.Helper()
	paths, _ := filepath.Glob(filepath.Join(dir, "*.kelp"))
	mods := map[string]*syntax.Module{}
	var out []diag.Diagnostic
	broken := map[string]bool{}
	var names []string
	for _, p := range paths {
		src, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		m, ds := syntax.Parse(filepath.Base(p), src)
		name := moduleOf(filepath.Base(p))
		mods[name] = m
		broken[name] = len(ds) > 0
		names = append(names, name)
		out = append(out, ds...)
	}
	sort.Strings(names)
	deps := copyDeps(stdIface)
	done := map[string]bool{}
	var checked []*Module
	var visit func(string)
	visit = func(name string) {
		if done[name] || mods[name] == nil {
			return
		}
		done[name] = true
		for _, im := range mods[name].Imports {
			visit(im.Path)
		}
		cfg := &Config{Module: name, Deps: iface.Of(copyDeps(deps)), Go: importer, Entry: entry && name == "Main"}
		if broken[name] {
			deps[name], _ = Interface(cfg, mods[name])
			return
		}
		src, _ := os.ReadFile(filepath.Join(dir, name+".kelp"))
		checked = append(checked, wayModule(name, name+".kelp", src, deps, func(r *iface.Reader) *Config {
			return &Config{Module: name, Deps: r, Go: importer, Entry: entry && name == "Main"}
		}))
		res, ds := Check(cfg, mods[name])
		deps[name] = res.Interface
		if slices.ContainsFunc(mods[name].Imports, func(im syntax.Import) bool { return broken[im.Path] }) {
			// As in the driver: what is odd here is not the fault of this module.
			ds = slices.DeleteFunc(ds, func(d diag.Diagnostic) bool { return d.Code == codeBug })
		}
		out = append(out, ds...)
	}
	for _, n := range names {
		visit(n)
	}
	diag.Sort(out)
	if raw {
		return out
	}
	return Way(out, checked)
}

// TestFixes applies the fix of the first diagnostic of each source and
// checks that the result has no diagnostics left.
func TestFixes(t *testing.T) {
	loadStd()
	const user = "type User(String id, String name)\n\ntype Project(String id, String name)\n\n"
	const effect = "effect Log {\n  log(String line)\n}\n\n"
	cases := map[string]struct {
		code diag.Code
		src  string
	}{
		"record to declared":    {CodeTypeMismatch, user + "User f((String id, String name) plain) {\n  plain\n}\n"},
		"declared to record":    {CodeTypeMismatch, user + "(String id, String name) f(User user) {\n  user\n}\n"},
		"declared to declared":  {CodeTypeMismatch, user + "Project f(User user) {\n  user\n}\n"},
		"record written out":    {CodeTypeMismatch, user + "User f() {\n  (id = \"1\", name = \"Ann\")\n}\n"},
		"name of a field":       {CodeUnknownField, "type Circle(Float radius)\n\nCircle f(Float r) {\n  Circle(r)\n}\n"},
		"name in a pattern":     {CodeUnknownField, "type Circle(Float radius)\n\nFloat f(Circle c) {\n  Circle(r) = c\n  r\n}\n"},
		"skip fields":           {CodeMissingField, user + "String f(User user) {\n  User(id) = user\n  id\n}\n"},
		"no fields":             {CodeArityMismatch, "type Stop\n\nStop f() {\n  Stop()\n}\n"},
		"requirement, none yet": {CodeUnhandledEffect, effect + "f() {\n  Log.log(\"x\")\n}\n"},
		"requirement, one more": {CodeUnhandledEffect, effect + "f[Fail<Int>](Int n) {\n  Log.log(\"x\")\n  fail(n)\n}\n"},
		"bare operation":        {CodeUnknownName, effect + "f[Log]() {\n  log(\"x\")\n}\n"},
		"bare method":           {CodeUnknownName, "String f(Int n) {\n  show(n)\n}\n"},
		"abort":                 {CodeMustAbort, "Int f() {\n  match fail(\"x\") {\n    Fail.raise(_) -> 0,\n    else n -> n\n  }\n}\n"},
		"second effect": {CodeUnhandledEffect, "a f[Fail<e>, r](e error, a fn[r]() action) {\n  if True { action() } else { fail(error) }\n}\n\n" +
			"Int g[Fail<String>]() {\n  f(\"a\", () -> fail(\"b\"))\n}\n"},
		"second effect, two actions": {CodeUnhandledEffect, effect + "f[Log, r](fn[r]() first, fn[r]() last) {\n  first()\n  Log.log(\"x\")\n  last()\n}\n\n" +
			"g[Log]() {\n  f(() -> Log.log(\"b\"), () -> ())\n}\n"},
		"second effect, method": {CodeUnhandledEffect, effect + "class C<c> {\n  run[Log, r](c value, fn[r]() action)\n}\n\n" +
			"instance C<Int> {\n  run(_value, action) {\n    Log.log(\"x\")\n    action()\n  }\n}\n\ng[Log](Int n) {\n  C.run(n, () -> Log.log(\"b\"))\n}\n"},
		"discard":                    {CodeResultDiscarded, "f[State<Int>]() {\n  State.get()\n  ()\n}\n"},
		"test result":                {CodeBadTestBody, "Int f[Test]() {\n  unreachable(\"x\")\n}\n"},
		"Int64":                      {CodeUnknownName, "Int64 n = 1\n"},
		"missing import":             {CodeUnknownName, "Int f(Array<Int> xs) {\n  Array.length(xs)\n}\n"},
		"missing import, documented": {CodeUnknownName, "/// A module.\n\n/// Its length.\nInt f(String text) {\n  String.length(text)\n}\n"},
		"missing second import":      {CodeUnknownName, "import Std.Int // numbers\n\nInt f(Array<Int> xs) {\n  Array.length(xs) + Int.fromInt32(2)\n}\n"},
		"import under another name":  {CodeUnknownName, "import Std.Array as A\n\nInt f(Array<Int> xs) {\n  A.length(xs) + Array.length(xs)\n}\n"},
		"no list":                    {CodeUnknownName, "import Std.Chan\n\nf(Chan<Int> _channel) {\n  ()\n}\n"},
		"no list, alias":             {CodeUnknownName, "import Std.Chan as C\n\nf(Chan<Int> _channel) {\n  ()\n}\n"},
		"not in the list":            {CodeUnknownName, "import Std.Json (Json)\n\ntype Name(String)\n\ninstance ToJson<Name> {\n  toJson(name, options) {\n    Name(text) = name\n    ToJson.toJson(text, options)\n  }\n}\n"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			run := func(src []byte) []diag.Diagnostic {
				m, ds := syntax.Parse("Main.kelp", src)
				if len(ds) > 0 {
					return ds
				}
				return checkWay(string(src), func(r *iface.Reader) *Config {
					return &Config{Module: "Main", Deps: r}
				}, stdIface, m)
			}
			src := []byte(c.src)
			ds := run(src)
			if len(ds) != 1 || ds[0].Code != c.code || ds[0].Fix == nil {
				t.Fatalf("want one %s with a fix, got:\n%s", c.code, renderDiags(ds, map[string][]byte{"Main.kelp": src}))
			}
			edits := ds[0].Fix.Edits
			sort.SliceStable(edits, func(i, j int) bool { return edits[i].Span.Start.Offset > edits[j].Span.Start.Offset })
			fixed := c.src
			for _, e := range edits {
				fixed = fixed[:e.Span.Start.Offset] + e.NewText + fixed[e.Span.End.Offset:]
			}
			if left := run([]byte(fixed)); len(left) > 0 {
				t.Errorf("the fixed source does not check:\n%s\n%s", fixed, renderDiags(left, map[string][]byte{"Main.kelp": []byte(fixed)}))
			}
		})
	}
}

// TestInstancesOfSiblings: two modules that do not know each other may each
// declare an instance for a Go type; the module that brings them together
// reports it.
func TestInstancesOfSiblings(t *testing.T) {
	loadStd()
	run := func(name, src string, more ...string) []diag.Diagnostic {
		deps := copyDeps(stdIface)
		for _, m := range more {
			p, _ := syntax.Parse(m+".kelp", []byte("import go \"net/http\" as Http\n\ninstance Show<Http.Request> {\n  show(value) { \"\" }\n}\n"))
			res, ds := Check(&Config{Module: m, Deps: iface.Of(copyDeps(stdIface)), Go: fakeGo()}, p)
			if len(ds) > 0 {
				t.Fatal(ds)
			}
			deps[m] = res.Interface
		}
		p, _ := syntax.Parse(name+".kelp", []byte(src))
		_, ds := Check(&Config{Module: name, Deps: iface.Of(deps), Go: fakeGo()}, p)
		return ds
	}
	if ds := run("Main", "import A\n", "A"); len(ds) > 0 {
		t.Errorf("one instance: %v", ds)
	}
	ds := run("Main", "import A\nimport B\n", "A", "B")
	if len(ds) != 1 || ds[0].Code != CodeDuplicateInstance || ds[0].Span.Start.Line != 1 {
		t.Errorf("two instances: got %v", ds)
	}
}

// TestManyFields: a match on a type with many fields is still checked in
// full.
func TestManyFields(t *testing.T) {
	loadStd()
	var fields, tests []string
	for i := range 100 {
		n := "f" + strings.Repeat("x", i)
		fields = append(fields, "Bool "+n)
		tests = append(tests, n+" = _")
	}
	tests[99] = strings.Replace(tests[99], "_", "True", 1)
	src := "type Wide(" + strings.Join(fields, ", ") + ")\n\nInt f(Wide w) {\n  match w {\n    Wide(" + strings.Join(tests, ", ") + ") -> 1\n  }\n}\n"
	m, ds := syntax.Parse("Main.kelp", []byte(src))
	if len(ds) > 0 {
		t.Fatal(ds)
	}
	_, ds = Check(&Config{Module: "Main", Deps: iface.Of(copyDeps(stdIface))}, m)
	if len(ds) != 1 || ds[0].Code != CodeNonExhaustive {
		t.Errorf("want one %s, got %v", CodeNonExhaustive, ds)
	}
}

// TestTypeModules: typeModules names the built-in types of the prelude that
// have a module of the standard library of the same name.
func TestTypeModules(t *testing.T) {
	all, err := stdlist.Load()
	if err != nil {
		t.Fatal(err)
	}
	modules := map[string]bool{}
	for _, m := range all {
		modules[m.Name] = true
	}
	for _, d := range types.Builtins[types.PreludeModule] {
		if name := d.Name.Name; typeModules[name] != modules["Std."+name] {
			t.Errorf("typeModules[%q] = %v, but Std.%s exists: %v", name, typeModules[name], name, modules["Std."+name])
		}
	}
}
