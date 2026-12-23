package syntax

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// formatString formats m.
func formatString(t testing.TB, m *Module) string {
	t.Helper()
	var b bytes.Buffer
	if err := Format(&b, m); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// withoutBraces removes from a tree the one thing the formatter may change:
// the braces of a block that is a single expression after "->" or "=".
func withoutBraces(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			withoutBraces(v.Elem())
		}
	case reflect.Slice:
		for i := 0; i < v.Len(); i++ {
			withoutBraces(v.Index(i))
		}
	case reflect.Struct:
		var field string
		switch x := v.Addr().Interface().(type) {
		case *Block: // and without the "()" after "_ = e"
			if _, unit := x.Result.(*UnitLit); unit && len(x.Stmts) > 0 && Discards(x.Stmts[len(x.Stmts)-1]) {
				x.Result = nil
			}
		case *Lambda, *PatternArm, *OpArm, *ElseArm:
			field = "Body"
		case *ConstDecl, *BindStmt, *FieldInit:
			field = "Value"
		case *Arg:
			if x.Name != nil {
				field = "Value"
			}
		}
		if field != "" {
			e := v.FieldByName(field)
			_, bind := v.Addr().Interface().(*BindStmt)
			keep := bind && holdsLambda(e.Interface()) // see formatter.boundBody
			for {
				b, ok := e.Interface().(*Block)
				if !ok || len(b.Stmts) > 0 || keep {
					break
				}
				e.Set(reflect.ValueOf(b.Result))
			}
		}
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() && v.Type().Field(i).Type != spanType {
				withoutBraces(v.Field(i))
			}
		}
	}
}

// holdsLambda reports whether x is a block that is only a lambda, possibly
// in more braces.
func holdsLambda(x any) bool {
	b, ok := x.(*Block)
	if !ok || len(b.Stmts) > 0 {
		return false
	}
	_, ok = b.Result.(*Lambda)
	return ok || holdsLambda(b.Result)
}

// commentPlaces lists the comments of m with the brackets that each stands in.
// Brackets are counted as they come in the tree, and
// only those with a comment inside, since the braces of others may go. A step
// "with" has no brackets of its own.
func commentPlaces(m *Module) []string {
	type place struct{ start, end, id int }
	var places []place
	withs := map[*Block]bool{}
	add := func(kind string, start, end int) {
		for _, c := range m.Comments {
			if at := c.Range.Start.Offset; start <= at && at < end {
				places = append(places, place{start, end, len(places) + 1})
				return
			}
		}
	}
	var walk func(v reflect.Value)
	walk = func(v reflect.Value) {
		switch v.Kind() {
		case reflect.Pointer, reflect.Interface:
			if !v.IsNil() {
				walk(v.Elem())
			}
		case reflect.Slice:
			for i := 0; i < v.Len(); i++ {
				walk(v.Index(i))
			}
		case reflect.Struct:
			switch x := v.Addr().Interface().(type) {
			case *Block:
				if c, l := WithStep(x.Result); c != nil {
					if rest, ok := l.Body.(*Block); ok {
						withs[rest] = true
					}
				}
				if !withs[x] {
					add("block", x.Range.Start.Offset, x.Range.End.Offset)
				}
			case *Match:
				add("arms", x.Scrutinee.Span().End.Offset, x.Range.End.Offset)
			case *Call:
				if !withCall(x) {
					add("arguments", x.Fn.Span().End.Offset, x.Range.End.Offset)
				}
			case *Array:
				add("array", x.Range.Start.Offset, x.Range.End.Offset)
			case *Tuple:
				add("tuple", x.Range.Start.Offset, x.Range.End.Offset)
			case *RecordLit:
				add("record", x.Range.Start.Offset, x.Range.End.Offset)
			case *EffectDecl:
				add("operations", x.Name.Range.End.Offset, x.Range.End.Offset)
			case *ClassDecl:
				add("methods", x.Name.Range.End.Offset, x.Range.End.Offset)
			case *InstanceDecl:
				add("instance", x.Range.Start.Offset, x.Range.End.Offset)
			}
			for i := 0; i < v.NumField(); i++ {
				if v.Type().Field(i).IsExported() && v.Type().Field(i).Type != spanType && v.Type().Field(i).Name != "Comments" {
					walk(v.Field(i))
				}
			}
		}
	}
	walk(reflect.ValueOf(m))
	var out []string
	for _, c := range m.Comments {
		in, size := 0, 1<<62
		for _, p := range places {
			if at := c.Range.Start.Offset; p.start <= at && at < p.end && p.end-p.start < size {
				in, size = p.id, p.end-p.start
			}
		}
		out = append(out, fmt.Sprintf("%5d %s", in, c.Text))
	}
	slices.Sort(out)
	return out
}

