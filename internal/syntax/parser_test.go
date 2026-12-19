package syntax

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kelp/internal/diag"
)

var update = flag.Bool("update", false, "rewrite golden files in testdata/")

// formatDiags renders diagnostics compactly for golden files and error
// tests: "E0100 3:5-3:6 message", then fix edits, one per line.
func formatDiags(ds []diag.Diagnostic) string {
	var b strings.Builder
	for _, d := range ds {
		fmt.Fprintf(&b, "%s %s %s\n", d.Code, fmtSpan(d.Span), d.Message)
		for _, r := range d.Related {
			fmt.Fprintf(&b, "  related %s %s\n", fmtSpan(r.Span), r.Message)
		}
		if d.Fix != nil {
			fmt.Fprintf(&b, "  fix: %s\n", d.Fix.Message)
			for _, e := range d.Fix.Edits {
				fmt.Fprintf(&b, "    %s %q\n", fmtSpan(e.Span), e.NewText)
			}
		}
	}
	return b.String()
}

// TestGolden parses every testdata/parse/*.kelp file and compares Dump plus
// diagnostics with the .golden file next to it (go test -update rewrites
// them). Files without diagnostics must also survive a format round trip
// and agree with ParseImports.
func TestGolden(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("testdata", "parse", "*.kelp"))
	if err != nil || len(files) == 0 {
		t.Fatal("no golden inputs", err)
	}
	for _, f := range files {
		t.Run(filepath.Base(f), func(t *testing.T) {
			src, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			name := filepath.Base(f)
			m, ds := Parse(name, src)
			got := dumpString(t, m, true)
			if len(ds) > 0 {
				got += "-- diagnostics --\n" + formatDiags(ds)
			}
			golden := strings.TrimSuffix(f, ".kelp") + ".golden"
			if *update {
				if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatalf("%v (run go test -update)", err)
			}
			if got != string(want) {
				t.Errorf("dump differs from %s (run go test -update and review the diff)\n%s", golden, firstDiff(string(want), got))
			}
			checkSpans(t, name, src, m, ds)
			if !strings.HasPrefix(name, "err_") {
				if len(ds) > 0 {
					t.Errorf("unexpected diagnostics:\n%s", formatDiags(ds))
				}
				checkRoundTrip(t, name, m)
			}
			ims, _ := ParseImports(name, src)
			if !sameImports(ims, m.Imports) {
				t.Errorf("ParseImports disagrees with Parse")
			}
		})
	}
}

func firstDiff(want, got string) string {
	wl, gl := strings.Split(want, "\n"), strings.Split(got, "\n")
	for i := 0; i < len(wl) || i < len(gl); i++ {
		var w, g string
		if i < len(wl) {
			w = wl[i]
		}
		if i < len(gl) {
			g = gl[i]
		}
		if w != g {
			return fmt.Sprintf("line %d:\nwant: %s\ngot:  %s", i+1, w, g)
		}
	}
	return ""
}

// TestFormatGolden checks that formatting is idempotent on every
// diagnostic-free golden input: format(parse(format(x))) == format(x).
func TestFormatGolden(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join("testdata", "parse", "*.kelp"))
	for _, f := range files {
		if strings.HasPrefix(filepath.Base(f), "err_") {
			continue
		}
		src, _ := os.ReadFile(f)
		m, _ := Parse("x.kelp", src)
		var a, b bytes.Buffer
		Format(&a, m)
		m2, _ := Parse("x.kelp", a.Bytes())
		Format(&b, m2)
		if a.String() != b.String() {
			t.Errorf("%s: format is not idempotent\n%s", f, firstDiff(a.String(), b.String()))
		}
	}
}
