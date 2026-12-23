package driver

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"kelp/internal/diag"
)

func TestGraphReportsMissingModuleAndCycle(t *testing.T) {
	fx := newFixture(t, map[string]string{
		"Main.kelp":     "import A\nimport Missing\nsig main\n",
		"A.kelp":        "import B\nsig a\n",
		"B.kelp":        "import C\nsig b\n",
		"C.kelp":        "import A\nsig c\n",
		"Other.kelp":    "sig other\nerror\n",
		"Unused.kelp":   "import Unused\n",
		"Nested/D.kelp": "import C\n",
	})
	ds, st := fx.check(".")
	byCode := map[diag.Code][]diag.Diagnostic{}
	for _, d := range ds {
		byCode[d.Code] = append(byCode[d.Code], d)
	}
	if got := byCode[CodeModuleNotFound]; len(got) != 1 || got[0].Span.File != "Main.kelp" || got[0].Span.Start.Line != 2 {
		t.Errorf("missing module: got %v", got)
	}
	cycles := byCode[CodeImportCycle]
	if len(cycles) != 2 {
		t.Fatalf("want two cycles, got %v", cycles)
	}
	if cycles[0].Message != "import cycle: A -> B -> C -> A" || cycles[0].Span.File != "A.kelp" || len(cycles[0].Related) != 2 {
		t.Errorf("cycle diagnostic: %+v", cycles[0])
	}
	if cycles[1].Message != "import cycle: Unused -> Unused" {
		t.Errorf("self import: %+v", cycles[1])
	}
	// Modules on or behind a broken edge are not checked; the rest is, and
	// its errors are reported in the same run.
	if !slices.Equal(st.Checked, []string{"Other", "Std.Prelude"}) {
		t.Errorf("checked %v", st.Checked)
	}
	if len(byCode["E0300"]) != 1 {
		t.Errorf("the independent module's type error is missing: %v", ds)
	}
}

func TestBadModulePaths(t *testing.T) {
	fx := newFixture(t, map[string]string{
		"lower/X.kelp": "sig x\n",
		"Std/Foo.kelp": "sig foo\n",
		"Good.kelp":    "sig good\n",
		"_skip/Y.kelp": "garbage\n",
		"Sub/go.mod":   "module other\n",
		"Sub/Z.kelp":   "garbage\n",
	})
	ds, st := fx.check(".")
	if got := codes(ds); !slices.Equal(got, []string{"E0004", "E0004"}) {
		t.Fatalf("got %v", ds)
	}
	if ds[0].Span.File != "Std/Foo.kelp" || ds[1].Span.File != "lower/X.kelp" {
		t.Errorf("spans: %v", ds)
	}
	if !slices.Contains(st.Checked, "Good") {
		t.Errorf("Good not checked: %v", st.Checked)
	}
	ds, _ = fx.check("good.kelp")
	// Either the file does not exist (case-sensitive file system) or its
	// spelling does not match the disk; never module "good".
	if len(ds) != 1 || ds[0].Code != CodeBadModuleName && ds[0].Code != CodeFileNotFound {
		t.Errorf("wrong-case path: %v", ds)
	}
	ds, _ = fx.check("Nope.kelp")
	if len(ds) != 1 || ds[0].Code != CodeFileNotFound {
		t.Errorf("missing path: %v", ds)
	}
}

func TestNoProject(t *testing.T) {
	dir := t.TempDir()
	opt := &Options{Dir: dir, fe: newFake(), stdFS: fakeStd, exeFP: "x"}
	ds, err := Check(context.Background(), opt, []string{"."})
	if err != nil || len(ds) != 1 || ds[0].Code != CodeNoProject {
		t.Fatalf("got %v, %v", ds, err)
	}
}

