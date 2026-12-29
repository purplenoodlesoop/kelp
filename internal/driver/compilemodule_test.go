package driver

import (
	"bytes"
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/emit"
	"kelp/internal/opt"
	"kelp/internal/syntax"
)

// The Nix library finds declarations by their layout, so what it hands over is
// a claim that compile-module must check.
func TestReducedSourceIsChecked(t *testing.T) {
	const full = `import Std.Array

/// Documented.
Int limit = 10

Int twice(Int n) {
  n * 2
}

a same(a value) {
  value
}

instance Show<Thing> {
  show(unit) {
    "unit"
  }
}

instance Show<Box<a>>[Show<a>] {
  show(box) {
    "box"
  }
}
`
	parse := func(src string) *syntax.Module {
		m, ds := syntax.Parse("M.kelp", []byte(src))
		if len(ds) > 0 {
			t.Fatalf("%v in:\n%s", ds, src)
		}
		return m
	}
	const absent = `Prelude.unreachable("")`
	reduce := func(pairs ...string) string { return strings.NewReplacer(pairs...).Replace(full) }
	good := reduce("/// Documented.\n", "", "= 10", "= "+absent, "{\n  n * 2\n}", "{ "+absent+" }", "{\n    \"unit\"\n  }", "{ "+absent+" }")
	if !reductionOf(parse(good), parse(full), nil) {
		t.Errorf("rejected:\n%s", good)
	}
	apart := strings.Replace(good, "{\n  value\n}", "{ "+absent+" }", 1)
	if reductionOf(parse(apart), parse(full), nil) || !reductionOf(parse(apart), parse(full), []string{"same"}) {
		t.Errorf("a generic function may be without its body when it is said to be, and only then:\n%s", apart)
	}
	if without := strings.Replace(good, "import Std.Array\n", "", 1); !reductionOf(parse(without), parse(full), nil) {
		t.Errorf("rejected without an import:\n%s", without)
	}
	if got := reducedNames(parse(good)); !slices.Equal(got, []string{"V_limit", "V_twice"}) {
		t.Errorf("reduced names: %v", got)
	}
	for what, src := range map[string]string{
		"another body":               reduce("n * 2", "n * 3"),
		"another signature":          reduce("twice(Int n) {\n  n * 2", "twice(Int m) {\n  "+absent),
		"another import":             reduce("Std.Array", "Std.Int"),
		"a generic function's body":  reduce("{\n  value\n}", "{ "+absent+" }"),
		"a generic instance's body":  reduce("{\n    \"box\"\n  }", "{ "+absent+" }"),
		"another method":             reduce("show(unit)", "show(other)"),
		"a declaration missing":      reduce("/// Documented.\nInt limit = 10\n", ""),
		"a declaration of its own":   full + "\nInt other = 1\n",
		"a constant of another type": reduce("Int limit = 10", "String limit = "+absent),
	} {
		if reductionOf(parse(src), parse(full), nil) {
			t.Errorf("%s was accepted", what)
		}
	}
}

// The runtime has files that exclude each other by build constraints; all of
// them together do not compile.
func TestSelectedRuntimeFilesDeclareNamesOnce(t *testing.T) {
	dir := t.TempDir()
	declared := map[string]string{}
	for _, f := range emit.Runtime() {
		name := filepath.Join(dir, filepath.Base(f.Path))
		if err := os.WriteFile(name, f.Content, 0o644); err != nil {
			t.Fatal(err)
		}
		ok, err := goBuildSelects(name)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, f.Content, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range file.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name != "init" {
				if other := declared[fn.Name.Name]; other != "" {
					t.Errorf("%s is declared in %s and %s", fn.Name.Name, other, f.Path)
				}
				declared[fn.Name.Name] = f.Path
			}
		}
	}
	if len(declared) == 0 {
		t.Error("no file was selected")
	}
}

