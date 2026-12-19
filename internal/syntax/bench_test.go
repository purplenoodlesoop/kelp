package syntax

import (
	"bytes"
	"fmt"
	"testing"
)

// syntheticSource builds a realistic module of about the given number of
// lines, mixing every kind of declaration.
func syntheticSource(lines int) []byte {
	var b bytes.Buffer
	b.WriteString("import Std.Map as M\nimport Std.Option (Option, Some, None)\nimport go \"net/http\" as Http\n\n")
	for i := 0; bytes.Count(b.Bytes(), []byte("\n")) < lines; i++ {
		fmt.Fprintf(&b, `// Section %[1]d
export type Shape%[1]d<a> {
  Circle(Float radius),
  Rect(Float width, Float height),
  Tagged(a, String)
}

type Point%[1]d {
  Int x,
  Int y
}

export effect Store%[1]d {
  load(String key) -> Option<Int>,
  store(String key, Int value) -> Unit
}

export area%[1]d(Shape%[1]d<a> shape) -> Float {
  match shape {
    Circle(r) -> 3.14159 * r * r,
    Rect(w, h) -> w * h,
    else -> 0.0
  }
}

export { Store%[1]d, Fail<String> } total%[1]d(Array<Shape%[1]d<a>> shapes, String key) -> Int {
  n = match load(key) {
    Some(v) -> v,
    None -> 0
  }
  user = { id = key, count = n + 1, label = "total \"%[1]d\"\n" }
  next = { ...user, count = user.count * 2 }
  store(key, next.count)
  if next.count > 100 && !(n == 0) { fail("too big") } else { () }
  shapes |> M.size |> (k) -> k + n - -1
}

{ Show<a> } instance Show<Shape%[1]d<a>> {
  show(shape) {
    match shape {
      Circle(_) -> "circle",
      Rect(_, _) -> "rect",
      Tagged(x, _) -> show(x)
    }
  }
}

{ Test } total%[1]dWorks() -> Unit {
  result = match total%[1]d([Circle(1.0)], "k") {
    load(key) -> Some(1),
    store(key, value) -> (),
    fail(message) -> abort 0,
    else value -> value
  }
  assertEqual(4, result)
}

`, i)
	}
	return append(bytes.TrimRight(b.Bytes(), "\n"), '\n')
}

func BenchmarkParse(b *testing.B) {
	src := syntheticSource(2000)
	if _, ds := Parse("bench.kelp", src); len(ds) != 0 {
		b.Fatalf("synthetic source has diagnostics: %v", ds[0])
	}
	b.Logf("%d lines, %d bytes", bytes.Count(src, []byte("\n")), len(src))
	b.SetBytes(int64(len(src)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		Parse("bench.kelp", src)
	}
}

func BenchmarkLex(b *testing.B) {
	src := syntheticSource(2000)
	b.SetBytes(int64(len(src)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		Lex("bench.kelp", src)
	}
}

func BenchmarkParseImports(b *testing.B) {
	src := syntheticSource(2000)
	b.SetBytes(int64(len(src)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ParseImports("bench.kelp", src)
	}
}

func BenchmarkFormat(b *testing.B) {
	src := syntheticSource(2000)
	m, _ := Parse("bench.kelp", src)
	b.SetBytes(int64(len(src)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var out bytes.Buffer
		Format(&out, m)
	}
}

// TestSyntheticSource: the benchmark input parses cleanly and is already
// in canonical form.
func TestSyntheticSource(t *testing.T) {
	src := syntheticSource(200)
	m, ds := Parse("bench.kelp", src)
	if len(ds) != 0 {
		t.Fatal(formatDiags(ds))
	}
	if out := checkFormat(t, "bench.kelp", m); out != string(src) {
		t.Errorf("synthetic source is not canonical\n%s", firstDiff(string(src), out))
	}
}
