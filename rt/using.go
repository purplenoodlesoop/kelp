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
	base := context.Background()
	if a := ctx.async(); a != nil {
		base = context.WithoutCancel(a.ctx)
	}
	_, failed := attempt(func() struct{} { return run(open(base), ctx, release) })
	return failed
}

// async returns the cancellation the code with context c runs under, as far
// as its handlers tell.
func (c *Ctx) async() *H_Async {
	for ; c != nil; c = c.parent {
		if a, ok := c.h.(*H_Async); ok {
			return a
		}
	}
	return nil
}
