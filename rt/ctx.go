package rt

import (
	"reflect"
	"strings"
)

// Ctx is the dynamic environment of handlers: an immutable list, innermost
// first, of (effect key, typed handler) pairs. It holds the handlers of
// the effects a function value or a row variable may perform; the nil *Ctx
// holds none.
type Ctx struct {
	parent *Ctx
	key    string
	h      any
}

// Push returns c extended with handler h for effect key.
func Push(c *Ctx, key string, h any) *Ctx { return &Ctx{parent: c, key: key, h: h} }

// Get returns the innermost handler for an effect label: the first entry
// with the effect's key whose handler has type H. The handler's Go type
// carries the label's type arguments (*H_Fail[int64] for Fail<Int>), so a row
// holding Fail<Int> and Fail<String> reaches the right one.
func Get[H any](c *Ctx, key string) H {
	for ; c != nil; c = c.parent {
		if c.key == key {
			if h, ok := c.h.(H); ok {
				return h
			}
		}
	}
	panic(&Error{Msg: "unhandled effect " + key + " " + strings.TrimPrefix(reflect.TypeFor[H]().String(), "*")})
}

// Frame identifies one execution of a handling match whose arms can abort,
// and carries the value they abort with.
type Frame[R any] struct {
	Value    R
	aborting bool
}

// Error describes an abort that no longer has a match to end.
func (f *Frame[R]) Error() string {
	return "abort reached no active handler (a handler arm escaped its match)"
}

func (f *Frame[R]) abortSignal() {}

// Abort unwinds to f's Handle and leaves v in f. It never returns; its type
// parameter lets emitted code use it where any type is expected.
func Abort[T, R any](f *Frame[R], v R) T {
	f.Value, f.aborting = v, true
	panic(f)
}

// Handle runs body and returns its result and true, or false after an Abort
// of f. It recovers only when an abort of f itself may be unwinding, so every
// other panic passes through untouched, its stack included.
func Handle[R, B any](f *Frame[R], body func() B) (result B, ok bool) {
	defer func() {
		if !f.aborting {
			return
		}
		f.aborting = false
		if x := recover(); x != nil && x != any(f) {
			panic(x)
		}
	}()
	return body(), true
}

// Next is what a function that tail-calls others returns besides its result:
// the call to make next, or nil when the result is final.
type Next[R any] func() (R, Next[R])