// withCall reports whether c is the call of a step "with", whose range has the
// rest of the block in it.
func withCall(c *Call) bool {
	got, _ := WithStep(c)
	return got != nil
}

// checkFormat asserts the formatter's contract on a diagnostic-free
// module: the output parses without diagnostics, to the same tree up to
// redundant braces (Dump without spans, comments included). It changes m by
// removing those braces. The comments are the same, each in the brackets where it
// was. Formatting the output again changes nothing. It returns the output.
func checkFormat(t *testing.T, name string, m *Module) string {
	t.Helper()
	out := formatString(t, m)
	m2, ds := Parse(name, []byte(out))
	if len(ds) > 0 {
		t.Errorf("%s: formatted output does not parse:\n%s\n%s", name, formatDiags(ds), out)
		return out
	}
	places, after := commentPlaces(m), commentPlaces(m2)
	withoutBraces(reflect.ValueOf(m))
	again := formatString(t, m2)
	withoutBraces(reflect.ValueOf(m2))
	m.Comments, m2.Comments = nil, nil // compared by their places
	if a, b := dumpString(t, m, false), dumpString(t, m2, false); a != b {
		t.Errorf("%s: formatting changed the tree\n%s\nformatted:\n%s", name, firstDiff(a, b), out)
	}
	if a, b := strings.Join(places, "\n"), strings.Join(after, "\n"); a != b {
		t.Errorf("%s: formatting changed the comments, or the brackets that they stand in\n%s", name, firstDiff(a, b))
	}
	if again != out {
		t.Errorf("%s: formatting is not idempotent\n%s", name, firstDiff(out, again))
	}
	return out
}

// notCanonical lists golden inputs written deliberately in non-canonical
// layout (to exercise the newline rules); they are checked for tree
// preservation and idempotence but are not fixed points.
var notCanonical = map[string]bool{"newlines.kelp": true}

// TestFormatGolden: every diagnostic-free golden input is formatted
// faithfully, and the canonical ones are fixed points of the formatter.
func TestFormatGolden(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join("testdata", "parse", "*.kelp"))
	for _, f := range files {
		name := filepath.Base(f)
		if strings.HasPrefix(name, "err_") {
			continue
		}
		src, _ := os.ReadFile(f)
		m, ds := Parse(name, src)
		if len(ds) > 0 {
			continue // reported by TestGolden
		}
		out := checkFormat(t, name, m)
		if !notCanonical[name] && out != string(src) {
			t.Errorf("%s is not in canonical form\n%s", name, firstDiff(string(src), out))
		}
	}
}

// TestFormatStd: the standard library formats faithfully and idempotently.
func TestFormatStd(t *testing.T) {
	for _, f := range stdFiles(t) {
		src, _ := os.ReadFile(f)
		m, ds := Parse(filepath.Base(f), src)
		if len(ds) > 0 {
			t.Fatalf("%s: %v", f, ds)
		}
		checkFormat(t, filepath.Base(f), m)
	}
}

