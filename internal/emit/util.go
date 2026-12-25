package emit

import (
	"strconv"
	"strings"
)

// gexpr is a compiled Go expression.
type gexpr struct {
	code string
	// pure is set when evaluating the expression has no effect, so it may
	// be evaluated after code emitted later without changing the program.
	pure bool
}

func pure(code string) gexpr   { return gexpr{code: code, pure: true} }
func impure(code string) gexpr { return gexpr{code: code} }

func codes(gs []gexpr) []string {
	out := make([]string, len(gs))
	for i, g := range gs {
		out[i] = g.code
	}
	return out
}

func allPure(gs []gexpr) bool {
	for _, g := range gs {
		if !g.pure {
			return false
		}
	}
	return true
}

// lazy is a declaration that is written only if something uses it, which is
// known once the code after it is compiled.
type lazy struct {
	name string
	text string
	used bool
	// decide, when set, gives the text at the first use: what the
	// declaration itself needs is then used too.
	decide func() string
	// without is written instead when nothing uses the declaration.
	without string
}

func (l *lazy) use() {
	if l.used {
		return
	}
	l.used = true
	if l.decide != nil {
		l.text = l.decide()
	}
}

// block is a list of Go statements; a statement may span several lines.
type block struct {
	stmts []stmt
}

type stmt struct {
	text string
	lazy *lazy
}

func (b *block) add(s ...string) {
	for _, x := range s {
		b.stmts = append(b.stmts, stmt{text: x})
	}
}

func (b *block) lazy(l *lazy) { b.stmts = append(b.stmts, stmt{lazy: l}) }

// String renders the statements; every lazy one must be decided by then.
func (b *block) String() string {
	var out []string
	for _, s := range b.stmts {
		switch {
		case s.lazy == nil:
			out = append(out, s.text)
		case s.lazy.used:
			out = append(out, s.lazy.text)
		case s.lazy.without != "":
			out = append(out, s.lazy.without)
		}
	}
	return strings.Join(out, "\n")
}

// isIdent reports whether code is an identifier or a qualified identifier
// (a local, a temporary, a package-level variable).
func isIdent(code string) bool {
	if code == "" {
		return false
	}
	for i := 0; i < len(code); i++ {
		c := code[i]
		switch {
		case c == 0: // a package marker (see marker)
			j := strings.IndexByte(code[i+1:], 0)
			if j < 0 {
				return false
			}
			i += j + 1
		case c == '_' || c == '.' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z':
		case c >= '0' && c <= '9' && i > 0:
		default:
			return false
		}
	}
	return true
}

// isPrimary reports whether code is a Go primary expression, to which a
// selector, index, call or type assertion can be appended without
// parentheses.
func isPrimary(code string) bool {
	if code == "" {
		return false
	}
	switch code[0] {
	case '!', '&', '-', '*', '<', '^', '+':
		return false
	}
	depth := 0
	for i := 0; i < len(code); i++ {
		switch c := code[i]; c {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case '"', '`':
			i = skipString(code, i)
		case '/':
			// A position directive is a comment and no operator.
			if end := strings.Index(code[i:], "*/"); strings.HasPrefix(code[i:], "/*") && end >= 0 {
				i += end + 1
				continue
			}
			if depth == 0 {
				return false
			}
		case ' ', '\n', '\t':
			if depth == 0 {
				return false
			}
		case '!', '&', '|', '+', '-', '*', '%', '<', '>', '=', '^':
			if depth == 0 {
				return false
			}
		}
	}
	return true
}

// skipString returns the index of the closing quote of the string literal
// starting at code[i].
func skipString(code string, i int) int {
	q := code[i]
	for j := i + 1; j < len(code); j++ {
		if q == '"' && code[j] == '\\' {
			j++
			continue
		}
		if code[j] == q {
			return j
		}
	}
	return len(code)
}

func paren(code string) string {
	if isPrimary(code) {
		return code
	}
	return "(" + code + ")"
}

func quote(s string) string { return strconv.Quote(s) }

// unquoted returns the text of a Go string literal, and whether code is one.
func unquoted(code string) (string, bool) {
	if !strings.HasPrefix(code, `"`) {
		return "", false
	}
	s, err := strconv.Unquote(code)
	return s, err == nil
}

func itoa(i int) string { return strconv.Itoa(i) }

func formatFloat(f float64) string {
	s := strconv.FormatFloat(f, 'g', -1, 64)
	return s
}

// cond wraps an if condition in parentheses when it contains a composite
// literal brace at top level, where Go would misparse it.
func cond(code string) string {
	depth := 0
	for i := 0; i < len(code); i++ {
		switch code[i] {
		case '(', '[':
			depth++
		case ')', ']':
			depth--
		case '"', '`':
			i = skipString(code, i)
		case '{':
			if depth == 0 {
				return "(" + code + ")"
			}
		}
	}
	return code
}

// fieldLines writes the fields of a struct value, each on a line of its own, in
// braces. There may be none: a class without methods marks types.
func fieldLines(fs []string) string {
	if len(fs) == 0 {
		return "{}"
	}
	return "{\n" + strings.Join(fs, ",\n") + ",\n}"
}
