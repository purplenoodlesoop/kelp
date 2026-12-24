package check

import (
	"kelp/internal/core"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// A Go slice that nobody but one call sees cannot change, so what is done to
// it needs no Go. That is so in two places, and only when the calls are
// written one inside the other:
//
//	Go.toBytes(Hex.DecodeString(text))        the slice is made by the call and read at once
//	Hex.EncodeToString(Go.fromBytes(bytes))   the slice is made for the call
//
// They combine: a slice that one Go function makes may be made for another.
//
// The first needs a function whose result is proved to be of its own making
// (GoFunc.PureFresh), the second one that is pure when its slices are copies.
type goSlices struct {
	// read is the call whose result is being read, pure the last such call
	// that was found to be pure.
	read, pure *syntax.Call
	// offered holds arguments for which a slice may be made. made holds those
	// that are one, whose requirement of Go waits for the call, with the Go
	// function that makes it, or nil for one of Std.Go.
	offered map[*syntax.Call]bool
	made    map[*syntax.Call]*types.GoFunc
	// first are the pure calls in front of a dot, Hex.DecodeString(text).toBytes(),
	// which are checked before it is known what reads them.
	first map[*syntax.Call]bool
}

var (
	sliceReaders = map[string]bool{"bytesToString": true, "toBytes": true, "bytesLength": true, "bytesGet": true,
		"sliceToArray": true, "sliceLength": true, "sliceGet": true}
	sliceMakers = map[string]bool{"stringToBytes": true, "fromBytes": true, "arrayToSlice": true}
)

// argCall is argument i of a call when it is a call itself, or nil.
func argCall(e *syntax.Call, i int) *syntax.Call {
	if i >= len(e.Args) {
		return nil
	}
	call, _ := stripParens(e.Args[i].Value).(*syntax.Call)
	return call
}

// stdGoName is the name of the function of Std.Go that fn is, or "".
func stdGoName(fn core.Expr) string {
	if g, ok := fn.(*core.Global); ok && g.Name.Module == types.GoModule {
		return g.Name.Name
	}
	return ""
}

// readsSlice prepares a call of fn whose argument may be a new slice. The
// result tells, once the argument is checked, whether it was one.
func (c *checker) readsSlice(fn core.Expr, e *syntax.Call) (fresh func() bool) {
	call := argCall(e, 0)
	if e.Dot != nil && call != nil {
		return func() bool { return c.slices.first[call] } // inferSubject
	}
	if call == nil || !sliceReaders[stdGoName(fn)] {
		return func() bool { return false }
	}
	outer := c.slices.read
	c.slices.read = call
	return func() bool {
		c.slices.read = outer
		return c.slices.pure == call
	}
}

// inferSubject checks what is in front of a dot.
func (c *checker) inferSubject(x *ctx, sel *syntax.Select) (core.Expr, types.Type) {
	call, ok := stripParens(sel.X).(*syntax.Call)
	if !ok || !sliceReaders[sel.Name] {
		return c.infer(x, sel.X)
	}
	outer := c.slices.read
	c.slices.read = call
	ce, t := c.infer(x, sel.X)
	c.slices.read = outer
	if c.slices.pure == call {
		if c.slices.first == nil {
			c.slices.first = map[*syntax.Call]bool{}
		}
		c.slices.first[call] = true
	}
	return ce, t
}

// notRead adds the requirement of Go of a slice in front of a dot after which
// stands no function of Std.Go that reads it.
func (c *checker) notRead(x *ctx, e *syntax.Call, ent *valueEnt) {
	call := argCall(e, 0)
	if c.slices.first[call] && !(ent.kind == valGlobal && ent.q.Module == types.GoModule) {
		delete(c.slices.first, call)
		c.effects(x, call.Span(), c.goRow(nil))
	}
}

// offerSlice says that a slice made by call would be seen only by the Go
// function that it is an argument of.
func (c *checker) offerSlice(call *syntax.Call) {
	if call == nil {
		return
	}
	if c.slices.offered == nil {
		c.slices.offered, c.slices.made = map[*syntax.Call]bool{}, map[*syntax.Call]*types.GoFunc{}
	}
	c.slices.offered[call] = true
}

// makesSlice reports whether e, a call of fn, makes a slice where one is
// offered. Its requirement of Go is then up to goCalled.
func (c *checker) makesSlice(fn core.Expr, e *syntax.Call) bool {
	at := e
	if e.Dot != nil {
		at = e.Dot
	}
	if !c.slices.offered[at] || !sliceMakers[stdGoName(fn)] {
		return false
	}
	c.slices.made[at] = nil
	return true
}

// goSlicesKept adds the requirement of Go of the slices made for a call that
// turned out not to be pure.
func (c *checker) goSlicesKept(x *ctx, e *syntax.Call) {
	for i := range e.Args {
		call := argCall(e, i)
		if fn, ok := c.slices.made[call]; ok {
			if fn != nil {
				fn.Pure = false
			}
			c.effects(x, call.Span(), c.goRow(nil))
		}
	}
}
