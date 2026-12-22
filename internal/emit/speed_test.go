package emit

import "testing"

// BenchmarkEmitPrelude measures the emitter itself on the largest module of
// the standard library.
func BenchmarkEmitPrelude(b *testing.B) {
	loadStd()
	if stdErr != "" {
		b.Fatal(stdErr)
	}
	for i := 0; i < b.N; i++ {
		if _, err := Module(stdCore["Std.Prelude"], opts()); err != nil {
			b.Fatal(err)
		}
	}
}
