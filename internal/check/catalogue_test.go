package check

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"kelp/internal/diag"
	"kelp/internal/iface"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// The catalogue holds a small wrong program for every diagnostic of the parser
// and the checker, and for what people write by habit from Haskell, Go, Rust,
// TypeScript and Python. testdata/catalogue/output.golden shows what each one prints:
// whoever changes a message reads there what a newcomer will read (go test
// ./internal/check -run TestCatalogue -update).
//
// Besides, every program gives one error, and one whose errors all have fixes
// checks once they are applied.

// severalMistakes are the programs with more than one mistake.
var severalMistakes = map[string]int{
	"data":                    2, // the word, and the fields of a variant
	"function ts":             3, // the header, "return" and ";"
	"match rust arrow":        2, // two arms
	"boolean":                 2, // each use has its fix, here and below
	"Maybe":                   2,
	"Either":                  2,
	"or in words":             2, // "or" and "not"
	"return in both branches": 2,
}

// unfinished are the programs whose fixes lead to the next error, and why.
var unfinished = map[string]string{
	"a module of Lib that is not imported": "the catalogue has no Lib",
	"Array.map":                            "nothing uses the import any more",
	"Array.fold":                           "nothing uses the import any more",
}

// catalogueLibrary are modules that the programs may import. Std.Process
// stands for the real one, which needs Go packages.
var catalogueLibrary = []struct{ name, src string }{
	{"Std.Process", "print[Go](String text) {\n  ()\n}\n"},
	{"Shop", `opaque type Token(String text)

type Item(String name)

class Priced<a> {
  Int price(a item)
}

instance Priced<Item> {
  price(_item) { 1 }
}

Int _secret() {
  1
}
`},
	{"Other", "type Item(Int number)\n"},
	{"Keeps", `effect Log {
  log(String text)
}

effect Store {
  String read(String path)
}

a run[Log, r](a fn[Store, r]() action) {
  match action() {
    Store.read(path) -> {
      Log.log(path)
      path
    }
  }
}
`},
}

func TestCatalogue(t *testing.T) {
	loadStd()
	deps := copyDeps(stdIface)
	for _, m := range catalogueLibrary {
		ast, ds := syntax.Parse(m.name+".kelp", []byte(m.src))
		res, more := Check(&Config{Module: m.name, Std: strings.HasPrefix(m.name, "Std."), Deps: iface.Of(copyDeps(deps)), loose: true}, ast)
		if ds = append(ds, more...); len(ds) > 0 {
			t.Fatal(ds)
		}
		deps[m.name] = res.Interface
	}
	data, err := os.ReadFile(filepath.Join("testdata", "catalogue", "programs.txt"))
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	seen := map[diag.Code]bool{}
	for _, section := range strings.Split("\n"+string(data), "\n== ")[1:] {
		name, src, _ := strings.Cut(section, "\n")
		ds := checkProgram(deps, name, src)
		fmt.Fprintf(&out, "== %s\n%s", name, renderDiags(ds, map[string][]byte{"Main.kelp": []byte(src)}))
		fixes := len(ds) > 0
		for _, d := range ds {
			seen[d.Code] = true
			fixes = fixes && d.Fix != nil
		}
		if want := max(severalMistakes[name], 1); len(ds) != want {
			t.Errorf("%s: %d diagnostics, want %d:\n%s", name, len(ds), want, renderDiags(ds, map[string][]byte{"Main.kelp": []byte(src)}))
		}
		if !fixes {
			continue
		}
		fixed := applyAllFixes(src, ds)
		left := checkProgram(deps, name, fixed)
		if ok := unfinished[name] == ""; ok != (len(left) == 0) {
			t.Errorf("%s: the fixed program has %d diagnostics:\n%s\n%s", name, len(left), fixed, renderDiags(left, map[string][]byte{"Main.kelp": []byte(fixed)}))
		}
	}
	compareGolden(t, filepath.Join("testdata", "catalogue", "output.golden"), out.String())
	for _, code := range allCodes(t) {
		if !seen[code] && notInCatalogue[code] == "" {
			t.Errorf("no program of the catalogue gives %s", code)
		}
	}
}

