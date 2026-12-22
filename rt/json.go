package rt

import (
	"math"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Natives of Std.Json (std/Std/Json.kelp): reading and writing text. They do
// not know the Kelp type Json: _parse is given its variants as functions, and
// _write a function that takes a value apart.

// Kinds of a value, as _parts names them; the order is that of the variants.
const (
	jsonNull = iota
	jsonBool
	jsonInt
	jsonFloat
	jsonString
	jsonArray
	jsonObject
)

// What _parse reports.
const (
	jsonOk = iota
	jsonSyntax
	jsonTooDeep
)

type jsonParser[J any] struct {
	s, message string
	at         int
	status     int64
	depth, max int64
	null       J
	ofBool     func(bool) J
	ofInt      func(int64) J
	ofFloat    func(float64) J
	ofString   func(string) J
	ofArray    func([]J) J
	ofObject   func([]struct {
		F0 string
		F1 J
	}) J
}

// N_Std_Json__parse reads one JSON value (RFC 8259) and nothing after it. It
// returns the value, or null, a status, the line and column where reading
// stopped, counted in characters from 1, and what was wrong.
func N_Std_Json__parse[J any](s string, maxDepth int64, null J, ofBool func(bool) J, ofInt func(int64) J, ofFloat func(float64) J,
	ofString func(string) J, ofArray func([]J) J, ofObject func([]struct {
		F0 string
		F1 J
	}) J) struct {
	F0 J
	F1 int64
	F2 int64
	F3 int64
	F4 string
} {
	p := &jsonParser[J]{s: s, max: maxDepth, null: null, ofBool: ofBool, ofInt: ofInt, ofFloat: ofFloat, ofString: ofString, ofArray: ofArray, ofObject: ofObject}
	v := p.value()
	if p.status == jsonOk {
		if p.skip(); p.at < len(s) {
			p.fail("expected the end of the text")
		}
	}
	out := struct {
		F0 J
		F1 int64
		F2 int64
		F3 int64
		F4 string
	}{F0: v, F1: p.status, F4: p.message}
	if p.status != jsonOk {
		out.F0 = null
		before := s[:min(p.at, len(s))]
		line := strings.LastIndexByte(before, '\n') + 1
		out.F2 = int64(strings.Count(before, "\n") + 1)
		out.F3 = int64(utf8.RuneCountInString(before[line:]) + 1)
	}
	return out
}

func (p *jsonParser[J]) fail(message string) {
	if p.status == jsonOk {
		p.status, p.message = jsonSyntax, message
	}
}

// expected fails with what stands at the current place.
func (p *jsonParser[J]) expected(what string) {
	found := "the end of the text"
	if p.at < len(p.s) {
		r, _ := utf8.DecodeRuneInString(p.s[p.at:])
		found = strconv.QuoteRune(r)
	}
	p.fail("expected " + what + ", found " + found)
}

func (p *jsonParser[J]) skip() {
	for p.at < len(p.s) {
		switch p.s[p.at] {
		case ' ', '\n', '\t', '\r':
			p.at++
		default:
			return
		}
	}
}

// next skips white space and returns the byte there, 0 at the end.
func (p *jsonParser[J]) next() byte {
	p.skip()
	if p.at < len(p.s) {
		return p.s[p.at]
	}
	return 0
}

func (p *jsonParser[J]) value() J {
	switch c := p.next(); {
	case c == '{':
		return p.object()
	case c == '[':
		return p.array()
	case c == '"':
		return p.ofString(p.str())
	case c == '-' || '0' <= c && c <= '9':
		return p.number()
	case c == 't' && strings.HasPrefix(p.s[p.at:], "true"):
		p.at += 4
		return p.ofBool(true)
	case c == 'f' && strings.HasPrefix(p.s[p.at:], "false"):
		p.at += 5
		return p.ofBool(false)
	case c == 'n' && strings.HasPrefix(p.s[p.at:], "null"):
		p.at += 4
		return p.null
	}
	p.expected("a value")
	return p.null
}

// enter goes one level deeper; every enter is followed by p.depth--.
func (p *jsonParser[J]) enter() bool {
	if p.depth++; p.depth > p.max && p.status == jsonOk {
		p.status = jsonTooDeep
	}
	p.at++
	return p.status == jsonOk
}

func (p *jsonParser[J]) array() J {
	items := []J{}
	if ok := p.enter(); ok && p.next() == ']' {
		p.at++
	} else {
		for p.status == jsonOk {
			items = append(items, p.value())
			if !p.more(']', "\",\" or \"]\"") {
				break
			}
		}
	}
	p.depth--
	return p.ofArray(items)
}

func (p *jsonParser[J]) object() J {
	type pair = struct {
		F0 string
		F1 J
	}
	pairs := []pair{}
	if ok := p.enter(); ok && p.next() == '}' {
		p.at++
	} else {
		for p.status == jsonOk {
			if p.next() != '"' {
				p.expected("a name in quotes")
				break
			}
			name := p.str()
			if p.status == jsonOk && p.next() != ':' {
				p.expected("\":\"")
				break
			}
			p.at++
			if p.status != jsonOk {
				break
			}
			pairs = append(pairs, pair{name, p.value()})
			if !p.more('}', "\",\" or \"}\"") {
				break
			}
		}
	}
	p.depth--
	return p.ofObject(pairs)
}

// more reads what follows a member and reports whether another one does.
func (p *jsonParser[J]) more(end byte, expected string) bool {
	if p.status != jsonOk {
		return false
	}
	switch p.next() {
	case ',':
		p.at++
		return true
	case end:
		p.at++
		return false
	}
	p.expected(expected)
	return false
}

func (p *jsonParser[J]) digits() {
	from := p.at
	for p.at < len(p.s) && '0' <= p.s[p.at] && p.s[p.at] <= '9' {
		p.at++
	}
	if p.at == from {
		p.expected("a digit")
	}
}

func (p *jsonParser[J]) number() J {
	from, whole := p.at, true
	if p.s[p.at] == '-' {
		p.at++
	}
	if p.at < len(p.s) && p.s[p.at] == '0' {
		if p.at++; p.at < len(p.s) && '0' <= p.s[p.at] && p.s[p.at] <= '9' {
			p.fail("a number does not begin with 0")
		}
	} else {
		p.digits()
	}
	if p.at < len(p.s) && p.s[p.at] == '.' {
		whole = false
		p.at++
		p.digits()
	}
	if p.at < len(p.s) && (p.s[p.at] == 'e' || p.s[p.at] == 'E') {
		whole = false
		if p.at++; p.at < len(p.s) && (p.s[p.at] == '+' || p.s[p.at] == '-') {
			p.at++
		}
		p.digits()
	}
	if p.status != jsonOk {
		return p.null
	}
	text := p.s[from:p.at]
	if whole {
		if n, err := strconv.ParseInt(text, 10, 64); err == nil {
			return p.ofInt(n)
		}
	}
	f, err := strconv.ParseFloat(text, 64)
	if err != nil {
		p.at = from
		p.fail("the number is too large")
	}
	return p.ofFloat(f)
}

// str reads a string from its opening quote.
func (p *jsonParser[J]) str() string {
	p.at++
	from := p.at
	for p.at < len(p.s) && p.s[p.at] != '"' && p.s[p.at] != '\\' && p.s[p.at] >= ' ' {
		p.at++
	}
	if p.at < len(p.s) && p.s[p.at] == '"' {
		p.at++
		return p.s[from : p.at-1]
	}
	b := []byte(p.s[from:p.at])
	for p.at < len(p.s) {
		switch c := p.s[p.at]; {
		case c == '"':
			p.at++
			return string(b)
		case c < ' ':
			p.fail("a control character in a string is written with \\")
			return ""
		case c == '\\':
			r, ok := p.escape()
			if !ok {
				return ""
			}
			b = utf8.AppendRune(b, r)
		default:
			b = append(b, c)
			p.at++
		}
	}
	p.expected("the closing quote")
	return ""
}

func (p *jsonParser[J]) escape() (rune, bool) {
	if p.at++; p.at < len(p.s) {
		c := p.s[p.at]
		if i := strings.IndexByte(`"\/bfnrt`, c); i >= 0 {
			p.at++
			return rune("\"\\/\b\f\n\r\t"[i]), true
		}
		if c == 'u' {
			p.at++
			r, ok := p.hex()
			if !ok || !utf16.IsSurrogate(r) {
				return r, ok
			}
			// Half of a character outside the first 65536: the other half must
			// follow. One on its own is no character and becomes U+FFFD.
			if back := p.at; strings.HasPrefix(p.s[p.at:], `\u`) {
				p.at += 2
				low, ok := p.hex()
				if !ok {
					return 0, false
				}
				if both := utf16.DecodeRune(r, low); both != utf8.RuneError {
					return both, true
				}
				p.at = back
			}
			return utf8.RuneError, true
		}
	}
	p.expected(`one of " \ / b f n r t u after \`)
	return 0, false
}

func (p *jsonParser[J]) hex() (rune, bool) {
	if p.at+4 <= len(p.s) {
		if n, err := strconv.ParseUint(p.s[p.at:p.at+4], 16, 32); err == nil && !strings.ContainsAny(p.s[p.at:p.at+4], "_+") {
			p.at += 4
			return rune(n), true
		}
	}
	p.fail(`expected four hexadecimal digits after \u`)
	return 0, false
}

// jsonParts is a value taken apart: its kind, and what a value of that kind
// holds.
type jsonParts[J any] = struct {
	F0 int64
	F1 bool
	F2 int64
	F3 float64
	F4 string
	F5 []J
	F6 []struct {
		F0 string
		F1 J
	}
}

// N_Std_Json__write writes a value, on one line when indent is not above 0.
func N_Std_Json__write[J any](v J, indent int64, parts func(J) jsonParts[J]) string {
	w := jsonWriter[J]{indent: max(0, int(min(indent, 1000))), parts: parts}
	w.value(v, 0)
	return string(w.b)
}

type jsonWriter[J any] struct {
	b      []byte
	indent int
	parts  func(J) jsonParts[J]
}

func (w *jsonWriter[J]) line(depth int) {
	if w.indent > 0 {
		w.b = append(w.b, '\n')
		for range depth * w.indent {
			w.b = append(w.b, ' ')
		}
	}
}

func (w *jsonWriter[J]) value(v J, depth int) {
	switch p := w.parts(v); p.F0 {
	case jsonNull:
		w.b = append(w.b, "null"...)
	case jsonBool:
		w.b = strconv.AppendBool(w.b, p.F1)
	case jsonInt:
		w.b = strconv.AppendInt(w.b, p.F2, 10)
	case jsonFloat:
		if math.IsNaN(p.F3) || math.IsInf(p.F3, 0) {
			w.b = append(w.b, "null"...)
		} else {
			w.b = append(w.b, showFloat(p.F3)...)
		}
	case jsonString:
		w.b = appendJSONString(w.b, p.F4)
	case jsonArray:
		w.b = append(w.b, '[')
		for i, x := range p.F5 {
			if i > 0 {
				w.b = append(w.b, ',')
			}
			w.line(depth + 1)
			w.value(x, depth+1)
		}
		if len(p.F5) > 0 {
			w.line(depth)
		}
		w.b = append(w.b, ']')
	case jsonObject:
		w.b = append(w.b, '{')
		for i, x := range p.F6 {
			if i > 0 {
				w.b = append(w.b, ',')
			}
			w.line(depth + 1)
			w.b = append(appendJSONString(w.b, x.F0), ':')
			if w.indent > 0 {
				w.b = append(w.b, ' ')
			}
			w.value(x.F1, depth+1)
		}
		if len(p.F6) > 0 {
			w.line(depth)
		}
		w.b = append(w.b, '}')
	}
}

func appendJSONString(b []byte, s string) []byte {
	b = append(b, '"')
	from := 0
	for i := range len(s) {
		c := s[i]
		if c >= ' ' && c != '"' && c != '\\' {
			continue
		}
		b = append(b, s[from:i]...)
		from = i + 1
		switch c {
		case '"', '\\':
			b = append(b, '\\', c)
		case '\n':
			b = append(b, `\n`...)
		case '\t':
			b = append(b, `\t`...)
		case '\r':
			b = append(b, `\r`...)
		default:
			b = append(b, `\u00`...)
			b = append(b, "0123456789abcdef"[c>>4], "0123456789abcdef"[c&15])
		}
	}
	return append(append(b, s[from:]...), '"')
}