// TestFormatCases checks specific layout decisions.
func TestFormatCases(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"blank lines collapse", "Int a = 1\n\n\n\nInt b = 2\n", "Int a = 1\n\nInt b = 2\n"},
		{"no blank line kept", "Int a = 1\nInt b = 2\n", "Int a = 1\nInt b = 2\n"},
		{"spacing normalised", "main [ Go,Async ] ( ){\n()}\n", "main[Go, Async]() {\n  ()\n}\n"},
		{"function body always broken", "Int f() { 1 }\n", "Int f() {\n  1\n}\n"},
		{"instance method body inline when short", "instance Show<Int> { show(x) {\n intShow(x)\n} }\n",
			"instance Show<Int> {\n  show(x) { intShow(x) }\n}\n"},
		{"fields on one line when they fit", "type T(\n  Int a,\n  Int b\n)\n", "type T(Int a, Int b)\n"},
		{"variants on one line when they fit", "type O<a> =\n  | Some(a)\n  | None\n", "type O<a> = Some(a) | None\n"},
		{"the Shape sample of SPEC.md section 4",
			"type Shape = Circle(Float radius) | Rect(Float width, Float height) | Polygon(Array<(Float x, Float y)> corners, Bool closed)\n",
			"type Shape =\n  | Circle(Float radius)\n  | Rect(Float width, Float height)\n  | Polygon(Array<(Float x, Float y)> corners, Bool closed)\n"},
		{"leading | dropped on one line", "type O = | A | B\n", "type O = A | B\n"},
		{"trailing commas removed", "type T(Int a,)\nInt x = f([a,], (b, c,),)\n", "type T(Int a)\nInt x = f([a], (b, c))\n"},
		{"empty bodies", "effect Go {  }\n", "effect Go {}\n"},
		{"match always broken", "Int f(Int x) {\n  match x { 0 -> 1, else -> 2 }\n}\n",
			"Int f(Int x) {\n  match x {\n    0 -> 1,\n    else -> 2\n  }\n}\n"},
		{"short if inline", "Int f(Bool c) {\n  if c {\n 1\n } else {\n 2\n }\n}\n",
			"Int f(Bool c) {\n  if c { 1 } else { 2 }\n}\n"},
		{"record literal spacing", "Int r = ( a=1,b = 2 )\n", "Int r = (a = 1, b = 2)\n"},
		{"continuation lines joined", "Int x = a +\n  b\n", "Int x = a + b\n"},
		{"strings re-escaped", "String s = \"\\u{41}\\u{9}\\'\\$x\\${\"\n", "String s = \"A\\t'$x\\${\"\n"},
		{"unseen characters stay escapes", "String s = \"\\u{a0}\\u{202e}é\\u{200b}👩\\u{200d}🚀\\u{200d}\"\nChar c = '\\u{2028}'\n",
			"String s = \"\\u{a0}\\u{202e}é\\u{200b}👩\u200d🚀\\u{200d}\"\nChar c = '\\u{2028}'\n"},
		{"characters re-escaped", "Char c = '\\\"'\nChar d = '\\u{27}'\n", "Char c = '\"'\nChar d = '\\''\n"},
		{"multi-line string re-indented", "f() {\n      x = \"\"\"\n            a\n              b\n\n            \"\"\"\n      x\n}\n",
			"f() {\n  x = \"\"\"\n    a\n      b\n\n    \"\"\"\n  x\n}\n"},
		{"multi-line string with CRLF and a short blank line", "String x = \"\"\"\r\n    a\r\n\r\n    b\r\n    \"\"\"\r\n",
			"String x = \"\"\"\n  a\n\n  b\n  \"\"\"\n"},
		{"trailing comment kept on its line", "Int a = 1 // one\nInt b = 2\n", "Int a = 1 // one\nInt b = 2\n"},
		{"comment inside expression moves to next slot", "Int f() {\n  x = a + // why\n    b\n  x\n}\n",
			"Int f() {\n  x = a + b\n  // why\n  x\n}\n"},
		{"comments only", "// a\n\n// b\n", "// a\n\n// b\n"},
		{"empty file", "", ""},
		{"long parameter list breaks one per line",
			"Int f(Int aaaaaaaaaaaaaaaaaaaa, Int bbbbbbbbbbbbbbbbbbbbbbbbb, Int cccccccccccccccccccccccc, Int ddddddddddd) {\n  1\n}\n",
			"Int f(\n  Int aaaaaaaaaaaaaaaaaaaa,\n  Int bbbbbbbbbbbbbbbbbbbbbbbbb,\n  Int cccccccccccccccccccccccc,\n  Int ddddddddddd\n) {\n  1\n}\n"},
		{"parameters break before the result and the requirements",
			"(Int aaaaaaaaaaaaaaaa, Int bbbbbbbbbbbbbbb) f[Aaaaaaaaaaaaaa, Bbbbbbbbbbbbbbbb](Int cccccccc, Int ddddddddddd)\n",
			"(Int aaaaaaaaaaaaaaaa, Int bbbbbbbbbbbbbbb) f[Aaaaaaaaaaaaaa, Bbbbbbbbbbbbbbbb](\n  Int cccccccc,\n  Int ddddddddddd\n)\n"},
		{"requirements break when there are no parameters",
			"f[Aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa, Bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb, Ccccccccccccccccccc]()\n",
			"f[\n  Aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa,\n  Bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb,\n  Ccccccccccccccccccc\n]()\n"},
		{"a line never ends in >",
			"Bool x = aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa(b) > bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb(c)\n",
			"Bool x = aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa(\n  b\n) > bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb(c)\n"},
		{"interpolation is not broken",
			"String x = \"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa ${f(aaaaaaaaaaaa, bbbbbbbbbbbbbb)}\"\n",
			"String x = \"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa ${f(aaaaaaaaaaaa, bbbbbbbbbbbbbb)}\"\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, ds := Parse("c.kelp", []byte(c.in))
			if len(ds) > 0 {
				t.Fatalf("input has diagnostics:\n%s", formatDiags(ds))
			}
			out := checkFormat(t, "c.kelp", m)
			if out != c.want {
				t.Errorf("got:\n%s\nwant:\n%s", out, c.want)
			}
		})
	}
}

