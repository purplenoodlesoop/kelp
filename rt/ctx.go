package rt

import (
	"strconv"
	"sync/atomic"
)

// Ctx is the effect context passed as the first argument of every Kelp
// function. It is an immutable linked list of handler frames, innermost
// first; the nil *Ctx is the root context, which handles nothing.
//
// A handler frame is a *Ctx node: NewFrame creates it with the context the
// handle expression is written in as its parent, On registers the clauses
// of each handled effect, and Handle runs the body under it. The node's
// pointer is the frame identity that Abort unwinds to, so nested and
// recursive handlers of the same effect are distinct.
type Ctx struct {
	parent *Ctx
	// The first handled effect is stored inline; a handle expression
	// handling several effects keeps the others in more.
	has     bool
	effect  string
	clauses []any
	more    []handler
	// aborting is set by Abort just before it panics, so that Handle
	// recovers only when an abort of this very frame may be unwinding and
	// lets every other panic pass through untouched.
	aborting atomic.Bool
}

type handler struct {
	effect  string
	clauses []any
}

// NewFrame returns a new handler frame whose clauses run in outer, the
// context where the handle expression is written.
func NewFrame(outer *Ctx) *Ctx { return &Ctx{parent: outer} }

// On registers the clauses for one effect, identified by its canonical
// QName string, in operation index order. Each clause is a Kelp function
// value whose arity is the operation's; it is called with the frame's
// outer context. On must be called before Handle and returns the frame.
func (f *Ctx) On(effect string, clauses ...any) *Ctx {
	if !f.has {
		f.has, f.effect, f.clauses = true, effect, clauses
		return f
	}
	f.more = append(f.more, handler{effect, clauses})
	return f
}

// Outer returns the context a frame's clauses run in.
func (f *Ctx) Outer() *Ctx { return f.parent }

// Handle runs body under the frame and returns its value, transformed by
// ret (called with the outer context) when ret is not nil. An Abort
// naming this frame, raised in a clause during body or ret, makes Handle
// return the aborted value instead. Any other panic passes through
// unchanged.
func (f *Ctx) Handle(body func(*Ctx) any, ret func(*Ctx, any) any) (result any) {
	defer func() {
		if !f.aborting.Load() {
			return
		}
		r := recover()
		if r == nil {
			return
		}
		if a, ok := r.(*abortSignal); ok && a.frame == f {
			result = a.value
			return
		}
		panic(r)
	}()
	result = body(f)
	if ret != nil {
		result = ret(f.parent, result)
	}
	return result
}

// abortSignal is the panic value of Abort.
type abortSignal struct {
	frame *Ctx
	value any
}

func (a *abortSignal) Error() string {
	return "abort reached no active handler (a handler clause escaped its handle expression)"
}

// Abort abandons the computation of frame's Handle, which then returns
// value. It never returns; its result type lets emitted code use it as an
// expression.
func Abort(frame *Ctx, value any) any {
	frame.aborting.Store(true)
	panic(&abortSignal{frame: frame, value: value})
}

// Lookup finds the innermost frame handling effect and returns the
// context its clauses run in and clause op. It panics with an *Error when
// no frame handles the effect, which the checker makes unreachable.
func Lookup(ctx *Ctx, effect string, op int) (*Ctx, any) {
	for f := ctx; f != nil; f = f.parent {
		if f.has && f.effect == effect {
			return f.parent, f.clauses[op]
		}
		for i := range f.more {
			if f.more[i].effect == effect {
				return f.parent, f.more[i].clauses[op]
			}
		}
	}
	panic(&Error{Msg: "unhandled effect " + effect + " (operation " + strconv.Itoa(op) + ")"})
}

// Perform0 calls operation op of effect, of arity 0, in ctx.
func Perform0(ctx *Ctx, effect string, op int) any {
	outer, c := Lookup(ctx, effect, op)
	return c.(func(*Ctx) any)(outer)
}

// Perform1 calls operation op of effect, of arity 1, in ctx.
func Perform1(ctx *Ctx, effect string, op int, a any) any {
	outer, c := Lookup(ctx, effect, op)
	return c.(func(*Ctx, any) any)(outer, a)
}

// Perform2 calls operation op of effect, of arity 2, in ctx.
func Perform2(ctx *Ctx, effect string, op int, a, b any) any {
	outer, c := Lookup(ctx, effect, op)
	return c.(func(*Ctx, any, any) any)(outer, a, b)
}

// Perform3 calls operation op of effect, of arity 3, in ctx.
func Perform3(ctx *Ctx, effect string, op int, a, b, c any) any {
	outer, cl := Lookup(ctx, effect, op)
	return cl.(func(*Ctx, any, any, any) any)(outer, a, b, c)
}