func TestCacheSkipsUnchangedModules(t *testing.T) {
	fx := newFixture(t, map[string]string{
		"Lib.kelp":  "sig f\nbody 1\n",
		"Main.kelp": "import Lib\nsig main\nbody\n",
		"Far.kelp":  "import Main\nsig far\n",
	})
	_, st := fx.check("Far.kelp")
	if !slices.Equal(st.Checked, []string{"Far", "Lib", "Main", "Std.Prelude"}) {
		t.Fatalf("cold run checked %v", st.Checked)
	}
	parses := fx.fe.count("parse")

	_, st = fx.check("Far.kelp")
	if len(st.Checked) != 0 || len(st.Cached) != 4 || fx.fe.count("parse") != parses {
		t.Fatalf("warm run checked %v, parsed %d more", st.Checked, fx.fe.count("parse")-parses)
	}

	// A body-only edit changes no interface fingerprint: only the edited
	// module is checked.
	fx.write("Lib.kelp", "sig f\nbody 2\n")
	_, st = fx.check("Far.kelp")
	if !slices.Equal(st.Checked, []string{"Lib"}) {
		t.Fatalf("body edit checked %v", st.Checked)
	}

	// An interface edit re-checks the modules that read it, which here are its
	// importers, and no others as long as theirs stay the same.
	fx.write("Lib.kelp", "sig f\nsig g\nbody 2\n")
	_, st = fx.check("Far.kelp")
	if !slices.Equal(st.Checked, []string{"Lib", "Main"}) {
		t.Fatalf("interface edit checked %v", st.Checked)
	}

	// A different compiler invalidates everything.
	fx.fp = "fake-compiler-2"
	_, st = fx.check("Far.kelp")
	if len(st.Checked) != 4 {
		t.Fatalf("new compiler checked %v", st.Checked)
	}

	// --no-cache recomputes everything.
	opt := fx.options()
	opt.NoCache = true
	if _, err := Check(context.Background(), opt, []string{"Far.kelp"}); err != nil {
		t.Fatal(err)
	}
	if len(opt.Stats.Checked) != 4 {
		t.Fatalf("--no-cache checked %v", opt.Stats.Checked)
	}
}

func TestCacheNeverStoresErrors(t *testing.T) {
	fx := newFixture(t, map[string]string{"Main.kelp": "sig main\nerror\n"})
	for range 2 {
		ds, st := fx.check(".")
		if len(ds) != 1 || ds[0].Code != "E0300" || !slices.Contains(st.Checked, "Main") {
			t.Fatalf("got %v, checked %v", ds, st.Checked)
		}
	}
}

