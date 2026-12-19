package emit

import (
	"strconv"
	"strings"
)

// gexpr is a compiled Go expression.
type gexpr struct {
	code string
	// typ is the expression's static Go type when the emitter knows it to
	// be something other than any ("int32", "*LMain.C_Some", ...); empty
	// means any.
	typ string
	// pure is set when evaluating the expression has no effect, so it may
	// be evaluated after code emitted later without changing the program.
	pure bool
}

func pure(code, typ string) gexpr   { return gexpr{code: code, typ: typ, pure: true} }
func impure(code, typ string) gexpr { return gexpr{code: code, typ: typ} }

// block is a list of Go statements; a statement may span several lines.
type block struct {
	stmts []string
}

func (b *block) add(s ...string) { b.stmts = append(b.stmts, s...) }

func (b *block) String() string { return strings.Join(b.stmts, "\n") }

// isIdent reports whether code is an identifier or a qualified identifier
// (a local, a temporary, a package-level variable).
func isIdent(code string) bool {
	if code == "" {
		return false
	}
	for i := 0; i < len(code); i++ {
		c := code[i]
		switch {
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
		case ' ', '\n', '\t':
			if depth == 0 {
				return false
			}
		case '!', '&', '|', '+', '-', '*', '/', '%', '<', '>', '=', '^':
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

// assertTo converts g to the Go type t.
func assertTo(g gexpr, t string) string {
	switch g.typ {
	case t:
		return g.code
	case "":
		return paren(g.code) + ".(" + t + ")"
	}
	return "any(" + g.code + ").(" + t + ")"
}

// boolCode returns g as a Go bool expression.
func boolCode(g gexpr) string { return assertTo(g, "bool") }

func quote(s string) string { return strconv.Quote(s) }

func itoa(i int) string { return strconv.Itoa(i) }

func formatFloat(f float64) string {
	s := strconv.FormatFloat(f, 'g', -1, 64)
	return s
}

// funcType is the Go type of a Kelp function value of arity n.
func funcType(n int) string {
	return "func(*rt.Ctx" + strings.Repeat(", any", n) + ") any"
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