// longLines returns the lines of s longer than the formatting width.
func longLines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if len(l) > formatWidth {
			out = append(out, l)
		}
	}
	return out
}

// TestFormatLayout checks the layout rules of doc/decisions-syntax.md on
// what a person would write: the file is in canonical form.
func TestFormatLayout(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("testdata", "format", "layout.kelp"))
	if err != nil {
		t.Fatal(err)
	}
	m, ds := Parse("layout.kelp", src)
	if len(ds) > 0 {
		t.Fatal(formatDiags(ds))
	}
	if out := checkFormat(t, "layout.kelp", m); out != string(src) {
		t.Errorf("layout.kelp is not in canonical form\n%s\ngot:\n%s", firstDiff(string(src), out), out)
	}
}

// TestFormatBraces: braces around a single expression go after "->" and "=",
// and stay where they hold a comment or steps, or mean something.
func TestFormatBraces(t *testing.T) {
	for in, want := range map[string]string{
		"f = (x) -> { x }":             "f = (x) -> x",
		"f = (x) -> { { { x } } }":     "f = (x) -> x",
		"f = { x }":                    "f = x",
		"f = (x) -> { () }":            "f = (x) -> ()",
		"f = U(a = { x })":             "f = U(a = x)",
		"f = (a = { x })":              "f = (a = x)",
		"f = match x { A -> { 1 } }":   "f = match x {\n    A -> 1\n  }",
		"f = match x { else -> {1} }":  "f = match x {\n    else -> 1\n  }",
		"f = match x { E.o() -> {1} }": "f = match x {\n    E.o() -> 1\n  }",
		"f = U({ x })":                 "f = U({ x })",        // not U(x), which is short for U(x = x)
		"f = { (x) -> f(x) }":          "f = { (x) -> f(x) }", // the f inside is an outer one
		"f = { x }.a":                  "f = { x }.a",
		"f = (x) -> { x } |> g":        "f = (x) -> { x } |> g",
		"f = (x) -> {\n// why\nx }":    "f = (x) -> {\n    // why\n    x\n  }",
		"f = (x) -> { y = x\ny }":      "f = (x) -> {\n    y = x\n    y\n  }",
	} {
		m, ds := Parse("b.kelp", []byte("g() {\n  "+in+"\n  f\n}\n"))
		if len(ds) > 0 {
			t.Errorf("%s: %s", in, formatDiags(ds))
			continue
		}
		if out, want := checkFormat(t, "b.kelp", m), "g() {\n  "+want+"\n  f\n}\n"; out != want {
			t.Errorf("%s:\ngot:\n%s\nwant:\n%s", in, out, want)
		}
	}
}

