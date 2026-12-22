package syntax

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func stdFiles(tb testing.TB) []string {
	files, _ := filepath.Glob(filepath.Join("..", "..", "std", "Std", "*.kelp"))
	return files
}

// TestStd checks that the standard-library sources parse without
// diagnostics and agree with ParseImports.
func TestStd(t *testing.T) {
	files := stdFiles(t)
	if len(files) == 0 {
		t.Skip("no std sources found")
	}
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		name := "$std/Std/" + filepath.Base(f)
		m, ds := Parse(name, src)
		for _, d := range ds {
			t.Errorf("%s: %v", f, d)
		}
		checkSpans(t, name, src, m, ds)
		ims, ds2 := ParseImports(name, src)
		if len(ds2) != 0 || !sameImports(ims, m.Imports) {
			t.Errorf("%s: ParseImports disagrees with Parse", f)
		}
	}
}

// TestCanonicalSources: the syntax sample of the documentation and the
// example programs parse and are fixed points of the formatter.
func TestCanonicalSources(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join("..", "..", "examples", "*", "*.kelp"))
	sample, _ := filepath.Glob(filepath.Join("..", "..", "doc", "example.kelp"))
	for _, f := range append(files, sample...) {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		m, ds := Parse(filepath.Base(f), src)
		if len(ds) > 0 {
			t.Errorf("%s:\n%s", f, formatDiags(ds))
			continue
		}
		if out := checkFormat(t, filepath.Base(f), m); out != string(src) {
			t.Errorf("%s is not in canonical form\n%s", f, firstDiff(string(src), out))
		}
	}
}

func dumpString(t testing.TB, n Node, spans bool) string {
	t.Helper()
	var b bytes.Buffer
	if err := dump(&b, n, spans); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func sameImports(a, b []Import) bool {
	if len(a) != len(b) {
		return false
	}
	var x, y bytes.Buffer
	for i := range a {
		dump(&x, &a[i], true)
		dump(&y, &b[i], true)
	}
	return x.String() == y.String()
}
