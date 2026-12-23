package rt

import (
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"unsafe"
)

// Ctx is the dynamic environment of handlers: an immutable list, innermost
// first. It holds the handlers of the effects a function value or a row
// variable may perform; the nil *Ctx holds none.
type Ctx struct {
	parent *Ctx
	effect string
	types  string
	h      any
	// cross is set instead of a handler where the context crosses (share.go).
	cross *crossing
	// shared says that this link and those further out were made safe for
	// other goroutines.
	shared bool
}

// Push returns c extended with a handler of effect. types is the text of the
// Kelp types the effect is for ("Std.Prelude.String" for Fail<String>), as the
// emitter writes it: equal texts are equal types.
func Push(c *Ctx, effect, types string, h any) *Ctx {
	return &Ctx{parent: c, effect: effect, types: types, h: h}
}

// same is a == b, quick where the two are one constant, as the texts of an
// effect in the program almost always are.
func same(a, b string) bool {
	return len(a) == len(b) && (unsafe.StringData(a) == unsafe.StringData(b) || a == b)
}

// Get returns the innermost handler of effect for the given types. Code that
// boxes some of those types may have pushed it with another Go type than H;
// it is then converted.
func Get[H any](c *Ctx, effect, types string) H {
	h := c.find(effect, types)
	if h == nil {
		if types != "" {
			effect += "<" + types + ">"
		}
		panic(&Error{Msg: "unhandled effect " + effect})
	}
	return Unbox[H](h)
}

// find returns the innermost handler of effect, or nil.
func (c *Ctx) find(effect, types string) any {
	for ; c != nil; c = c.parent {
		if c.cross != nil {
			return c.findCrossed(effect, types)
		}
		if same(c.effect, effect) && same(c.types, types) {
			return c.h
		}
	}
	return nil
}

// Without returns c without the innermost handler of effect for the given
// types. Code that handles an effect itself passes it on where the effects of
// a row variable are asked for, which are for handlers further out.
func Without(c *Ctx, effect, types string) *Ctx {
	switch {
	case c == nil:
		return nil
	case c.cross != nil:
		return c.crossedWithout(effect, types)
	case c.effect == effect && c.types == types:
		return c.parent
	}
	rest := Without(c.parent, effect, types)
	if rest == c.parent {
		return c
	}
	return &Ctx{parent: rest, effect: c.effect, types: c.types, h: c.h, shared: c.shared}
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

// A key with fields is the text of a record type, and after it, where Each<f, a>
// has to find them, its fields: the mark, then for each the label, the length
// of the text of its type, and that text.
const fieldsMark = "\x01"

// FieldsKey is the key with fields of a type, given its text and then the label
// and the text of the type of each field, in order of label.
func FieldsKey(key string, fields ...string) string {
	var b strings.Builder
	b.WriteString(key + fieldsMark)
	for i := 0; i+1 < len(fields); i += 2 {
		b.WriteString(fields[i] + ":" + strconv.Itoa(len(fields[i+1])) + ":" + fields[i+1])
	}
	return b.String()
}

// TypeKey is the text of the type that a key with fields is for.
func TypeKey(key string) string {
	key, _, _ = strings.Cut(key, fieldsMark)
	return key
}

// EachKey is the key with fields of Each<f, a>, given the text of f and the key
// with fields of a: that of the record it is. Where the fields of a are not
// known, nothing outside can tell what a stands for, and the text says so.
func EachKey(f, of string) string {
	_, rest, known := strings.Cut(of, fieldsMark)
	if !known {
		return "Each(" + f + "," + of + ")"
	}
	record := "{"
	var fields []string
	for rest != "" {
		label, after, _ := strings.Cut(rest, ":")
		size, after, _ := strings.Cut(after, ":")
		n, _ := strconv.Atoi(size)
		t := f + "(" + after[:n] + ")"
		fields = append(fields, label, t)
		record += label + ":" + t + ","
		rest = after[n:]
	}
	return FieldsKey(record+"}", fields...)
}

// Frame identifies one execution of a handling match whose arms can abort,
// and carries what they abort with.
type Frame[R any] struct {
	Value R
	// later is set instead of Value when that is computed after unwinding.
	later *later
	live  Live
	// aborted is set once there has been an abort of the frame.
	aborted atomic.Bool
}

// Framed is a frame allocated together with a handler of its match.
type Framed[R, H any] struct {
	Frame   Frame[R]
	Handler H
}

// later says which value an abort has and holds the variables it needs.
type later struct {
	sel  int
	vars any
}

// Sel returns the number of the value to compute after an abort, 0 for none.
func (f *Frame[R]) Sel() int {
	if f.later == nil {
		return 0
	}
	return f.later.sel
}

// Vars returns the variables that value needs.
func (f *Frame[R]) Vars() any { return f.later.vars }

// Enter is the package's Enter for the match of the frame.
func (f *Frame[R]) Enter() *Live {
	if !Tasks {
		return nil
	}
	return &f.live
}

const strayAbort = "abort reached no active handler (a handler arm escaped its match)"

// Error describes an abort that no longer has a match to end.
func (f *Frame[R]) Error() string { return strayAbort }
func (f *Frame[R]) abortSignal()  {}
func (f *Frame[R]) dead() bool    { return f.live.finished.Load() }

// aborted is an abort of frame f in a program with tasks. Several tasks may
// abort to one match, and the abort of all but one is dropped, so each carries
// its own value instead of leaving it in the frame.
type aborted[R any] struct {
	f     *Frame[R]
	value R
	later *later
}

func (a *aborted[R]) Error() string { return strayAbort }
func (a *aborted[R]) abortSignal()  {}
func (a *aborted[R]) dead() bool    { return a.f.dead() }

// Abort unwinds to f's Handle and leaves v in f. It never returns; its type
// parameter lets emitted code use it where any type is expected.
func Abort[T, R any](f *Frame[R], v R) T {
	first := !f.aborted.Swap(true)
	if Tasks {
		panic(&aborted[R]{f: f, value: v})
	}
	if first { // a release after an abort may abort as well: the first goes on
		f.Value = v
	}
	panic(f)
}

// AbortLater is Abort with a value that is computed after unwinding.
func AbortLater[T, R any](f *Frame[R], sel int, vars any) T {
	first := !f.aborted.Swap(true)
	l := &later{sel, vars}
	if Tasks {
		panic(&aborted[R]{f: f, later: l})
	}
	if first {
		f.later = l
	}
	panic(f)
}

// Handle runs body and returns its result and true, or false after an Abort
// of f. It recovers only when an abort of f itself may be unwinding, so every
// other panic passes through untouched, its stack included.
func Handle[R, B any](f *Frame[R], body func() B) (result B, ok bool) {
	defer func() {
		if Tasks {
			f.live.finish()
		}
		if !f.aborted.Load() {
			return
		}
		switch x := recover().(type) {
		case nil:
		case *Frame[R]:
			if x != f {
				panic(x)
			}
		case *aborted[R]:
			if x.f != f {
				panic(x)
			}
			f.Value, f.later = x.value, x.later
		default:
			panic(kept(x))
		}
	}()
	return body(), true
}

// Next is what a function that tail-calls others returns besides its result:
// the call to make next, or nil when the result is final.
type Next[R any] func() (R, Next[R])
