package records

import (
	"testing"

	"kelpbench/records/dev"
	"kelpbench/records/rel"
)

const n = 10000
const steps = 10

var (
	items = Items(n)
	sinkF float64
	sinkS []Item
)

func TestAgree(t *testing.T) {
	want := Pipeline(items)
	for name, got := range map[string]float64{"dev": dev.V_pipeline(items), "devRow": dev.V_pipelineRow(items), "rel": rel.V_pipeline(items)} {
		if got != want {
			t.Errorf("%s %v, want %v", name, got, want)
		}
	}
	w := Simulate(Items(n), steps)
	for name, got := range map[string][]Item{"dev": dev.V_simulate(Items(n), steps), "copy": rel.V_simulateCopy(Items(n), steps), "inplace": rel.V_simulateInPlace(Items(n), steps)} {
		for i := range w {
			if got[i] != w[i] {
				t.Fatalf("%s: item %d differs", name, i)
			}
		}
	}
}

func BenchmarkPipelineDev(b *testing.B) {
	for i := 0; i < b.N; i++ {
		sinkF = dev.V_pipeline(items)
	}
}

func BenchmarkPipelineDevOpenRow(b *testing.B) {
	for i := 0; i < b.N; i++ {
		sinkF = dev.V_pipelineRow(items)
	}
}

func BenchmarkPipelineReleaseFused(b *testing.B) {
	for i := 0; i < b.N; i++ {
		sinkF = rel.V_pipeline(items)
	}
}

func BenchmarkPipelineGo(b *testing.B) {
	for i := 0; i < b.N; i++ {
		sinkF = Pipeline(items)
	}
}

// The simulate benchmarks build their input each time, so that it is
// unique and every version starts from the same state.

func BenchmarkSimulateDev(b *testing.B) {
	for i := 0; i < b.N; i++ {
		sinkS = dev.V_simulate(Items(n), steps)
	}
}

func BenchmarkSimulateReleaseCopy(b *testing.B) {
	for i := 0; i < b.N; i++ {
		sinkS = rel.V_simulateCopy(Items(n), steps)
	}
}

func BenchmarkSimulateReleaseInPlace(b *testing.B) {
	for i := 0; i < b.N; i++ {
		sinkS = rel.V_simulateInPlace(Items(n), steps)
	}
}

func BenchmarkSimulateGo(b *testing.B) {
	for i := 0; i < b.N; i++ {
		sinkS = Simulate(Items(n), steps)
	}
}
