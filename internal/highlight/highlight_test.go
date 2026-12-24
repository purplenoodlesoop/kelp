package highlight

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"kelp/internal/syntax"
)

// kelpFiles reads every Kelp file of the repository that parses, by its path
// from the root.
func kelpFiles(t *testing.T) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	root := filepath.Join("..", "..")
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if n := d.Name(); n == "node_modules" || n == "_kelp" || n == "dist" || n == "fuzz" || p != root && strings.HasPrefix(n, ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".kelp") {
			return nil
		}
		src, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if m, ds := syntax.Parse(p, src); len(ds) == 0 && len(m.Pipes) == 0 {
			rel, err := filepath.Rel(root, p)
			files[filepath.ToSlash(rel)] = src
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) < 100 {
		t.Fatalf("only %d Kelp files found", len(files))
	}
	return files
}

// show writes the names and literals of a file with their kinds.
func show(src string) string {
	var out []string
	for _, p := range File("Main.kelp", []byte(src)) {
		if p.Kind != Plain && p.Kind != Punctuation && p.Kind != Operator && p.Kind != Keyword {
			out = append(out, src[p.Start:p.End]+":"+string(p.Kind))
		}
	}
	return strings.Join(out, " ")
}

func TestKinds(t *testing.T) {
	for _, c := range []struct{ name, src, want string }{
		{"imports", "import Std.Map (Map)\nimport Lib.Http (Http, Request)\nimport App.Users as U (Users)\nimport go \"net/http\" as Web\nfind[Users]() { U.count() }",
			`Std:module Map:module Map:type Lib:module Http:module Http:effect Request:type App:module Users:module U:module Users:effect "net/http":external Web:module find:declaration Users:effect U:module count:function`},
		{"texts", `String x = "a\n${f("b", 'c')}\u{41}\q${1}"`,
			"String:type x:constant \"a:string \\n:escape ${:interpolation f:function \"b\":string 'c':character }:interpolation \\u{41}:escape \\q:string ${:interpolation 1:number }:interpolation \":string"},
		{"numbers", "Int x = -5 - 0xFF * -1.5e-9", "Int:type x:constant -5:number 0xFF:number -1.5e-9:number"},
		{"comments", "/// doc\nInt x = 1 // why\n//// line", "/// doc:doc Int:type x:constant 1:number // why:comment //// line:comment"},
		{"requirements", "a f[Go, Show<a>, State<Int>, Mine<a>, r](a x) { x }\nclass Mine<a> { a m(a) }",
			"a:typevar f:declaration Go:effect Show:class a:typevar State:effect Int:type Mine:class a:typevar r:typevar a:typevar x:parameter x:parameter Mine:class a:typevar a:typevar m:declaration a:typevar"},
		{"scopes", "f(Int a) {\n  b = (c) -> b(a, c)\n  g = g(b)\n  fail(k)\n}\nInt k = 1\nInt g(Int x) { x }",
			"f:declaration Int:type a:parameter b:local c:parameter b:local a:parameter c:parameter g:local g:function b:local fail:function k:constant Int:type k:constant 1:number Int:type g:declaration Int:type x:parameter x:parameter"},
		{"products", "type U(String id as \"key\")\nU f(U u) { U(...u, id = u.id) }\nh(U u) { U(id) = u\n u.save(True) }",
			`U:type String:type id:field "key":external U:type f:declaration U:type u:parameter U:variant u:parameter id:field u:parameter id:field h:declaration U:type u:parameter U:variant id:local u:parameter u:parameter save:function True:literal`},
		{"handlers", "f() { match g() { Repo.Users.find(id) -> id, Ask.ask() if a -> 1, else x -> x } }",
			"f:declaration g:function Repo:module Users:effect find:function id:parameter id:parameter Ask:effect ask:function a:local 1:number x:local x:local"},
		{"a requirement of a record", "f[Columns<Each<Column, a>>, Rows<Int>](a x)",
			"f:declaration Columns:class Each:type Column:type a:typevar Rows:effect Int:type a:typevar x:parameter"},
		{"with", "f(Int with) {\n  with Log.run(with)\n  with a = A.b(with)\n  with (c, _) = d()\n  with Map<Int, Int> m = d()\n  g(a, c, m)\n}",
			"f:declaration Int:type with:parameter Log:module run:function with:parameter a:local A:module b:function with:parameter c:local d:function " +
				"Map:type Int:type Int:type m:local d:function g:function a:local c:local m:local"},
		{"with as a name", "f(Int with) {\n  a = with + with.name + Jobs.with(1)\n  with(a)\n}\nwith(Int x) { x }",
			"f:declaration Int:type with:parameter a:local with:parameter with:parameter name:field Jobs:module with:function 1:number with:parameter a:local with:declaration Int:type x:parameter x:parameter"},
		{"a name alone", "Fail<String>", "Fail:effect String:type"},
		{"a class alone", "Show<Option<a>>", "Show:class Option:type a:typevar"},
		{"a type alone", "Option<Fail>", "Option:type Fail:type"},
		{"Go", "import go \"os\" as Os\nf() { Os.Exit(Os.Clean(Os.Args)); Os.File(Name = 1); Os.Stdout.Close() }",
			`"os":external Os:module f:declaration Os:module Exit:function Os:module Clean:function Os:module Args:constant Os:module File:variant Name:field 1:number Os:module Stdout:constant Close:function`},
		{"one name, a module and an effect", "import Std.Random\nInt f[Random]() { Random.between(1, 2) + Random.pick([1]) }",
			"Std:module Random:module Int:type f:declaration Random:effect Random:effect between:function 1:number 2:number Random:module pick:function 1:number"},
	} {
		if got := show(c.src); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, c.want)
		}
	}
}

