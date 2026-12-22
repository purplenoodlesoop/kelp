package rt

import "sync/atomic"

// Handlers that cross to another goroutine.
//
// A handler is a struct of Go functions made by the match that is written
// in some task. Three things change when a task or a function passed to Go
// uses it: its cells are shared, its arms run under the cancellation of the
// goroutine that performs the operation instead of the one the match was
// written in, and its match may have finished. So a context is rebound
// (Ctx.Rebind) wherever it crosses: every handler in it is replaced by a copy
// that checks for both and whose arms use rebound handlers in turn. Code that
// never crosses uses the handler as it was made and pays for none of this.

// Tasks is set, before main or any test starts, in a program that can run
// Kelp code in more than one goroutine: main or a test requires Async, or
// some module passes Go a function that performs effects. In other programs
// handlers carry nothing extra.
var Tasks bool

// Live says whether the match of a handler is still running.
type Live struct{ finished atomic.Bool }

// Enter returns the Live of a match that is about to run, or nil in a
// program without tasks.
func Enter() *Live {
	if !Tasks {
		return nil
	}
	return new(Live)
}

func (l *Live) finish() {
	if l != nil {
		l.finished.Store(true)
	}
}

// Within runs the computation of a match that no arm aborts.
func Within[B any](l *Live, body func() B) B {
	if l == nil {
		return body()
	}
	return finishing(l, body)
}

func finishing[B any](l *Live, body func() B) B {
	defer l.finish()
	return body()
}

// Shared is what a handler needs to cross. It is nil in a program without
// tasks.
type Shared struct {
	live *Live
	// again makes the handler anew with its arms bound to a; nil when they
	// use no handler from outside.
	again func(a *H_Async) any
	// orig is the handler a rebound copy was made from, and bound the
	// cancellation the copy checks: nil for a call from Go without a scope.
	orig  any
	bound *H_Async
}

// Shared returns the Shared of a new handler.
func (l *Live) Shared(again func(a *H_Async) any) *Shared {
	if l == nil {
		return nil
	}
	return &Shared{live: l, again: again}
}

// Check runs before every operation of a rebound handler of effect.
func (s *Shared) Check(effect string) {
	if s.bound != nil {
		s.bound.Check()
	}
	if s.live.finished.Load() {
		panic(&Error{Msg: "an operation of " + effect + " was performed after its handler had finished"})
	}
}

// Crossing starts the rebinding of handler h to a. It returns the Shared of
// the copy and the handler the copy calls, or false when h stays as it is.
func Crossing[H any](h *H, s *Shared, a *H_Async) (*Shared, *H, bool) {
	if s == nil || s.orig != nil && (a == nil || s.bound == a) {
		return nil, h, false
	}
	orig := h
	if s.orig != nil {
		orig = Unbox[*H](s.orig)
	}
	base := orig
	if s.again != nil {
		base = Unbox[*H](s.again(a))
	}
	return &Shared{live: s.live, again: s.again, orig: orig, bound: a}, base, true
}

type rebinder interface{ Rebind(a *H_Async) any }

// Rebind returns a handler for use under the cancellation of a.
func Rebind[H rebinder](h H, a *H_Async) H { return h.Rebind(a).(H) }

// Rebind returns the context with every handler rebound to a. With a nil a
// they keep their cancellation, and are only made safe to share.
func (c *Ctx) Rebind(a *H_Async) *Ctx {
	if c == nil {
		return nil
	}
	parent, h := c.parent.Rebind(a), c.h
	if r, ok := h.(rebinder); ok {
		h = r.Rebind(a)
	}
	return &Ctx{parent: parent, effect: c.effect, types: c.types, h: h}
}
