package rt

import (
	"reflect"
	"strings"
)

// Ctx is the dynamic environment of handlers: an immutable list, innermost
// first, of (effect key, typed handler) pairs. It holds the handlers of
// the effects a function value or the tail of an open row may perform; the
// nil *Ctx holds none.
type Ctx struct {
	parent *Ctx
	key    string
	h      any
}

// Push returns c extended with handler h for effect key.
func Push(c *Ctx, key string, h any) *Ctx { return &Ctx{parent: c, key: key, h: h} }

// Get returns the innermost handler for an effect label: the first entry
// with the effect's key whose handler has type H. The handler's Go type
// carries the label's type arguments (*H_Fail[int32] for Fail<Int>), and
// the mapping of Kelp types to Go types is injective, so a row holding
// Fail<Int> and Fail<String> reaches the right one; among identical labels
// the innermost wins.
func Get[H any](c *Ctx, key string) H {
	for ; c != nil; c = c.parent {
		if c.key == key {
			if h, ok := c.h.(H); ok {
				return h
			}
		}
	}
	var zero H
	panic(&Error{Msg: "unhandled effect " + key + " " + strings.TrimPrefix(reflect.TypeOf(&zero).Elem().String(), "*")})
}

// Frame identifies one execution of a handling match whose clauses can
// abort.
type Frame struct {
	aborting bool
	value    any
}

type abortSignal struct{ f *Frame }

func (abortSignal) Error() string {
	return "abort reached no active handler (a handler clause escaped its match)"
}

// Abort unwinds to f's Handle, which returns v. It never returns; its type
// parameter lets emitted code use it where any type is expected.
func Abort[T any](f *Frame, v any) T {
	f.aborting, f.value = true, v
	panic(abortSignal{f})
}

// Handle runs body; an Abort of f makes it return the aborted value. It
// recovers only when an abort of f itself may be unwinding, so every other
// panic passes through untouched.
func Handle[R any](f *Frame, body func() R) (r R) {
	defer func() {
		if !f.aborting {
			return
		}
		x := recover()
		if x == nil {
			return
		}
		if a, ok := x.(abortSignal); ok && a.f == f {
			r = f.value.(R)
			return
		}
		panic(x)
	}()
	return body()
}
