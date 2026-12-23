package rt

import (
	"math"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf16"
	"unicode/utf8"
	"unsafe"
)

// Natives of Std.Json (std/Std/Json.kelp).
//
// Text is read once into a tape: the values one after another, each knowing
// where the next one begins. Derived instances read their fields from it
// (JSONReader), others get a tree of the Kelp type Json made from it. Writing
// goes the other way: a JSONWriter makes text, or a tape for a tree.

// Kinds of a value; the order is that of the variants of Json.
const (
	jsonNull = iota
	jsonBool
	jsonInt
	jsonFloat
	jsonString
	jsonArray
	jsonObject
	// jsonKey is the name of a member, before its value.
	jsonKey
)

// jsonToken is a value on the tape. The items of an array, and the names and
// values of an object, follow it.
type jsonToken struct {
	kind uint8
	// twice is set for an object that has a name more than once.
	twice bool
	// next is where the value after this one begins, from this one on.
	next int
	// n is the number, a bool as 0 or 1, the bits of a float, or the number of
	// items or members.
	n int64
	s string
}

type jsonTape struct {
	tokens []jsonToken
}

func (t *jsonTape) scalar(kind uint8, n int64, s string) {
	t.tokens = append(t.tokens, jsonToken{kind: kind, next: 1, n: n, s: s})
}

func (t *jsonTape) open(kind uint8) int {
	t.tokens = append(t.tokens, jsonToken{kind: kind})
	return len(t.tokens) - 1
}

func (t *jsonTape) close(at int, count int) {
	o := &t.tokens[at]
	o.next, o.n = len(t.tokens)-at, int64(count)
	if o.kind == jsonObject && count > 1 {
		o.twice = t.hasTwins(at)
	}
}

// hasTwins reports whether an object has a name twice.
func (t *jsonTape) hasTwins(at int) bool {
	end := at + t.tokens[at].next
	if t.tokens[at].n > 16 {
		seen := make(map[string]struct{}, t.tokens[at].n)
		for i := at + 1; i < end; i += 1 + t.tokens[i+1].next {
			seen[t.tokens[i].s] = struct{}{}
		}
		return len(seen) < int(t.tokens[at].n)
	}
	for i := at + 1; i < end; i += 1 + t.tokens[i+1].next {
		for j := at + 1; j < i; j += 1 + t.tokens[j+1].next {
			if t.tokens[i].s == t.tokens[j].s {
				return true
			}
		}
	}
	return false
}

// JSONReader is a value on a tape. It never changes.
type JSONReader struct {
	tape *jsonTape
	at   int
}

func (r JSONReader) token() *jsonToken { return &r.tape.tokens[r.at] }

// What _parse reports.
const (
	jsonOk = iota
	jsonSyntax
	jsonTooDeep
)

type jsonParser struct {
	s, message string
	at         int
	status     int64
	depth, max int64
	tape       *jsonTape
}

// N_Std_Json__parse reads one JSON value (RFC 8259) and nothing after it. It
// returns the value, a status, the line and column where reading stopped,
// counted in characters from 1, and what was wrong.
func N_Std_Json__parse(s string, maxDepth int64) struct {
	F0 JSONReader
	F1 int64
	F2 int64
	F3 int64
	F4 string
} {
	p := &jsonParser{s: s, max: maxDepth, tape: &jsonTape{tokens: make([]jsonToken, 0, 4+len(s)/12)}}
	p.value()
	if p.status == jsonOk {
		if p.skip(); p.at < len(s) {
			p.fail("expected the end of the text")
		}
	}
	out := struct {
		F0 JSONReader
		F1 int64
		F2 int64
		F3 int64
		F4 string
	}{F0: JSONReader{tape: p.tape}, F1: p.status, F4: p.message}
	if p.status != jsonOk {
		before := s[:min(p.at, len(s))]
		line := strings.LastIndexByte(before, '\n') + 1
		out.F2 = int64(strings.Count(before, "\n") + 1)
		out.F3 = int64(utf8.RuneCountInString(before[line:]) + 1)
	}
	return out
}

