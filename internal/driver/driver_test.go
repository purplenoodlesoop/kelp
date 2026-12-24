package driver

import (
	"bytes"
	"context"
	"io/fs"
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
	opt := &Options{Dir: dir, fe: newFake(), stdFS: fakeStd}
	ds, err := Check(context.Background(), opt, []string{"."})
	if err != nil || len(ds) != 1 || ds[0].Code != CodeNoProject {
		t.Fatalf("got %v, %v", ds, err)
	}
}

func TestPanicsBecomeInternalErrors(t *testing.T) {
	fx := newFixture(t, map[string]string{
		"A.kelp": "sig a\npanic check\n",
		"B.kelp": "sig b\nerror\n",
		"C.kelp": "panic parse\n",
	})
	ds, st := fx.check(".")
	if !st.Internal {
		t.Error("the run does not say that the compiler has a bug")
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

func TestEmitWritesTheProgram(t *testing.T) {
	fx := newFixture(t, map[string]string{
		"Main.kelp":     "import Lib\nsig main\n",
		"Lib.kelp":      "import Deep.Mod\nsig f\n",
		"Deep/Mod.kelp": "sig g\n",
		"Other.kelp":    "sig h\n",
	})
	gen := filepath.Join(fx.dir, "_kelp", "gen")
	written := func() []string {
		t.Helper()
		if ds, _ := fx.emit("Main.kelp"); len(ds) != 0 {
			t.Fatal(ds)
		}
		var files []string
		if err := fs.WalkDir(os.DirFS(gen), ".", func(p string, e fs.DirEntry, err error) error {
			if err == nil && !e.IsDir() {
				files = append(files, p)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return files
	}
	want := []string{"Deep/Mod/module.go", "Lib/module.go", "Main/module.go", "Std/Prelude/module.go", "_main/main.go", "rt/rt.go"}
	if got := written(); !slices.Equal(got, want) {
		t.Errorf("wrote %v, want %v", got, want)
	}
	// What a module left behind that is no part of the program any more goes.
	fx.write("Lib.kelp", "sig f\n")
	if got := written(); !slices.Equal(got, want[1:]) {
		t.Errorf("wrote %v, want %v", got, want[1:])
	}
}

func TestEmitRequiresExportedMain(t *testing.T) {
	fx := newFixture(t, map[string]string{"Main.kelp": "sig other\n"})
	ds, _ := fx.emit("Main.kelp")
	if len(ds) != 1 || ds[0].Code != CodeNoMain {
		t.Fatalf("got %v", ds)
	}
}

func TestGoImportsLoadedOnlyWhenNeeded(t *testing.T) {
	fx := newFixture(t, map[string]string{"Main.kelp": "import go \"fmt\" as Fmt\nsig main\n", "Plain.kelp": "sig plain\n"})
	fx.check("Plain.kelp")
	if n := fx.fe.count("importer"); n != 0 {
		t.Fatalf("importer created %d times for a program without Go packages", n)
	}
	fx.check(".")
	if fx.fe.count("importer") != 1 || len(fx.fe.seenGo) != 1 {
		t.Fatalf("importer created %d times, seen %v", fx.fe.count("importer"), fx.fe.seenGo)
	}
}

func TestTestRunner(t *testing.T) {
	fx := newFixture(t, map[string]string{"T.kelp": "test one\ntest two\n", "Plain.kelp": "sig plain\n"})
	s, err := newSession(context.Background(), fx.options(), modeTest)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.compile([]string{"."}); err != nil {
		t.Fatal(err)
	}
	if got := s.testModules(); !slices.Equal(got, []string{"T"}) || len(s.selectTests()) != 2 {
		t.Fatalf("test modules %v, tests %v", got, s.selectTests())
	}
	data, err := os.ReadFile(filepath.Join(s.genDir(), testDir, "main.go"))
	if err != nil || !strings.Contains(string(data), "// T") {
		t.Fatalf("test main: %q %v", data, err)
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
		&Options{fe: fx.fe, stdFS: fakeStd, Stdout: &out, Stderr: &errb})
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