// TestFormatDiscard: a block that ends with "_ = e" has no "()" after it, and
// no comment moves for that.
func TestFormatDiscard(t *testing.T) {
	for in, want := range map[string]string{
		"_ = x\n()":                          "_ = x",
		"y = x\n_ = y\n\n()":                 "y = x\n  _ = y",
		"_ = x // why\n()":                   "_ = x // why",
		"// why\n_ = x\n()":                  "// why\n  _ = x",
		"_ = x\n// why\n()":                  "_ = x\n  // why\n  ()",
		"_ = x\n() // why":                   "_ = x\n  () // why",
		"_ = x\n()\n// why":                  "_ = x\n  ()\n  // why",
		"_ = x\n// why":                      "_ = x\n  // why",
		"_ = {\nx // why\n}\n()":             "_ = {\n    x // why\n  }",
		"A _ = x\n()":                        "A _ = x\n  ()", // it states a type
		"_ = x\n(())":                        "_ = x\n  (())",
		"_ = x\ny":                           "_ = x\n  y",
		"()":                                 "()",
		"f((y) -> { _ = g(y)\n() })":         "f((y) -> { _ = g(y) })",
		"f((y) -> {\n_ = g(y)\n})":           "f((y) -> { _ = g(y) })",
		"f((y) -> {\n_ = g(y) // why\n() })": "f((y) -> {\n    _ = g(y) // why\n  })",
		"if x { _ = f()\n() }":               "if x { _ = f() }",
		"if x { _ = f()\n() } else { () }":   "if x { _ = f() } else { () }",
		"match x { A -> { _ = f()\n() } }":   "match x {\n    A -> { _ = f() }\n  }",
	} {
		m, ds := Parse("d.kelp", []byte("g() {\n"+in+"\n}\n"))
		if len(ds) > 0 {
			t.Errorf("%q: %s", in, formatDiags(ds))
			continue
		}
		if out, want := checkFormat(t, "d.kelp", m), "g() {\n  "+want+"\n}\n"; out != want {
			t.Errorf("%q:\ngot:\n%s\nwant:\n%s", in, out, want)
		}
	}
}

// TestFormatWith: a step "with" stays one, the steps below it stay beside it, and a
// block that has one keeps its braces.
func TestFormatWith(t *testing.T) {
	for in, want := range map[string]string{
		"with  f( x )\n\n\ny":                                         "with f(x)\n\n  y",
		"with a=f()\nwith (b,c) =g(a)\nh(b)":                          "with a = f()\n  with (b, c) = g(a)\n  h(b)",
		"with Int a = f()\n_ = a\n()":                                 "with Int a = f()\n  _ = a",
		"// one\nwith f() // two\n// three\nx// four":                 "// one\n  with f() // two\n  // three\n  x // four",
		"g((x) -> { with f(x)\ny })":                                  "g((x) -> {\n    with f(x)\n    y\n  })",
		"y = (x) -> { with f(x)\ny }\ny":                              "y = (x) -> {\n    with f(x)\n    y\n  }\n  y",
		"match x { A -> { with f(x)\ny } }":                           "match x {\n    A -> {\n      with f(x)\n      y\n    }\n  }",
		"if x { with f(x)\ny } else { y }":                            "if x {\n    with f(x)\n    y\n  } else {\n    y\n  }",
		"with f((x) -> { x })\ny":                                     "with f((x) -> x)\n  y",
		"with a = f(" + strings.Repeat("argument, ", 10) + "last)\ny": "with a = f(\n" + strings.Repeat("    argument,\n", 10) + "    last\n  )\n  y",
		"with(x)\nwith (x)\nwith + 1":                                 "with(x)\n  with(x)\n  with + 1", // a function of that name
	} {
		m, ds := Parse("w.kelp", []byte("g() {\n"+in+"\n}\n"))
		if len(ds) > 0 {
			t.Errorf("%q: %s", in, formatDiags(ds))
			continue
		}
		if out, want := checkFormat(t, "w.kelp", m), "g() {\n  "+want+"\n}\n"; out != want {
			t.Errorf("%q:\ngot:\n%s\nwant:\n%s", in, out, want)
		}
	}
}

