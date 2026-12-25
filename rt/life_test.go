package rt

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// Every scope ends with the one around it, and one that has ended is out of
// the way of its neighbours, in whatever order they end.
func TestLivesEndTogether(t *testing.T) {
	outer := open(context.Background())
	var inner []*scope
	for range 5 {
		inner = append(inner, open(&outer.life))
	}
	for _, i := range []int{2, 0, 4} {
		inner[i].cancel(errEnded)
	}
	if inner[1].over.Load() || inner[3].over.Load() || outer.over.Load() {
		t.Fatal("one ended with its neighbour")
	}
	deep := open(&inner[1].life)
	why := errors.New("why")
	outer.cancel(why)
	for i, s := range []*scope{inner[1], inner[3], deep, open(&outer.life)} {
		if s.cause != why || s.Err() != context.Canceled {
			t.Errorf("%d: %v, %v", i, s.cause, s.Err())
		}
		<-s.Done()
	}
	if outer.ends != nil || inner[1].ends != nil {
		t.Error("what has ended is still linked")
	}
}

// A scope works as the parent of Go's own contexts, and follows one.
func TestLivesAndGoContexts(t *testing.T) {
	type key struct{}
	from, stop := context.WithCancelCause(context.WithValue(context.Background(), key{}, 7))
	outer := open(from)
	inner := open(&outer.life)
	below, cancel := context.WithTimeout(&inner.life, time.Hour)
	defer cancel()
	if below.Value(key{}) != 7 {
		t.Error("the value is lost")
	}
	called := make(chan struct{})
	context.AfterFunc(&inner.life, func() { close(called) })
	left := context.AfterFunc(&inner.life, func() { t.Error("called after it was stopped") })
	if !left() || left() {
		t.Error("stopping counts once")
	}
	why := errors.New("why")
	stop(why)
	<-below.Done()
	<-called
	if inner.cause != why {
		t.Errorf("ended by %v", inner.cause)
	}
	if s := open(from); !s.over.Load() {
		t.Error("a scope under a context that is over is not")
	}
}

func TestLivesRace(t *testing.T) {
	for range 200 {
		from, stop := context.WithCancel(context.Background())
		outer := open(from)
		var all sync.WaitGroup
		start := func(f func()) {
			all.Add(1)
			go func() { defer all.Done(); f() }()
		}
		for i := range 8 {
			start(func() {
				s := open(&outer.life)
				if i%2 == 0 {
					s.cancel(errEnded)
				}
				<-s.Done()
			})
		}
		start(func() { outer.cancel(errSibling) })
		start(stop)
		all.Wait()
	}
}

func TestAScopeIsOneAllocation(t *testing.T) {
	outer := open(context.Background())
	if n := testing.AllocsPerRun(100, func() { open(&outer.life).cancel(errEnded) }); n != 1 {
		t.Errorf("%v allocations", n)
	}
}

// A context that Go derives from that of a scope ends with it, and Go tells of no cause
// but its own. A scope that hears of the end from that context first has to know the
// cause all the same: a time limit takes only its own for the end of its action.
func TestCauseThroughAContextOfGo(t *testing.T) {
	type key struct{}
	derived := map[string]func(context.Context) context.Context{
		"a value": func(c context.Context) context.Context { return context.WithValue(c, key{}, 1) },
		"a cancel": func(c context.Context) context.Context {
			d, cancel := context.WithCancel(c)
			t.Cleanup(cancel)
			return d
		},
	}
	root, cancel := context.WithCancel(context.Background())
	defer cancel()
	for name, derive := range derived {
		over := open(root)
		over.cancel(errLost)
		if got := causeOf(derive(over)); got != errLost {
			t.Errorf("%s, already over: %v", name, got)
		}
		outer := open(root)
		// It hears of the end from Go's context alone.
		got := N_Std_Task__timeout(outer.async, nil, nanos(int(time.Millisecond)), func(c *Ctx) string {
			return run(open(derive(c.async().ctx)), c, func(c *Ctx) string { return N_Std_Task_forever[string](c.async()) })
		}, func(s string) string { return s }, func() string { return "time is up" })
		if got != "time is up" {
			t.Errorf("%s: %q", name, got)
		}
	}
	// What Go cancels itself keeps its own cause.
	alone, stop := context.WithCancelCause(open(root))
	stop(errEnded)
	if got := causeOf(alone); got != errEnded {
		t.Error("cancelled by Go:", got)
	}
}
