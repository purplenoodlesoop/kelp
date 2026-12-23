package rt

import "sync/atomic"

// Handlers that cross to another goroutine.
//
// A handler is a struct of Go functions made by the match that is written
// in some task. Three things change when a task or a function passed to Go
// uses it: its cells are shared, its arms run under the cancellation of the
// goroutine that performs the operation instead of the one the match was
// written in, and its match may have finished. So the new user gets a copy
// that checks for both and whose arms use rebound handlers in turn. Code that
// never crosses uses the handler as it was made and pays for none of this.
//
// A context that crosses (Ctx.crossTo) gets a link that says so, a crossing.
// The cells of all handlers it reaches are shared then, before the other
// goroutine starts; a copy of a handler is made when it is looked up past the
// crossing. doc/decisions-emit.md, "Handlers that cross", has the reasons.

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
	// shared says that the handler, and those its arms use, were made safe for
	// other goroutines. Only one goroutine knows a handler where it is not set.
	shared bool
}

// sharing stands for a cancellation where a handler is asked to become safe
// for other goroutines and not to be copied.
var sharing = new(H_Async)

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
	if a == sharing {
		if s != nil && !s.shared {
			s.shared = true
			if s.again != nil {
				s.again(sharing)
			}
		}
		return nil, h, false
	}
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
	return &Shared{live: s.live, again: s.again, orig: orig, bound: a, shared: true}, base, true
}

type rebinder interface{ Rebind(a *H_Async) any }

// Rebind returns a handler for use under the cancellation of a.
func Rebind[H rebinder](h H, a *H_Async) H { return h.Rebind(a).(H) }

// crossing is a link of a context where its handlers come to another user.
type crossing struct {
	// a is the cancellation of the user, nil for a call from Go without a
	// scope: a handler then keeps the one it has.
	a *H_Async
	// async is the handler of Async for the user, nil when it is found further
	// out.
	async *H_Async
	// bound are the handlers rebound so far.
	bound atomic.Pointer[bound]
	// parts are the contexts without one of the handlers made so far.
	parts atomic.Pointer[part]
}

type bound struct {
	next          *bound
	effect, types string
	h             any
}

type part struct {
	next          *part
	effect, types string
	ctx           *Ctx
}

// Rebind returns the context for use under the cancellation of a. With a nil
// a handlers keep their cancellation, and are only made safe to share.
func (c *Ctx) Rebind(a *H_Async) *Ctx {
	if a == sharing {
		c.share()
		return c
	}
	return c.crossTo(a, nil)
}

// crossTo returns c with a crossing. Neighbouring crossings become one, as the
// inner one counts, and handlers of Async that async hides are left out.
func (c *Ctx) crossTo(a, async *H_Async) *Ctx { return c.crossIn(new(link), a, async) }

// link is a link of a context with its crossing, one allocation.
type link struct {
	Ctx
	crossing
}

// crossIn is crossTo with the memory for the link.
func (c *Ctx) crossIn(l *link, a, async *H_Async) *Ctx {
	c.share()
	for c != nil {
		if c.cross != nil {
			if a == nil {
				return c
			}
			if async == nil && c.cross.async != nil {
				async = c.cross.async.Rebind(a).(*H_Async)
			}
		} else if async == nil || c.effect != AsyncEffect {
			break
		}
		c = c.parent
	}
	if c == nil && async == nil {
		return nil
	}
	l.Ctx = Ctx{parent: c, cross: &l.crossing, shared: true}
	l.crossing.a, l.crossing.async = a, async
	return &l.Ctx
}

// share makes the handlers in the context safe for other goroutines.
func (c *Ctx) share() {
	for ; c != nil && !c.shared; c = c.parent {
		c.shared = true
		if r, ok := c.h.(rebinder); ok {
			r.Rebind(sharing)
		}
	}
}

// findCrossed is find where c is a crossing. The handler is rebound to the
// innermost cancellation on the way to it, and remembered here.
func (c *Ctx) findCrossed(effect, types string) any {
	x := c.cross
	if effect == AsyncEffect && x.async != nil {
		return x.async
	}
	known := x.bound.Load()
	for b := known; b != nil; b = b.next {
		if same(b.effect, effect) && same(b.types, types) {
			return b.h
		}
	}
	a := x.a
	var h any
	for c = c.parent; c != nil && h == nil; c = c.parent {
		switch {
		case c.cross == nil:
			if same(c.effect, effect) && same(c.types, types) {
				h = c.h
			}
		case effect == AsyncEffect && c.cross.async != nil:
			h = c.cross.async
		case a == nil:
			a = c.cross.a
		}
	}
	r, ok := h.(rebinder)
	if !ok {
		return h
	}
	h = r.Rebind(a)
	// Another goroutine may remember one at the same time. Then this copy is
	// made again when it is needed again.
	x.bound.CompareAndSwap(known, &bound{known, effect, types, h})
	return h
}

// crossedWithout is Without where c is a crossing. The rest crosses anew, so
// neighbouring crossings join, and is remembered here: the handlers rebound
// for it are then found again as well.
func (c *Ctx) crossedWithout(effect, types string) *Ctx {
	x := c.cross
	known := x.parts.Load()
	for p := known; p != nil; p = p.next {
		if p.effect == effect && p.types == types {
			return p.ctx
		}
	}
	rest := Without(c.parent, effect, types)
	if rest == c.parent {
		return c
	}
	rest = rest.crossTo(x.a, x.async)
	x.parts.CompareAndSwap(known, &part{known, effect, types, rest})
	return rest
}
