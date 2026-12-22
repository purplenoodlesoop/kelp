package syntax

import (
	"strings"
	"testing"
)

// kinds renders the token stream compactly: punctuation and keywords by
// spelling, names and literals by text, Newline as "NL"; EOF is dropped.
func kinds(toks []Token) string {
	var parts []string
	for _, t := range toks {
		switch t.Kind {
		case EOF:
		case Newline:
			parts = append(parts, "NL")
		case LowerIdent, UpperIdent, Int, Float, Char, String, StrHead, StrMid, StrTail:
			parts = append(parts, t.Text)
		default:
			parts = append(parts, t.Kind.String())
		}
	}
	return strings.Join(parts, " ")
}

func TestLexTokens(t *testing.T) {
	cases := []struct{ src, want string }{
		{"", ""},
		{"x", "x"},
		{"foo _bar _ Baz9 X_y _Row __x", "foo _bar _ Baz9 X_y _Row __x"},
		{"import as export opaque type effect class instance fn match if else abort",
			"import as export opaque type effect class instance fn match if else abort"},
		{"go js let handle data where test assert deriving True False", "go js let handle data where test assert deriving True False"},
		{"42 1.5 0 0.5 1.x", "42 1.5 0 0.5 1 . x"},
		{"1_000 0xFF 0b1010 0o17 1e9 1.5e-9 1e-9", "1_000 0xFF 0b1010 0o17 1e9 1.5e-9 1e-9"},
		{"1e9-9 0xF-1", "1e9 - 9 0xF - 1"},
		{`'a' '\'' '"' '\u{41}'`, `'a' '\'' '"' '\u{41}'`},
		{`"a ${x} b ${ {y} }" z`, `"a ${ x } b ${ { y } }" z`},
		{`"${"${a}"}"`, `"${ "${ a }" }"`},
		{`"${'}'}${"}"}"`, `"${ '}' }${ "}" }"`},
		{`"\${a}"`, `"\${a}"`},
		{"\"\"\"\na \"b\" ${c}\n\"\"\"\nd", "\"\"\"\na \"b\" ${ c }\n\"\"\" NL d"},
		{`"a" "b\"c" "\u{41}"`, `"a" "b\"c" "\u{41}"`},
		{"( ) [ ] { } , . ... = -> ! | |> || && == != < <= > >= ++ + - * / %",
			"( ) [ ] { } , . ... = -> ! | |> || && == != < <= > >= ++ + - * / %"},
		{"a>>b", "a > > b"},
		{"x!=y !x", "x != y ! x"},
		{"a.b", "a . b"},
		{"x // comment\ny", "x NL y"},
		{"// only a comment", ""},
	}
	for _, c := range cases {
		toks, ds := Lex("t.kelp", []byte(c.src))
		if len(ds) != 0 {
			t.Errorf("%q: unexpected diagnostics %v", c.src, ds)
		}
		if got := kinds(toks); got != c.want {
			t.Errorf("%q:\ngot  %s\nwant %s", c.src, got, c.want)
		}
		if toks[len(toks)-1].Kind != EOF {
			t.Errorf("%q: missing EOF", c.src)
		}
	}
}

// TestLexNewlines covers every rule of SPEC.md "Newlines" that the lexer
// resolves.
func TestLexNewlines(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"newline ends a step", "a\nb", "a NL b"},
		{"blank lines collapse", "a\n\n\n  \nb", "a NL b"},
		{"leading newlines dropped", "\n\na", "a"},
		{"trailing newline kept", "a\n", "a NL"},
		{"comment lines collapse", "a\n// c\n\nb", "a NL b"},
		{"inside parens", "f(\na,\nb\n)", "f ( a , b )"},
		{"inside brackets", "[\n1\n,2\n]", "[ 1 , 2 ]"},
		{"inside braces kept", "{\na\nb\n}", "{ a NL b NL }"},
		{"braces inside parens", "f({\na\nb\n})", "f ( { a NL b NL } )"},
		{"parens inside braces", "{ f(\na\n)\nb }", "{ f ( a ) NL b }"},
		{"ends with plus", "a +\nb", "a + b"},
		{"ends with every binary operator", "a |>\nb ||\nc &&\nd ==\ne !=\nf <\ng <=\nh >=\ni ++\nj -\nk *\nl /\nm %\nn",
			"a |> b || c && d == e != f < g <= h >= i ++ j - k * l / m % n"},
		{"ends with comma", "a,\nb", "a , b"},
		{"ends with assign", "x =\n1", "x = 1"},
		{"ends with arrow", "a ->\nb", "a -> b"},
		{"ends with bang keeps newline", "a !\nb", "a ! NL b"},
		{"ends with opening brace", "{\na }", "{ a }"},
		{"ends with opening paren", "f(\na)", "f ( a )"},
		{"ends with gt keeps newline", "x Option<Int>\ny", "x Option < Int > NL y"},
		{"next line starts with dot", "a\n.b", "a . b"},
		{"next line starts with pipe", "a\n|> f", "a |> f"},
		{"next line starts with bar", "a\n| b", "a | b"},
		{"next line starts with or", "a\n|| b", "a NL || b"},
		{"inside an interpolation", "\"${a\n}${\nb\n+ c}\"\nd", "\"${ a }${ b + c }\" NL d"},
		{"block inside an interpolation", "\"${{a\nb\n}}\"", "\"${ { a NL b NL } }\""},
		{"next line starts with ellipsis", "{a\n...b}", "{ a ... b }"},
		{"next line starts with paren", "f\n(x)", "f NL ( x )"},
		{"next line starts with bracket", "f\n[x]", "f NL [ x ]"},
		{"next line starts with minus", "a\n-b", "a NL - b"},
		{"operator line then paren line continues", "x =\n(a, b)", "x = ( a , b )"},
		{"comment after operator", "a + // more\nb", "a + b"},
		{"closing brace then newline", "{ a }\nb", "{ a } NL b"},
		{"unbalanced closer", ")\na", ") NL a"},
		{"crlf", "a\r\nb\r\n", "a NL b NL"},
	}
	for _, c := range cases {
		toks, _ := Lex("t.kelp", []byte(c.src))
		if got := kinds(toks); got != c.want {
			t.Errorf("%s: %q\ngot  %s\nwant %s", c.name, c.src, got, c.want)
		}
	}
}