// TestFormatCommentStays: a comment stays in the block, the arm or the list where
// it stands, whatever comes before and after that.
func TestFormatCommentStays(t *testing.T) {
	for in, want := range map[string]string{
		"f((n) -> {\n// why\nm = n\nm\n})\n|> g()":               "f((n) -> {\n    // why\n    m = n\n    m\n  })\n    |> g()",
		"f((n) -> {\nm = n\nm\n// why\n}) |> g((k) -> k)":        "f((n) -> {\n    m = n\n    m\n    // why\n  })\n    |> g((k) -> k)",
		"a\n|> f((n) -> {\n// one\nn\n})\n|> g({\n// two\nb\n})": "a\n    |> f((n) -> {\n      // one\n      n\n    })\n    |> g({\n      // two\n      b\n    })",
		"a // why\n|> f((n) -> {\n// in\nn\n})":                  "// why\n  a\n    |> f((n) -> {\n      // in\n      n\n    })",
		"a\n// why\n|> f()":                                      "a |> f()\n  // why",
		"{\n// one\na\n} + {\n// two\nb\n}":                      "{\n    // one\n    a\n  } +\n    {\n      // two\n      b\n    }",
		"{\n// one\na\n} ++ b":                                   "{\n    // one\n    a\n  } ++\n    b",
		"f((n) -> // why\nn)":                                    "f(\n    (n) -> n\n    // why\n  )",
		"f((n) -> // why\n{\n// in\nn\n})":                       "f(\n    // why\n    (n) -> {\n      // in\n      n\n    }\n  )",
		"f(\n// one\na, b // two\n) |> g()":                      "f(\n    // one\n    a,\n    b // two\n  )\n    |> g()",
		"f({\na\n// one\n}, b)\n// two":                          "f(\n    {\n      a\n      // one\n    },\n    b\n  )\n  // two",
		"match f({\n// one\na\n}) {\n// two\nB -> {\n// three\nc\n// four\n}\n// five\n}": "match f({\n    // one\n    a\n  }) {\n    // two\n    B -> {\n      // three\n      c\n      // four\n    }\n    // five\n  }",
		"with x = f((n) -> {\n// one\nn\n})\n// two\ng(x) |> h()":                         "with x = f((n) -> {\n    // one\n    n\n  })\n  // two\n  g(x) |> h()",
		"with f() // one\n// two\na |> g({\nb\n// three\n})":                              "with f() // one\n  // two\n  a\n    |> g({\n      b\n      // three\n    })",
	} {
		m, ds := Parse("s.kelp", []byte("g() {\n"+in+"\n}\n"))
		if len(ds) > 0 {
			t.Errorf("%q: %s", in, formatDiags(ds))
			continue
		}
		if out, want := checkFormat(t, "s.kelp", m), "g() {\n  "+want+"\n}\n"; out != want {
			t.Errorf("%q:\ngot:\n%s\nwant:\n%s", in, out, want)
		}
	}
}

