package syntax

import (
	"fmt"
	"strings"
	"testing"

	"kelp/internal/diag"
)

type errCase struct {
	name  string
	src   string
	want  []string // "E0100 1:5-1:6" per diagnostic, in order
	decls int      // expected number of declarations recovered; -1 to skip
	fix   string   // if set, the first diagnostic's fix renders as this
}

func diagKeys(ds []diag.Diagnostic) []string {
	var ks []string
	for _, d := range ds {
		ks = append(ks, fmt.Sprintf("%s %s", d.Code, fmtSpan(d.Span)))
	}
	return ks
}

func fixString(d diag.Diagnostic) string {
	if d.Fix == nil {
		return ""
	}
	var parts []string
	for _, e := range d.Fix.Edits {
		parts = append(parts, fmt.Sprintf("%s %q", fmtSpan(e.Span), e.NewText))
	}
	return strings.Join(parts, "; ")
}

var errCases = []errCase{
	{name: "semicolon at end of line", src: "x = 1;\ny = 2\n",
		want: []string{"E0110 1:6-1:7"}, decls: 2, fix: `1:6-1:7 ""`},
	{name: "semicolon mid-line splits steps", src: "f = {\n  let a = 1; a\n}\n",
		want: []string{"E0110 2:12-2:13"}, decls: 1, fix: "2:12-2:14 \"\\n  \""},
	{name: "semicolon after import", src: "import A;\nx = 1\n",
		want: []string{"E0110 1:9-1:10"}, decls: 1},
	{name: "reserved data name", src: "data True { A }\n",
		want: []string{"E0109 1:6-1:10"}, decls: 1},
	{name: "reserved constructor", src: "data B { False, T }\n",
		want: []string{"E0109 1:10-1:15"}, decls: 1},
	{name: "chained comparison", src: "x = a < b < c\n",
		want: []string{"E0108 1:11-1:12"}, decls: 1},
	{name: "chained equality", src: "x = a == b != c\n",
		want: []string{"E0108 1:12-1:14"}, decls: 1},
	{name: "parenthesized comparison is fine", src: "x = (a < b) == c\n", decls: 1},
	{name: "empty if block", src: "x = if c {}\n",
		want: []string{"E0106 1:10-1:12"}, decls: 1},
	{name: "block ends with let", src: "x = { let a = 1 }\n",
		want: []string{"E0107 1:7-1:16"}, decls: 1},
	{name: "unterminated string", src: "x = \"abc\ny = 1\n",
		want: []string{"E0102 1:5-1:9"}, decls: 2},
	{name: "bad escape", src: `x = "a\qb"` + "\n",
		want: []string{"E0103 1:7-1:9"}, decls: 1},
	{name: "bad unicode escape", src: `x = "\u{D800}" ++ "\u{}" ++ "\u12"` + "\n",
		want: []string{"E0103 1:6-1:14", "E0103 1:20-1:24", "E0103 1:30-1:32"}, decls: 1},
	{name: "integer too large", src: "x = 99999999999999999999\n",
		want: []string{"E0104 1:5-1:25"}, decls: 1},
	{name: "malformed number", src: "x = 1e5\n",
		want: []string{"E0104 1:5-1:8"}, decls: 1},
	{name: "bad character", src: "x = a # b\n",
		want: []string{"E0101 1:7-1:8", "E0100 1:9-1:10"}, decls: 1},
	{name: "non-ASCII identifier", src: "x = é\n",
		want: []string{"E0101 1:5-1:7", "E0100 2:1-2:1"}, decls: 1},
	{name: "single ampersand", src: "x = a & b\n",
		want: []string{"E0101 1:7-1:8", "E0100 1:9-1:10"}, decls: 1},
	{name: "import after declaration", src: "x = 1\nimport A\ny = 2\n",
		want: []string{"E0105 2:1-2:7"}, decls: 2},
	{name: "go import without alias", src: "import go \"net/http\"\n",
		want: []string{"E0113 1:21-1:21"}, decls: 0},
	{name: "lower-case module component", src: "import Std.map\n",
		want: []string{"E0113 1:12-1:15"}, decls: 0},
	{name: "import continued on next line", src: "import Std.Option (a,\n  b)\nx = 1\n",
		want: []string{"E0111 1:19-1:20", "E0100 2:4-2:5"}, decls: 1},
	{name: "junk after import", src: "import A.B x\n",
		want: []string{"E0113 1:12-1:13"}, decls: 0},
	{name: "unclosed paren recovers at next declaration", src: "f = g(1, 2\n\ndata X { A }\n",
		want: []string{"E0111 1:6-1:7"}, decls: 2},
	{name: "unclosed brace recovers at next declaration", src: "f = {\n  let a = 1\n  a\n\ntest \"t\" { () }\n",
		want: []string{"E0111 1:5-1:6"}, decls: 2},
	{name: "several errors in one run", src: "a = )\nb = 1\nc = ]\nd: Int Int\ne = 2\n",
		want: []string{"E0100 1:5-1:6", "E0100 3:5-3:6", "E0100 4:8-4:11"}, decls: 5},
	{name: "error in a step continues with the next step", src: "f = {\n  let = 1\n  let b = )\n  b\n}\n",
		want: []string{"E0100 2:7-2:8", "E0100 3:11-3:12"}, decls: 1},
	{name: "missing comma between lines", src: "effect E {\n  a: () -> Int\n  b: () -> Int,\n}\n",
		want: []string{"E0100 3:3-3:4"}, decls: 1, fix: `2:15-2:15 ","`},
	{name: "missing comma on one line", src: "x = f(a b)\n",
		want: []string{"E0100 1:9-1:10"}, decls: 1},
	{name: "else on a new line", src: "f = if c {\n  a\n}\nelse {\n  b\n}\n",
		want: []string{"E0114 4:1-4:5"}, decls: 1, fix: `3:2-4:1 " "`},
	{name: "export instance", src: "export instance Show<Int> {}\n",
		want: []string{"E0100 1:1-1:7"}, decls: 1, fix: `1:1-1:8 ""`},
	{name: "unparenthesized function parameter", src: "x: Int -> Int\n",
		want: []string{"E0100 1:4-1:7"}, decls: 1, fix: `1:4-1:4 "("; 1:7-1:7 ")"`},
	{name: "class with two parameters", src: "class C<a, b> {}\n",
		want: []string{"E0100 1:12-1:13"}, decls: 1},
	{name: "two return clauses", src: "x = handle a() { return(x) => x, return(y) => y }\n",
		want: []string{"E0100 1:34-1:48"}, decls: 1},
	{name: "let as an expression", src: "x = let a = 1\n",
		want: []string{"E0100 1:5-1:8"}, decls: 1},
	{name: "stray closing brace", src: "}\nx = 1\n",
		want: []string{"E0100 1:1-1:2"}, decls: 1},
	{name: "two steps on one line", src: "f = {\n  a b\n  c\n}\n",
		want: []string{"E0100 2:5-2:6"}, decls: 1},
	{name: "row variable inside braces", src: "x: () -> Unit ! {e}\n",
		want: []string{"E0100 1:18-1:19"}, decls: 1},
	{name: "line beginning with minus is a new step", src: "f = {\n  a\n  - b\n}\n", decls: 1},
	{name: "line beginning with plus is an error", src: "f = {\n  a\n  + b\n}\n",
		want: []string{"E0100 3:3-3:4"}, decls: 1},
}

