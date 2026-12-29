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
func fn(steps string) string { return "f() {\n" + steps + "\n}\n" }

var errCases = []errCase{
	// Lexical.
	{name: "semicolon at end of line", src: "Int x = 1;\nInt y = 2\n",
		want: []string{"E0110 1:10-1:11"}, decls: 2, fix: `1:10-1:11 ""`},
	{name: "semicolon mid-line splits steps", src: fn("  a = 1; a"),
		want: []string{"E0110 2:8-2:9"}, decls: 1, fix: "2:8-2:10 \"\\n  \""},
	{name: "unterminated string", src: "String x = \"abc\nInt y = 1\n",
		want: []string{"E0102 1:12-1:16"}, decls: 2},
	{name: "unterminated multi-line string", src: "String x = \"\"\"\n  abc\nInt y = 1\n",
		want: []string{"E0102 1:12-1:15"}, decls: 1},
	{name: "unterminated string over several lines is one error",
		src:  "Int a = 1\nString x = \"usage:\n\n  add TITLE [--all]\n  done N\"\nInt y = 2\n",
		want: []string{"E0102 2:12-2:19"}, decls: 5},
	{name: "unterminated string in parentheses is one error",
		src:  "Int y = f(\"abc)\n",
		want: []string{"E0102 1:11-1:16"}, decls: 1},
	{name: "bad escape", src: `String x = "a\qb"` + "\n",
		want: []string{"E0103 1:14-1:16"}, decls: 1},
	{name: "integer too large", src: "Int x = 99999999999999999999\n",
		want: []string{"E0104 1:9-1:29"}, decls: 1},
	{name: "hexadecimal too large", src: "Int x = 0x1_0000_0000_0000_0000\n",
		want: []string{"E0104 1:9-1:32"}, decls: 1},
	{name: "malformed number", src: "Int x = 1abc\n",
		want: []string{"E0104 1:9-1:13"}, decls: 1},
	{name: "leading zeros", src: "Int x = 007\n",
		want: []string{"E0104 1:9-1:12"}, decls: 1, fix: `1:9-1:11 ""`},
	{name: "only zeros", src: "Int x = 0_0\n",
		want: []string{"E0104 1:9-1:12"}, decls: 1, fix: `1:9-1:11 ""`},
	{name: "leading zeros after a minus", src: "Int x = -01\n",
		want: []string{"E0104 1:10-1:12"}, decls: 1, fix: `1:10-1:11 ""`},
	{name: "leading zeros of a float", src: "Float x = 00.5\n",
		want: []string{"E0104 1:11-1:15"}, decls: 1, fix: `1:11-1:12 ""`},
	{name: "leading zeros before an exponent", src: "Float x = 01e9\n",
		want: []string{"E0104 1:11-1:15"}, decls: 1, fix: `1:11-1:12 ""`},
	{name: "leading zeros and no digit after the point", src: "Float x = 05.\n",
		want: []string{"E0104 1:11-1:14"}, decls: 1, fix: `1:11-1:14 "5.0"`},
	{name: "leading zero of an exponent", src: "Float x = 1e09\n",
		want: []string{"E0104 1:11-1:15"}, decls: 1, fix: `1:13-1:14 ""`},
	{name: "leading zero of a negative exponent", src: "Float x = 1.5e-09\n",
		want: []string{"E0104 1:11-1:18"}, decls: 1, fix: `1:16-1:17 ""`},
	{name: "only zeros in an exponent", src: "Float x = 1e00\n",
		want: []string{"E0104 1:11-1:15"}, decls: 1, fix: `1:13-1:14 ""`},
	{name: "leading zeros in both places", src: "Float x = 01e09\n",
		want: []string{"E0104 1:11-1:16"}, decls: 1, fix: `1:11-1:12 ""; 1:14-1:15 ""`},
	{name: "zeros that are fine", src: "Int x = f(0, 0x00F, 0b01, 0o07, 0.5, 0e1, 10.05, 1e0, 1e-0, 1e10)\n", decls: 1},
	{name: "exponent with a plus", src: "Float x = 1e+9\n",
		want: []string{"E0104 1:11-1:13"}, decls: 1},
	{name: "float without digits before the point", src: "Float x = .5\n",
		want: []string{"E0104 1:11-1:13"}, decls: 1, fix: `1:11-1:13 "0.5"`},
	{name: "float without digits after the point", src: "Float x = 5.\n",
		want: []string{"E0104 1:11-1:13"}, decls: 1, fix: `1:11-1:13 "5.0"`},
	{name: "bad character", src: "Int x = a ~ b\n",
		want: []string{"E0101 1:11-1:12"}, decls: 1},
	{name: "comment after a #", src: "Int x = a # b\n",
		want: []string{"E0123 1:11-1:12"}, decls: 1, fix: `1:11-1:12 "//"`},
	{name: "two characters in a character literal", src: "Char x = 'ab'\n",
		want: []string{"E0136 1:10-1:14"}, decls: 1, fix: `1:10-1:14 "\"ab\""`},
	{name: "empty character literal", src: "Char x = ''\n",
		want: []string{"E0136 1:10-1:12"}, decls: 1},
	{name: "unclosed interpolation", src: fn("  x = \"a ${b\"\n  x"),
		want: []string{"E0142 2:10-2:12"}, decls: 1, fix: `2:10-2:10 "\\"`},
	{name: "empty interpolation", src: "String x = \"a ${} b\"\n",
		want: []string{"E0100 1:17-1:21"}, decls: 1},
	{name: "junk in an interpolation", src: "String x = \"a ${b c} d\" ++ e\n",
		want: []string{"E0100 1:19-1:20"}, decls: 1},
	{name: "unbalanced bracket in an interpolation", src: "String x = f(\"a ${(b} d\")\n",
		want: []string{"E0100 1:21-1:25"}, decls: 1},
	{name: "multi-line string on one line", src: "String x = \"\"\"abc\"\"\"\n",
		want: []string{"E0137 1:12-1:15"}, decls: 1},
	{name: "multi-line string closed after text", src: "String x = \"\"\"\n  abc\"\"\"\n",
		want: []string{"E0137 2:6-2:9"}, decls: 1},
	{name: "multi-line string with a line to the left", src: "String x = \"\"\"\n    a\n  b\n    \"\"\"\n",
		want: []string{"E0137 3:1-3:1"}, decls: 1},
	{name: "underscores without a letter", src: "Int _1 = 2\nInt __ = 3\n",
		want: []string{"E0124 1:5-1:7", "E0124 2:5-2:7"}, decls: 2},

	// Declarations.
	{name: "reserved type name", src: "type True = A | B\n",
		want: []string{"E0109 1:6-1:10"}, decls: 1},
	{name: "reserved variant", src: "type B = False | T\n",
		want: []string{"E0109 1:10-1:15"}, decls: 1},
	{name: "mixed fields", src: "type T(Int x, String)\n",
		want: []string{"E0126 1:15-1:21"}, decls: 1},
	{name: "mixed fields of an anonymous type", src: "f((Int, Int x) p)\n",
		want: []string{"E0126 1:4-1:7"}, decls: 1},
	{name: "several unnamed fields", src: "type T = A | B(Int, Int)\n",
		want: []string{"E0127 1:16-1:19"}, decls: 1},
	{name: "single variant after =", src: "type Token<a> = Raw(String)\n",
		want: []string{"E0129 1:17-1:28"}, decls: 1, fix: `1:14-1:20 ""`},
	{name: "single variant after |", src: "type Token = | Raw\n",
		want: []string{"E0129 1:16-1:19"}, decls: 1, fix: `1:11-1:19 ""`},
	{name: "missing | between variants", src: "type T = A(Int) B\n",
		want: []string{"E0100 1:17-1:18"}, decls: 1, fix: `1:17-1:17 "| "`},
	{name: "variant that is a type", src: "type T = Option<Int> | B\n",
		want: []string{"E0100 1:10-1:21"}, decls: 1},
	{name: "variant without fields in parentheses", src: "type T = A() | B\n",
		want: []string{"E0140 1:11-1:13"}, decls: 1, fix: `1:11-1:13 ""`},
	{name: "type without fields in parentheses", src: "type Stop()\n",
		want: []string{"E0140 1:10-1:12"}, decls: 1, fix: `1:10-1:12 ""`},
	{name: "opaque alias", src: "opaque type Id = String\n",
		want: []string{"E0141 1:1-1:7"}, decls: 1},
	{name: "opaque without type", src: "opaque Id(String)\n",
		want: []string{"E0100 1:8-1:10"}, decls: 0},
	{name: "external name on an unnamed field", src: "type Id(String as \"x\")\n",
		want: []string{"E0138 1:16-1:22"}, decls: 1},
	{name: "external name in an anonymous type", src: "f((String id as \"x\") r)\n",
		want: []string{"E0138 1:14-1:20"}, decls: 1},
	{name: "external name without a string", src: "type T = A as a | B\n",
		want: []string{"E0100 1:15-1:16"}, decls: 1},
	{name: "external name of a type", src: "type T as \"t\"\n",
		want: []string{"E0138 1:8-1:14"}, decls: 1, fix: `1:7-1:14 ""`},
	{name: "negative number before a dot", src: "Int f() {\n  -5.abs()\n}\n",
		want: []string{"E0100 2:3-2:5"}, decls: 1, fix: `2:3-2:3 "("; 2:5-2:5 ")"`},
	{name: "keyword as a field name", src: "type T(String type, Int b)\n",
		want: []string{"E0100 1:15-1:19"}, decls: 1},
	{name: "missing parameter name with a body", src: "Int f(Int, Int y) {\n  y\n}\n",
		want: []string{"E0119 1:7-1:10"}, decls: 1},
	{name: "parameter name on the next line", src: "Int f(\n  Int\n  x\n) {\n  x\n}\n",
		want: []string{"E0119 2:3-2:6", "E0100 3:3-3:4", "E0119 3:3-3:4"}, decls: 1},
	{name: "native without names is fine", src: "Int f(Int, Int)\n", decls: 1},
	{name: "unit as a result", src: "() f(Int x)\n",
		want: []string{"E0128 1:1-1:3"}, decls: 1, fix: `1:1-1:4 ""`},
	{name: "unit as the result of a function type", src: "f(() fn(Int) g)\n",
		want: []string{"E0128 1:3-1:5"}, decls: 1, fix: `1:3-1:6 ""`},
	{name: "empty requirements", src: "f[](Int x)\n",
		want: []string{"E0130 1:2-1:4"}, decls: 1, fix: `1:2-1:4 ""`},
	{name: "empty requirement alias", src: "type App = []\n",
		want: []string{"E0130 1:12-1:14"}, decls: 1},
	{name: "class with two parameters", src: "class C<a, b> {}\n",
		want: []string{"E0100 1:12-1:13"}, decls: 1},
	{name: "operation with a body", src: "effect E {\n  Int op() {\n    1\n  }\n}\n",
		want: []string{"E0100 2:12-4:4"}, decls: 1},
	{name: "operation with requirements", src: "effect E {\n  op[Go]()\n}\n",
		want: []string{"E0100 2:5-2:9"}, decls: 1},
	{name: "typed instance method", src: "instance Eq<Int> {\n  eq(Int a, Int b) { True }\n}\n",
		want: []string{"E0100 2:6-2:11"}, decls: 1},
	{name: "import after declaration", src: "Int x = 1\nimport A\nexport import B (C)\nInt y = 2\n",
		want: []string{"E0105 2:1-2:7", "E0105 3:1-3:7"}, decls: 2},
	{name: "wildcard as a constant", src: "Int _ = 1\n",
		want: []string{"E0124 1:5-1:6"}, decls: 1},

	// Imports.
	{name: "go import without alias", src: "import go \"net/http\"\n",
		want: []string{"E0113 1:21-1:21"}, decls: 0},
	{name: "lower-case module component", src: "import Std.map\n",
		want: []string{"E0113 1:12-1:15"}, decls: 0},
	{name: "import list over several lines", src: "import Std.Option (A, // the first )\n\n// of\n  B,\n)\nInt x = 1\n", decls: 1},
	{name: "import list that is not closed", src: "import Std.Option (A,\n  B\nInt x = f()\n",
		want: []string{"E0111 1:19-1:20"}, decls: -1},
	{name: "alias on the next line", src: "import Std.Option\n  as O\nInt x = 1\n",
		want: []string{"E0100 2:3-2:5"}, decls: 1},
	{name: "junk after import", src: "import A.B x\n",
		want: []string{"E0113 1:12-1:13"}, decls: 0},
	{name: "function in an import list", src: "import Std.Map as M (Map, insert)\n",
		want: []string{"E0125 1:27-1:33"}, decls: 0},
	{name: "empty import list", src: "import A ()\n",
		want: []string{"E0113 1:10-1:12"}, decls: 0},
	{name: "re-export without names", src: "export import A\n",
		want: []string{"E0113 1:16-1:16"}, decls: 0},
	{name: "re-export with an alias", src: "export import A as B (C)\n",
		want: []string{"E0113 1:17-1:19"}, decls: 0},
	{name: "re-export of a Go package", src: "export import go \"fmt\" as Fmt\n",
		want: []string{"E0113 1:15-1:17"}, decls: 0},

	// Members and commas.
	{name: "trailing commas are fine", src: "import A (T,)\ntype T(Int a, Int b,)\nInt x = f(a, [b,],)\nf[Go,](Int x,)\n", decls: 3},
	{name: "two commas", src: "Int x = f(a,, b)\n",
		want: []string{"E0100 1:13-1:14"}, decls: 1},
	{name: "missing comma between lines", src: "effect E {\n  Int a()\n  Int b()\n}\n",
		want: []string{"E0100 3:3-3:6"}, decls: 1, fix: `2:10-2:10 ","`},
	{name: "missing comma on one line", src: "Int x = f(a b)\n",
		want: []string{"E0100 1:13-1:14"}, decls: 1},

	// Expressions and steps.
	{name: "chained comparison", src: "Bool x = a < b < c\n",
		want: []string{"E0108 1:16-1:17"}, decls: 1},
	{name: "parenthesized comparison is fine", src: "Bool x = (a < b) == c\n", decls: 1},
	{name: "line ending in >", src: fn("  a >\n    b"),
		want: []string{"E0100 2:5-2:6"}, decls: 1},
	{name: "empty if block", src: fn("  if c {}"),
		want: []string{"E0106 2:8-2:10"}, decls: 1},
	{name: "empty block expression", src: "Int x = {}\n",
		want: []string{"E0106 1:9-1:11"}, decls: 1},
	{name: "block ends with a binding", src: fn("  a = 1"),
		want: []string{"E0107 2:3-2:8"}, decls: 1},
	{name: "else on a new line", src: fn("  if c {\n    a\n  }\n  else {\n    b\n  }"),
		want: []string{"E0114 5:3-5:7"}, decls: 1, fix: `4:4-5:3 " "`},
	{name: "two steps on one line", src: fn("  a() b\n  c"),
		want: []string{"E0100 2:7-2:8"}, decls: 1},
	{name: "call without parentheses", src: fn("  a b\n  c"),
		want: []string{"E0123 2:5-2:6"}, decls: 1, fix: `2:4-2:6 "(b)"`},
	{name: "line beginning with minus is a new step", src: fn("  a\n  -b"), decls: 1},
	{name: "line beginning with plus is an error", src: fn("  a\n  + b"),
		want: []string{"E0100 3:3-3:4"}, decls: 1},
	{name: "binding without a left side", src: fn("  = 1\n  ()"),
		want: []string{"E0100 2:3-2:4"}, decls: 1},
	{name: "assignment to a field", src: fn("  user.name = 1\n  ()"),
		want: []string{"E0100 2:3-2:12"}, decls: 1},
	{name: "tuple access", src: fn("  pair.0"),
		want: []string{"E0100 2:8-2:9"}, decls: 1},
	{name: "wildcard as an argument", src: fn("  add(_, 1)"),
		want: []string{"E0124 2:7-2:8"}, decls: 1},
	{name: "lambda with fn", src: "Int x = fn(a) -> a\n",
		want: []string{"E0100 1:9-1:11"}, decls: 1},
	{name: "lambda with some types", src: "Int x = (Int a, b) -> a\n",
		want: []string{"E0126 1:17-1:18"}, decls: 1},

	// Products.
	{name: "mixed arguments", src: "Int x = Rect(width = 2, 3)\n",
		want: []string{"E0126 1:25-1:26"}, decls: 1},
	{name: "unnamed value after a spread", src: "Int x = User(...user, 3)\n",
		want: []string{"E0126 1:23-1:24"}, decls: 1},
	{name: "mixed anonymous record", src: "Int x = (id = 1, name)\n",
		want: []string{"E0126 1:18-1:22"}, decls: 1, fix: `1:18-1:18 "name = "`},
	{name: "named argument to a function", src: "Int x = f(a = 1)\n",
		want: []string{"E0131 1:11-1:12"}, decls: 1},
	{name: "spread into a function", src: "Int x = Map.get(...a)\n",
		want: []string{"E0131 1:17-1:20"}, decls: 1},
	{name: "spread not first", src: "Int x = User(id = 1, ...user)\n",
		want: []string{"E0132 1:22-1:25"}, decls: 1},
	{name: "plain ... when building", src: "Int x = User(id = 1, ...)\n",
		want: []string{"E0132 1:22-1:25"}, decls: 1},
	{name: "spread in an array", src: "Int x = [1, ...xs]\n",
		want: []string{"E0132 1:13-1:16"}, decls: 1},

	// Match arms and patterns.
	{name: "bare variable arm", src: fn("  match x {\n    0 -> 1,\n    n -> n\n  }"),
		want: []string{"E0120 4:5-4:6"}, decls: 1, fix: `4:5-4:6 "else n"`},
	{name: "wildcard arm", src: fn("  match x {\n    _ -> 0\n  }"),
		want: []string{"E0120 3:5-3:6"}, decls: 1, fix: `3:5-3:6 "else"`},
	{name: "wildcard arm with a name", src: fn("  match x {\n    _ as n -> 0\n  }"),
		want: []string{"E0120 3:5-3:11"}, decls: 1, fix: `3:5-3:11 "else n"`},
	{name: "guarded bare arm", src: fn("  match x {\n    n if n > 0 -> 0,\n    else -> 1\n  }"),
		want: []string{"E0120 3:5-3:6"}, decls: 1},
	{name: "else with a wildcard", src: fn("  match x {\n    else _ -> 0\n  }"),
		want: []string{"E0124 3:10-3:11"}, decls: 1, fix: `3:9-3:11 ""`},
	{name: "else arm not last", src: fn("  match x {\n    else -> 0,\n    1 -> 1\n  }"),
		want: []string{"E0121 3:5-3:14"}, decls: 1},
	{name: "two else arms", src: fn("  match x {\n    else -> 0,\n    else -> 1\n  }"),
		want: []string{"E0121 3:5-3:14", "E0121 4:5-4:14"}, decls: 1},
	{name: "operation arm without parentheses", src: fn("  match x {\n    M.op -> 0\n  }"),
		want: []string{"E0100 3:10-3:12"}, decls: 1},
	{name: "operation arm without its effect", src: fn("  match x {\n    find(id) -> 0\n  }"),
		want: []string{"E0123 3:5-3:9"}, decls: 1},
	{name: "guard on an operation arm", src: fn("  match x {\n    E.op(a) if a -> 0\n  }"),
		want: []string{"E0139 3:13-3:17"}, decls: 1},
	{name: "guard on an else arm", src: fn("  match x {\n    else a if a -> 0\n  }"),
		want: []string{"E0139 3:12-3:16"}, decls: 1},
	{name: "interpolation in a pattern", src: fn("  match x {\n    \"${a}\" -> 0\n  }"),
		want: []string{"E0142 3:5-3:11"}, decls: 1},
	{name: "alternatives in a binding", src: fn("  Some(1 | 2) = x\n  ()"),
		want: []string{"E0134 2:8-2:13"}, decls: 1},
	{name: "alternatives in a lambda", src: "Int f = (Some(1 | 2)) -> 1\n",
		want: []string{"E0134 1:15-1:20"}, decls: 1},
	{name: "as beside |", src: fn("  match x {\n    A | B as b -> 0\n  }"),
		want: []string{"E0134 3:9-3:15"}, decls: 1},
	{name: "nested type test", src: fn("  match x {\n    Some(P.T t) -> 0\n  }"),
		want: []string{"E0134 3:10-3:15"}, decls: 1},
	{name: "type test with alternatives", src: fn("  match x {\n    P.T t | P.U t -> 0\n  }"),
		want: []string{"E0134 3:5-3:10"}, decls: 1},
	{name: "type test without a name is fine", src: fn("  match x {\n    P.T _ -> 0\n  }"), decls: 1},
	{name: "nested type test without a name", src: fn("  match x {\n    Some(P.T _) -> 0\n  }"),
		want: []string{"E0134 3:10-3:15"}, decls: 1},
	{name: "variant pattern with empty parentheses", src: fn("  match x {\n    None() -> 0\n  }"),
		want: []string{"E0140 3:9-3:11"}, decls: 1, fix: `3:9-3:11 ""`},
	{name: "mixed pattern", src: fn("  match x {\n    Rect(width = w, 1) -> 0\n  }"),
		want: []string{"E0126 3:21-3:22"}, decls: 1},
	{name: "mixed anonymous pattern", src: fn("  (id = i, name) = x\n  ()"),
		want: []string{"E0126 2:12-2:16"}, decls: 1, fix: `2:12-2:12 "name = "`},
	{name: "... not last in a pattern", src: fn("  User(..., id) = x\n  ()"),
		want: []string{"E0132 2:8-2:11"}, decls: 1},
	{name: "pattern that skips everything", src: fn("  (...) = x\n  ()"),
		want: []string{"E0132 2:3-2:8"}, decls: 1, fix: `2:3-2:8 "_"`},
	{name: "named rest in a product", src: fn("  User(id, ...rest) = x\n  ()"),
		want: []string{"E0132 2:15-2:19"}, decls: 1},
	{name: "unnamed rest in an array is fine", src: fn("  match x {\n    [a, ...] -> 0\n  }"), decls: 1},
	{name: "wildcard rest in an array", src: fn("  match x {\n    [a, ..._] -> 0\n  }"),
		want: []string{"E0132 3:12-3:13"}, decls: 1, fix: `3:12-3:13 ""`},
	{name: "two rests in an array", src: fn("  match x {\n    [..., a, ...b] -> 0\n  }"),
		want: []string{"E0132 3:6-3:9"}, decls: 1},
	{name: "array pattern that skips everything", src: fn("  [...] = x\n  ()"),
		want: []string{"E0132 2:3-2:8"}, decls: 1, fix: `2:3-2:8 "_"`},
	{name: "type arguments on an operation arm", src: fn("  match x {\n    Fail<String>.raise(e) -> 0\n  }"),
		want: []string{"E0100 3:9-3:10"}, decls: 1},

	// Types.
	{name: "unparenthesized function parameter", src: "Int -> Int f\n",
		want: []string{"E0123 1:5-1:7"}, decls: 1, fix: `1:1-1:11 "Int fn(Int)"`},
	{name: "requirements without a function type", src: "{ Go } (Int) x\n",
		want: []string{"E0100 1:1-1:7"}, decls: 1},
	{name: "names in a function type", src: "f(Int fn(Int x) g)\n",
		want: []string{"E0100 1:14-1:15"}, decls: 1, fix: `1:13-1:15 ""`},
	{name: "label outside type arguments", src: "f(\"id\" x)\n",
		want: []string{"E0100 1:3-1:7"}, decls: 1},
	{name: "empty effects as a type argument are fine", src: "Route<[]> x\n", decls: 1},
	{name: "effects outside type arguments", src: "f([Go] x)\n",
		want: []string{"E0100 1:3-1:4"}, decls: 1},
	{name: "old function type as a type argument", src: "Array<[Go] (Int) -> Int> x\n",
		want: []string{"E0123 1:18-1:20"}, decls: 1, fix: `1:7-1:24 "Int fn[Go](Int)"`},
	{name: "open record type", src: "f((String name | r) x)\n",
		want: []string{"E0123 1:16-1:19"}, decls: 1},

	// Documentation comments.
	{name: "documentation before a blank line", src: "Int a = 1\n\n/// text\n\nInt x = 1\n",
		want: []string{"E0135 3:1-3:9"}, decls: 2},
	{name: "documentation after code", src: "Int x = 1 /// text\nInt y = 1\n",
		want: []string{"E0135 1:11-1:19"}, decls: 2},
	{name: "documentation of a step", src: fn("  /// text\n  a"),
		want: []string{"E0135 2:3-2:11"}, decls: 1},

	// Constructs of the earlier syntax.
	{name: "let", src: fn("  let a = 1\n  a"),
		want: []string{"E0123 2:3-2:6"}, decls: 1, fix: `2:3-2:7 ""`},
	{name: "fat arrow", src: "Int x = (a) => a\n",
		want: []string{"E0123 1:13-1:15"}, decls: 1, fix: `1:13-1:15 "->"`},
	{name: "export", src: "export Int x = 1\n",
		want: []string{"E0123 1:1-1:7"}, decls: 1, fix: `1:1-1:8 ""`},
	{name: "result after the parameters", src: "f(Int x) -> Option<Int> {\n  x\n}\n",
		want: []string{"E0123 1:10-1:12"}, decls: 1, fix: `1:9-1:24 ""; 1:1-1:1 "Option<Int> "`},
	{name: "unit result after the parameters", src: "f(Int x) -> Unit {\n  ()\n}\n",
		want: []string{"E0123 1:10-1:12"}, decls: 1, fix: `1:9-1:17 ""`},
	{name: "unit result", src: "Unit f(Int x)\n",
		want: []string{"E0128 1:1-1:5"}, decls: 1, fix: `1:1-1:6 ""`},
	{name: "unit type", src: "Array<Unit> x\n",
		want: []string{"E0123 1:7-1:11"}, decls: 1, fix: `1:7-1:11 "()"`},
	{name: "a type of its own named Unit", src: "type Unit = Meter | Foot\nUnit x\n", decls: 2},
	{name: "requirements in braces before a name", src: "{ Go, Show<a> } f(a x)\n",
		want: []string{"E0123 1:1-1:16"}, decls: 1, fix: `1:1-1:17 ""; 1:18-1:18 "[Go, Show<a>]"`},
	{name: "requirements in braces after the result", src: "Int { Go } f(a x)\n",
		want: []string{"E0123 1:5-1:11"}, decls: 1, fix: `1:5-1:12 ""; 1:13-1:13 "[Go]"`},
	{name: "requirements before a class", src: "{ Eq<a> } class Ord<a> {}\n",
		want: []string{"E0123 1:1-1:10"}, decls: 1, fix: `1:1-1:11 ""; 1:23-1:23 "[Eq<a>]"`},
	{name: "requirements on a type", src: "{ Go } type T = Int\n",
		want: []string{"E0123 1:1-1:7"}, decls: 1},
	{name: "function type with an arrow", src: "f([Go] (Int, String) -> Unit g)\n",
		want: []string{"E0123 1:22-1:24"}, decls: 1, fix: `1:3-1:29 "fn[Go](Int, String)"`},
	{name: "record in braces", src: "Int x = { a = 1, b }\n",
		want: []string{"E0123 1:9-1:10"}, decls: 1, fix: `1:9-1:10 "("; 1:19-1:19 " = b"; 1:20-1:21 ")"`},
	{name: "record with one field in braces", src: "Int x = { a = 1 }\n",
		want: []string{"E0123 1:9-1:10"}, decls: 1, fix: `1:9-1:10 "("; 1:17-1:18 ")"`},
	{name: "update in braces", src: "Int x = { ...user, a = 1 }\n",
		want: []string{"E0123 1:9-1:10"}, decls: 1, fix: `1:9-1:10 "("; 1:26-1:27 ")"`},
	{name: "record type in braces", src: "{ Int x } y\n",
		want: []string{"E0123 1:1-1:2"}, decls: 1, fix: `1:1-1:2 "("; 1:9-1:10 ")"`},
	{name: "record pattern in braces", src: fn("  { a, b } = x\n  ()"),
		want: []string{"E0123 2:3-2:4"}, decls: 1},
	{name: "type fields in braces", src: "type P {\n  Int x,\n  Int y\n}\n",
		want: []string{"E0123 1:8-1:9"}, decls: 1, fix: `1:7-1:9 "("; 4:1-4:2 ")"`},
	{name: "variants in braces", src: "type P {\n  A,\n  B(Int)\n}\n",
		want: []string{"E0123 1:8-1:9"}, decls: 1, fix: `1:7-1:9 " ="; 2:3-2:3 "| "; 2:4-2:5 ""; 3:3-3:3 "| "; 4:1-4:2 ""`},
	{name: "one variant in braces", src: "type P { P(Int) }\n",
		want: []string{"E0123 1:8-1:9"}, decls: 1, fix: `1:7-1:11 ""; 1:16-1:18 ""`},
	{name: "empty type in braces", src: "type P {}\n",
		want: []string{"E0123 1:8-1:9"}, decls: 1, fix: `1:7-1:10 ""`},
	{name: "data", src: "data Color = Red | Green\n",
		want: []string{"E0123 1:1-1:5"}, decls: 1, fix: `1:1-1:5 "type"`},
	{name: "colon field", src: "type P(\n  x: Int\n)\n",
		want: []string{"E0115 2:4-2:5"}, decls: 1, fix: `2:3-2:9 "Int x"`},
	{name: "colon with generic type", src: "type P(\n  xs: Array<Option<Int>>\n)\n",
		want: []string{"E0115 2:5-2:6"}, decls: 1, fix: `2:3-2:25 "Array<Option<Int>> xs"`},
	{name: "old signature", src: "rename: (String) -> User\nInt x = 1\n",
		want: []string{"E0123 1:1-1:7"}, decls: 1},
	{name: "effect row after bang", src: "f() -> Unit ! {Go} {\n  ()\n}\n",
		want: []string{"E0123 1:5-1:7", "E0123 1:13-1:19"}, decls: 1},
	{name: "where clause", src: "String f(a x) where Show<a> {\n  x\n}\n",
		want: []string{"E0123 1:15-1:28"}, decls: 1},
	{name: "handle", src: fn("  handle go() {\n    Fail.raise(e) -> 0\n  }"),
		want: []string{"E0123 2:3-2:9"}, decls: 1, fix: `2:3-2:9 "match"`},
	{name: "return clause", src: fn("  match go() {\n    return(x) -> x\n  }"),
		want: []string{"E0123 3:5-3:14"}, decls: 1, fix: `3:5-3:14 "else x"`},
	{name: "assert statement", src: fn("  assert a == b"),
		want: []string{"E0123 2:3-2:9"}, decls: 1, fix: `2:3-2:10 "Test.assert("; 2:16-2:16 ")"`},
	{name: "test block", src: "test \"t\" {\n  ()\n}\nInt x = 1\n",
		want: []string{"E0123 1:1-1:5"}, decls: 1},
	{name: "untyped constant", src: "answer = 42\n",
		want: []string{"E0123 1:1-1:7"}, decls: 1},
	{name: "old instance method", src: "instance Show<C> {\n  show(c) = \"c\"\n}\n",
		want: []string{"E0123 2:11-2:12"}, decls: 1, fix: `2:11-2:13 "{ "; 2:16-2:16 " }"`},
	{name: "deriving", src: "type C = R | S deriving (Eq)\n",
		want: []string{"E0123 1:16-1:29"}, decls: 1},

	// Recovery.
	{name: "unclosed paren recovers at next declaration", src: "Int f = g(1, 2\n\ntype X = A | B\n",
		want: []string{"E0111 1:10-1:11"}, decls: 2},
	{name: "unclosed brace recovers at next function", src: "Int f() {\n  a = 1\n  a\n\nOption<Int> g[Go](Int x) {\n  1\n}\n",
		want: []string{"E0111 1:9-1:10"}, decls: 2},
	{name: "closer of an outer bracket", src: fn("  f([1, 2)\n  a"),
		want: []string{"E0100 2:10-2:11"}, decls: 1},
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

// partialFixes lists the error cases whose fix repairs only a part of what
// is wrong, or whose fixed form is an error of its own.
var partialFixes = map[string]bool{
	"unclosed interpolation": true, // the string then ends where its author meant it to
}

// TestFixesApply applies every fix of the error cases of which each
// diagnostic has one, and checks that the result parses without diagnostics.
func TestFixesApply(t *testing.T) {
	n := 0
	for _, c := range errCases {
		_, ds := Parse("e.kelp", []byte(c.src))
		all := len(ds) > 0
		for _, d := range ds {
			all = all && d.Fix != nil
		}
		if !all || partialFixes[c.name] {
			continue
		}
		n++
		fixed := applyFixes(c.src, ds)
		if _, ds2 := Parse("e.kelp", []byte(fixed)); len(ds2) > 0 {
			t.Errorf("%s: fixed source still has diagnostics:\n%s\n%s", c.name, fixed, formatDiags(ds2))
		}
	}
	if n < 40 {
		t.Errorf("only %d cases have fixes", n)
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
		"f() {\n" + strings.Repeat("Some(", 5000) + "x" + strings.Repeat(")", 5000) + " = y\n()\n}\n",
		"String x = " + strings.Repeat("\"${", 5000) + "1" + strings.Repeat("}\"", 5000) + "\n",
		"Int x = " + strings.Repeat("{ ", 5000) + "\n",
		"f() {\n" + strings.Repeat("with g()\n", 5000) + "()\n}\n",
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
	src := "Int go(Int js) {\n  go = js\n  go\n}\n"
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