func (p *jsonParser) fail(message string) {
	if p.status == jsonOk {
		p.status, p.message = jsonSyntax, message
	}
}

// expected fails with what stands at the current place.
func (p *jsonParser) expected(what string) {
	found := "the end of the text"
	if p.at < len(p.s) {
		r, _ := utf8.DecodeRuneInString(p.s[p.at:])
		found = strconv.QuoteRune(r)
	}
	p.fail("expected " + what + ", found " + found)
}

func (p *jsonParser) skip() {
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
func (p *jsonParser) next() byte {
	p.skip()
	if p.at < len(p.s) {
		return p.s[p.at]
	}
	return 0
}

// value reads a value onto the tape. After a failure the tape is not used.
func (p *jsonParser) value() {
	word := func(w string, kind uint8, n int64) {
		if !strings.HasPrefix(p.s[p.at:], w) {
			p.expected("a value")
			return
		}
		p.at += len(w)
		p.tape.scalar(kind, n, "")
	}
	switch c := p.next(); {
	case c == '{':
		p.object()
	case c == '[':
		p.array()
	case c == '"':
		p.tape.scalar(jsonString, 0, p.str())
	case c == '-' || '0' <= c && c <= '9':
		p.number()
	case c == 't':
		word("true", jsonBool, 1)
	case c == 'f':
		word("false", jsonBool, 0)
	case c == 'n':
		word("null", jsonNull, 0)
	default:
		p.expected("a value")
	}
}

// enter goes one level deeper; every enter is followed by p.depth--.
func (p *jsonParser) enter() bool {
	if p.depth++; p.depth > p.max && p.status == jsonOk {
		p.status = jsonTooDeep
	}
	p.at++
	return p.status == jsonOk
}

func (p *jsonParser) array() {
	at, count := p.tape.open(jsonArray), 0
	if ok := p.enter(); ok && p.next() == ']' {
		p.at++
	} else {
		for p.status == jsonOk {
			p.value()
			count++
			if !p.more(']', "\",\" or \"]\"") {
				break
			}
		}
	}
	p.depth--
	if p.status == jsonOk {
		p.tape.close(at, count)
	}
}

func (p *jsonParser) object() {
	at, count := p.tape.open(jsonObject), 0
	if ok := p.enter(); ok && p.next() == '}' {
		p.at++
	} else {
		for p.status == jsonOk {
			if p.next() != '"' {
				p.expected("a name in quotes")
				break
			}
			p.tape.scalar(jsonKey, 0, p.str())
			if p.status == jsonOk && p.next() != ':' {
				p.expected("\":\"")
			}
			if p.status != jsonOk {
				break
			}
			p.at++
			p.value()
			count++
			if !p.more('}', "\",\" or \"}\"") {
				break
			}
		}
	}
	p.depth--
	if p.status == jsonOk {
		p.tape.close(at, count)
	}
}

// more reads what follows a member and reports whether another one does.
func (p *jsonParser) more(end byte, expected string) bool {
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

func (p *jsonParser) digits() {
	from := p.at
	for p.at < len(p.s) && '0' <= p.s[p.at] && p.s[p.at] <= '9' {
		p.at++
	}
	if p.at == from {
		p.expected("a digit")
	}
}

func (p *jsonParser) number() {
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
		return
	}
	text := p.s[from:p.at]
	if whole {
		if n, err := strconv.ParseInt(text, 10, 64); err == nil {
			p.tape.scalar(jsonInt, n, "")
			return
		}
	}
	f, err := strconv.ParseFloat(text, 64)
	if err != nil {
		p.at = from
		p.fail("the number is too large")
	}
	p.tape.scalar(jsonFloat, int64(math.Float64bits(f)), "")
}

// str reads a string from its opening quote.
func (p *jsonParser) str() string {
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

func (p *jsonParser) escape() (rune, bool) {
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

func (p *jsonParser) hex() (rune, bool) {
	if p.at+4 <= len(p.s) {
		if n, err := strconv.ParseUint(p.s[p.at:p.at+4], 16, 32); err == nil && !strings.ContainsAny(p.s[p.at:p.at+4], "_+") {
			p.at += 4
			return rune(n), true
		}
	}
	p.fail(`expected four hexadecimal digits after \u`)
	return 0, false
}

// ---------------------------------------------------------------------------
// Reading a value on a tape

func N_Std_Json__kind(r JSONReader) int64 { return int64(r.token().kind) }

// N_Std_Json__number is the number of an Int, 1 for True, and the number of items or
// members.
func N_Std_Json__number(r JSONReader) int64  { return r.token().n }
func N_Std_Json__float(r JSONReader) float64 { return math.Float64frombits(uint64(r.token().n)) }
func N_Std_Json__text(r JSONReader) string   { return r.token().s }

// N_Std_Json__member finds the value of a member, looking first where the
// member after the last one found is. It returns 0 for none. Of two members of
// one name the last counts.
func N_Std_Json__member(r JSONReader, name string, first int64) int64 {
	ts := r.tape.tokens[r.at : r.at+r.token().next]
	if i := int(first); !ts[0].twice && i < len(ts) && ts[i].s == name {
		return int64(i + 1)
	}
	found := 0
	for i := 1; i < len(ts); i += 1 + ts[i+1].next {
		if ts[i].s == name {
			if found = i + 1; !ts[0].twice {
				break
			}
		}
	}
	return int64(found)
}

// N_Std_Json__only is the place of the value of the only member, 0 when there
// are members of other names.
func N_Std_Json__only(r JSONReader) int64 {
	ts := r.tape.tokens[r.at : r.at+r.token().next]
	last := 0
	for i := 1; i < len(ts); i += 1 + ts[i+1].next {
		if ts[i].s != ts[1].s {
			return 0
		}
		last = i + 1
	}
	return int64(last)
}

func N_Std_Json__nameAt(r JSONReader, place int64) string { return r.tape.tokens[r.at+int(place)-1].s }

// N_Std_Json__at is the part of r that begins at a place in it, and _after the
// place of what follows that part.
func N_Std_Json__at(r JSONReader, place int64) JSONReader {
	return JSONReader{r.tape, r.at + int(place)}
}

func N_Std_Json__after(r JSONReader, place int64) int64 {
	return place + int64(r.tape.tokens[r.at+int(place)].next)
}

func N_Std_Json__items[A any](ctx *Ctx, r JSONReader, read func(*Ctx, JSONReader) A) []A {
	out := make([]A, r.token().n)
	at := r.at + 1
	for i := range out {
		out[i] = read(ctx, JSONReader{r.tape, at})
		at += r.tape.tokens[at].next
	}
	return out
}

func N_Std_Json__members[A any](ctx *Ctx, r JSONReader, read func(*Ctx, string, JSONReader) A) []A {
	out := make([]A, r.token().n)
	at := r.at + 1
	for i := range out {
		out[i] = read(ctx, r.tape.tokens[at].s, JSONReader{r.tape, at + 1})
		at += 1 + r.tape.tokens[at+1].next
	}
	return out
}

// N_Std_Json__path says where on its tape a value is, as in users[2].name. An
// error looks for it when it is needed, so reading does not keep track.
func N_Std_Json__path(r JSONReader) string {
	var b strings.Builder
	for at := 0; at != r.at; {
		t := &r.tape.tokens[at]
		i := at + 1
		if t.kind == jsonObject {
			for i+1+r.tape.tokens[i+1].next <= r.at {
				i += 1 + r.tape.tokens[i+1].next
			}
			b.WriteString(joinPath(b.Len() > 0, r.tape.tokens[i].s))
			i++
		} else {
			n := 0
			for ; i+r.tape.tokens[i].next <= r.at; n++ {
				i += r.tape.tokens[i].next
			}
			b.WriteString("[" + strconv.Itoa(n) + "]")
		}
		at = i
	}
	return b.String()
}

// joinPath is a name as the next step of a path.
func joinPath(inside bool, name string) string {
	if !inside || name == "" || name[0] == '[' {
		return name
	}
	return "." + name
}

func N_Std_Json__join(path, name string) string { return path + joinPath(path != "", name) }

// N_Std_Json__tree makes the Kelp value; the functions make its variants.
func N_Std_Json__tree[J any](r JSONReader, null J, ofBool func(bool) J, ofInt func(int64) J, ofFloat func(float64) J,
	ofString func(string) J, ofArray func([]J) J, ofObject func([]struct {
		F0 string
		F1 J
	}) J) J {
	type pair = struct {
		F0 string
		F1 J
	}
	var tree func(_ *Ctx, r JSONReader) J
	tree = func(_ *Ctx, r JSONReader) J {
		switch r.token().kind {
		case jsonBool:
			return ofBool(r.token().n != 0)
		case jsonInt:
			return ofInt(r.token().n)
		case jsonFloat:
			return ofFloat(N_Std_Json__float(r))
		case jsonString:
			return ofString(r.token().s)
		case jsonArray:
			return ofArray(N_Std_Json__items(nil, r, tree))
		case jsonObject:
			return ofObject(N_Std_Json__members(nil, r, func(_ *Ctx, name string, v JSONReader) pair { return pair{name, tree(nil, v)} }))
		}
		return null
	}
	return tree(nil, r)
}

// ---------------------------------------------------------------------------
// Writing

// JSONWriter is what has been written so far. Like an array it never changes:
// writing appends in place only if nothing else was written after it, and
// copies the output otherwise.
type JSONWriter struct {
	to    *jsonOutput
	n     int // how much of the output is this writer's: bytes, or tokens
	depth int // how many arrays and objects are open
}

type jsonOutput struct {
	indent int
	b      []byte
	// tape is set to write tokens instead of text.
	tape *jsonTape
	open []openValue // on a tape, the arrays and objects not closed yet
}

type openValue struct{ at, count int }

// N_Std_Json__encoded returns the text that write writes. The buffer grows
// while it does, so it is taken from an earlier text and the result copied out of it
// at its size. Nothing holds a writer after its text is done: write is pure and
// returns only the last one.
func N_Std_Json__encoded(indent int64, write func(JSONWriter) JSONWriter) string {
	buffer := jsonBuffers.Get().(*[]byte)
	w := write(JSONWriter{to: &jsonOutput{indent: max(0, int(min(indent, 1000))), b: (*buffer)[:0]}})
	text := string(w.to.b[:w.n])
	if cap(w.to.b) <= maxJSONBuffer {
		*buffer = w.to.b[:0]
		jsonBuffers.Put(buffer)
	}
	return text
}

// A buffer that one large text needed is not kept for the small ones.
const maxJSONBuffer = 64 << 10

var jsonBuffers = sync.Pool{New: func() any { return new([]byte) }}

func N_Std_Json__tapeWriter() JSONWriter { return JSONWriter{to: &jsonOutput{tape: &jsonTape{}}} }

// N_Std_Json__reader reads what was written to a tape.
func N_Std_Json__reader(w JSONWriter) JSONReader { return JSONReader{tape: w.to.tape} }

// own returns the output with w at its end.
func (w *JSONWriter) own() *jsonOutput {
	switch o := w.to; {
	case o.tape != nil && (len(o.tape.tokens) != w.n || len(o.open) != w.depth):
		w.to = o.fork(w.n, w.depth)
	case o.tape == nil && len(o.b) != w.n:
		w.to = &jsonOutput{indent: o.indent, b: append([]byte(nil), o.b[:w.n]...)}
	}
	return w.to
}

// fork copies the first n tokens of a tape as they were when depth values were
// open. What was written later may have closed those.
func (o *jsonOutput) fork(n, depth int) *jsonOutput {
	f := &jsonOutput{tape: &jsonTape{tokens: append([]jsonToken(nil), o.tape.tokens[:n]...)}}
	at := 0
	for range depth {
		t := &f.tape.tokens[at]
		*t = jsonToken{kind: t.kind}
		count, last := 0, 0
		for i := at + 1; i < n; {
			if f.tape.tokens[i].kind == jsonKey {
				if i++; i == n { // a name whose value comes next
					count++
					break
				}
			}
			count, last = count+1, i
			if next := f.tape.tokens[i].next; next > 0 {
				i += next
			} else {
				break
			}
		}
		f.open = append(f.open, openValue{at: at, count: count})
		at = last
	}
	return f
}

func (w *JSONWriter) done() JSONWriter {
	if w.to.tape != nil {
		w.n, w.depth = len(w.to.tape.tokens), len(w.to.open)
	} else {
		w.n = len(w.to.b)
	}
	return *w
}

func (o *jsonOutput) line(depth int) {
	if o.indent > 0 {
		o.b = append(o.b, '\n')
		for range depth * o.indent {
			o.b = append(o.b, ' ')
		}
	}
}

// member goes to the place of the next value or name. What stands before it
// tells whether it is the first: these characters end no value.
func (o *jsonOutput) member(depth int) {
	if len(o.b) == 0 {
		return
	}
	switch o.b[len(o.b)-1] {
	case ':':
		if o.indent > 0 {
			o.b = append(o.b, ' ')
		}
		return
	case '[', '{':
	default:
		o.b = append(o.b, ',')
	}
	o.line(depth)
}

func (o *jsonOutput) counted() {
	if n := len(o.open); n > 0 && (len(o.tape.tokens) == 0 || o.tape.tokens[len(o.tape.tokens)-1].kind != jsonKey) {
		o.open[n-1].count++
	}
}

func (w JSONWriter) scalar(kind uint8, n int64, s string) JSONWriter {
	o := w.own()
	if o.tape != nil {
		o.counted()
		o.tape.scalar(kind, n, s)
		return w.done()
	}
	o.member(w.depth)
	switch kind {
	case jsonNull:
		o.b = append(o.b, "null"...)
	case jsonBool:
		o.b = strconv.AppendBool(o.b, n != 0)
	case jsonInt:
		o.b = strconv.AppendInt(o.b, n, 10)
	case jsonFloat:
		if f := math.Float64frombits(uint64(n)); math.IsNaN(f) || math.IsInf(f, 0) {
			o.b = append(o.b, "null"...)
		} else {
			o.b = append(o.b, showFloat(f)...)
		}
	case jsonString:
		o.b = appendJSONString(o.b, s)
	case jsonKey:
		o.b = append(appendJSONString(o.b, s), ':')
	}
	return w.done()
}

func N_Std_Json__writeNull(w JSONWriter) JSONWriter { return w.scalar(jsonNull, 0, "") }
func N_Std_Json__writeBool(w JSONWriter, b bool) JSONWriter {
	n := int64(0)
	if b {
		n = 1
	}
	return w.scalar(jsonBool, n, "")
}
func N_Std_Json__writeInt(w JSONWriter, n int64) JSONWriter { return w.scalar(jsonInt, n, "") }
func N_Std_Json__writeFloat(w JSONWriter, f float64) JSONWriter {
	return w.scalar(jsonFloat, int64(math.Float64bits(f)), "")
}
func N_Std_Json__writeText(w JSONWriter, s string) JSONWriter { return w.scalar(jsonString, 0, s) }
func N_Std_Json__writeName(w JSONWriter, s string) JSONWriter { return w.scalar(jsonKey, 0, s) }

func (w JSONWriter) begin(kind uint8, c byte) JSONWriter {
	o := w.own()
	if o.tape != nil {
		o.counted()
		o.open = append(o.open, openValue{at: o.tape.open(kind)})
		return w.done()
	}
	o.member(w.depth)
	o.b = append(o.b, c)
	w.depth++
	return w.done()
}

func (w JSONWriter) end(c byte) JSONWriter {
	o := w.own()
	if o.tape != nil {
		last := len(o.open) - 1
		o.tape.close(o.open[last].at, o.open[last].count)
		o.open = o.open[:last]
		return w.done()
	}
	w.depth--
	if last := o.b[len(o.b)-1]; last != '[' && last != '{' {
		o.line(w.depth)
	}
	o.b = append(o.b, c)
	return w.done()
}

func N_Std_Json__beginArray(w JSONWriter) JSONWriter  { return w.begin(jsonArray, '[') }
func N_Std_Json__endArray(w JSONWriter) JSONWriter    { return w.end(']') }
func N_Std_Json__beginObject(w JSONWriter) JSONWriter { return w.begin(jsonObject, '{') }
func N_Std_Json__endObject(w JSONWriter) JSONWriter   { return w.end('}') }

// jsonParts is a value of Json taken apart: its kind, and what a value of
// that kind holds.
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

func N_Std_Json__writeTree[J any](w JSONWriter, v J, parts func(J) jsonParts[J]) JSONWriter {
	switch p := parts(v); p.F0 {
	case jsonBool:
		return N_Std_Json__writeBool(w, p.F1)
	case jsonInt:
		return N_Std_Json__writeInt(w, p.F2)
	case jsonFloat:
		return N_Std_Json__writeFloat(w, p.F3)
	case jsonString:
		return N_Std_Json__writeText(w, p.F4)
	case jsonArray:
		w = N_Std_Json__beginArray(w)
		for _, x := range p.F5 {
			w = N_Std_Json__writeTree(w, x, parts)
		}
		return N_Std_Json__endArray(w)
	case jsonObject:
		w = N_Std_Json__beginObject(w)
		for _, x := range p.F6 {
			w = N_Std_Json__writeTree(N_Std_Json__writeName(w, x.F0), x.F1, parts)
		}
		return N_Std_Json__endObject(w)
	}
	return N_Std_Json__writeNull(w)
}

// ---------------------------------------------------------------------------
// Names

// nameCache remembers what a naming policy made of the names of fields and
// variants, which are few and asked for again for every record. The names are
// literals, so the address of one tells it apart quickly; what is remembered
// keeps its name in memory, so no other text can come to that address. There is
// one for the program, so that writing a small value does not fill its own.
type nameCache [256]atomic.Pointer[namedAs]

var jsonNames nameCache

type namedAs struct {
	name   *byte
	size   int
	naming func(string) string
	made   string
}

func (c *nameCache) get(name string, naming func(string) string) string {
	if name == "" {
		return naming(name)
	}
	at := unsafe.StringData(name)
	policy := *(*uintptr)(unsafe.Pointer(&naming))
	slot := &c[(uintptr(unsafe.Pointer(at))>>1^uintptr(len(name))^policy>>4)%uintptr(len(c))]
	s := slot.Load()
	if s == nil || s.name != at || s.size != len(name) || !sameFunc(s.naming, naming) {
		s = &namedAs{at, len(name), naming, naming(name)}
		slot.Store(s)
	}
	return s.made
}

// sameFunc reports whether f and g are one function value.
func sameFunc(f, g func(string) string) bool {
	return *(*unsafe.Pointer)(unsafe.Pointer(&f)) == *(*unsafe.Pointer)(unsafe.Pointer(&g))
}

func N_Std_Json__readName(r JSONReader, name string, naming func(string) string) string {
	return jsonNames.get(name, naming)
}

func N_Std_Json__madeName(w JSONWriter, name string, naming func(string) string) string {
	return jsonNames.get(name, naming)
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