func TestErrors(t *testing.T) {
	for _, c := range errCases {
		t.Run(c.name, func(t *testing.T) {
			m, ds := Parse("e.kelp", []byte(c.src))
			got := diagKeys(ds)
			if strings.Join(got, "\n") != strings.Join(c.want, "\n") {
				t.Errorf("diagnostics:\ngot:\n%s\nwant:\n%s\nfull:\n%s", strings.Join(got, "\n"), strings.Join(c.want, "\n"), formatDiags(ds))
			}
			if c.decls >= 0 && len(m.Decls) != c.decls {
				t.Errorf("recovered %d declarations, want %d", len(m.Decls), c.decls)
			}
			if c.fix != "" {
				if len(ds) == 0 {
					t.Fatal("no diagnostic")
				}
				if f := fixString(ds[0]); f != c.fix {
					t.Errorf("fix = %s, want %s", f, c.fix)
				}
			}
			checkSpans(t, "e.kelp", []byte(c.src), m, ds)
		})
	}
}

func TestSemicolonMessage(t *testing.T) {
	_, ds := Parse("e.kelp", []byte("x = 1;\n"))
	if len(ds) != 1 || ds[0].Message != "Kelp has no semicolons" || ds[0].Fix == nil {
		t.Fatalf("got %v", ds)
	}
}

func TestTooDeep(t *testing.T) {
	for _, src := range []string{
		"x = " + strings.Repeat("(", 5000) + "1" + strings.Repeat(")", 5000) + "\n",
		"x = " + strings.Repeat("-", 5000) + "1\n",
		"x: " + strings.Repeat("Option<", 5000) + "a" + strings.Repeat(">", 5000) + "\n",
		"f(" + strings.Repeat("(", 5000) + "x" + "\n",
		"x = " + strings.Repeat("{ ", 5000) + "\n",
		"x = " + strings.Repeat("a ++ ", 5000) + "a\n",
	} {
		m, ds := Parse("e.kelp", []byte(src))
		if !diag.HasErrors(ds) && strings.Count(src, "++") == 0 {
			t.Errorf("no error for deep nesting")
		}
		checkSpans(t, "e.kelp", []byte(src), m, ds)
	}
}

// TestParseImportsCheap checks that ParseImports stops at the header and
// never looks at the rest of the file.
func TestParseImportsCheap(t *testing.T) {
	src := "// header\nimport Std.Map\n\nimport go \"fmt\" as Fmt\nx = 1\n" + "\x00\xff ### \"unterminated\n"
	ims, ds := ParseImports("a.kelp", []byte(src))
	if len(ds) != 0 || len(ims) != 2 {
		t.Fatalf("imports %d, diagnostics %v", len(ims), ds)
	}
	if ims[0].Path != "Std.Map" || ims[1].Path != "fmt" || ims[1].Alias != "Fmt" {
		t.Fatalf("bad imports %+v", ims)
	}
	_, all := Parse("a.kelp", []byte(src))
	if len(all) == 0 {
		t.Fatal("Parse should report the junk")
	}
}
