package rt

import (
	"math"
	"sync"
	"sync/atomic"
	"time"
)

// Natives of Std.Time (std/Std/Time.kelp) for timeout, whose limit goes by a
// handler of Clock.
//
// Nobody can tell from outside which clock that is. So a limit waits on a timer
// for as long as is left by the clock, and looks at the clock when the timer is
// over: a real one has got there by then, and it looks once. The clock of
// runClockFrom says when it was moved, and all limits look then, on the
// goroutine that moved it: its sleep returns with the limit over.

// limits are those that run.
var limits struct {
	sync.Mutex
	all   map[*limit]struct{}
	count atomic.Int64
}

type limit struct {
	scope *scope
	over  *expiry
	// gone is how far the clock has gone on since begun.
	gone  func() time.Duration
	begun time.Time

	mu    sync.Mutex
	timer *time.Timer // nil at the end
	// pause is the least time that the timer waits. It grows, so that a clock
	// that stands still is asked ever more seldom.
	pause time.Duration
}

// N_Std_Time__move changes the clock of runClockFrom. The text is that of S (see
// Push), which it does not need.
func N_Std_Time__move[S any](h *H_State[S], _ string, change func(S) S) struct{} {
	h.O_update(change)
	if limits.count.Load() == 0 {
		return struct{}{}
	}
	limits.Lock()
	all := make([]*limit, 0, len(limits.all))
	for l := range limits.all {
		all = append(all, l)
	}
	limits.Unlock()
	for _, l := range all {
		l.look()
	}
	return struct{}{}
}

func N_Std_Time__timeout[D, A, B any](a *H_Async, ctx *Ctx, duration D, gone func(*Ctx) D, action func(*Ctx) A, some func(A) B, none func() B) B {
	a.Check()
	d := durationOf(duration)
	if d <= 0 {
		return none()
	}
	s := open(a.ctx)
	c := s.handlers(ctx)
	l := &limit{scope: s, over: &expiry{d}, begun: time.Now(), pause: time.Millisecond / 2,
		gone: func() time.Duration { return durationOf(gone(c)) }}
	l.begin()
	defer l.end()
	l.look() // the clock may have been moved since the beginning was read
	r, failed := attempt(func() A {
		return run(s, ctx, func(c *Ctx) A {
			r := action(c)
			// A clock that tells nobody that it was moved is asked at last.
			l.look()
			return r
		})
	})
	if s.over.Load() && s.cause == error(l.over) {
		if c, ok := failed.(*cancellation); failed == nil || ok && c.cause == error(l.over) {
			return none()
		}
	}
	if failed != nil {
		panic(failed)
	}
	return some(r)
}

func (l *limit) begin() {
	l.mu.Lock()
	l.timer = time.AfterFunc(l.over.after, func() {
		l.mu.Lock()
		l.pause *= 2
		l.mu.Unlock()
		l.look()
	})
	l.mu.Unlock()
	limits.Lock()
	if limits.all == nil {
		limits.all = map[*limit]struct{}{}
	}
	limits.all[l] = struct{}{}
	limits.count.Add(1)
	limits.Unlock()
}

func (l *limit) end() {
	limits.Lock()
	delete(limits.all, l)
	limits.count.Add(-1)
	limits.Unlock()
	l.mu.Lock()
	l.timer.Stop()
	l.timer = nil
	l.mu.Unlock()
}

// look asks the clock, and cancels the scope when the time is up. Several
// goroutines may do so at once, each for its own move, and the scope waits for
// them. The clock is a handler that somebody may have written, so it can fail.
func (l *limit) look() {
	if l.scope.over.Load() || !l.scope.join() {
		return
	}
	defer l.scope.leave()
	left, failed := attempt(l.left)
	switch {
	case failed != nil:
		l.scope.fail(failed)
	case left <= 0:
		l.scope.cancel(l.over)
	default:
		l.mu.Lock()
		if l.timer != nil {
			l.timer.Reset(max(left, l.pause))
		}
		l.mu.Unlock()
	}
}

// left is what is left of the limit by the clock.
func (l *limit) left() time.Duration {
	gone := l.gone()
	// When the system's clock was set meanwhile, the limit goes by the time that
	// has gone by, as that of Task.timeout does.
	now := time.Now()
	set := now.Sub(l.begun) - now.Round(0).Sub(l.begun.Round(0))
	if (set < -time.Second || set > time.Second) && gone < math.MaxInt64/2 {
		gone += set
	}
	return l.over.after - max(gone, 0)
}
