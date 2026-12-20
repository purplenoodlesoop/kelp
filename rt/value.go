package rt

import (
	"sync"
	"sync/atomic"
)

// Lazy holds a top-level constant, computed on first use.
type Lazy[T any] struct {
	done atomic.Bool
	mu   sync.Mutex
	v    T
}

// Get returns the value, computing it with init on first use.
func (l *Lazy[T]) Get(init func() T) T {
	if l.done.Load() {
		return l.v
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.done.Load() {
		l.v = init()
		l.done.Store(true)
	}
	return l.v
}

// MapSlice converts every element of a slice; the emitter uses it to box
// and unbox arrays at the boundary of higher-kinded code.
func MapSlice[A, B any](xs []A, f func(A) B) []B {
	out := make([]B, len(xs))
	for i, x := range xs {
		out[i] = f(x)
	}
	return out
}

// Field is the evidence passed for one label of an open record row: how to
// read and replace that field in the concrete record type R.
type Field[R, T any] struct {
	Get func(R) T
	Set func(R, T) R
}
