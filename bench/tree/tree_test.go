package tree

import (
	"testing"

	"kelpbench/tree/dev"
	"kelpbench/tree/rel"
)

var (
	ins  = Keys(100000, 1)
	look = append(Keys(50000, 1), Keys(50000, 2)...)
	sink int32
)

func TestAgree(t *testing.T) {
	want := Workload(ins, look)
	if got := dev.V_count(dev.V_build(ins), look); got != want {
		t.Errorf("dev %d, want %d", got, want)
	}
	if got := rel.V_count(rel.V_build(ins), look); got != want {
		t.Errorf("rel %d, want %d", got, want)
	}
}

func BenchmarkDev(b *testing.B) {
	for i := 0; i < b.N; i++ {
		sink = dev.V_count(dev.V_build(ins), look)
	}
}

func BenchmarkRelease(b *testing.B) {
	for i := 0; i < b.N; i++ {
		sink = rel.V_count(rel.V_build(ins), look)
	}
}

func BenchmarkGo(b *testing.B) {
	for i := 0; i < b.N; i++ {
		sink = Workload(ins, look)
	}
}
