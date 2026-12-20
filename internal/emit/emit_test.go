package emit

import (
	"bytes"
	"flag"
	"go/format"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kelp/internal/core"
	"kelp/internal/types"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata/")

func corpusModules(t *testing.T) []*core.Module {
	var out []*core.Module
	seen := map[string]bool{}
	for _, files := range corpusPrograms(t) {
		for _, m := range compileKelp(t, files) {
			key := m.Name
			if m.Name == "Main" {
				key = m.File + "#" + itoa(len(out))
			}
			if !seen[key] {
				seen[key] = true
				out = append(out, m)
			}
		}
	}
	return out
}

// TestDeterministicAndFormatted: emitting twice gives identical,
// gofmt-clean output, for every corpus module and the standard library.
func TestDeterministicAndFormatted(t *testing.T) {
	for _, m := range corpusModules(t) {
		a, err := Module(m, opts())
		if err != nil {
			t.Fatalf("%s: %v", m.Name, err)
		}
		b, err := Module(m, opts())
		if err != nil {
			t.Fatal(err)
		}
		for i := range a {
			if !bytes.Equal(a[i].Content, b[i].Content) {
				t.Errorf("%s: output differs between runs", a[i].Path)
			}
			f, err := format.Source(a[i].Content)
			if err != nil || !bytes.Equal(f, a[i].Content) {
				t.Errorf("%s: not gofmt-clean (%v)", a[i].Path, err)
			}
		}
	}
}

// TestLineDirectives: spans become //line and /*line*/ directives naming
// the source relative to the generated file; standard library spans stay
// $std/...; NoLineDirectives turns them off.
func TestLineDirectives(t *testing.T) {
	mods := compileKelp(t, map[string]string{"Main": `
double(Int x) -> Int {
  x * 2
}
`})
	var main, prelude *core.Module
	for _, m := range mods {
		switch m.Name {
		case "Main":
			main = m
		case "Std.Prelude":
			prelude = m
		}
	}
	files, err := Module(main, opts())
	if err != nil {
		t.Fatal(err)
	}
	src := string(files[0].Content)
	if !strings.Contains(src, "//line ../../../Main.kelp:2:1\nfunc V_double(") {
		t.Errorf("no //line directive before V_double:\n%s", src)
	}
	if !strings.Contains(src, "/*line ../../../Main.kelp:3:3*/ return ") {
		t.Errorf("no /*line*/ directive in the body:\n%s", src)
	}
	pf, err := Module(prelude, opts())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(pf[0].Content), "//line $std/Std/Prelude.kelp:") || strings.Contains(string(pf[0].Content), "../$std") {
		t.Errorf("standard library spans must stay $std/...")
	}
	o := opts()
	o.NoLineDirectives = true
	files, _ = Module(main, o)
	if strings.Contains(string(files[0].Content), "line ") {
		t.Errorf("NoLineDirectives ignored")
	}
}

// TestErrors: malformed core is reported as an error, never a panic.
func TestErrors(t *testing.T) {
	if _, err := Module(nil, opts()); err == nil {
		t.Error("nil module accepted")
	}
	if _, err := Module(&core.Module{Name: "Main"}, Options{}); err == nil {
		t.Error("empty GenImportPath accepted")
	}
	fn0 := types.Mono(&types.Func{Result: types.Unit, Effects: types.PureRow()})
	q := types.QName{Module: "Main", Name: "f"}
	unit := &core.Lit{Kind: core.LitUnit}
	cases := map[string]*core.Def{
		"no body":     {Name: q, Scheme: fn0, Params: []*core.Var{}},
		"no scheme":   {Name: q, Body: unit},
		"stray abort": {Name: q, Scheme: fn0, Params: []*core.Var{}, Body: &core.Abort{Handle: 7, Value: unit}},
		"nil expr":    {Name: q, Scheme: fn0, Params: []*core.Var{}, Body: &core.Block{}},
		"unknown global": {Name: q, Scheme: fn0, Params: []*core.Var{},
			Body: &core.Call{Fn: &core.Global{Name: types.QName{Module: "Main", Name: "g"}, Arity: 0}}},
		"unknown type": {Name: q, Scheme: types.Mono(&types.Func{Result: &types.Con{Name: types.QName{Module: "Main", Name: "Nope"}}, Effects: types.PureRow()}),
			Params: []*core.Var{}, Body: unit},
	}
	for name, d := range cases {
		m := &core.Module{Name: "Main", Defs: []*core.Def{d}}
		if _, err := Module(m, opts()); err == nil {
			t.Errorf("%s: no error", name)
		} else if !strings.Contains(err.Error(), "emit Main") {
			t.Errorf("%s: error %q lacks context", name, err)
		}
	}
	if _, err := Main("", opts()); err == nil {
		t.Error("empty entry module accepted")
	}
}

