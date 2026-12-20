package layout

import (
	"fmt"
	"testing"
)

var sinkI int
var sinkF float64
var sinkI32 int32

const N = 1024

func BenchmarkEnum(b *testing.B) {
	b.Run("int", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			sinkI += weightInt(mkColorInt(i))
		}
	})
	b.Run("iface", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			sinkI += weightIface(mkColorIface(i))
		}
	})
	b.Run("ptr", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			sinkI += weightPtr(mkColorPtr(i))
		}
	})
	b.Run("int-array", func(b *testing.B) {
		xs := make([]ColorInt, N)
		for i := 0; i < b.N; i++ {
			for j := range xs {
				xs[j] = ColorInt(j % 3)
			}
			for _, c := range xs {
				sinkI += weightInt(c)
			}
		}
	})
	b.Run("iface-array", func(b *testing.B) {
		xs := make([]ColorIface, N)
		vs := [3]ColorIface{RedV{}, GreenV{}, BlueV{}}
		for i := 0; i < b.N; i++ {
			for j := range xs {
				xs[j] = vs[j%3]
			}
			for _, c := range xs {
				sinkI += weightIface(c)
			}
		}
	})
}

func BenchmarkShape(b *testing.B) {
	b.Run("iface", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			sinkF += areaIface(mkShapeIface(i))
		}
	})
	b.Run("value", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			sinkF += area(mkShape(i))
		}
	})
	b.Run("ptr", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			sinkF += areaPtr(mkShapePtr(i))
		}
	})
	b.Run("iface-array", func(b *testing.B) {
		xs := make([]ShapeIface, N)
		for i := 0; i < b.N; i++ {
			for j := range xs {
				xs[j] = mkShapeIface(j)
			}
			for _, s := range xs {
				sinkF += areaIface(s)
			}
		}
	})
	b.Run("value-array", func(b *testing.B) {
		xs := make([]Shape, N)
		for i := 0; i < b.N; i++ {
			for j := range xs {
				xs[j] = mkShape(j)
			}
			for _, s := range xs {
				sinkF += area(s)
			}
		}
	})
	b.Run("ptr-array", func(b *testing.B) {
		xs := make([]*Shape, N)
		for i := 0; i < b.N; i++ {
			for j := range xs {
				xs[j] = mkShapePtr(j)
			}
			for _, s := range xs {
				sinkF += areaPtr(s)
			}
		}
	})
}

func sweep[P any](b *testing.B, p P) {
	var probe Tagged[P]
	size := fmt.Sprintf("%dB", sizeOf(probe))
	b.Run(size+"/value", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			sinkI += useVal(mkVal(i, p))
		}
	})
	b.Run(size+"/ptr", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			sinkI += usePtr(mkPtr(i, p))
		}
	})
	b.Run(size+"/value-relay8", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			sinkI += relayVal(mkVal(i, p), 8)
		}
	})
	b.Run(size+"/ptr-relay8", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			sinkI += relayPtr(mkPtr(i, p), 8)
		}
	})
	b.Run(size+"/value-array", func(b *testing.B) {
		xs := make([]Tagged[P], N)
		for i := 0; i < b.N; i++ {
			for j := range xs {
				xs[j] = mkVal(j, p)
			}
			for j := range xs {
				sinkI += int(xs[j].Tag)
			}
		}
	})
	b.Run(size+"/ptr-array", func(b *testing.B) {
		xs := make([]*Tagged[P], N)
		for i := 0; i < b.N; i++ {
			for j := range xs {
				xs[j] = mkPtr(j, p)
			}
			for j := range xs {
				sinkI += int(xs[j].Tag)
			}
		}
	})
}

func BenchmarkSize(b *testing.B) {
	sweep(b, [1]float64{1})
	sweep(b, [3]float64{1})
	sweep(b, [7]float64{1})
	sweep(b, [15]float64{1})
	sweep(b, [31]float64{1})
	sweep(b, [63]float64{1})
}

func BenchmarkRecursiveNil(b *testing.B) {
	ln, lt := BuildNil(N*N), BuildTag(N*N)
	b.Run("nil/traverse", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			sinkI32 += SumNil(ln)
		}
	})
	b.Run("tag/traverse", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			sinkI32 += SumTag(lt)
		}
	})
	b.Run("nil/build", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			sinkI32 += BuildNil(N).Head
		}
	})
	b.Run("tag/build", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			sinkI32 += BuildTag(N).Head
		}
	})
}

func BenchmarkOptionPtr(b *testing.B) {
	t := make([]*Acct, N)
	for i := range t {
		t[i] = &Acct{int64(i)}
	}
	b.Run("nilable", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if a := findNilable(t, i%(2*N)); a != nil {
				sinkI += int(a.Balance)
			}
		}
	})
	b.Run("struct", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if o := findStruct(t, i%(2*N)); o.Tag == 0 {
				sinkI += int(o.Some_0.Balance)
			}
		}
	})
	b.Run("iface", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if o := findIface(t, i%(2*N)); o != nil {
				sinkI += int(o.(*Acct).Balance)
			}
		}
	})
}
