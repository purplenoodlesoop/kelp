package rt

import (
	"encoding/binary"
	"math"
	"math/bits"
	"slices"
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

// jsonToken is a value on the tape, in 16 bytes, since there is one for every value of the
// text and most are never asked for. The items of an array, and the names and
// values of an object, follow it.
type jsonToken struct {
	// meta has the kind, the flags and a size: where the value after an array or
	// object begins, from this one on, or how long the text of a name, a string or
	// a jsonLater number is.
	meta uint64
	// n is the number, a bool as 0 or 1, the bits of a float, the number of items
	// or members, or where the text begins.
	n int64
}

const (
	jsonKinds = 0xf
	// jsonTwice is set for an object that has a name more than once.
	jsonTwice = 1 << 4
	// jsonEscaped is set for a text that is written with escapes. They are read
	// when the text is asked for.
	jsonEscaped = 1 << 5
	// jsonHeld is set for a text that a writer was given: n is its place in held.
	jsonHeld = 1 << 6
	// jsonLater is set for a float that is read when it is asked for.
	jsonLater = 1 << 7
	jsonSize  = 8 // where the size begins
)

func (t *jsonToken) kind() uint8 { return uint8(t.meta & jsonKinds) }
func (t *jsonToken) size() int   { return int(t.meta >> jsonSize) }

// next is where the value after this one begins, from this one on. It is 0 for an
// array or object that a writer has not closed.
func (t *jsonToken) next() int {
	if k := t.kind(); k == jsonArray || k == jsonObject {
		return t.size()
	}
	return 1
}

type jsonTape struct {
	tokens []jsonToken
	text   string   // what was parsed
	held   []string // the texts a writer was given
	wide   map[string]struct{}
}

// str is the text of a name or a string.
func (t *jsonTape) str(at int) string {
	k := &t.tokens[at]
	switch {
	case k.meta&jsonHeld != 0:
		return t.held[k.n]
	case k.meta&jsonEscaped != 0:
		return unescape(t.text[k.n : int(k.n)+k.size()])
	}
	return t.text[k.n : int(k.n)+k.size()]
}

// own is str in memory of its own.
func (t *jsonTape) own(at int) string {
	s := t.str(at)
	if t.tokens[at].meta&(jsonHeld|jsonEscaped) == 0 {
		return strings.Clone(s)
	}
	return s
}

func (t *jsonTape) is(at int, name string) bool {
	k := &t.tokens[at]
	if k.meta&(jsonHeld|jsonEscaped) == 0 {
		return k.size() == len(name) && t.text[k.n:int(k.n)+len(name)] == name
	}
	return t.str(at) == name
}

// heldBy is how many of the held texts the first n tokens have.
func (t *jsonTape) heldBy(n int) int {
	for n--; n >= 0; n-- {
		if k := &t.tokens[n]; k.meta&jsonHeld != 0 {
			return int(k.n) + 1
		}
	}
	return 0
}

func (t *jsonTape) scalar(kind uint8, n int64) {
	t.tokens = append(t.tokens, jsonToken{uint64(kind), n})
}

func (t *jsonTape) open(kind uint8) int {
	t.scalar(kind, 0)
	return len(t.tokens) - 1
}

func (t *jsonTape) close(at int, count int) {
	o := &t.tokens[at]
	o.meta, o.n = uint64(o.kind())|uint64(len(t.tokens)-at)<<jsonSize, int64(count)
	if o.kind() == jsonObject && count > 1 && t.hasTwins(at) {
		o.meta |= jsonTwice
	}
}

// hasTwins reports whether an object has a name twice.
func (t *jsonTape) hasTwins(at int) bool {
	end, n := at+t.tokens[at].next(), int(t.tokens[at].n)
	if n > 16 {
		// The map is used again for objects that are not much smaller: to clear it
		// takes as long as the largest one did.
		seen := t.wide
		if seen == nil || n > 1024 {
			seen = make(map[string]struct{}, n)
		}
		for i := at + 1; i < end; i += 1 + t.tokens[i+1].next() {
			seen[t.str(i)] = struct{}{}
		}
		twins := len(seen) < n
		if n <= 1024 {
			clear(seen)
			t.wide = seen
		}
		return twins
	}
	for i := at + 1; i < end; i += 1 + t.tokens[i+1].next() {
		k := &t.tokens[i]
		for j := at + 1; j < i; j += 1 + t.tokens[j+1].next() {
			o := &t.tokens[j]
			if (k.meta|o.meta)&(jsonHeld|jsonEscaped) == 0 && k.meta != o.meta {
				continue // of different lengths
			}
			if t.is(j, t.str(i)) {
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

// The tape grows in a buffer that is used again, and is copied out of it at its size. A
// buffer that a very long text needed, more than 4 MB, becomes its tape.
var jsonTokens = sync.Pool{New: func() any { return new([]jsonToken) }}

const maxJSONTokens = 4 << 20 / 16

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
	buffer := jsonTokens.Get().(*[]jsonToken)
	p := &jsonParser{s: s, max: maxDepth, tape: &jsonTape{tokens: (*buffer)[:0], text: s}}
	p.value()
	p.tape.wide = nil
	if ts := p.tape.tokens; cap(ts) <= maxJSONTokens {
		p.tape.tokens = append(make([]jsonToken, 0, len(ts)), ts...)
		*buffer = ts[:0]
		jsonTokens.Put(buffer)
	}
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
		p.tape.scalar(kind, n)
	}
	switch c := p.next(); {
	case c == '{':
		p.object()
	case c == '[':
		p.array()
	case c == '"':
		p.str(jsonString)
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
			p.str(jsonKey)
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
			p.tape.scalar(jsonInt, n)
			return
		}
	}
	// Only a number with an exponent or very many digits can be too large.
	if len(text) < 300 && !strings.ContainsAny(text, "eE") {
		p.tape.tokens = append(p.tape.tokens, jsonToken{jsonFloat | jsonLater | uint64(len(text))<<jsonSize, int64(from)})
		return
	}
	f, err := strconv.ParseFloat(text, 64)
	if err != nil {
		p.at = from
		p.fail("the number is too large")
	}
	p.tape.scalar(jsonFloat, int64(math.Float64bits(f)))
}

// str reads a string from its opening quote. What its escapes stand for is left to
// unescape.
func (p *jsonParser) str(kind uint8) {
	p.at++
	from, flags := p.at, uint64(kind)
	for {
		p.at = plainEnd(p.s, p.at)
		if p.at == len(p.s) {
			p.expected("the closing quote")
			return
		}
		switch p.s[p.at] {
		case '"':
			p.tape.tokens = append(p.tape.tokens, jsonToken{flags | uint64(p.at-from)<<jsonSize, int64(from)})
			p.at++
			return
		case '\\':
			flags |= jsonEscaped
			if p.at+1 < len(p.s) && jsonMeaning[p.s[p.at+1]] != 0 {
				p.at += 2
			} else if !p.escape() {
				return
			}
		default:
			p.fail("a control character in a string is written with \\")
			return
		}
	}
}

// plainEnd is the place of the first quote, backslash or control character from
// at on. It looks at eight bytes at once.
func plainEnd(s string, at int) int {
	const ones, tops = 0x0101010101010101, 0x8080808080808080
	b := unsafe.Slice(unsafe.StringData(s), len(s))
	for ; at+8 <= len(b); at += 8 {
		w := binary.LittleEndian.Uint64(b[at:])
		quote, slash := w^ones*'"', w^ones*'\\'
		// The top bit is set for each byte that is one of them, and above the first
		// perhaps for others.
		if found := ((quote-ones)&^quote | (slash-ones)&^slash | (w-ones*' ')&^w) & tops; found != 0 {
			return at + bits.TrailingZeros64(found)/8
		}
	}
	for ; at < len(b) && b[at] != '"' && b[at] != '\\' && b[at] >= ' '; at++ {
	}
	return at
}

// jsonMeaning is what the letter after a backslash stands for, 0 for none.
var jsonMeaning = [256]byte{'"': '"', '\\': '\\', '/': '/', 'b': '\b', 'f': '\f', 'n': '\n', 'r': '\r', 't': '\t'}

// escape goes over an escape of four digits and reports whether it is one.
func (p *jsonParser) escape() bool {
	if p.at++; p.at < len(p.s) {
		if p.s[p.at] == 'u' {
			p.at++
			if _, ok := hex4(p.s[p.at:]); !ok {
				p.fail(`expected four hexadecimal digits after \u`)
				return false
			}
			p.at += 4
			return true
		}
	}
	p.expected(`one of " \ / b f n r t u after \`)
	return false
}

// hex4 is the number of the four hexadecimal digits that s begins with.
func hex4(s string) (rune, bool) {
	if len(s) < 4 {
		return 0, false
	}
	var r rune
	for i := range 4 {
		switch c := s[i]; {
		case '0' <= c && c <= '9':
			r = r<<4 | rune(c-'0')
		case 'a' <= c|' ' && c|' ' <= 'f':
			r = r<<4 | rune(c|' '-'a'+10)
		default:
			return 0, false
		}
	}
	return r, true
}

// unescape is the text that a string with escapes stands for, which p.str has read.
func unescape(s string) string {
	b, n := make([]byte, len(s)), 0
	for i, plain := 0, 0; i < len(s); {
		c := s[i]
		if c != '\\' {
			b[n] = c
			i, n = i+1, n+1
			// Escapes often stand close together. Where they do not, look for the next.
			if plain++; plain == 16 {
				rest := s[i:]
				if j := strings.IndexByte(rest, '\\'); j >= 0 {
					rest = rest[:j]
				}
				i, n, plain = i+len(rest), n+copy(b[n:], rest), 0
			}
			continue
		}
		plain = 0
		if c = s[i+1]; c != 'u' {
			b[n] = jsonMeaning[c]
			i, n = i+2, n+1
			continue
		}
		r, _ := hex4(s[i+2:])
		i += 6
		if utf16.IsSurrogate(r) {
			// Half of a character outside the first 65536: the other half must
			// follow. One on its own is no character and becomes U+FFFD.
			both := rune(utf8.RuneError)
			if strings.HasPrefix(s[i:], `\u`) {
				low, _ := hex4(s[i+2:])
				if both = utf16.DecodeRune(r, low); both != utf8.RuneError {
					i += 6
				}
			}
			r = both
		}
		n += utf8.EncodeRune(b[n:], r)
	}
	if n < len(b)/2 {
		return string(b[:n]) // it may be kept, and an escape is up to six times as long
	}
	return unsafe.String(unsafe.SliceData(b), n) // nobody else has b
}

// ---------------------------------------------------------------------------
// Reading a value on a tape

func N_Std_Json__kind(r JSONReader) int64 { return int64(r.token().kind()) }

// N_Std_Json__number is the number of an Int, 1 for True, and the number of items or
// members.
func N_Std_Json__number(r JSONReader) int64 { return r.token().n }
func N_Std_Json__float(r JSONReader) float64 {
	t := r.token()
	if t.meta&jsonLater != 0 {
		f, _ := strconv.ParseFloat(r.tape.text[t.n:int(t.n)+t.size()], 64)
		return f
	}
	return math.Float64frombits(uint64(t.n))
}
func N_Std_Json__text(r JSONReader) string { return r.tape.str(r.at) }

// N_Std_Json__ownText is what a decoded value is made of. It may live long after the
// text it was read from, and would keep all of that in memory if it were a part of it. That it
// is most of the text is no reason to share: the text itself may be a line of a large file.
func N_Std_Json__ownText(r JSONReader) string { return r.tape.own(r.at) }

// N_Std_Json__member finds the value of a member, looking first where the
// member after the last one found is. It returns 0 for none. Of two members of
// one name the last counts.
func N_Std_Json__member(r JSONReader, name string, first int64) int64 {
	t, o := r.tape, r.token()
	end := r.at + o.next()
	twice := o.meta&jsonTwice != 0
	if i := r.at + int(first); !twice && i < end && t.tokens[i].kind() == jsonKey && t.is(i, name) {
		return first + 1
	}
	found := 0
	for i := r.at + 1; i < end; i += 1 + t.tokens[i+1].next() {
		if t.is(i, name) {
			if found = i + 1 - r.at; !twice {
				break
			}
		}
	}
	return int64(found)
}

// N_Std_Json__only is the place of the value of the only member, 0 when there
// are members of other names.
func N_Std_Json__only(r JSONReader) int64 {
	t, end, last := r.tape, r.at+r.token().next(), 0
	for i := r.at + 1; i < end; i += 1 + t.tokens[i+1].next() {
		if last > 0 && t.str(i) != t.str(r.at+1) {
			return 0
		}
		last = i + 1 - r.at
	}
	return int64(last)
}

func N_Std_Json__nameAt(r JSONReader, place int64) string { return r.tape.str(r.at + int(place) - 1) }

// N_Std_Json__at is the part of r that begins at a place in it, and _after the
// place of what follows that part.
func N_Std_Json__at(r JSONReader, place int64) JSONReader {
	return JSONReader{r.tape, r.at + int(place)}
}

func N_Std_Json__after(r JSONReader, place int64) int64 {
	return place + int64(r.tape.tokens[r.at+int(place)].next())
}

func N_Std_Json__items[A any](ctx *Ctx, r JSONReader, read func(*Ctx, JSONReader) A) []A {
	out := make([]A, r.token().n)
	at := r.at + 1
	for i := range out {
		out[i] = read(ctx, JSONReader{r.tape, at})
		at += r.tape.tokens[at].next()
	}
	return out
}

func N_Std_Json__members[A any](ctx *Ctx, r JSONReader, read func(*Ctx, string, JSONReader) A) []A {
	out := make([]A, r.token().n)
	at := r.at + 1
	for i := range out {
		out[i] = read(ctx, r.tape.own(at), JSONReader{r.tape, at + 1})
		at += 1 + r.tape.tokens[at+1].next()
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
		if t.kind() == jsonObject {
			for i+1+r.tape.tokens[i+1].next() <= r.at {
				i += 1 + r.tape.tokens[i+1].next()
			}
			b.WriteString(joinPath(b.Len() > 0, r.tape.str(i)))
			i++
		} else {
			n := 0
			for ; i+r.tape.tokens[i].next() <= r.at; n++ {
				i += r.tape.tokens[i].next()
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
		switch r.token().kind() {
		case jsonBool:
			return ofBool(r.token().n != 0)
		case jsonInt:
			return ofInt(r.token().n)
		case jsonFloat:
			return ofFloat(N_Std_Json__float(r))
		case jsonString:
			return ofString(N_Std_Json__ownText(r))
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
	f := &jsonOutput{tape: &jsonTape{tokens: slices.Clone(o.tape.tokens[:n]), held: slices.Clone(o.tape.held[:o.tape.heldBy(n)])}}
	at := 0
	for range depth {
		t := &f.tape.tokens[at]
		*t = jsonToken{meta: uint64(t.kind())}
		count, last := 0, 0
		for i := at + 1; i < n; {
			if f.tape.tokens[i].kind() == jsonKey {
				if i++; i == n { // a name whose value comes next
					count++
					break
				}
			}
			count, last = count+1, i
			if next := f.tape.tokens[i].next(); next > 0 {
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
	if n := len(o.open); n > 0 && (len(o.tape.tokens) == 0 || o.tape.tokens[len(o.tape.tokens)-1].kind() != jsonKey) {
		o.open[n-1].count++
	}
}

func (w JSONWriter) scalar(kind uint8, n int64, s string) JSONWriter {
	o := w.own()
	if o.tape != nil {
		o.counted()
		if kind == jsonString || kind == jsonKey {
			o.tape.held = append(o.tape.held, s)
			o.tape.tokens = append(o.tape.tokens, jsonToken{uint64(kind) | jsonHeld, int64(len(o.tape.held) - 1)})
		} else {
			o.tape.scalar(kind, n)
		}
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
	// In a long text the next character to escape is looked for, eight bytes at once. Names
	// and most values are short, and faster byte by byte.
	for len(s) >= 32 {
		i := plainEnd(s, 0)
		b = append(b, s[:i]...)
		if i == len(s) {
			return append(b, '"')
		}
		b = appendEscape(b, s[i])
		s = s[i+1:]
	}
	from := 0
	for i := range len(s) {
		c := s[i]
		if c >= ' ' && c != '"' && c != '\\' {
			continue
		}
		b = appendEscape(append(b, s[from:i]...), c)
		from = i + 1
	}
	return append(append(b, s[from:]...), '"')
}

func appendEscape(b []byte, c byte) []byte {
	switch c {
	case '"', '\\':
		return append(b, '\\', c)
	case '\n':
		return append(b, `\n`...)
	case '\t':
		return append(b, `\t`...)
	case '\r':
		return append(b, `\r`...)
	}
	return append(append(b, `\u00`...), "0123456789abcdef"[c>>4], "0123456789abcdef"[c&15])
}