// TestRuntimeFiles: Runtime ships the non-test sources of rt.
func TestRuntimeFiles(t *testing.T) {
	names := map[string]bool{}
	for _, f := range Runtime() {
		if strings.HasSuffix(f.Path, "_test.go") || !strings.HasPrefix(f.Path, "rt/") {
			t.Errorf("unexpected runtime file %s", f.Path)
		}
		names[f.Path] = true
	}
	for _, want := range []string{"rt/ctx.go", "rt/prelude.go", "rt/prog.go", "rt/show.go"} {
		if !names[want] {
			t.Errorf("missing %s", want)
		}
	}
}

// TestImportsExactlyNamedPackages: a package is imported exactly when the
// emitted file names it. request.URL.Path reads a field of a type of
// net/url without naming it, so net/url is not imported.
func TestImportsExactlyNamedPackages(t *testing.T) {
	mods := compileKelp(t, map[string]string{"Main": `
import Std.Go
import go "net/http" as Http

{ Go } path(Go.Ptr<Http.Request> request) -> String {
  request.URL.Path
}
`})
	for _, m := range mods {
		if m.Name != "Main" {
			continue
		}
		files, err := Module(m, opts())
		if err != nil {
			t.Fatal(err)
		}
		src := string(files[0].Content)
		if strings.Contains(src, `"net/url"`) || !strings.Contains(src, `"net/http"`) {
			t.Errorf("imports:\n%s", src)
		}
	}
}

// TestGolden compares the emitted Go of a few corpus programs and of the
// standard library with testdata/golden. Run with -update to rewrite.
func TestGolden(t *testing.T) {
	progs := corpusPrograms(t)
	cases := map[string]string{"variants": "Main", "records": "Main", "effects": "Main", "classes": "Main", "gointerop": "Main", "prelude": "Std.Prelude"}
	for name, module := range cases {
		files := progs[name]
		if files == nil {
			files = progs["basics"]
		}
		for _, m := range compileKelp(t, files) {
			if m.Name != module {
				continue
			}
			o := opts()
			o.NoLineDirectives = true
			out, err := Module(m, o)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			path := filepath.Join("testdata", "golden", name+".go.golden")
			if *update {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, out[0].Content, 0o644); err != nil {
					t.Fatal(err)
				}
				continue
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("%s: %v (run go test -run TestGolden -update)", name, err)
			}
			if !bytes.Equal(out[0].Content, want) {
				t.Errorf("%s: emitted Go differs from %s (run with -update and review the diff)", name, path)
			}
		}
	}
}

func TestFormatDiff(t *testing.T) {
	if os.Getenv("KELP_FMTDIFF") == "" {
		t.Skip()
	}
	for _, m := range corpusModules(t) {
		a, _ := Module(m, opts())
		f, _ := format.Source(a[0].Content)
		if !bytes.Equal(f, a[0].Content) {
			os.WriteFile("/tmp/fmt-a.go", a[0].Content, 0o644)
			os.WriteFile("/tmp/fmt-b.go", f, 0o644)
			return
		}
	}
}
