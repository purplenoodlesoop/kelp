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

// TestStdDrafts checks that the standard-library sources parse without
// diagnostics and agree with ParseImports.
func TestStdDrafts(t *testing.T) {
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