// notInCatalogue are the codes without a program, and why.
var notInCatalogue = map[diag.Code]string{
	"E0112": "needs a thousand brackets; syntax.TestTooDeep has them",
	"E0212": "natives are declared only in the standard library",
	"E0221": "no construct is unsupported at the moment",
}

func checkProgram(deps map[string]*iface.Interface, name, src string) []diag.Diagnostic {
	m, ds := syntax.Parse("Main.kelp", []byte(src))
	if len(ds) > 0 {
		return ds
	}
	return checkWay(src, func(r *iface.Reader) *Config {
		return &Config{Module: "Main", Deps: r, Go: fakeGo(), Entry: strings.Contains(name, "main"),
			Library: strings.HasPrefix(name, "library for Go")}
	}, deps, m)
}

// checkWay checks a program of one module as the driver does.
func checkWay(src string, config func(*iface.Reader) *Config, deps map[string]*iface.Interface, m *syntax.Module) []diag.Diagnostic {
	_, ds := Check(config(iface.NewReader(interfaces(deps))), m)
	return Way(ds, []*Module{wayModule("Main", "Main.kelp", []byte(src), deps, config)})
}

// interfaces is an iface.Source.
type interfaces map[string]*iface.Interface

func (s interfaces) Index(module string) *iface.Index {
	if i := s[module]; i != nil {
		return iface.NewIndex(i)
	}
	return nil
}

func (s interfaces) Foreign() []*types.InstanceInfo {
	var out []*types.InstanceInfo
	for _, m := range slices.Sorted(maps.Keys(s)) {
		if s[m] != nil {
			out = append(out, iface.NewIndex(s[m]).Foreign()...)
		}
	}
	return out
}

func wayModule(name, file string, src []byte, deps map[string]*iface.Interface, config func(*iface.Reader) *Config) *Module {
	deps = copyDeps(deps)
	return &Module{Name: name, File: file, Source: src, Below: func(m string) bool { return deps[m] != nil && m != name },
		Config: func(over Changed) *Config { return config(iface.NewReader(over.On(interfaces(deps)))) }}
}

func applyAllFixes(src string, ds []diag.Diagnostic) string {
	var edits []diag.TextEdit
	for _, d := range ds {
		edits = append(edits, d.Fix.Edits...)
	}
	sort.SliceStable(edits, func(i, j int) bool { return edits[i].Span.Start.Offset > edits[j].Span.Start.Offset })
	for _, e := range edits {
		src = src[:e.Span.Start.Offset] + e.NewText + src[e.Span.End.Offset:]
	}
	return src
}

// allCodes reads the codes in use from the sources that declare them.
func allCodes(t *testing.T) []diag.Code {
	t.Helper()
	decl := regexp.MustCompile(`(?m)^\tCode\w+ +diag\.Code = "(E\d+)"(.*)$`)
	var out []diag.Code
	for _, f := range []string{"codes.go", filepath.Join("..", "syntax", "codes.go")} {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range decl.FindAllStringSubmatch(string(src), -1) {
			if !strings.Contains(m[2], "retired") {
				out = append(out, diag.Code(m[1]))
			}
		}
	}
	return out
}

func compareGolden(t *testing.T, path, got string) {
	t.Helper()
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got == string(want) {
		return
	}
	w, g := strings.Split(string(want), "\n"), strings.Split(got, "\n")
	for i := range max(len(w), len(g)) {
		a, b := "", ""
		if i < len(w) {
			a = w[i]
		}
		if i < len(g) {
			b = g[i]
		}
		if a != b {
			t.Errorf("%s:%d:\nwant: %s\ngot:  %s\nread the whole difference before accepting it with -update", path, i+1, a, b)
			return
		}
	}
}
