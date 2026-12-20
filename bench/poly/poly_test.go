package poly

import (
	"testing"

	"kelpbench/poly/dev"
	"kelpbench/poly/devgen"
	"kelpbench/poly/rel"
	"kelpbench/std"
)

const n = 10000

var (
	ints = func() []int32 {
		x := make([]int32, n)
		for i := range x {
			x[i] = int32(i)
		}
		return x
	}()
	floats = func() []float64 {
		x := make([]float64, n)
		for i := range x {
			x[i] = float64(i) / 2
		}
		return x
	}()
	sinkI int32
	sinkF float64
	sinkA []int32
	sinkO std.Option[int32]
)

func TestAgree(t *testing.T) {
	if a, b, c, d := dev.V_sumInts(ints), devgen.V_sumInts(ints), rel.V_sumAll_Int(ints), Sum(ints); a != d || b != d || c != d {
		t.Errorf("sum ints %d %d %d, want %d", a, b, c, d)
	}
	if a, b, c := dev.V_sumFloats(floats), devgen.V_sumFloats(floats), rel.V_sumAll_Float(floats); a != Sum(floats) || b != a || c != a {
		t.Errorf("sum floats")
	}
	w := IncAll(ints)
	for _, got := range [][]int32{dev.V_incArray(ints), rel.V_incAll_Array(ints)} {
		for i := range w {
			if got[i] != w[i] {
				t.Fatal("incAll")
			}
		}
	}
	o := std.Option[int32]{Tag: 0, Some_0: 41}
	if dev.V_incOption(o) != rel.V_incAll_Option(o) || rel.V_incAll_Option(o).Some_0 != 42 {
		t.Error("incOption")
	}
}

func BenchmarkSumIntDict(b *testing.B) {
	for i := 0; i < b.N; i++ {
		sinkI = dev.V_sumInts(ints)
	}
}

func BenchmarkSumIntGenerics(b *testing.B) {
	for i := 0; i < b.N; i++ {
		sinkI = devgen.V_sumInts(ints)
	}
}

func BenchmarkSumIntGenericsLoop(b *testing.B) {
	for i := 0; i < b.N; i++ {
		sinkI = devgen.V_sumIntsLoop(ints)
	}
}

func BenchmarkSumIntSpecialized(b *testing.B) {
	for i := 0; i < b.N; i++ {
		sinkI = rel.V_sumAll_Int(ints)
	}
}

func BenchmarkSumIntGo(b *testing.B) {
	for i := 0; i < b.N; i++ {
		sinkI = Sum(ints)
	}
}

func BenchmarkSumFloatDict(b *testing.B) {
	for i := 0; i < b.N; i++ {
		sinkF = dev.V_sumFloats(floats)
	}
}

func BenchmarkSumFloatSpecialized(b *testing.B) {
	for i := 0; i < b.N; i++ {
		sinkF = rel.V_sumAll_Float(floats)
	}
}

func BenchmarkSumFloatGo(b *testing.B) {
	for i := 0; i < b.N; i++ {
		sinkF = Sum(floats)
	}
}

func BenchmarkMapArrayBoxed(b *testing.B) {
	for i := 0; i < b.N; i++ {
		sinkA = dev.V_incArray(ints)
	}
}

func BenchmarkMapArraySpecialized(b *testing.B) {
	for i := 0; i < b.N; i++ {
		sinkA = rel.V_incAll_Array(ints)
	}
}

func BenchmarkMapArrayGo(b *testing.B) {
	for i := 0; i < b.N; i++ {
		sinkA = IncAll(ints)
	}
}

func BenchmarkMapOptionBoxed(b *testing.B) {
	o := std.Option[int32]{Tag: 0, Some_0: 41}
	for i := 0; i < b.N; i++ {
		sinkO = dev.V_incOption(o)
	}
}

func BenchmarkMapOptionSpecialized(b *testing.B) {
	o := std.Option[int32]{Tag: 0, Some_0: 41}
	for i := 0; i < b.N; i++ {
		sinkO = rel.V_incAll_Option(o)
	}
}
