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

// fn wraps steps in a function body.
func fn(steps string) string { return "f() -> Unit {\n" + steps + "\n}\n" }

var errCases = []errCase{
	// Lexical.
	{name: "semicolon at end of line", src: "Int x = 1;\nInt y = 2\n",
		want: []string{"E0110 1:10-1:11"}, decls: 2, fix: `1:10-1:11 ""`},
	{name: "semicolon mid-line splits steps", src: fn("  a = 1; a"),
		want: []string{"E0110 2:8-2:9"}, decls: 1, fix: "2:8-2:10 \"\\n  \""},
	{name: "unterminated string", src: "String x = \"abc\nInt y = 1\n",
		want: []string{"E0102 1:12-1:16"}, decls: 2},
	{name: "bad escape", src: `String x = "a\qb"` + "\n",
		want: []string{"E0103 1:14-1:16"}, decls: 1},
	{name: "integer too large", src: "Int x = 99999999999999999999\n",
		want: []string{"E0104 1:9-1:29"}, decls: 1},
	{name: "malformed number", src: "Int x = 1e5\n",
		want: []string{"E0104 1:9-1:12"}, decls: 1},
	{name: "bad character", src: "Int x = a # b\n",
		want: []string{"E0101 1:11-1:12", "E0100 1:13-1:14"}, decls: 1},

	// Declarations.
	{name: "reserved type name", src: "type True { A }\n",
		want: []string{"E0109 1:6-1:10"}, decls: 1},
	{name: "reserved variant", src: "type B { False, T }\n",
		want: []string{"E0109 1:10-1:15"}, decls: 1},
	{name: "mixed type body", src: "type T { A, Int x }\n",
		want: []string{"E0117 1:13-1:18"}, decls: 1},
	{name: "mixed type body, field first", src: "type T { Int x, A }\n",
		want: []string{"E0117 1:17-1:18"}, decls: 1},
	{name: "missing result type", src: "f(Int x) {\n  x\n}\n",
		want: []string{"E0118 1:9-1:9"}, decls: 1},
	{name: "missing parameter name with a body", src: "f(Int, Int y) -> Int {\n  y\n}\n",
		want: []string{"E0119 1:3-1:6"}, decls: 1},
	{name: "native without names is fine", src: "f(Int, Int) -> Int\n", decls: 1},
	{name: "export instance", src: "export instance Show<Int> {}\n",
		want: []string{"E0122 1:1-1:7"}, decls: 1, fix: `1:1-1:8 ""`},
	{name: "requirements on a type", src: "{ Go } type T = Int\n",
		want: []string{"E0100 1:1-1:7"}, decls: 1},
	{name: "class with two parameters", src: "class C<a, b> {}\n",
		want: []string{"E0100 1:12-1:13"}, decls: 1},
	{name: "operation with a body", src: "effect E {\n  op() -> Int {\n    1\n  }\n}\n",
		want: []string{"E0100 2:15-4:4"}, decls: 1},
	{name: "typed instance method", src: "instance Eq<Int> {\n  eq(Int a, Int b) { True }\n}\n",
		want: []string{"E0100 2:6-2:11"}, decls: 1},
	{name: "import after declaration", src: "Int x = 1\nimport A\nInt y = 2\n",
		want: []string{"E0105 2:1-2:7"}, decls: 2},

	// Imports.
	{name: "go import without alias", src: "import go \"net/http\"\n",
		want: []string{"E0113 1:21-1:21"}, decls: 0},
	{name: "lower-case module component", src: "import Std.map\n",
		want: []string{"E0113 1:12-1:15"}, decls: 0},
	{name: "import continued on next line", src: "import Std.Option (a,\n  b)\nInt x = 1\n",
		want: []string{"E0111 1:19-1:20", "E0100 2:4-2:5"}, decls: -1},
	{name: "junk after import", src: "import A.B x\n",
		want: []string{"E0113 1:12-1:13"}, decls: 0},
	{name: "trailing comma in import list", src: "import A (x, y,)\n",
		want: []string{"E0116 1:15-1:16"}, decls: 0},

	// Members and commas.
	{name: "trailing comma in a type body", src: "type T {\n  A,\n  B,\n}\n",
		want: []string{"E0116 3:4-3:5"}, decls: 1, fix: `3:4-3:5 ""`},
	{name: "trailing comma in arguments", src: "Int x = f(a, b,)\n",
		want: []string{"E0116 1:15-1:16"}, decls: 1},
	{name: "trailing comma in a record", src: "Int x = { a = 1, }\n",
		want: []string{"E0116 1:16-1:17"}, decls: 1},
	{name: "missing comma between lines", src: "effect E {\n  a() -> Int\n  b() -> Int\n}\n",
		want: []string{"E0100 3:3-3:4"}, decls: 1, fix: `2:13-2:13 ","`},
	{name: "missing comma on one line", src: "Int x = f(a b)\n",
		want: []string{"E0100 1:13-1:14"}, decls: 1},

	// Expressions and steps.
	{name: "chained comparison", src: "Bool x = a < b < c\n",
		want: []string{"E0108 1:16-1:17"}, decls: 1},
	{name: "parenthesized comparison is fine", src: "Bool x = (a < b) == c\n", decls: 1},
	{name: "empty if block", src: fn("  if c {}"),
		want: []string{"E0106 2:8-2:10"}, decls: 1},
	{name: "block ends with a binding", src: fn("  a = 1"),
		want: []string{"E0107 2:3-2:8"}, decls: 1},
	{name: "else on a new line", src: fn("  if c {\n    a\n  }\n  else {\n    b\n  }"),
		want: []string{"E0114 5:3-5:7"}, decls: 1, fix: `4:4-5:3 " "`},
	{name: "two steps on one line", src: fn("  a b\n  c"),
		want: []string{"E0100 2:5-2:6"}, decls: 1},
	{name: "line beginning with minus is a new step", src: fn("  a\n  -b"), decls: 1},
	{name: "line beginning with plus is an error", src: fn("  a\n  + b"),
		want: []string{"E0100 3:3-3:4"}, decls: 1},
	{name: "binding without a left side", src: fn("  = 1\n  ()"),
		want: []string{"E0100 2:3-2:4"}, decls: 1},

	// Match arms.
	{name: "bare variable arm", src: fn("  match x {\n    0 -> 1,\n    n -> n\n  }"),
		want: []string{"E0120 4:5-4:6"}, decls: 1, fix: `4:5-4:6 "else n"`},
	{name: "wildcard arm", src: fn("  match x {\n    _ -> 0\n  }"),
		want: []string{"E0120 3:5-3:6"}, decls: 1, fix: `3:5-3:6 "else"`},
	{name: "else arm not last", src: fn("  match x {\n    else -> 0,\n    1 -> 1\n  }"),
		want: []string{"E0121 3:5-3:14"}, decls: 1},
	{name: "two else arms", src: fn("  match x {\n    else -> 0,\n    else -> 1\n  }"),
		want: []string{"E0121 3:5-3:14", "E0121 4:5-4:14"}, decls: 1},
	{name: "operation arm without parentheses", src: fn("  match x {\n    M.op -> 0\n  }"),
		want: []string{"E0100 3:10-3:12"}, decls: 1},

	// Types.
	{name: "unparenthesized function parameter", src: "Int -> Int f\n",
		want: []string{"E0100 1:1-1:4"}, decls: 1, fix: `1:1-1:1 "("; 1:4-1:4 ")"`},
	{name: "requirements without a function type", src: "{ Go } (Int) x\n",
		want: []string{"E0100 1:14-1:15"}, decls: 1},

	// Constructs of the earlier syntax.
	{name: "let", src: fn("  let a = 1\n  a"),
		want: []string{"E0123 2:3-2:6"}, decls: 1, fix: `2:3-2:7 ""`},
	{name: "fat arrow", src: "Int x = (a) => a\n",
		want: []string{"E0123 1:13-1:15"}, decls: 1, fix: `1:13-1:15 "->"`},
	{name: "data", src: "data Color { Red, Green }\n",
		want: []string{"E0123 1:1-1:5"}, decls: 1, fix: `1:1-1:5 "type"`},
	{name: "colon field", src: "type P {\n  x: Int\n}\n",
		want: []string{"E0115 2:4-2:5"}, decls: 1, fix: `2:3-2:9 "Int x"`},
	{name: "colon with generic type", src: "type P {\n  xs: Array<Option<Int>>\n}\n",
		want: []string{"E0115 2:5-2:6"}, decls: 1, fix: `2:3-2:25 "Array<Option<Int>> xs"`},
	{name: "old signature", src: "rename: (String) -> User\nInt x = 1\n",
		want: []string{"E0115 1:7-1:8"}, decls: 1},
	{name: "effect row after bang", src: "f() -> Unit ! {Go} {\n  ()\n}\n",
		want: []string{"E0123 1:13-1:19"}, decls: 1},
	{name: "where clause", src: "f(a x) -> String where Show<a> {\n  show(x)\n}\n",
		want: []string{"E0123 1:18-1:31"}, decls: 1},
	{name: "handle", src: fn("  handle go() {\n    fail(e) -> 0\n  }"),
		want: []string{"E0123 2:3-2:9"}, decls: 1, fix: `2:3-2:9 "match"`},
	{name: "return clause", src: fn("  match go() {\n    return(x) -> x\n  }"),
		want: []string{"E0123 3:5-3:14"}, decls: 1, fix: `3:5-3:14 "else x"`},
	{name: "assert statement", src: fn("  assert a == b"),
		want: []string{"E0123 2:3-2:9"}, decls: 1, fix: `2:9-2:10 "("; 2:16-2:16 ")"`},
	{name: "test block", src: "test \"t\" {\n  ()\n}\nInt x = 1\n",
		want: []string{"E0123 1:1-1:5"}, decls: 1},
	{name: "untyped constant", src: "answer = 42\n",
		want: []string{"E0123 1:1-1:7"}, decls: 1},
	{name: "old instance method", src: "instance Show<C> {\n  show(c) = \"c\"\n}\n",
		want: []string{"E0123 2:11-2:12"}, decls: 1, fix: `2:11-2:13 "{ "; 2:16-2:16 " }"`},
	{name: "deriving", src: "type C { R } deriving (Eq)\n",
		want: []string{"E0123 1:14-1:27"}, decls: 1},

	// Recovery.
	{name: "unclosed paren recovers at next declaration", src: "Int f = g(1, 2\n\ntype X { A }\n",
		want: []string{"E0111 1:10-1:11"}, decls: 2},
	{name: "unclosed brace recovers at next function", src: "f() -> Int {\n  a = 1\n  a\n\ng() -> Int {\n  1\n}\n",
		want: []string{"E0111 1:12-1:13"}, decls: 2},
	{name: "several errors in one run", src: "Int a = )\nInt b = 1\nInt c = ]\nInt d e\nInt e = 2\n",
		want: []string{"E0100 1:9-1:10", "E0100 3:9-3:10", "E0100 4:7-4:8"}, decls: 5},
	{name: "error in a step continues with the next step", src: fn("  x = )\n  y = ]\n  y"),
		want: []string{"E0100 2:7-2:8", "E0100 3:7-3:8"}, decls: 1},
	{name: "stray closing brace", src: "}\nInt x = 1\n",
		want: []string{"E0100 1:1-1:2"}, decls: 1},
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

// TestFixesApply applies every fix of the error cases whose fixes are
// complete and checks that the result parses without diagnostics.
func TestFixesApply(t *testing.T) {
	for _, name := range []string{"semicolon at end of line", "semicolon mid-line splits steps", "export instance",
		"trailing comma in a type body", "missing comma between lines", "else on a new line", "bare variable arm",
		"wildcard arm", "let", "fat arrow", "data", "colon field", "colon with generic type", "handle", "return clause",
		"assert statement", "old instance method", "unparenthesized function parameter"} {
		var c *errCase
		for i := range errCases {
			if errCases[i].name == name {
				c = &errCases[i]
			}
		}
		if c == nil {
			t.Fatalf("no case %q", name)
		}
		_, ds := Parse("e.kelp", []byte(c.src))
		fixed := applyFixes(c.src, ds)
		if _, ds2 := Parse("e.kelp", []byte(fixed)); len(ds2) > 0 {
			t.Errorf("%s: fixed source still has diagnostics:\n%s\n%s", name, fixed, formatDiags(ds2))
		}
	}
}

// applyFixes applies the edits of every fix, last edit first.
func applyFixes(src string, ds []diag.Diagnostic) string {
	var edits []diag.TextEdit
	for _, d := range ds {
		if d.Fix != nil {
			edits = append(edits, d.Fix.Edits...)
		}
	}
	for i := 0; i < len(edits); i++ {
		for j := i + 1; j < len(edits); j++ {
			if edits[j].Span.Start.Offset > edits[i].Span.Start.Offset {
				edits[i], edits[j] = edits[j], edits[i]
			}
		}
	}
	for _, e := range edits {
		src = src[:e.Span.Start.Offset] + e.NewText + src[e.Span.End.Offset:]
	}
	return src
}

func TestSemicolonMessage(t *testing.T) {
	_, ds := Parse("e.kelp", []byte("Int x = 1;\n"))
	if len(ds) != 1 || ds[0].Message != "Kelp has no semicolons" || ds[0].Fix == nil {
		t.Fatalf("got %v", ds)
	}
}

func TestTooDeep(t *testing.T) {
	for _, src := range []string{
		"Int x = " + strings.Repeat("(", 5000) + "1" + strings.Repeat(")", 5000) + "\n",
		"Int x = " + strings.Repeat("-", 5000) + "1\n",
		strings.Repeat("Option<", 5000) + "a" + strings.Repeat(">", 5000) + " x\n",
		"f(" + strings.Repeat("(", 5000) + "x" + "\n",
		"Int x = " + strings.Repeat("{ ", 5000) + "\n",
	} {
		m, ds := Parse("e.kelp", []byte(src))
		if !diag.HasErrors(ds) {
			t.Errorf("no error for deep nesting")
		}
		checkSpans(t, "e.kelp", []byte(src), m, ds)
	}
	// A long right-associative chain is not nesting the parser must refuse.
	src := "String x = " + strings.Repeat("a ++ ", 900) + "a\n"
	if _, ds := Parse("e.kelp", []byte(src)); len(ds) != 0 {
		t.Errorf("long chain: %v", ds[0])
	}
}

// TestParseImportsCheap checks that ParseImports stops at the header and
// never looks at the rest of the file.
func TestParseImportsCheap(t *testing.T) {
	src := "// header\nimport Std.Map\n\nimport go \"fmt\" as Fmt\nimport js \"preact\" as P\nInt x = 1\n" + "\x00\xff ### \"unterminated\n"
	ims, ds := ParseImports("a.kelp", []byte(src))
	if len(ds) != 0 || len(ims) != 3 {
		t.Fatalf("imports %d, diagnostics %v", len(ims), ds)
	}
	if ims[0].Path != "Std.Map" || ims[1].Path != "fmt" || ims[1].Alias != "Fmt" || ims[2].Kind != ImportJS {
		t.Fatalf("bad imports %+v", ims)
	}
	_, all := Parse("a.kelp", []byte(src))
	if len(all) == 0 {
		t.Fatal("Parse should report the junk")
	}
}

// TestGoJSAreNames: go and js are ordinary names outside import lines.
func TestGoJSAreNames(t *testing.T) {
	src := "go(Int js) -> Int {\n  go = js\n  go\n}\n"
	if _, ds := Parse("a.kelp", []byte(src)); len(ds) != 0 {
		t.Fatal(formatDiags(ds))
	}
}

// TestComments: comments are collected in order with their spans, header
// comments included, and are not tokens.
func TestComments(t *testing.T) {
	src := "// one\nimport A // two\n\nInt x = 1 // three\n// four\n"
	m, ds := Parse("c.kelp", []byte(src))
	if len(ds) != 0 {
		t.Fatal(formatDiags(ds))
	}
	var got []string
	for _, c := range m.Comments {
		got = append(got, fmtSpan(c.Range)+" "+c.Text)
	}
	want := "1:1-1:7 // one|2:10-2:16 // two|4:11-4:19 // three|5:1-5:8 // four"
	if strings.Join(got, "|") != want {
		t.Errorf("got %s\nwant %s", strings.Join(got, "|"), want)
	}
	toks, _ := Lex("c.kelp", []byte(src))
	for _, tk := range toks {
		if strings.HasPrefix(tk.Text, "//") {
			t.Errorf("comment token %v", tk)
		}
	}
}
