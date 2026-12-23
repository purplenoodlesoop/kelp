package check

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"kelp/internal/diag"
	"kelp/internal/iface"
	"kelp/internal/syntax"
)

// TestWay follows the programs of testdata/way: each is a folder of modules
// with one mistake. out.golden has what is said about it, and the program after the fix
// if one is offered, which then has to be right.
func TestWay(t *testing.T) {
	loadStd()
	dirs, _ := filepath.Glob(filepath.Join("testdata", "way", "*"))
	if len(dirs) == 0 {
		t.Fatal("no programs")
	}
	for _, dir := range dirs {
		t.Run(filepath.Base(dir), func(t *testing.T) {
			ds := checkDir(t, dir, fakeGo(), true)
			files, _ := filepath.Glob(filepath.Join(dir, "*.kelp"))
			srcs := map[string][]byte{}
			for _, f := range files {
				srcs[filepath.Base(f)], _ = os.ReadFile(f)
			}
			out := renderDiags(ds, srcs)
			if len(ds) != 1 {
				t.Errorf("%d errors, want 1:\n%s", len(ds), out)
			}
			if len(ds) == 1 && ds[0].Fix != nil {
				fixed := t.TempDir()
				edits := ds[0].Fix.Edits
				sort.SliceStable(edits, func(i, j int) bool { return edits[i].Span.Start.Offset > edits[j].Span.Start.Offset })
				for _, name := range slices.Sorted(maps.Keys(srcs)) {
					src := srcs[name]
					text := string(src)
					for _, e := range edits {
						if e.Span.File == name {
							text = text[:e.Span.Start.Offset] + e.NewText + text[e.Span.End.Offset:]
						}
					}
					if text != string(src) {
						out += "\n== " + name + " mended\n" + diffLines(string(src), text)
					}
					if err := os.WriteFile(filepath.Join(fixed, name), []byte(text), 0o644); err != nil {
						t.Fatal(err)
					}
				}
				if left := checkDir(t, fixed, fakeGo(), true); diag.HasErrors(left) {
					t.Errorf("the mended program is wrong:\n%s", renderDiags(left, nil))
				}
			}
			compareGolden(t, filepath.Join(dir, "out.golden"), strings.TrimLeft(out, "\n"))
		})
	}
}

// TestWayKeepsToTheProject: no fix edits a module of a library or a package.
func TestWayKeepsToTheProject(t *testing.T) {
	loadStd()
	src := "Int f(Int n) {\n  fail(\"x\")\n}\n"
	for _, fixed := range []bool{false, true} {
		m, _ := syntax.Parse("Main.kelp", []byte(src))
		config := func(r *iface.Reader) *Config { return &Config{Module: "Main", Deps: r} }
		_, ds := Check(config(iface.NewReader(interfaces(stdIface))), m)
		mod := wayModule("Main", "Main.kelp", []byte(src), stdIface, config)
		mod.Fixed = fixed
		if ds = Way(ds, []*Module{mod}); len(ds) != 1 || (ds[0].Fix == nil) != fixed {
			t.Errorf("fixed %v: %s", fixed, renderDiags(ds, nil))
		}
	}
}
