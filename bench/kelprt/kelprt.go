// Package kelprt stands in for the typed runtime of milestone 2: the
// dynamic environment for effect row tails, handler frames and abort, and
// the generic array natives used by development builds.
package kelprt

// Ctx is the dynamic environment of an effect row tail: the handlers of
// effects a row-polymorphic function does not name, looked up by effect key
// once per function entry (doc/typed-representation.md, "Effects").
// Functions whose rows are closed take typed handlers instead and never see
// a Ctx. The nil *Ctx is the empty environment.
type Ctx struct {
	parent *Ctx
	key    string
	h      any
}

// Push returns c extended with handler h for effect key.
func (c *Ctx) Push(key string, h any) *Ctx { return &Ctx{parent: c, key: key, h: h} }

// Get returns the innermost handler for key.
func Get[H any](c *Ctx, key string) H {
	for ; c != nil; c = c.parent {
		if c.key == key {
			return c.h.(H)
		}
	}
	panic("unhandled effect " + key)
}

// Frame identifies one execution of a handling match, for abort.
type Frame struct {
	aborting bool
	value    any
}

type abortSignal struct{ f *Frame }

// Abort unwinds to f's Handle, which returns v.
func Abort[R any](f *Frame, v R) {
	f.aborting, f.value = true, v
	panic(abortSignal{f})
}

// Handle runs body; an Abort of f makes it return the aborted value. Other
// panics are not recovered.
func Handle[R any](f *Frame, body func() R) (r R) {
	defer func() {
		if !f.aborting {
			return
		}
		x := recover()
		if a, ok := x.(abortSignal); ok && a.f == f {
			r = f.value.(R)
			return
		}
		panic(x)
	}()
	return body()
}

// Generic natives of development builds. Their function parameters are
// effect-polymorphic, so they take the row-tail environment and pass it on;
// a pure lambda receives and ignores it.

func ArrayMap[A, B any](ctx *Ctx, xs []A, fn func(*Ctx, A) B) []B {
	out := make([]B, len(xs))
	for i, x := range xs {
		out[i] = fn(ctx, x)
	}
	return out
}

func ArrayFilter[A any](ctx *Ctx, xs []A, keep func(*Ctx, A) bool) []A {
	out := make([]A, 0, len(xs))
	for _, x := range xs {
		if keep(ctx, x) {
			out = append(out, x)
		}
	}
	return out
}

func ArrayFold[A, B any](ctx *Ctx, xs []A, init B, fn func(*Ctx, B, A) B) B {
	acc := init
	for _, x := range xs {
		acc = fn(ctx, acc, x)
	}
	return acc
}

func ArrayLength[A any](xs []A) int64 { return int64(len(xs)) }

func ArrayGet[A any](xs []A, i int64) A { return xs[i] }

// Field is the evidence a development build passes for one label of an
// open record row: how to read and replace that field in the concrete
// record type R.
type Field[R, T any] struct {
	Get func(R) T
	Set func(R, T) R
}

// T2 is the tuple (a, b): a struct passed by value.
type T2[A, B any] struct {
	F0 A
	F1 B
}

// Unreachable is the end of a compiled match.
func Unreachable() { panic("kelp: no match arm matched") }

// IntFold is a row-polymorphic native used by the effects benchmark:
// intFold(Int n, b init, (b, Int) -> b fn) -> b folds fn over 0 .. n-1.
func IntFold[B any](ctx *Ctx, n int64, init B, fn func(*Ctx, B, int64) B) B {
	acc := init
	for i := int64(0); i < n; i++ {
		acc = fn(ctx, acc, i)
	}
	return acc
}