func TestCacheReplaysWarningsAndSurvivesCorruption(t *testing.T) {
	fx := newFixture(t, map[string]string{"Main.kelp": "sig main\n"})
	fx.check(".")
	idx := cachePath(stateDir(filepath.Join(fx.dir, "_kelp"), fx.fp))
	if err := os.WriteFile(idx, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, st := fx.check(".")
	if len(st.Checked) != 2 {
		t.Fatalf("a corrupt cache must be ignored, checked %v", st.Checked)
	}
}

func TestPanicsBecomeInternalErrors(t *testing.T) {
	fx := newFixture(t, map[string]string{
		"A.kelp": "sig a\npanic check\n",
		"B.kelp": "sig b\nerror\n",
		"C.kelp": "panic parse\n",
	})
	var out, errb bytes.Buffer
	code := mainWith(context.Background(), []string{"-C", fx.dir, "check", "--json", "."},
		&Options{fe: fx.fe, stdFS: fakeStd, exeFP: fx.fp, Stdout: &out, Stderr: &errb})
	if code != 2 {
		t.Errorf("exit code %d, want 2", code)
	}
	ds, err := diag.ReadJSON(&out)
	if err != nil {
		t.Fatal(err)
	}
	if got := codes(ds); !slices.Equal(got, []string{"E0009", "E0300", "E0009"}) {
		t.Fatalf("got %v", ds)
	}
	if !strings.Contains(ds[0].Message, "check of module A") || !strings.Contains(ds[0].Message, "fake check bug") {
		t.Errorf("message %q", ds[0].Message)
	}
	if !strings.Contains(ds[2].Message, "parse of module C") {
		t.Errorf("message %q", ds[2].Message)
	}
}

func TestSyntaxErrorsSkipBodiesButKeepDependents(t *testing.T) {
	fx := newFixture(t, map[string]string{
		"Lib.kelp":  "sig f\nsyntax\nerror\n",
		"Main.kelp": "import Lib\nsig main\nerror\n",
	})
	ds, st := fx.check(".")
	if got := codes(ds); !slices.Equal(got, []string{"E0100", "E0300"}) {
		t.Fatalf("got %v", ds)
	}
	if ds[1].Span.File != "Main.kelp" || slices.Contains(st.Checked, "Lib") {
		t.Errorf("Lib's body must not be checked: %v, checked %v", ds, st.Checked)
	}
}

func TestEmitWritesChangedFilesAndRemovesStale(t *testing.T) {
	fx := newFixture(t, map[string]string{
		"Main.kelp":     "import Lib\nsig main\n",
		"Lib.kelp":      "import Deep.Mod\nsig f\n",
		"Deep/Mod.kelp": "sig g\n",
	})
	ds, _ := fx.emit("Main.kelp")
	if len(ds) != 0 {
		t.Fatal(ds)
	}
	gen := filepath.Join(fx.dir, "_kelp", "gen")
	for _, f := range []string{"Main/module.go", "Lib/module.go", "Deep/Mod/module.go", "Std/Prelude/module.go", "rt/rt.go", "_main/main.go"} {
		if _, err := os.Stat(filepath.Join(gen, f)); err != nil {
			t.Errorf("missing %s", f)
		}
	}
	// A file the driver does not own, and a stale module whose source is
	// gone.
	stray := filepath.Join(gen, "Gone", "module.go")
	os.MkdirAll(filepath.Dir(stray), 0o755)
	os.WriteFile(stray, []byte("package LGone\n"), 0o644)
	mainGo := filepath.Join(gen, "Main", "module.go")
	old, _ := os.Stat(mainGo)
	os.Chtimes(mainGo, old.ModTime().Add(-3600e9), old.ModTime().Add(-3600e9))
	before, _ := os.Stat(mainGo)

	fx.write("Lib.kelp", "import Deep.Mod\nsig f\nbody changed\n")
	ds, st := fx.emit("Main.kelp")
	if len(ds) != 0 {
		t.Fatal(ds)
	}
	if !slices.Equal(st.Checked, []string{"Lib"}) {
		t.Errorf("checked %v", st.Checked)
	}
	after, _ := os.Stat(mainGo)
	if !after.ModTime().Equal(before.ModTime()) {
		t.Errorf("unchanged file was rewritten")
	}
	if _, err := os.Stat(stray); !os.IsNotExist(err) {
		t.Errorf("stale module directory kept")
	}

	// A module that left the program keeps its files while its source
	// exists.
	fx.write("Lib.kelp", "sig f\nbody changed\n")
	fx.emit("Main.kelp")
	if _, err := os.Stat(filepath.Join(gen, "Deep", "Mod", "module.go")); err != nil {
		t.Errorf("a module that still exists must keep its files: %v", err)
	}

	// Deleting what kelp emit wrote loses nothing, and deleting the code that
	// the cache speaks of forces it to be emitted again.
	os.Remove(mainGo)
	if _, st = fx.emit("Main.kelp"); len(st.Checked) != 0 {
		t.Errorf("checked %v", st.Checked)
	}
	if _, err := os.Stat(mainGo); err != nil {
		t.Error("Main not written again")
	}
	os.RemoveAll(filepath.Join(stateDir(filepath.Join(fx.dir, "_kelp"), fx.fp), "Main"))
	_, st = fx.emit("Main.kelp")
	if !slices.Equal(st.Checked, []string{"Main"}) {
		t.Errorf("checked %v", st.Checked)
	}
	if _, err := os.Stat(mainGo); err != nil {
		t.Error("Main not re-emitted")
	}
}

func TestEmitRequiresExportedMain(t *testing.T) {
	fx := newFixture(t, map[string]string{"Main.kelp": "sig other\n"})
	ds, _ := fx.emit("Main.kelp")
	if len(ds) != 1 || ds[0].Code != CodeNoMain {
		t.Fatalf("got %v", ds)
	}
}

func TestOutputMustBeInsideProject(t *testing.T) {
	fx := newFixture(t, map[string]string{"Main.kelp": "sig main\n"})
	opt := fx.options()
	opt.Out = t.TempDir()
	ds, _ := Emit(context.Background(), opt, "Main.kelp")
	if len(ds) != 1 || ds[0].Code != CodeOutsideProject {
		t.Fatalf("got %v", ds)
	}
}

func TestGoImportsLoadedOnlyWhenChecking(t *testing.T) {
	fx := newFixture(t, map[string]string{"Main.kelp": "import go \"fmt\" as Fmt\nsig main\n"})
	fx.check(".")
	if fx.fe.count("importer") != 1 || len(fx.fe.seenGo) != 1 {
		t.Fatalf("importer created %d times, seen %v", fx.fe.count("importer"), fx.fe.seenGo)
	}
	fx.check(".")
	if fx.fe.count("importer") != 1 {
		t.Fatalf("a fully cached run must not load Go packages")
	}
	// When the Go side changes, a module is asked for again what it asked, and
	// checked again when an answer differs.
	fx.write("go.mod", "module example.org/p\n\ngo 1.24\n")
	if _, st := fx.check("."); len(st.Checked) != 0 || fx.fe.count("importer") != 2 {
		t.Fatalf("the same answers: checked %v, %d importers", st.Checked, fx.fe.count("importer"))
	}
	if fx.check("."); fx.fe.count("importer") != 2 {
		t.Fatal("that the answers hold was not remembered")
	}
	fx.fe.goChange = "2"
	fx.write("go.mod", "module example.org/p\n\ngo 1.25\n")
	if _, st := fx.check("."); !slices.Equal(st.Checked, []string{"Main"}) {
		t.Fatalf("another answer: checked %v", st.Checked)
	}
}

func TestTestRunnerNeedsCoreOfTestModules(t *testing.T) {
	fx := newFixture(t, map[string]string{"T.kelp": "test one\ntest two\n"})
	s := func() *session {
		opt := fx.options()
		s, _ := newSession(context.Background(), opt, modeTest)
		if err := s.compile([]string{"T.kelp"}); err != nil {
			t.Fatal(err)
		}
		s.finish()
		return s
	}
	first := s()
	if got := first.testModules(); !slices.Equal(got, []string{"T"}) {
		t.Fatalf("test modules %v", got)
	}
	data, err := os.ReadFile(first.genPath(first.runnerRec.File))
	if err != nil || !strings.Contains(string(data), "// T") {
		t.Fatalf("test main: %q %v", data, err)
	}
	second := s()
	if second.units["T"].checked || len(second.units["T"].testsInfo()) != 2 {
		t.Fatalf("an unchanged test module must come from the cache with its tests")
	}
}

func TestFmt(t *testing.T) {
	fx := newFixture(t, map[string]string{
		"Clean.kelp":            "sig a\n",
		"Messy.kelp":            "sig b   \n",
		"Broken.kelp":           "syntax\n",
		"Bad.kelp":              "unstable\n",
		"testdata/Skip.kelp":    "skip   \n",
		"nested/go.mod":         "module other\n",
		"nested/Inner.kelp":     "x  \n",
		"lower/not_module.kelp": "y \n",
	})
	opt := fx.options()
	changed, ds, err := Fmt(context.Background(), opt, []string{"."}, true)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"Messy.kelp", "lower/not_module.kelp", "nested/Inner.kelp"}; !slices.Equal(changed, want) {
		t.Errorf("changed %v, want %v", changed, want)
	}
	if got := codes(ds); !slices.Equal(got, []string{"E0009", "E0100"}) || ds[0].Span.File != "Bad.kelp" {
		t.Errorf("diagnostics %v", ds)
	}
	if data, _ := os.ReadFile(filepath.Join(fx.dir, "Messy.kelp")); string(data) != "sig b   \n" {
		t.Error("--check wrote a file")
	}
	changed, _, _ = Fmt(context.Background(), fx.options(), []string{"Messy.kelp"}, false)
	if data, _ := os.ReadFile(filepath.Join(fx.dir, "Messy.kelp")); string(data) != "sig b\n" || len(changed) != 1 {
		t.Errorf("not rewritten: %q %v", data, changed)
	}
	if data, _ := os.ReadFile(filepath.Join(fx.dir, "Bad.kelp")); string(data) != "unstable\n" {
		t.Error("a file the formatter mishandles must be left alone")
	}

	var out, errb bytes.Buffer
	code := mainWith(context.Background(), []string{"-C", fx.dir, "fmt", "--check", "nested"},
		&Options{fe: fx.fe, stdFS: fakeStd, exeFP: fx.fp, Stdout: &out, Stderr: &errb})
	if code != 1 || out.String() != "nested/Inner.kelp\n" {
		t.Errorf("fmt --check: code %d, stdout %q, stderr %q", code, out.String(), errb.String())
	}
}

func TestJSImportsAreNotModules(t *testing.T) {
	fx := newFixture(t, map[string]string{"Main.kelp": "import js \"preact\" as Preact\nsig main\n"})
	ds, st := fx.check(".")
	if len(ds) != 0 || !slices.Equal(st.Checked, []string{"Main", "Std.Prelude"}) || fx.fe.count("importer") != 0 {
		t.Fatalf("got %v, checked %v", ds, st.Checked)
	}
}

// TestOnlyModulesBelowAreKnown: a module is told about the modules it depends
// on, directly or not, and never about another that happens to be finished.
func TestOnlyModulesBelowAreKnown(t *testing.T) {
	fx := newFixture(t, map[string]string{
		"A.kelp":    "sig a\n",
		"B.kelp":    "ask A\nsig b\n",
		"C.kelp":    "import A\nask A\nask B\nsig c\n",
		"Main.kelp": "import C\nask A\nask B\nask C\nsig main\n",
	})
	fx.check(".")
	got := slices.Sorted(slices.Values(fx.fe.calls["known"]))
	if want := []string{"C A", "Main A", "Main C"}; !slices.Equal(got, want) {
		t.Errorf("known: %q, want %q", got, want)
	}
}