// A module compiled by itself must give the Go code that a build as a whole gives it.
func TestModulesCompileAsInABuild(t *testing.T) {
	_, noExamples := os.Stat("../../examples")
	_, noTests := os.Stat("../../tests")
	if os.IsNotExist(noExamples) && os.IsNotExist(noTests) {
		t.Skip("no projects next to the compiler's sources; the e2e check of nix/go.nix runs this test with them")
	}
	for _, project := range []string{"../../examples/todo", "../../tests/nix_modules"} {
		t.Run(filepath.Base(project), func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if err := os.CopyFS(dir, os.DirFS(project)); err != nil {
				t.Fatal(err)
			}
			s, err := newSession(context.Background(), &Options{Dir: dir}, modeBuild)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.compile([]string{"Main.kelp"}); err != nil {
				t.Fatal(err)
			}
			if ds := s.finish(); len(ds) > 0 {
				t.Fatal(ds)
			}
			b := &moduleBuild{ctx: context.Background(), opt: &Options{}, moduleStep: &moduleStep{}, tmp: t.TempDir()}
			arts := map[string]*artifact{}
			for _, name := range s.g.order {
				u := s.units[name]
				var deps []*artifact
				below := map[string]bool{}
				var add func(m string)
				add = func(m string) {
					for _, d := range s.units[m].deps {
						if !below[d] {
							below[d] = true
							deps = append(deps, arts[d])
							add(d)
						}
					}
				}
				add(name)
				code := t.TempDir()
				data, err := opt.Encode(opt.Publish(s.expanded(u)))
				if err != nil {
					t.Fatal(err)
				}
				writeFile(t, filepath.Join(code, publishedFile), string(data))
				arts[name] = &artifact{dir: code, Module: name, File: u.file, imports: u.deps, source: u.src, ifc: u.ifc, fp: u.fingerprint}
				b.published = nil
				for _, d := range deps {
					if !isShipped(d.Module) {
						b.published = append(b.published, d.dir)
					}
				}
				if u.seesGo {
					continue // needs the output of the go-packages step
				}
				c, err := b.front(u.source, deps, "", "", name == "Main", false, optimizedGo)
				if err != nil {
					t.Fatalf("%s: %v %v", name, err, c.ds)
				}
				want, err := os.ReadFile(filepath.Join(s.genDir(), core.PackageDir(name), goFileName))
				if err != nil {
					t.Fatal(err)
				}
				if got := strings.ReplaceAll(string(c.goSrc), moduleGen, s.emitOpt.GenImportPath); got != string(want) {
					t.Errorf("%s: the Go code differs from that of the whole program", name)
				}
			}
		})
	}
}

func TestMissesSource(t *testing.T) {
	for message, want := range map[string]bool{
		"expected: Ok(\"x\")\nactual: Err(FileNotFound(path = \"Main.kelp\"))": true,
		"Main.kelp: not found":                             true,
		"open Shapes/Area.kelp: no such file or directory": true,
		"FileNotFound(path = \"words.txt\")":               false,
		"a crash at Main.kelp:3:1":                         false,
	} {
		if missesSource(message) != want {
			t.Errorf("missesSource(%q) is not %v", message, want)
		}
	}
}

// Every step but the check stops at what the go-packages step found wrong in
// kelp.facts.
func TestGoCheckedStep(t *testing.T) {
	project, found := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(project, "kelp.facts"), "a\nwrong line\n")
	run := func() (string, int, string) {
		out := filepath.Join(t.TempDir(), "out")
		var said bytes.Buffer
		code := Main([]string{"compile-module", "go-checked", "--out", out, "--go-packages", found, "--project", project}, &said, &said)
		return out, code, said.String()
	}
	out, code, said := run()
	if to, err := os.Readlink(out); code != 0 || err != nil || to != found {
		t.Errorf("without errors: exit %d, link to %q: %v\n%s", code, to, err, said)
	}
	at := diag.Span{File: "kelp.facts", Start: diag.Pos{Line: 2, Col: 1}, End: diag.Pos{Line: 2, Col: 6}}
	var lines bytes.Buffer
	if err := diag.WriteJSON(&lines, []diag.Diagnostic{diag.Errorf("E0509", at, "no such member")}); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(found, goErrorsFile), lines.String())
	_, code, said = run()
	if want := "kelp.facts:2:1: error[E0509]: no such member\n2 | wrong line\n  | ^~~~~\n"; code != 1 || said != want {
		t.Errorf("exit %d, want 1:\n%s\nwant\n%s", code, said, want)
	}
}
