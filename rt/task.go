package rt

import (
	"context"
	"errors"
	"reflect"
	"sync/atomic"
	"time"
	"unsafe"
)

// Natives of Std.Task (std/Std/Task.kelp).

// Task is the Go form of Task<a>. The type parameter only keeps tasks of
// different types apart: their forms convert to each other.
type Task[A any] struct{ T *TaskState }

// TaskState is a started task.
type TaskState struct {
	done chan struct{} // closed when the task has ended
	// value holds the result, failed what the task ended with instead.
	value  any
	failed any
}

func N_Std_Task_scope[A any](a *H_Async, ctx *Ctx, action func(*Ctx) A) A {
	a.Check()
	return run(open(a.ctx), ctx, action)
}

func N_Std_Task_spawn[A any](a *H_Async, ctx *Ctx, action func(*Ctx) A) Task[A] {
	a.Check()
	s := a.scope
	t := &TaskState{done: make(chan struct{})}
	c := s.handlers(ctx)
	s.start("Task.spawn", func() {
		t.failed = exited()
		defer func() {
			// In this order a sibling that is cancelled because of this task
			// finds it ended, so awaiting it always raises its failure.
			close(t.done)
			if t.failed != nil {
				s.fail(t.failed)
			}
		}()
		r, failed := attempt(func() A { return action(c) })
		t.value, t.failed = r, failed
	})
	return Task[A]{t}
}

func N_Std_Task_await[A any](a *H_Async, task Task[A]) A {
	t := task.T
	select {
	case <-t.done:
	default:
		select {
		case <-t.done:
		case <-a.done():
			select {
			case <-t.done:
			default:
				panic(a.cancelled())
			}
		}
	}
	if t.failed != nil {
		panic(t.failed)
	}
	return Unbox[A](t.value)
}

func N_Std_Task_all[A, B any](a *H_Async, ctx *Ctx, items []A, limit int64, work func(*Ctx, A) B) []B {
	a.Check()
	out := make([]B, len(items))
	if len(items) == 0 {
		return out
	}
	s := open(a.ctx)
	return run(s, ctx, func(c *Ctx) []B {
		var next atomic.Int64
		for range min(max(limit, 1), int64(len(items))) {
			s.start("Task.all", func() {
				failed := exited()
				defer func() {
					if failed != nil {
						s.fail(failed)
					}
				}()
				_, x := attempt(func() struct{} {
					for {
						i := next.Add(1) - 1
						if i >= int64(len(items)) {
							return struct{}{}
						}
						s.async.Check()
						out[i] = work(c, items[i])
					}
				})
				failed = x
			})
		}
		return out
	})
}

var errLost = errors.New("the other side of the race finished first")

func N_Std_Task_race[A any](a *H_Async, ctx *Ctx, first, second func(*Ctx) A) A {
	a.Check()
	type end struct {
		value  A
		failed any
	}
	s := open(a.ctx)
	ends := make(chan end, 2)
	_, failed := attempt(func() struct{} {
		return run(s, ctx, func(c *Ctx) struct{} {
			for _, action := range []func(*Ctx) A{first, second} {
				s.start("Task.race", func() {
					e := end{failed: exited()}
					defer func() {
						ends <- e
						s.cancel(errLost)
					}()
					e.value, e.failed = attempt(func() A { return run(open(s.async.ctx), c, action) })
				})
			}
			return struct{}{}
		})
	})
	if failed != nil {
		panic(failed)
	}
	// Both have ended; the first in the channel finished first. What the
	// other ended with no longer matters.
	e := <-ends
	if e.failed != nil {
		panic(e.failed)
	}
	return e.value
}

// expiry is the cause of the cancellation when a Task.timeout is over.
type expiry struct{ after time.Duration }

func (e *expiry) Error() string { return "timed out after " + e.after.String() }

// N_Std_Task__timeout does not tell the deadline to Go code through the
// context: a Go function could then fail with an error of its own just
// before the time is up here, and the result would be a matter of chance.
func N_Std_Task__timeout[D, A, B any](a *H_Async, ctx *Ctx, duration D, action func(*Ctx) A, some func(A) B, none func() B) B {
	a.Check()
	d := durationOf(duration)
	if d <= 0 {
		return none()
	}
	s, over := open(a.ctx), &expiry{d}
	timer := time.AfterFunc(d, func() { s.cancel(over) })
	defer timer.Stop()
	r, failed := attempt(func() A { return run(s, ctx, action) })
	if failed == nil {
		if s.over.Load() && s.cause == error(over) {
			// The time was up before the action had ended, though it did not
			// notice.
			return none()
		}
		return some(r)
	}
	if c, ok := failed.(*cancellation); ok && c.cause == error(over) {
		return none()
	}
	panic(failed)
}

func N_Std_Task__sleep[D any](a *H_Async, duration D) struct{} {
	a.Check()
	if d := durationOf(duration); d > 0 {
		timer := time.NewTimer(d)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-a.done():
			panic(a.cancelled())
		}
	}
	return struct{}{}
}

// durationOf reads a Std.Time.Duration, whose Go type the runtime cannot
// name: a type with one field, the nanoseconds.
func durationOf[D any](d D) time.Duration {
	if t := reflect.TypeFor[D](); t.Kind() == reflect.Struct && t.NumField() == 1 && t.Field(0).Type.Kind() == reflect.Int64 {
		return *(*time.Duration)(unsafe.Pointer(&d))
	}
	return boxedDuration(d)
}

func boxedDuration(d any) time.Duration {
	if v, ok := d.(interface {
		KelpVariant() (string, []string, []any)
	}); ok {
		if _, _, fields := v.KelpVariant(); len(fields) == 1 {
			if ns, ok := fields[0].(int64); ok {
				return time.Duration(ns)
			}
		}
	}
	panic(&Error{Msg: "internal error: not a Duration"})
}

func N_Std_Task__attempt[A, B any](a *H_Async, ctx *Ctx, action func(*Ctx) A, ok func(A) B, crashed func(message, location string) B) B {
	a.Check()
	r, failed := apart(func() A { return run(open(a.ctx), ctx, action) })
	if failed == nil {
		return ok(r)
	}
	if c, is := failed.(*Crashed); is {
		return crashed(c.Msg, c.Loc)
	}
	panic(failed)
}

func N_Std_Task_uncancelled[A any](a *H_Async, ctx *Ctx, action func(*Ctx) A) A {
	a.Check()
	return run(apartFrom(a), ctx, action)
}

func N_Std_Task_forever[A any](a *H_Async) A {
	<-a.done()
	panic(a.cancelled())
}

func N_Std_Task_withContext[A any](a *H_Async, ctx *Ctx, context context.Context, action func(*Ctx) A) A {
	a.Check()
	return run(openJoined(context, a.ctx), ctx, action)
}

// openJoined starts a scope that is cancelled with either context and has the
// values of both.
func openJoined(inner context.Context, outer *life) *scope {
	s := open(outer)
	s.also = inner
	s.follow(inner)
	return s
}
