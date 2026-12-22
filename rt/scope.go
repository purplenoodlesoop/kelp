package rt

import (
	"context"
	"errors"
	"sync"
)

// AsyncEffect is the runtime key of the Async effect.
const AsyncEffect = "Std.Prelude.Async"

// H_Async is the handler of Std.Prelude.Async: the innermost scope, where
// new tasks go, and the cancellation of the code that holds it. The two part
// only in an operation arm, which starts tasks where its match is written
// but is cancelled with the task that performed the operation.
type H_Async struct {
	scope *scope
	ctx   context.Context
	done  <-chan struct{}
}

// Check ends the task here if it is cancelled.
func (a *H_Async) Check() {
	select {
	case <-a.done:
		panic(a.cancelled())
	default:
	}
}

// Checked is Check before an operation of handler h.
func Checked[H any](a *H_Async, h H) H {
	a.Check()
	return h
}

// Context is the context for a call into Go, checked first.
func (a *H_Async) Context() context.Context {
	a.Check()
	return a.ctx
}

func (a *H_Async) cancelled() *cancellation {
	return &cancellation{cause: context.Cause(a.ctx), err: a.ctx.Err()}
}

// Rebind keeps the scope and takes the cancellation of b.
func (a *H_Async) Rebind(b *H_Async) any {
	switch {
	case b == nil || a.done == b.done:
		return a
	case a.scope == b.scope:
		return b
	}
	return &H_Async{scope: a.scope, ctx: b.ctx, done: b.done}
}

// A panic is how code ends early. What a task or a call from Go ended with is
// kept as the value of its panic, and raised again by panicking with it:
//
//   - *cancellation: it noticed that it was cancelled;
//   - an abortSignal: an operation arm aborted to a match further out;
//   - *AssertError: an assertion of a test failed;
//   - *Crashed: anything else.

// cancellation ends code that was cancelled.
type cancellation struct {
	cause error // why, see context.Cause
	err   error // context.Canceled or context.DeadlineExceeded
}

func (c *cancellation) Error() string {
	if c.cause != nil && c.cause != c.err {
		return "cancelled: " + c.cause.Error()
	}
	return "cancelled: " + c.err.Error()
}

func (c *cancellation) Unwrap() error { return c.err }

type abortSignal interface {
	error
	abortSignal()
	// dead reports whether the match it aborts to has finished.
	dead() bool
}

// errSibling is the cause of cancelling the rest of a scope.
var (
	errSibling = errors.New("another task of the scope failed")
	errEnded   = errors.New("the scope has ended")
)

// kept turns a recovered panic into the value to keep. It must be called
// while the stack of the panic is still there, by the deferred function that
// recovered.
func kept(x any) any {
	switch x.(type) {
	case *cancellation, abortSignal, *AssertError, *Crashed:
		return x
	}
	return crash(x)
}

// attempt runs f and returns its result, or what it ended with.
func attempt[A any](f func() A) (result A, failed any) {
	returned := false
	defer func() {
		if returned {
			return
		}
		if x := recover(); x != nil {
			failed = kept(x)
		}
		// Otherwise Go code is ending the goroutine (runtime.Goexit), and
		// nothing below here runs again.
	}()
	result = f()
	returned = true
	return result, nil
}

// scope is a running Task.scope, or what runs like one: it waits for its
// tasks, and the first failure of any cancels all.
type scope struct {
	async  *H_Async
	cancel context.CancelCauseFunc

	mu      sync.Mutex
	running int
	idle    chan struct{} // closed when running reaches 0, once waited for
	closed  bool
	failure any // the first failure
	stopped any // the first cancellation that came from outside
}

// open starts a scope that is cancelled with parent.
func open(parent context.Context) *scope {
	ctx, cancel := context.WithCancelCause(parent)
	s := &scope{cancel: cancel}
	s.async = &H_Async{scope: s, ctx: ctx, done: ctx.Done()}
	return s
}

// handlers returns c for code that runs in the scope. The Async handlers it
// had are dropped, as nothing can reach them any more: a task that starts its
// successor would otherwise pass on one more each time.
func (s *scope) handlers(c *Ctx) *Ctx {
	return Push(c.Rebind(s.async).without(AsyncEffect), AsyncEffect, "", s.async)
}

// fail records what a task or the body ended with and cancels the rest.
func (s *scope) fail(x any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := x.(*cancellation); ok && s.async.ctx.Err() != nil {
		if s.stopped == nil {
			s.stopped = x
		}
		return
	}
	if s.failure == nil {
		s.failure = x
		s.cancel(errSibling)
	}
}

// start runs f as a task of the scope. f must not panic; it reports what it
// ended with to fail.
func (s *scope) start(what string, f func()) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		panic(&Error{Msg: what + ": the scope has finished"})
	}
	s.running++
	s.mu.Unlock()
	go func() {
		defer func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.running--
			if s.running == 0 && s.idle != nil {
				s.closed = true
				close(s.idle)
			}
		}()
		f()
	}()
}

// wait waits for the tasks, after which the scope takes no more.
func (s *scope) wait() {
	s.mu.Lock()
	if s.running == 0 {
		s.closed = true
		s.mu.Unlock()
		return
	}
	s.idle = make(chan struct{})
	s.mu.Unlock()
	<-s.idle
}

// run runs body in the scope with the handlers of c, waits for the tasks,
// and returns the result or raises the first failure.
func run[A any](s *scope, c *Ctx, body func(*Ctx) A) A {
	ended := false
	defer func() {
		if !ended { // Go code ends the goroutine
			s.cancel(errEnded)
			s.wait()
		}
	}()
	result, failed := attempt(func() A { return body(s.handlers(c)) })
	if failed != nil {
		s.fail(failed)
	}
	s.wait()
	ended = true
	s.cancel(errEnded)
	if x := s.outcome(); x != nil {
		panic(x)
	}
	return result
}

func (s *scope) outcome() any {
	x := s.failure
	if x == nil {
		return s.stopped
	}
	if a, ok := x.(abortSignal); ok && a.dead() {
		return crash(&Error{Msg: "a task aborted to a match that is inside the task's own scope: write the match around the scope, or inside the task"})
	}
	return x
}

// apart runs f on a goroutine of its own and returns how it ended.
func apart[A any](f func() A) (result A, failed any) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		failed = exited()
		r, x := attempt(f)
		result, failed = r, x
	}()
	<-done
	return result, failed
}

// exited is what a task ends with when Go code ends its goroutine.
func exited() any {
	return &Crashed{Msg: "a Go function ended the goroutine of the task (runtime.Goexit)"}
}