func TestLexSpans(t *testing.T) {
	src := "ab = \"é\"\n  cd"
	toks, _ := Lex("dir/t.kelp", []byte(src))
	want := []string{"1:1-1:3", "1:4-1:5", "1:6-1:10", "1:10-2:1", "2:3-2:5", "2:5-2:5"}
	if len(toks) != len(want) {
		t.Fatalf("got %d tokens: %s", len(toks), kinds(toks))
	}
	for i, tk := range toks {
		if got := fmtSpan(tk.Span); got != want[i] || tk.Span.File != "dir/t.kelp" {
			t.Errorf("token %d (%s): span %s %s, want %s", i, tk.Kind, tk.Span.File, got, want[i])
		}
	}
	if toks[2].Span.Start.Offset != 5 || toks[2].Span.End.Offset != 9 {
		t.Errorf("string offsets %+v", toks[2].Span)
	}
}

func TestLexErrors(t *testing.T) {
	cases := []struct{ src, want string }{
		{"a # b", "E0123 1:3-1:4"},
		{"a ; b", "E0110 1:3-1:4"},
		{"a : b", "E0115 1:3-1:4"},
		{"a => b", "E0123 1:3-1:5"},
		{"\"abc", "E0102 1:1-1:5"},
		{"\"a\\x\"", "E0103 1:3-1:5"},
		{"12abc", "E0104 1:1-1:6"},
		{"\xff", "E0101 1:1-1:2"},
		{"1_", "E0104 1:1-1:3"},
		{"1__0", "E0104 1:1-1:5"},
		{"0X1F", "E0104 1:1-1:5"},
		{"0x", "E0104 1:1-1:3"},
		{"0b12", "E0104 1:1-1:5"},
		{"007", "E0104 1:1-1:4"},
		{"1E9", "E0104 1:1-1:4"},
		{"_1", "E0124 1:1-1:3"},
		{"'ab'", "E0136 1:1-1:5"},
		{"''", "E0136 1:1-1:3"},
		{"'\\q'", "E0103 1:2-1:4"},
		{"it's", "E0101 1:3-1:4"},
		{"\"a\\", "E0103 1:3-1:4\nE0102 1:1-1:4"},
		{"\"${a\"", "E0142 1:2-1:4"},
		{"\"\"\"\n\\q\n\"\"\"", "E0103 2:1-2:3"},
		{"\"a\\", "E0103 1:3-1:4\nE0102 1:1-1:4"},
	}
	for _, c := range cases {
		_, ds := Lex("t.kelp", []byte(c.src))
		if got := strings.Join(diagKeys(ds), "\n"); got != c.want {
			t.Errorf("%q:\ngot  %s\nwant %s", c.src, got, c.want)
		}
	}
}

func TestDecodeString(t *testing.T) {
	cases := map[string]string{
		`"plain"`:           "plain",
		`"a\nb\tc"`:         "a\nb\tc",
		`"q\"b\\"`:          "q\"b\\",
		`"\u{1F600}\u{41}"`: "\U0001F600A",
		`"unterminated`:     "unterminated",
		`"\r\0\'\$"`:        "\r\x00'$",
		`"é"`:               "é",
	}
	for in, want := range cases {
		if got := decodeString(in); got != want {
			t.Errorf("%s: got %q want %q", in, got, want)
		}
	}
	for _, s := range []string{"a\"b\\c\n\t\x01é", "", "${a} $ $${", "\x00\r'"} {
		if got := decodeString(quoteString(s)); got != s {
			t.Errorf("quote round trip %q -> %q", s, got)
		}
	}
}
