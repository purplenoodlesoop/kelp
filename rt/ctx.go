package rt

import (
	"slices"
	"sort"
	"strings"
)

// Ctx is the dynamic environment of handlers: an immutable list, innermost
// first. It holds the handlers of the effects a function value or a row
// variable may perform; the nil *Ctx holds none.
type Ctx struct {
	parent *Ctx
	effect string
	types  string
	h      any
}

// Push returns c extended with a handler of effect. types is the text of the
// Kelp types the effect is for ("Std.Prelude.String" for Fail<String>), as the
// emitter writes it: equal texts are equal types.
func Push(c *Ctx, effect, types string, h any) *Ctx {
	return &Ctx{parent: c, effect: effect, types: types, h: h}
}

// Get returns the innermost handler of effect for the given types. Code that
// boxes some of those types may have pushed it with another Go type than H;
// it is then converted.
func Get[H any](c *Ctx, effect, types string) H {
	for ; c != nil; c = c.parent {
		if c.effect == effect && c.types == types {
			return Unbox[H](c.h)
		}
	}
	if types != "" {
		effect += "<" + types + ">"
	}
	panic(&Error{Msg: "unhandled effect " + effect})
}

// RowKey is the text of an effect row put together from the texts of labels
// and of other rows: every label once per occurrence, in order of text, with
// Go and Async at most once.
func RowKey(parts ...string) string {
	var labels []string
	for _, p := range parts {
		depth, start := 0, 0
		for i := 0; i <= len(p); i++ {
			if i == len(p) || p[i] == ',' && depth == 0 {
				if i > start {
					labels = append(labels, p[start:i])
				}
				start = i + 1
				continue
			}
			switch p[i] {
			case '(', '[', '{':
				depth++
			case ')', ']', '}':
				depth--
			}
		}
	}
	sort.Strings(labels)
	labels = slices.CompactFunc(labels, func(a, b string) bool {
		return a == b && (a == "Std.Prelude.Go" || a == "Std.Prelude.Async")
	})
	return strings.Join(labels, ",")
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
