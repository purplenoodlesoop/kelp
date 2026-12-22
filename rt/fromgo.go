package rt

import "context"

// Functions passed to Go (SPEC.md section 9, "Functions passed to Go").

// Crossed is the context of a function that is passed to Go.
type Crossed struct {
	ctx   *Ctx
	scope bool
}

// Cross prepares the handlers in scope for a function that Go may call from
// any goroutine and at any time. scope says that it requires Async, so that
// every call opens a scope.
func Cross(ctx *Ctx, scope bool) *Crossed { return &Crossed{ctx.Rebind(nil), scope} }

// CrossFailing is Cross for a function whose failure is the error it returns to
// Go. fail makes a handler of Fail<Go.Error> from what raising does.
//
// All calls share the handler, so that a call allocates nothing. That is right
// because a function value takes its handlers from its caller: what a call runs
// raises to that call. What could carry the handler elsewhere is another
// function given to Go, where a failure that passes through is a crash anyway.
func CrossFailing(ctx *Ctx, scope bool, fail func(raise func(error) any) any) *Crossed {
	c := Cross(ctx, scope)
	c.ctx = Push(c.ctx, "Std.Prelude.Fail", "Std.Go.Error", fail(func(err error) any { panic(&raised{c, err}) }))
	c.ctx.share() // calls on several goroutines have it
	return c
}

// raised is a failure on its way to the call from Go that returns it.
type raised struct {
	to  *Crossed
	err error
}

func (r *raised) Error() string { return strayAbort }
func (r *raised) abortSignal()  {}
func (r *raised) dead() bool    { return false }

// ContextOf is the context of the first argument of a call from Go that has
// one, as *http.Request does, and nil when none has.
func ContextOf(args ...any) context.Context {
	for _, x := range args {
		if x, ok := x.(interface{ Context() context.Context }); ok {
			return x.Context()
		}
	}
	return nil
}

// FromGo runs body for one call from Go. The scope of the call is tied to the
// Go context tie, if there is one. A nil c is a function without handlers.
func FromGo[R any](c *Crossed, tie context.Context, body func(*Ctx) R) (R, *Failed) {
	result, x := attempt(func() R {
		switch {
		case c == nil:
			return body(nil)
		case !c.scope:
			return body(c.ctx)
		case tie == nil:
			return run(open(context.Background()), c.ctx, body)
		}
		return run(open(tie), c.ctx, body)
	})
	switch s := x.(type) {
	case nil:
		return result, nil
	case *raised:
		if s.to == c {
			return result, &Failed{failure{s.err}}
		}
	}
	if s, ok := x.(abortSignal); ok {
		x = &Crashed{Msg: "an abort cannot leave a function that Go called: handle the effect inside the function", Loc: kelpLocation(), Value: s}
	}
	return result, &Failed{x}
}

// Failed is how a call from Go ended instead of returning.
type Failed struct{ x any }

// failure is an error the function failed with.
type failure struct{ err error }

// Err is the failure as the error the function returns to Go.
func (f *Failed) Err() error {
	switch x := f.x.(type) {
	case failure:
		return x.err
	case *cancellation:
		return x.err
	case error:
		return x
	}
	return &Crashed{Msg: "the function failed", Value: f.x}
}

// Raise hands the failure to the Go caller as a panic. A function without
// results that was only cancelled returns instead, as Go code does when its
// context is done.
func (f *Failed) Raise(results bool) {
	if _, ok := f.x.(*cancellation); ok && !results {
		return
	}
	panic(f.x)
}
