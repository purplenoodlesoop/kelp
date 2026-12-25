package rt

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

// life is how long a scope may run: the Go context of its tasks. Unlike the
// contexts of the package context it is a part of the scope, is linked to that
// of the scope around it without an allocation, and has a channel only when
// somebody waits for its end. To ask whether it is over is to read one word.
type life struct {
	// outer has the values and the deadline, nil for none.
	outer context.Context
	// also is a second context with values, which come first.
	also context.Context

	// over is set after cause and err, which do not change then.
	over  atomic.Bool
	cause error // why, see context.Cause
	err   error // context.Canceled or context.DeadlineExceeded

	mu   sync.Mutex
	done chan struct{}
	// ends are what ends with it, a ring, and end its own place in another's.
	ends *ending
	end  ending
	// stop ends the watch over the context of Go that it follows.
	stop func() bool
}

// ending is something that a life ends with itself: another life, or a call.
type ending struct {
	next, prev *ending
	in         *life // the life whose ring it is in, nil when in none
	life       *life
	call       func()
}

// live makes l end with outer.
func (l *life) live(outer *life) {
	l.outer = outer
	l.end.life = l
	if !outer.with(&l.end) {
		l.finish(outer.cause, outer.err)
	}
}

// follow makes l end with a context of Go, one at most.
func (l *life) follow(c context.Context) {
	if l.outer == nil {
		l.outer = c
	}
	if c.Done() == nil {
		return
	}
	if err := c.Err(); err != nil {
		l.finish(causeOf(c), err)
		return
	}
	stop := context.AfterFunc(c, func() { l.finish(causeOf(c), c.Err()) })
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.over.Load() {
		stop()
	} else {
		l.stop = stop
	}
}

// causeOf is context.Cause, which knows only the contexts of its own package. A context
// that Go made from that of a scope ends with the scope, and may be the first to say so:
// its watchers wake when done is closed. Go gives no cause for that end but its own error,
// and then it is the scope's.
func causeOf(c context.Context) error {
	l, _ := c.Value(lifeKey{}).(*life)
	over := l != nil && l.over.Load()
	if over && c == context.Context(l) {
		return l.cause
	}
	cause := context.Cause(c)
	if over && (cause == nil || cause == c.Err()) {
		return l.cause
	}
	return cause
}

// lifeKey is the key under which a context has the innermost life that it was made from.
type lifeKey struct{}

// with adds e to what ends with l, and reports false when l is over.
func (l *life) with(e *ending) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.over.Load() {
		return false
	}
	e.in = l
	if l.ends == nil {
		e.next, e.prev, l.ends = e, e, e
		return true
	}
	e.next, e.prev = l.ends, l.ends.prev
	e.prev.next, e.next.prev = e, e
	return true
}

// without takes e out again, and reports whether it was there.
func (l *life) without(e *ending) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if e.in != l {
		return false
	}
	l.unlink(e)
	return true
}

func (l *life) unlink(e *ending) {
	if e.next == e {
		l.ends = nil
	} else {
		e.prev.next, e.next.prev = e.next, e.prev
		if l.ends == e {
			l.ends = e.next
		}
	}
	e.next, e.prev, e.in = nil, nil, nil
}

// cancel ends the scope early; only the first call counts.
func (l *life) cancel(cause error) { l.finish(cause, context.Canceled) }

func (l *life) finish(cause, err error) {
	l.mu.Lock()
	if l.over.Load() {
		l.mu.Unlock()
		return
	}
	l.cause, l.err = cause, err
	l.over.Store(true)
	if l.done != nil {
		close(l.done)
	}
	stop := l.stop
	l.mu.Unlock()
	// One at a time and without the lock, as what ends may take itself out.
	for {
		l.mu.Lock()
		e := l.ends
		if e == nil {
			l.mu.Unlock()
			break
		}
		l.unlink(e)
		l.mu.Unlock()
		if e.life != nil {
			e.life.finish(cause, err)
		} else {
			go e.call()
		}
	}
	if outer, ok := l.outer.(*life); ok {
		outer.without(&l.end)
	}
	if stop != nil {
		stop()
	}
}

func (l *life) Done() <-chan struct{} {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.done == nil {
		l.done = make(chan struct{})
		if l.over.Load() {
			close(l.done)
		}
	}
	return l.done
}

func (l *life) Err() error {
	if l.over.Load() {
		return l.err
	}
	return nil
}

func (l *life) Deadline() (time.Time, bool) {
	for _, c := range []context.Context{l.also, l.outer} {
		if c != nil {
			return c.Deadline()
		}
	}
	return time.Time{}, false
}

func (l *life) Value(key any) any {
	if key == (lifeKey{}) {
		return l
	}
	if l.also != nil {
		if v := l.also.Value(key); v != nil {
			return v
		}
	}
	if l.outer != nil {
		return l.outer.Value(key)
	}
	return nil
}

// AfterFunc is what the package context calls to end its own contexts with
// this one, and spares it a goroutine for each.
func (l *life) AfterFunc(f func()) func() bool {
	e := &ending{call: f}
	if !l.with(e) {
		go f()
		return func() bool { return false }
	}
	return func() bool { return l.without(e) }
}
