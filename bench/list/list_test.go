package list

import (
	"testing"

	"kelpbench/list/dev"
	"kelpbench/list/rel"
)

const n = 1000000

func TestAgree(t *testing.T) {
	want := SumSlice(n)
	for name, got := range map[string]int32{"dev": dev.V_listBench(n), "rel": rel.V_listBench(n), "linked": SumLinked(n)} {
		if got != want {
			t.Errorf("%s: %d, want %d", name, got, want)
		}
	}
}

var sink int32

func BenchmarkDev(b *testing.B) {
	for i := 0; i < b.N; i++ {
		sink = dev.V_listBench(n)
	}
}

func BenchmarkRelease(b *testing.B) {
	for i := 0; i < b.N; i++ {
		sink = rel.V_listBench(n)
	}
}

func BenchmarkGoSlice(b *testing.B) {
	for i := 0; i < b.N; i++ {
		sink = SumSlice(n)
	}
}

func BenchmarkGoLinked(b *testing.B) {
	for i := 0; i < b.N; i++ {
		sink = SumLinked(n)
	}
}
