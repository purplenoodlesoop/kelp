package rt

import (
	"encoding/json"
	"math/rand/v2"
	"reflect"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"
)

type jsonPair = struct {
	F0 string
	F1 any
}

// treeAny makes the values encoding/json makes.
func treeAny(r JSONReader) any {
	return N_Std_Json__tree(r, any(nil), func(b bool) any { return b }, func(n int64) any { return float64(n) },
		func(f float64) any { return f }, func(s string) any { return s }, func(xs []any) any { return xs },
		func(ps []jsonPair) any {
			m := map[string]any{}
			for _, p := range ps {
				m[p.F0] = p.F1
			}
			return m
		})
}

// parseAny reads with _parse, and reports whether the text is JSON.
func parseAny(s string) (any, bool) {
	r := N_Std_Json__parse(s, 1<<30)
	if r.F1 != jsonOk {
		return nil, false
	}
	return treeAny(r.F0), true
}

func writeAny(w JSONWriter, v any) JSONWriter {
	return N_Std_Json__writeTree(w, v, func(v any) (p jsonParts[any]) {
		switch v := v.(type) {
		case bool:
			p.F0, p.F1 = jsonBool, v
		case float64:
			p.F0, p.F3 = jsonFloat, v
		case string:
			p.F0, p.F4 = jsonString, v
		case []any:
			p.F0, p.F5 = jsonArray, v
		case map[string]any:
			p.F0 = jsonObject
			for k, x := range v {
				p.F6 = append(p.F6, jsonPair{k, x})
			}
		}
		return p
	})
}

// A writer is a value: whatever else is written after it, it goes on from
// where it was. Writers are taken from anywhere in a tree of steps and compared
// with one that had only the steps on its own way.
func TestJSONWritersAreValues(t *testing.T) {
	type written struct {
		w     JSONWriter
		steps []int
		open  string // the closing brackets
		named bool   // a name was written, its value comes next
	}
	step := func(x written, n int) written {
		steps := append(append([]int(nil), x.steps...), n)
		top := byte(0)
		if len(x.open) > 0 {
			top = x.open[len(x.open)-1]
		}
		if top == '}' && !x.named && n%5 != 0 {
			return written{N_Std_Json__writeName(x.w, strings.Repeat("k", n)), steps, x.open, true}
		}
		switch n % 5 {
		case 0:
			if top == ']' {
				return written{N_Std_Json__endArray(x.w), steps, x.open[:len(x.open)-1], false}
			} else if top == '}' && !x.named {
				return written{N_Std_Json__endObject(x.w), steps, x.open[:len(x.open)-1], false}
			}
			return written{N_Std_Json__writeNull(x.w), steps, x.open, false}
		case 1:
			return written{N_Std_Json__beginArray(x.w), steps, x.open + "]", false}
		case 2:
			return written{N_Std_Json__beginObject(x.w), steps, x.open + "}", false}
		default:
			return written{N_Std_Json__writeInt(x.w, int64(n)), steps, x.open, false}
		}
	}
	finish := func(x written) JSONWriter {
		for x.open != "" {
			x = step(x, 0)
		}
		return x.w
	}
	random := rand.New(rand.NewPCG(1, 2))
	for range 300 {
		for _, start := range []func() JSONWriter{func() JSONWriter { return textWriter(1) }, N_Std_Json__tapeWriter} {
			all := []written{step(written{w: start()}, 1)}
			for range 60 {
				from := all[random.IntN(len(all))]
				if from.open != "" {
					all = append(all, step(from, random.IntN(20)))
				}
			}
			for _, i := range random.Perm(len(all)) {
				alone := written{w: start()}
				for _, n := range all[i].steps {
					alone = step(alone, n)
				}
				got, want := finish(all[i]), finish(alone)
				if got.to.tape == nil {
					if a, b := writtenSoFar(got), writtenSoFar(want); a != b {
						t.Fatalf("steps %v: %s, alone %s", all[i].steps, a, b)
					}
				} else if a, b := got.to.tape.tokens[:got.n], want.to.tape.tokens; !reflect.DeepEqual(a, b) {
					t.Fatalf("steps %v: %v, alone %v", all[i].steps, a, b)
				}
			}
		}
	}
}

// FuzzJSON compares reading and writing with encoding/json.
func FuzzJSON(f *testing.F) {
	for _, s := range []string{
		`{"a":[1,2.5e3,-0,null,true,"x\n\u00e9\ud83d\ude00\ud800"],"a":{}}`, `[[],{}]`, `01`, `1.`, `-`, `1e5`, `"\u12"`, `"`, `{"a"}`, `[1,]`, ` 1 `,
		`"\ud83dx"`, `"\ud83d\u0041"`, `1E+2`, `tru`, "\"\x01\"", `1e999`, `12345678901234567890`,
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if !utf8.ValidString(s) || len(s) > 5000 {
			return // a Kelp string is valid; Go's nesting limit is 10000
		}
		var want any
		err := json.Unmarshal([]byte(s), &want)
		got, ok := parseAny(s)
		if ok != (err == nil) {
			t.Fatalf("%q: read: %v, encoding/json: %v", s, ok, err)
		}
		if !ok {
			return
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%q: got %#v, want %#v", s, got, want)
		}
		if back := treeAny(N_Std_Json__reader(writeAny(N_Std_Json__tapeWriter(), got))); !reflect.DeepEqual(back, want) {
			t.Fatalf("%q: by way of a tape %#v, want %#v", s, back, want)
		}
		for _, indent := range []int64{0, 2} {
			text := N_Std_Json__encoded(indent, func(w JSONWriter) JSONWriter { return writeAny(w, got) })
			var again any
			if err := json.Unmarshal([]byte(text), &again); err != nil || !reflect.DeepEqual(again, want) {
				t.Fatalf("%q is written as %q: %v", s, text, err)
			}
			if indent == 0 && strings.ContainsAny(text, "\n") {
				t.Fatalf("%q has a line break", text)
			}
		}
	})
}

