package pipeline

import (
	"testing"

	"kelpbench/pipeline/dev"
	"kelpbench/pipeline/rel"
)

var (
	inputs = Inputs(10000, 1000)
	table  = Table(1000)
	sink   int64
)

func TestAgree(t *testing.T) {
	want := Total(inputs, table)
	if got := dev.V_total(inputs, table); got != want {
		t.Errorf("dev %d, want %d", got, want)
	}
	if got := rel.V_total(inputs, table); got != want {
		t.Errorf("rel %d, want %d", got, want)
	}
}

func BenchmarkDev(b *testing.B) {
	for i := 0; i < b.N; i++ {
		sink = dev.V_total(inputs, table)
	}
}

func BenchmarkRelease(b *testing.B) {
	for i := 0; i < b.N; i++ {
		sink = rel.V_total(inputs, table)
	}
}

func BenchmarkGo(b *testing.B) {
	for i := 0; i < b.N; i++ {
		sink = Total(inputs, table)
	}
}
