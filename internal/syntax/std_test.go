package syntax

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// TestStdDrafts checks that the standard-library sources parse without
// diagnostics and survive a format round trip.
func TestStdDrafts(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join("..", "..", "std", "Std", "*.kelp"))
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
		checkRoundTrip(t, name, m)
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

// checkRoundTrip asserts parse(format(m)) dumps like m, ignoring spans.
func checkRoundTrip(t *testing.T, name string, m *Module) {
	t.Helper()
	var out bytes.Buffer
	if err := Format(&out, m); err != nil {
		t.Fatal(err)
	}
	m2, ds := Parse(name, out.Bytes())
	for _, d := range ds {
		t.Errorf("%s: formatted output does not parse: %v\n%s", name, d, out.String())
		return
	}
	if a, b := dumpString(t, m, false), dumpString(t, m2, false); a != b {
		t.Errorf("%s: format round trip changed the tree\nformatted:\n%s\nbefore:\n%s\nafter:\n%s", name, out.String(), a, b)
	}
}