// TestFormatWidth: every construct that may be printed on one line is
// printed so only when the line fits in formatWidth (100) columns, and is
// broken otherwise. Each case has an input whose one-line form is exactly
// at the limit and one a column over it.
func TestFormatWidth(t *testing.T) {
	// pad returns an identifier of n characters.
	pad := func(n int) string { return "x" + strings.Repeat("y", n-1) }
	cases := []struct {
		name  string
		build func(n int) string // a module whose longest flat line is 100 columns for some n
		n     int                // n that makes the flat line exactly 100 columns
	}{
		{"instance method body", func(n int) string {
			return "instance Show<Box> {\n  show(value) { " + pad(n) + " }\n}\n"
		}, 100 - len("  show(value) {  }")},
		{"if branches", func(n int) string {
			return "Int f(Bool c) {\n  if c { " + pad(n) + " } else { 2 }\n}\n"
		}, 100 - len("  if c {  } else { 2 }")},
		{"lambda body", func(n int) string {
			return "f() {\n  g = (x) -> " + pad(n) + "\n  ()\n}\n"
		}, 100 - len("  g = (x) -> ")},
		{"match arm body", func(n int) string {
			return "Int f(Int v) {\n  match v {\n    0 -> " + pad(n) + ",\n    else -> 1\n  }\n}\n"
		}, 100 - len("    0 -> ,")},
		{"arguments", func(n int) string {
			return "f() {\n  g(a, " + pad(n) + ")\n}\n"
		}, 100 - len("  g(a, )")},
		{"record literal", func(n int) string {
			return "f() {\n  r = (a = 1, b = " + pad(n) + ")\n  ()\n}\n"
		}, 100 - len("  r = (a = 1, b = )")},
		{"parameters", func(n int) string {
			return "Int f(Int a, Int " + pad(n) + ")\n"
		}, 100 - len("Int f(Int a, Int )")},
		{"pipe", func(n int) string {
			return "f() {\n  x |> g |> " + pad(n) + "\n}\n"
		}, 100 - len("  x |> g |> ")},
		{"binary chain", func(n int) string {
			return "f() {\n  a && b && " + pad(n) + "\n}\n"
		}, 100 - len("  a && b && ")},
		{"requirements", func(n int) string {
			return "f[Go, " + pad(n) + "]()\n"
		}, 100 - len("f[Go, ]()")},
		{"type fields", func(n int) string {
			return "type T(Int a, Int " + pad(n) + ")\n"
		}, 100 - len("type T(Int a, Int )")},
		{"variants", func(n int) string {
			return "type T = A | B(Int " + pad(n) + ")\n"
		}, 100 - len("type T = A | B(Int )")},
		{"nested function type", func(n int) string {
			return "f(Int fn(Int) a, Int " + pad(n) + ")\n"
		}, 100 - len("f(Int fn(Int) a, Int )")},
		{"alternatives", func(n int) string {
			return "f(Int v) {\n  match v {\n    A | B | C(" + pad(n) + ") -> 1\n  }\n}\n"
		}, 100 - len("    A | B | C() -> 1")},
		{"hugged lambda argument", func(n int) string {
			return "f() {\n  g(" + pad(n) + ", (x) -> {\n    y = x\n    y\n  })\n}\n"
		}, 100 - len("  g(, (x) -> {")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for _, n := range []int{c.n, c.n + 1} {
				src := c.build(n)
				m, ds := Parse("w.kelp", []byte(src))
				if len(ds) > 0 {
					t.Fatalf("n=%d: input has diagnostics:\n%s\n%s", n, formatDiags(ds), src)
				}
				out := checkFormat(t, "w.kelp", m)
				if long := longLines(out); len(long) > 0 {
					t.Errorf("n=%d: lines over %d columns:\n%s", n, formatWidth, strings.Join(long, "\n"))
				}
				flat := strings.Count(out, "\n") == strings.Count(src, "\n")
				if n == c.n && !flat {
					t.Errorf("n=%d: a line of exactly %d columns was broken:\n%s", n, formatWidth, out)
				}
				if n == c.n+1 && flat {
					t.Errorf("n=%d: a line over %d columns was not broken:\n%s", n, formatWidth, out)
				}
			}
		})
	}
}

// TestFormatNoLongLines: formatted test inputs, std and the benchmark
// source have no line over the width (none of them has an unbreakable
// token that long).
func TestFormatNoLongLines(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join("testdata", "parse", "*.kelp"))
	files = append(files, stdFiles(t)...)
	for _, f := range files {
		src, _ := os.ReadFile(f)
		m, ds := Parse("x.kelp", src)
		if len(ds) > 0 {
			continue
		}
		if long := longLines(formatString(t, m)); len(long) > 0 {
			t.Errorf("%s: %s", f, strings.Join(long, "\n"))
		}
	}
	m, _ := Parse("b.kelp", syntheticSource(300))
	if long := longLines(formatString(t, m)); len(long) > 0 {
		t.Errorf("synthetic: %s", strings.Join(long, "\n"))
	}
}

// TestFormatReproInstanceMethod: the end-to-end report; 95 columns fit the
// 100-column width, so the body stays on one line, and a longer one breaks.
func TestFormatReproInstanceMethod(t *testing.T) {
	src := "type Box(Int)\n\ninstance Show<Box> {\n  show(value) {\n    \"a fairly long string literal\" ++ \"another fairly long string literal\" ++ \"x\"\n  }\n}\n"
	m, _ := Parse("r.kelp", []byte(src))
	out := checkFormat(t, "r.kelp", m)
	if !strings.Contains(out, "  show(value) { \"a fairly") {
		t.Errorf("95-column body was broken:\n%s", out)
	}
	src = strings.Replace(src, `++ "x"`, `++ "xxxxxxx"`, 1)
	m, _ = Parse("r.kelp", []byte(src))
	out = checkFormat(t, "r.kelp", m)
	if long := longLines(out); len(long) > 0 {
		t.Errorf("101-column body not broken:\n%s", out)
	}
}
