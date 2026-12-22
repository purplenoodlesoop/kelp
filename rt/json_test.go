package rt

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

type jsonPair = struct {
	F0 string
	F1 any
}

// parseAny reads with _parse into the values encoding/json makes, and reports
// whether the text is JSON.
func parseAny(s string) (any, bool) {
	r := N_Std_Json__parse(s, 1<<30, any(nil), func(b bool) any { return b }, func(n int64) any { return float64(n) },
		func(f float64) any { return f }, func(s string) any { return s }, func(xs []any) any { return xs },
		func(ps []jsonPair) any {
			m := map[string]any{}
			for _, p := range ps {
				m[p.F0] = p.F1
			}
			return m
		})
	return r.F0, r.F1 == jsonOk
}

func writeAny(v any, indent int64) string {
	return N_Std_Json__write(v, indent, func(v any) (p jsonParts[any]) {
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
		for _, indent := range []int64{0, 2} {
			text := writeAny(got, indent)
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
