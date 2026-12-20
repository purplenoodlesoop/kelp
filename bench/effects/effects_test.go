package effects

import (
	"fmt"
	"testing"

	"kelpbench/effects/dev"
	"kelpbench/effects/rel"
)

const ops = 10000000
const tries = 100000

var sink int32

func TestAgree(t *testing.T) {
	for _, d := range []int32{1, 5, 20} {
		if dev.V_effectBench(d, 1000) != 1000 || dev.V_effectBenchFold(d, 1000) != 1000 || rel.V_effectBench(d, 1000) != 1000 {
			t.Errorf("depth %d", d)
		}
	}
	if a, b, c := dev.V_tryAll(tries), rel.V_tryAll(tries), TryAll(tries); a != c || b != c {
		t.Errorf("tryAll %d %d, want %d", a, b, c)
	}
}

func BenchmarkTick(b *testing.B) {
	for _, d := range []int32{1, 5, 20} {
		b.Run(fmt.Sprintf("depth%d/dev", d), func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				sink = dev.V_effectBench(d, ops)
			}
		})
		b.Run(fmt.Sprintf("depth%d/dev-rowtail", d), func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				sink = dev.V_effectBenchFold(d, ops)
			}
		})
		b.Run(fmt.Sprintf("depth%d/release", d), func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				sink = rel.V_effectBench(d, ops)
			}
		})
		b.Run(fmt.Sprintf("depth%d/go", d), func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				sink = Bench(d, ops)
			}
		})
	}
}

func BenchmarkTry(b *testing.B) {
	b.Run("dev", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			sink = dev.V_tryAll(tries)
		}
	})
	b.Run("release", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			sink = rel.V_tryAll(tries)
		}
	})
	b.Run("go", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			sink = TryAll(tries)
		}
	})
}
