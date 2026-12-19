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
	for i := 0; b.Len() == 0 || bytes.Count(b.Bytes(), []byte("\n")) < lines; i++ {
		fmt.Fprintf(&b, `// Section %[1]d
export data Shape%[1]d<a> { Circle(Float), Rect(Float, Float), Tagged(a, String) }

export effect Store%[1]d {
  load: (String) -> Option<Int>,
  store: (String, Int) -> Unit,
}

export area%[1]d: (Shape%[1]d<a>) -> Float
area%[1]d(s) = match s {
  Circle(r) => 3.14159 * r * r,
  Rect(w, h) => w * h,
  Tagged(_, name) => 0.0,
}

export total%[1]d: (Array<Shape%[1]d<a>>, String) -> Int ! {Store%[1]d, Fail<String>}
total%[1]d(xs, key) = {
  let n = match load(key) { Some(v) => v, None => 0 }
  let user = { id: key, count: n + 1, label: "total \"%[1]d\"\n" }
  let next = { ...user, count: user.count * 2 }
  store(key, next.count)
  if next.count > 100 && !(n == 0) { fail("too big") } else { () }
  xs |> M.size |> (k) => k + n - -1
}

instance Show<Shape%[1]d<a>> where Show<a> {
  show(s) = match s { Circle(_) => "circle", Rect(_, _) => "rect", Tagged(x, _) => show(x) },
}

test "total %[1]d" {
  let r = handle total%[1]d([Circle(1.0)], "k") {
    load(k) => Some(1),
    store(k, v) => (),
    fail(e) => abort 0,
    return(x) => x,
  }
  assert r == 4
}

`, i)
	}
	return b.Bytes()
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

func TestSyntheticSourceParses(t *testing.T) {
	src := syntheticSource(200)
	m, ds := Parse("bench.kelp", src)
	if len(ds) != 0 {
		t.Fatal(formatDiags(ds))
	}
	checkRoundTrip(t, "bench.kelp", m)
}
