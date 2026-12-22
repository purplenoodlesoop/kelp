package rt

import "context"

// N_Std_Prelude_using is using (SPEC.md section 15, "Cleanup"). When both the
// use and the release fail, the first failure goes on, unless it was only a
// cancellation.
func N_Std_Prelude_using[A, B any](ctx *Ctx, acquire func(*Ctx) A, release func(*Ctx, A) struct{}, use func(*Ctx, A) B) B {
	resource := acquire(ctx)
	ended := false
	defer func() {
		if !ended { // Go code ends the goroutine
			cleanup(ctx, func(c *Ctx) struct{} { return release(c, resource) })
		}
	}()
	result, failed := attempt(func() B { return use(ctx, resource) })
	ended = true
	x := cleanup(ctx, func(c *Ctx) struct{} { return release(c, resource) })
	if _, cancelled := failed.(*cancellation); x != nil && (failed == nil || cancelled) {
		failed = x
	}
	if failed != nil {
		panic(failed)
	}
	return result
}

// cleanup runs a release with cancellation switched off: in a scope of its
// own, which nothing outside cancels. It returns what it ended with.
func cleanup(ctx *Ctx, release func(*Ctx) struct{}) any {
	if !Tasks {
		_, failed := attempt(func() struct{} { return release(ctx) })
		return failed
	}
	_, failed := attempt(func() struct{} { return run(apartFrom(ctx.async()), ctx, release) })
	return failed
}

// apartFrom starts a scope that has the values of a's and is not cancelled
// with it. a may be nil.
func apartFrom(a *H_Async) *scope {
	s := begin()
	if a != nil {
		s.outer = context.WithoutCancel(a.ctx)
	}
	return s
}

// async returns the cancellation the code with context c runs under, as far
// as its handlers tell.
func (c *Ctx) async() *H_Async {
	a, _ := c.find(AsyncEffect, "").(*H_Async)
	return a
}
