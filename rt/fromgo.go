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

// FromGo runs body for one call from Go. The scope of the call is tied to the
// Go context tie, if there is one. A nil c is a function without handlers.
// With fail, which makes a handler of Fail<Go.Error>, failing with an error is
// a way to end too.
func FromGo[R any](c *Crossed, tie context.Context, fail func(raise func(error) any) any, body func(*Ctx) R) (R, *Failed) {
	var ctx *Ctx
	if c != nil {
		ctx = c.ctx
	}
	inScope := func() R {
		if c == nil || !c.scope {
			return body(ctx)
		}
		if tie == nil {
			tie = context.Background()
		}
		return run(open(tie), ctx, body)
	}
	var result R
	var x any
	if fail == nil {
		result, x = attempt(inScope)
	} else {
		f := &Frame[error]{}
		ctx = Push(ctx, "Std.Prelude.Fail", "Std.Go.Error", fail(func(err error) any { return Abort[any](f, err) }))
		ok := false
		result, x = attempt(func() (r R) {
			r, ok = Handle(f, inScope)
			return r
		})
		if x == nil && !ok {
			return result, &Failed{failure{f.Value}}
		}
	}
	switch s := x.(type) {
	case nil:
		return result, nil
	case abortSignal:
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