func textWriter(indent int) JSONWriter { return JSONWriter{to: &jsonOutput{indent: indent}} }

func writtenSoFar(w JSONWriter) string { return string(w.to.b[:w.n]) }

// Texts written one inside another and at the same time do not share a buffer,
// and a finished one stays as it is.
func TestTextsKeepTheirBuffers(t *testing.T) {
	list := func(n int64) string {
		return N_Std_Json__encoded(0, func(w JSONWriter) JSONWriter {
			w = N_Std_Json__beginArray(w)
			for i := range n {
				inner := N_Std_Json__encoded(0, func(w JSONWriter) JSONWriter { return N_Std_Json__writeInt(w, i) })
				w = N_Std_Json__writeText(w, inner)
			}
			return N_Std_Json__endArray(w)
		})
	}
	want := map[int64]string{}
	for n := range int64(40) {
		want[n] = list(n)
	}
	if want[2] != `["0","1"]` {
		t.Fatal(want[2])
	}
	var all sync.WaitGroup
	for range 8 {
		all.Add(1)
		go func() {
			defer all.Done()
			for range 50 {
				for n, text := range want {
					if got := list(n); got != text {
						t.Errorf("%d: %s", n, got)
						return
					}
				}
			}
		}()
	}
	all.Wait()
}

// A value that is written twice from one writer keeps both apart.
func TestATextFromAnEarlierWriter(t *testing.T) {
	got := N_Std_Json__encoded(0, func(w JSONWriter) JSONWriter {
		w = N_Std_Json__beginArray(w)
		N_Std_Json__writeInt(w, 1)
		return N_Std_Json__endArray(N_Std_Json__writeInt(w, 2))
	})
	if got != "[2]" {
		t.Error(got)
	}
	if again := N_Std_Json__encoded(0, func(w JSONWriter) JSONWriter { return N_Std_Json__writeInt(w, 3) }); again != "3" || got != "[2]" {
		t.Errorf("%s, then %s", got, again)
	}
}

// What nobody asks for takes a token of 16 bytes for each value and nothing for its text,
// escapes or not.
func TestWhatIsNotAskedForIsNotBuilt(t *testing.T) {
	line := `{"type":"user","text":"` + strings.Repeat(`a line of a text\n\t`, 50_000) + `","lines":[` +
		strings.Repeat(`"one \"line\" of many that are not asked for either",`, 10_000) + `0.5],"uuid":"\u0061b"}`
	result := testing.Benchmark(func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			r := N_Std_Json__parse(line, 512).F0
			if at := N_Std_Json__member(r, "uuid", 1); N_Std_Json__text(N_Std_Json__at(r, at)) != "ab" {
				b.Fatal("not read")
			}
		}
	})
	if most := int64(len(line)) / 2; result.AllocedBytesPerOp() > most {
		t.Errorf("%d bytes for a line of %d, want at most %d", result.AllocedBytesPerOp(), len(line), most)
	}
}

// byteByByte is the plain way to write a string, which appendJSONString has to agree with.
func byteByByte(b []byte, s string) []byte {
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

func TestStringsAreEscapedAsByteByByte(t *testing.T) {
	same := func(s string) {
		if got, want := string(appendJSONString(nil, s)), string(byteByByte(nil, s)); got != want {
			t.Fatalf("%q: %s, want %s", s, got, want)
		}
	}
	// Every character, at every place of eight bytes and at the end.
	for r := rune(0); r <= utf8.MaxRune; r++ {
		if utf8.ValidRune(r) {
			at := strings.Repeat("a", int(r%8))
			same(at + string(r))
			same(at + string(r) + "a text that is long enough for eight at once")
		}
	}
	// What is escaped, and its neighbours, at all places of several times eight,
	// and around the length from which on eight bytes are looked at.
	for _, c := range []byte{0, 1, 0x1f, ' ', '!', '"', '#', '[', '\\', ']', 0x7f} {
		for before := range 42 {
			for after := range 42 {
				same(strings.Repeat("x", before) + string(rune(c)) + strings.Repeat("y", after))
			}
		}
	}
	random := rand.New(rand.NewPCG(3, 4))
	some := []rune("ab \"\\\n\t\r\x00\x1f\x7f\u0080жé\u2028\uffff😀")
	for range 100_000 {
		s := make([]rune, random.IntN(120))
		for i := range s {
			if s[i] = some[random.IntN(len(some))]; random.IntN(4) > 0 {
				s[i] = 'a' + rune(random.IntN(26))
			}
		}
		same(string(s))
	}
}
