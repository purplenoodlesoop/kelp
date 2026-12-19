package emit

import (
	"bytes"
	"encoding/json"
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

// TestScenarios builds every scenario into one Main module, emits it with
// the hand-written Prelude and Std.Go, builds the program with the go
// command and compares each scenario's output.
func TestScenarios(t *testing.T) {
	goTool(t)
	t.Parallel()
	b := buildMain()
	var src strings.Builder
	src.WriteString("package main\n\nimport (\n\t\"fmt\"\n\n\tLMain \"" + genPath + "/Main\"\n)\n\nfunc main() {\n")
	for _, c := range b.checks {
		src.WriteString("\tfmt.Println(\"" + c.fn + "\", LMain." + core.ValueIdent(c.fn) + "(nil))\n")
	}
	src.WriteString("}\n")
	r := runMain(t, []*core.Module{prelude(), stdGo(), b.m}, src.String())
	if r.code != 0 {
		t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", r.code, r.stdout, r.stderr)
	}
	got := map[string]string{}
	for _, l := range strings.Split(strings.TrimRight(r.stdout, "\n"), "\n") {
		name, val, _ := strings.Cut(l, " ")
		got[name] = val
	}
	for _, c := range b.checks {
		if got[c.fn] != c.want {
			t.Errorf("%s:\n got  %q\n want %q", c.fn, got[c.fn], c.want)
		}
	}
}

// TestNilCheck: a Go result trusted to be non-nil that is nil stops the
// program with a message naming the Go function.
func TestNilCheck(t *testing.T) {
	goTool(t)
	t.Parallel()
	m := &core.Module{Name: M, File: "Main.kelp", Imports: []string{P},
		GoImports: []core.GoImport{{Path: "errors", Alias: "Errors"}}}
	m.Defs = []*core.Def{fnDef(M, "main", nil, blk(unit(),
		do(goCall(goUnwrap, nil, goCall(goErrorsNew, nil, sLit("plain"))))))}
	main, err := Main(M, opts())
	if err != nil {
		t.Fatal(err)
	}
	dir := project(t, []*core.Module{prelude(), m}, map[string]string{entryFile: string(main.Content)})
	r := run(t, build(t, dir, entryPkg))
	if r.code != 1 || !strings.Contains(r.stderr, "errors.Unwrap") || !strings.Contains(r.stderr, "nil") {
		t.Fatalf("want exit 1 naming errors.Unwrap, got %d\nstderr: %s\nstdout: %s", r.code, r.stderr, r.stdout)
	}
}

// TestForeignPanic: a Go panic and a Go runtime error raised under
// handler frames reach the caller unchanged.
func TestForeignPanic(t *testing.T) {
	goTool(t)
	t.Parallel()
	b := newMain()
	b.m.GoImports = []core.GoImport{{Path: "strings", Alias: "Strings"}}
	b.m.Effects = []*types.EffectInfo{
		{Name: eAsk, Ops: []*types.OpInfo{{Name: "ask", Index: 0}}},
		{Name: eExc, Ops: []*types.OpInfo{{Name: "raise", Index: 0}}},
	}
	wrap := func(body core.Expr) core.Expr {
		e := b.id.v("e")
		h1, h2 := b.handleID(), b.handleID()
		return handle(h1, handle(h2, body, nil, handler(eAsk, clause("ask", 0, nil, iLit(0)))),
			nil, handler(eExc, clause("raise", 0, []*core.Var{e}, abort(h1, loc(e)))))
	}
	b.def(fnDef(M, "bounds", nil, wrap(call(pre("arrayGet", 2), arr(iLit(1)), iLit(5)))))
	b.def(fnDef(M, "repeat", nil, wrap(goCall(goRepeat, nil, sLit("x"), i64Lit(-1)))))
	src := `package main

import (
	"fmt"

	LMain "` + genPath + `/Main"
	"` + genPath + `/rt"
)

func try(f func(*rt.Ctx) any) {
	defer func() {
		r := recover()
		_, isRuntime := r.(interface{ RuntimeError() })
		fmt.Printf("%T runtime=%v %v\n", r, isRuntime, r)
	}()
	f(nil)
}

func main() {
	try(LMain.V_bounds)
	try(LMain.V_repeat)
}
`
	r := runMain(t, []*core.Module{prelude(), b.m}, src)
	want := "runtime.boundsError runtime=true runtime error: index out of range [5] with length 1\n" +
		"string runtime=false strings: negative Repeat count\n"
	if r.stdout != want {
		t.Fatalf("got\n%s\nwant\n%s\nstderr: %s", r.stdout, want, r.stderr)
	}
}

func assertCall(cond core.Expr, line int) core.Expr {
	p := perform(types.TestEffect, "assert", types.TestAssert, cond)
	p.Span = sp("Main.kelp", line, 3)
	return p
}

func assertEqual(a, b core.Expr, line int) core.Expr {
	p := perform(types.TestEffect, "assertEqual", types.TestAssertEqual, a, b)
	p.Span = sp("Main.kelp", line, 3)
	return p
}

// TestTestRunner: tests are Defs requiring Test; the runner handles
// assert and assertEqual at the call site and prints one JSON object per
// test.
func TestTestRunner(t *testing.T) {
	goTool(t)
	t.Parallel()
	b := newMain()
	b.m.GoImports = []core.GoImport{{Path: "strings", Alias: "Strings"}}
	b.m.Data = []*types.DataInfo{{Name: tList, Ctors: []*types.CtorInfo{
		{Name: "Cons", Tag: 0, Fields: []types.Type{types.Int, types.Int}}, {Name: "Nil", Tag: 1}}}}
	type tc struct {
		name string
		body core.Expr
		pure bool
	}
	rec2 := func(x, y core.Expr) core.Expr { return rec(fld("name", x), fld("age", y)) }
	tests := []tc{
		{"passes", blk(unit(),
			do(assertCall(ieq(iLit(1), iLit(1)), 2)),
			do(assertEqual(some(list(1, 2)), some(list(1, 2)), 3)),
			do(assertEqual(tup(sLit("a"), arr(fLit(1.5))), tup(sLit("a"), arr(fLit(1.5))), 4)),
			do(assertEqual(rec2(sLit("Ann"), iLit(3)), rec2(sLit("Ann"), iLit(3)), 5))), true},
		{"failsAssert", blk(unit(), do(assertCall(ieq(iLit(1), iLit(2)), 10))), true},
		{"failsEqual", blk(unit(), do(assertEqual(some(list(1, 2)), some(list(1, 3)), 20))), true},
		{"failsRecord", blk(unit(), do(assertEqual(rec2(sLit("Ann"), iLit(3)), rec2(sLit("Bob"), iLit(3)), 25))), true},
		{"crashes", blk(unit(), do(call(pre("arrayGet", 2), arr(), iLit(0)))), true},
		{"usesGo", blk(unit(), do(assertEqual(goCall(goRepeat, nil, sLit("ab"), i64Lit(2)), sLit("abab"), 30))), false},
		// a user-written handler of Test receives and ignores the call site
		{"handled", blk(unit(), do(handle(b.handleID(), blk(unit(), do(assertCall(bLit(false), 35))), nil,
			handler(types.TestEffect,
				clause("assert", 0, []*core.Var{b.id.v("c")}, unit()),
				clause("assertEqual", 1, []*core.Var{b.id.v("x"), b.id.v("y")}, unit()))))), true},
	}
	for i, c := range tests {
		d := b.def(fnDef(M, c.name, nil, c.body))
		d.Span = sp("Main.kelp", 100+i, 1)
		b.m.Tests = append(b.m.Tests, &core.Test{Name: c.name, Def: d.Name, Span: d.Span, Pure: c.pure})
	}
	main, err := TestMain([]*core.Module{prelude(), b.m}, opts())
	if err != nil {
		t.Fatal(err)
	}
	dir := project(t, []*core.Module{prelude(), b.m}, map[string]string{testFile: string(main.Content)})
	r := run(t, build(t, dir, testPkg))
	if r.code != 1 {
		t.Errorf("exit code %d, want 1 (tests failed)\nstderr: %s", r.code, r.stderr)
	}
	type span struct {
		File  string
		Start struct{ Line, Col int }
	}
	type res struct {
		Module, Test, Status, Message string
		Pure                          bool
		Span                          span
	}
	var got []res
	lines := strings.Split(strings.TrimRight(r.stdout, "\n"), "\n")
	for _, l := range lines {
		var x res
		if err := json.Unmarshal([]byte(l), &x); err != nil {
			t.Fatalf("bad JSON line %q: %v", l, err)
		}
		got = append(got, x)
	}
	if len(got) != len(tests) {
		t.Fatalf("got %d results, want %d:\n%s", len(got), len(tests), r.stdout)
	}
	if !strings.HasPrefix(lines[0], `{"module":"Main","test":"passes","pure":true,"status":"pass","span":{"file":"Main.kelp","start":{`) {
		t.Errorf("field order or content: %s", lines[0])
	}
	expect := []struct {
		status, msg string
		line        int
	}{
		{"pass", "", 100},
		{"fail", "assertion failed", 10},
		{"fail", "assertEqual failed\n  expected: Some(Cons(1, Cons(2, Nil)))\n  actual:   Some(Cons(1, Cons(3, Nil)))", 20},
		{"fail", "assertEqual failed\n  expected: { age = 3, name = \"Ann\" }\n  actual:   { age = 3, name = \"Bob\" }", 25},
		{"fail", "runtime error: index out of range [0] with length 0", 104},
		{"pass", "", 105},
		{"pass", "", 106},
	}
	for i, e := range expect {
		g := got[i]
		if g.Module != "Main" || g.Test != tests[i].name || g.Pure != tests[i].pure || g.Status != e.status ||
			g.Span.File != "Main.kelp" || g.Span.Start.Line != e.line || !strings.Contains(g.Message, e.msg) {
			t.Errorf("result %d: got %+v, want status %s line %d message containing %q", i, g, e.status, e.line, e.msg)
		}
	}
}

// TestMainProgram: emit.Main runs the module's main through rt.Main; a
// Go call with an error result inside try.
func TestMainProgram(t *testing.T) {
	goTool(t)
	t.Parallel()
	m := &core.Module{Name: M, File: "Main.kelp", Imports: []string{P},
		GoImports: []core.GoImport{{Path: "fmt", Alias: "Fmt"}}}
	m.Defs = []*core.Def{fnDef(M, "main", nil, blk(unit(),
		do(call(pre("try", 1), lam(nil, goCall(goPrintln, nil, sLit("hello from Kelp"), i64Lit(42), fLit(0.5))))),
	))}
	main, err := Main(M, opts())
	if err != nil {
		t.Fatal(err)
	}
	dir := project(t, []*core.Module{prelude(), m}, map[string]string{entryFile: string(main.Content)})
	r := run(t, build(t, dir, entryPkg))
	if r.code != 0 || r.stdout != "hello from Kelp 42 0.5\n" {
		t.Fatalf("exit %d stdout %q stderr %q", r.code, r.stdout, r.stderr)
	}
}

// TestDeterministicAndFormatted: emitting twice gives identical,
// gofmt-clean output.
func TestDeterministicAndFormatted(t *testing.T) {
	for _, m := range []*core.Module{prelude(), stdGo(), buildMain().m} {
		a, err := Module(m, opts())
		if err != nil {
			t.Fatal(err)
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

// TestLineDirectives: spans become /*line*/ and //line directives naming
// the source relative to the generated file.
func TestLineDirectives(t *testing.T) {
	files, err := Module(buildMain().m, opts())
	if err != nil {
		t.Fatal(err)
	}
	src := string(files[0].Content)
	if !strings.Contains(src, "//line ../../../Main.kelp:1:1\nfunc V_sumSq(") {
		t.Errorf("no //line directive before V_sumSq")
	}
	c := call(pre("intShow", 1), iLit(1))
	c.Span = sp("Main.kelp", 7, 9)
	small := &core.Module{Name: M, Defs: []*core.Def{fnDef(M, "f", nil, c)}}
	sf, err := Module(small, opts())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(sf[0].Content), "/*line ../../../Main.kelp:7:9*/ return LStd_Prelude.V_intShow(") {
		t.Errorf("no /*line*/ directive in body:\n%s", sf[0].Content)
	}
	pf, err := Module(prelude(), Options{GenImportPath: genPath, ProjectFromGen: "../.."})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(pf[0].Content), "../$std") {
		t.Errorf("std spans must stay $std/...")
	}
	files, _ = Module(buildMain().m, Options{GenImportPath: genPath, NoLineDirectives: true})
	if strings.Contains(string(files[0].Content), "line ") && strings.Contains(string(files[0].Content), "/*line") {
		t.Errorf("NoLineDirectives ignored")
	}
}

// TestErrors: malformed core is reported as an error, never a panic.
func TestErrors(t *testing.T) {
	if _, err := Module(nil, opts()); err == nil {
		t.Error("nil module accepted")
	}
	if _, err := Module(&core.Module{Name: M}, Options{}); err == nil {
		t.Error("empty GenImportPath accepted")
	}
	cases := map[string]*core.Def{
		"no body":        {Name: q(M, "f"), Scheme: fnScheme(0), Params: []*core.Var{}},
		"no scheme":      {Name: q(M, "f"), Body: unit()},
		"stray abort":    fnDef(M, "f", nil, abort(7, unit())),
		"nil expression": fnDef(M, "f", nil, blk(nil)),
		"arity mismatch": fnDef(M, "f", nil, call(gl(M, "g", 2), unit())),
		"bad global":     fnDef(M, "f", nil, glD(M, "g", 1, 2)),
	}
	for name, d := range cases {
		m := &core.Module{Name: M, Defs: []*core.Def{d}}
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
	files := Runtime()
	names := map[string]bool{}
	for _, f := range files {
		if strings.HasSuffix(f.Path, "_test.go") || !strings.HasPrefix(f.Path, "rt/") {
			t.Errorf("unexpected runtime file %s", f.Path)
		}
		names[f.Path] = true
	}
	for _, want := range []string{"rt/ctx.go", "rt/prelude.go", "rt/prog.go"} {
		if !names[want] {
			t.Errorf("missing %s", want)
		}
	}
}

// TestGolden compares the emitted Go of a few modules with testdata/.
// Run with -update to rewrite.
func TestGolden(t *testing.T) {
	full := buildMain().m
	pick := func(name string, keep ...string) *core.Module {
		m := *full
		m.Name = name
		ks := map[string]bool{}
		for _, k := range keep {
			ks[k] = true
		}
		m.Defs = nil
		for _, d := range full.Defs {
			if ks[d.Name.Name] {
				m.Defs = append(m.Defs, d)
			}
		}
		m.Data, m.Effects = full.Data, full.Effects
		return &m
	}
	cases := map[string]*core.Module{
		"prelude": prelude(),
		"match":   pick("Main", "len", "describe", "label", "classify", "swapSum", "sumTo", "collect"),
		"effects": pick("Main", "prog", "abortA", "abortB", "depth", "multi", "next", "tState", "tEffects"),
		"gocalls": pick("Main", "atoi", "tGo"),
		"records": pick("Main", "mk", "older", "getName", "rename", "tRecords"),
	}
	for name, m := range cases {
		files, err := Module(m, Options{GenImportPath: genPath, NoLineDirectives: true})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		path := filepath.Join("testdata", name+".go.golden")
		if *update {
			if err := os.MkdirAll("testdata", 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, files[0].Content, 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%s: %v (run go test -run TestGolden -update)", name, err)
		}
		if !bytes.Equal(files[0].Content, want) {
			t.Errorf("%s: emitted Go differs from %s (run with -update and review the diff)", name, path)
		}
	}
}

// TestImportsExactlyNamedPackages is the regression test for an unused
// import: reading request.URL.Path names no type of net/url (the URL field
// already has the static type *url.URL), so net/url must not be imported;
// reading .Path from an untyped value asserts *url.URL, so there it must be.
func TestImportsExactlyNamedPackages(t *testing.T) {
	reqT, urlT := gPtr(gNamed("net/http", "Request")), gPtr(gNamed("net/url", "URL"))
	urlField := &types.GoObject{Kind: types.GoObjField, Pkg: "net/http", Name: "URL", Recv: &reqT,
		Value: &types.GoValue{Go: urlT, Conv: types.ConvNone, NilCheck: true}}
	pathField := &types.GoObject{Kind: types.GoObjField, Pkg: "net/url", Name: "Path", Recv: &urlT,
		Value: &types.GoValue{Go: gString, Conv: types.ConvNone}}
	id := &ids{}
	req, u := id.v("request"), id.v("u")
	m := &core.Module{Name: M, File: "Main.kelp", Imports: []string{P, types.GoModule},
		GoImports: []core.GoImport{{Path: "net/http", Alias: "Http"}}}
	m.Defs = []*core.Def{
		fnDef(M, "path", []*core.Var{req}, goRead(pathField, goRead(urlField, loc(req)))),
		fnDef(M, "main", nil, unit()),
	}
	files, err := Module(m, opts())
	if err != nil {
		t.Fatal(err)
	}
	if src := string(files[0].Content); strings.Contains(src, `"net/url"`) {
		t.Errorf("net/url imported but not named:\n%s", src)
	}
	m.Defs = append(m.Defs, fnDef(M, "path2", []*core.Var{u}, goRead(pathField, loc(u))))
	files, err = Module(m, opts())
	if err != nil {
		t.Fatal(err)
	}
	if src := string(files[0].Content); !strings.Contains(src, `G_x1 "net/url"`) || !strings.Contains(src, "(*G_x1.URL)") {
		t.Errorf("net/url not imported where its type is named:\n%s", src)
	}
	goTool(t)
	r := runMain(t, []*core.Module{prelude(), stdGo(), m}, `package main

import (
	"fmt"
	"net/http/httptest"
	"net/url"

	LMain "`+genPath+`/Main"
)

func main() {
	fmt.Println(LMain.V_path(nil, httptest.NewRequest("GET", "/a/b?x=1", nil)), LMain.V_path2(nil, &url.URL{Path: "/c"}))
}
`)
	if r.code != 0 || r.stdout != "/a/b /c\n" {
		t.Fatalf("exit %d stdout %q stderr %s", r.code, r.stdout, r.stderr)
	}
}