// Code that is being written has colours too.
func TestBrokenFiles(t *testing.T) {
	src := "Int good(Int x) { x }\n\nInt bad(Int y { y + }\n\nString after[Go](String s) { Test.assert(s) \"x\" }\n"
	got := show(src)
	for _, want := range []string{"good:declaration Int:type x:parameter x:parameter", "Int:type bad:", "after:declaration Go:effect String:type s:parameter"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in %s", want, got)
		}
	}
}

func TestPiecesCoverTheFile(t *testing.T) {
	check := func(name string, src []byte) {
		at := 0
		var last Kind = "none"
		for _, p := range File(name, src) {
			if p.Start != at || p.End <= p.Start || p.Kind == last || p.Kind != Plain && !slices.Contains(Kinds, p.Kind) {
				t.Fatalf("%s: a wrong piece %+v at %d", name, p, at)
			}
			if p.Kind == Plain && strings.TrimSpace(string(src[p.Start:p.End])) != "" {
				if _, ds := syntax.Parse(name, src); len(ds) == 0 {
					t.Errorf("%s: %q has no kind", name, src[p.Start:p.End])
				}
			}
			at, last = p.End, p.Kind
		}
		if at != len(src) {
			t.Fatalf("%s: covered %d of %d bytes", name, at, len(src))
		}
	}
	check("Empty.kelp", nil)
	for name, src := range kelpFiles(t) {
		check(name, src)
		if len(src) < 4000 { // and as it was while it was written
			for n := 0; n < len(src); n += 911 {
				check(name, src[:n])
			}
		}
	}
}

// The names known without their module are those the libraries declare.
func TestKnownNames(t *testing.T) {
	effects, classes := map[string]string{}, map[string][]string{}
	own := map[string][]string{}
	modules := map[string]bool{}
	var functions []string
	for name, src := range kelpFiles(t) {
		rest, ok := strings.CutPrefix(name, "std/")
		if !ok {
			if rest, ok = strings.CutPrefix(name, "lib/"); !ok || !strings.HasPrefix(rest, "Lib/") {
				continue
			}
		}
		module := strings.ReplaceAll(strings.TrimSuffix(rest, ".kelp"), "/", ".")
		modules[module[strings.LastIndexByte(module, '.')+1:]] = true
		m, _ := syntax.Parse(name, src)
		for _, d := range m.Decls {
			var n string
			var ops []*syntax.FuncDecl
			switch d := d.(type) {
			case *syntax.EffectDecl:
				n, ops = d.Name.Text, d.Ops
				if !syntax.IsPrivateName(n) {
					effects[n] = module
				}
			case *syntax.ClassDecl:
				n, ops = d.Name.Text, d.Methods
				if !syntax.IsPrivateName(n) {
					classes[n] = append(classes[n], module)
				}
			case *syntax.FuncDecl:
				if module == "Std.Prelude" && !syntax.IsPrivateName(d.Name.Text) {
					functions = append(functions, d.Name.Text)
				}
			}
			own[n] = []string{}
			for _, f := range ops {
				own[n] = append(own[n], f.Name.Text)
			}
		}
	}
	if !maps.Equal(effects, effectHome) {
		t.Errorf("effects: the libraries have %v", effects)
	}
	for _, homes := range classes {
		slices.Sort(homes)
	}
	if !maps.EqualFunc(classes, classHome, slices.Equal) {
		t.Errorf("classes: the libraries have %v", classes)
	}
	slices.Sort(functions)
	if !slices.Equal(functions, preludeFunctions) {
		t.Errorf("the prelude has the functions %v", functions)
	}
	both := map[string][]string{}
	for n := range modules {
		if effects[n] != "" || classes[n] != nil {
			both[n] = own[n]
		}
	}
	if !maps.EqualFunc(both, members, slices.Equal) {
		t.Errorf("effects and classes named like a module: %v", both)
	}
}

func TestStylesAreDocumented(t *testing.T) {
	doc, err := os.ReadFile(filepath.Join("..", "..", "doc", "highlighting.md"))
	if err != nil {
		t.Fatal(err)
	}
	var kinds []Kind
	for _, m := range regexp.MustCompile("(?m)^\\| `(\\w+)` .*\\| `(#\\w+)` *\\| `(#\\w+)` *\\| *(\\w*) *\\|$").FindAllStringSubmatch(string(doc), -1) {
		k := Kind(m[1])
		kinds = append(kinds, k)
		if s := (Style{Dark: m[2], Light: m[3], Bold: m[4] == "bold", Italic: m[4] == "italic"}); s != Styles[k] {
			t.Errorf("%s: documented as %+v, but it is %+v", k, s, Styles[k])
		}
	}
	if !slices.Equal(kinds, Kinds) {
		t.Errorf("documented kinds: %v", kinds)
	}
}

func TestHTML(t *testing.T) {
	src := []byte(`Bool ok = 1 < 2 && "<\n" == ""`)
	var b strings.Builder
	if err := HTML(&b, src, File("Main.kelp", src)); err != nil {
		t.Fatal(err)
	}
	_, code, _ := strings.Cut(b.String(), "<pre")
	want := ` class="kelp"><code><span class="type">Bool</span> <span class="constant">ok</span> <span class="operator">=</span> ` +
		`<span class="number">1</span> <span class="operator">&lt;</span> <span class="number">2</span> <span class="operator">&amp;&amp;</span> ` +
		`<span class="string">&quot;&lt;</span><span class="escape">\n</span><span class="string">&quot;</span> <span class="operator">==</span> <span class="string">&quot;&quot;</span></code></pre>` + "\n"
	if code != want {
		t.Errorf("got  %s\nwant %s", code, want)
	}
}
