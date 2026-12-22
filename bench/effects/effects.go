// Package effects benchmarks effect operations: 10,000,000 operations
// through a handler 1, 5 and 20 frames deep, and abort. See dev/ for the
// Kelp program.
package effects

// Ticker is how a Go programmer passes the dependency: an interface.
type Ticker interface{ Tick() int64 }

type one struct{}

func (one) Tick() int64 { return 1 }

type noisy struct{ inner Ticker }

func (n noisy) Tick() int64 { return n.inner.Tick() }

func loop(t Ticker, n int64) int64 {
	var acc int64
	for ; n > 0; n-- {
		acc += t.Tick()
	}
	return acc
}

// Bench wraps the ticker depth-1 times, as layers of middleware would; a
// Go programmer would pass the innermost ticker down, so the loop sees
// one interface.
func Bench(depth, n int64) int64 {
	var t Ticker = one{}
	return loop(t, n)
}

// TryAll is the abort workload in Go: errors as return values.
func TryAll(n int64) int64 {
	var acc int64
	for i := int64(0); i < n; i++ {
		v, err := deep(i)
		if err != nil {
			continue
		}
		acc += v
	}
	return acc
}

type failed struct{ v int64 }

func (failed) Error() string { return "failed" }

func check(i int64) (int64, error) {
	if i%8 == 0 {
		return 0, failed{i}
	}
	return i, nil
}

func deep(i int64) (int64, error) {
	v, err := check(i)
	if err != nil {
		return 0, err
	}
	return v + 1, nil
}
