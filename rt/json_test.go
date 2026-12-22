package rt

import (
	"encoding/json"
	"math/rand/v2"
	"reflect"
	"strings"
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
		for _, start := range []func() JSONWriter{func() JSONWriter { return N_Std_Json__writer(1) }, N_Std_Json__tapeWriter} {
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
					if a, b := N_Std_Json__written(got), N_Std_Json__written(want); a != b {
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
			text := N_Std_Json__written(writeAny(N_Std_Json__writer(indent), got))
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
