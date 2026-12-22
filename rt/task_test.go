package rt

import (
	"context"
	"errors"
	"math/rand"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// withTasks runs f in a scope, as main or a test runs.
func withTasks(t *testing.T, f func(a *H_Async)) {
	t.Helper()
	before := runtime.NumGoroutine()
	Tasks = true
	defer func() { Tasks = false }()
	if x := runTasks(context.Background(), f); x != nil {
		t.Fatalf("ended with %#v", x)
	}
	for range 1000 {
		if runtime.NumGoroutine() <= before {
			return
		}
		time.Sleep(time.Millisecond)
	}
	buf := make([]byte, 1<<16)
	t.Fatalf("goroutines are left:\n%s", buf[:runtime.Stack(buf, true)])
}

func runTasks(ctx context.Context, f func(a *H_Async)) any {
	s := open(ctx)
	_, failed := attempt(func() struct{} {
		return run(s, nil, func(*Ctx) struct{} { f(s.async); return struct{}{} })
	})
	return failed
}

func inner(c *Ctx) *H_Async { return Get[*H_Async](c, AsyncEffect, "") }

type unit = struct{}

// Trees of tasks that finish, fail, crash or are timed out at random leave no
// goroutine behind, release everything they acquired, and end as their first
// failure says.
func TestRandomTrees(t *testing.T) {
	seed := time.Now().UnixNano()
	t.Logf("seed %d", seed)
	rounds := 300
	if testing.Short() {
		rounds = 30
	}
	withTasks(t, func(a *H_Async) {
		N_Std_Task_all(a, nil, make([]int, rounds), 8, func(c *Ctx, _ int) unit {
			var held atomic.Int64
			r := rand.New(rand.NewSource(atomic.AddInt64(&seed, 1)))
			f := &Frame[int]{}
			var tree func(c *Ctx, depth int, seed int64) int
			tree = func(c *Ctx, depth int, seed int64) int {
				a, r := inner(c), rand.New(rand.NewSource(seed))
				return N_Std_Prelude_using(c, func(*Ctx) int { return int(held.Add(1)) },
					func(c *Ctx, _ int) unit {
						inner(c).Check() // never cancelled here
						held.Add(-1)
						return unit{}
					},
					func(c *Ctx, _ int) int {
						switch k := r.Intn(12); {
						case depth == 0 && k == 0:
							panic("crash")
						case depth == 0 && k == 1:
							return Abort[int](f, 1)
						case depth == 0:
							N_Std_Task__sleep(a, nanos(r.Intn(100_000)))
							return 1
						case k < 3:
							return N_Std_Task__timeout(a, c, nanos(r.Intn(200_000)), func(c *Ctx) int { return tree(c, depth-1, r.Int63()) },
								func(n int) int { return n }, func() int { return 0 })
						case k < 5:
							x, y := r.Int63(), r.Int63()
							return N_Std_Task_race(a, c, func(c *Ctx) int { return tree(c, depth-1, x) }, func(c *Ctx) int { return tree(c, depth-1, y) })
						case k < 7:
							return N_Std_Task__attempt(a, c, func(c *Ctx) int { return tree(c, depth-1, r.Int63()) },
								func(n int) int { return n }, func(string, string) int { return 0 })
						}
						return N_Std_Task_scope(a, c, func(c *Ctx) int {
							var ts []Task[int]
							for range 3 {
								x := r.Int63()
								ts = append(ts, N_Std_Task_spawn(inner(c), c, func(c *Ctx) int { return tree(c, depth-1, x) }))
							}
							n := 0
							for _, x := range ts {
								n += N_Std_Task_await(inner(c), x)
							}
							return n
						})
					})
			}
			_, failed := attempt(func() int {
				n, _ := Handle(f, func() int { return tree(c, 4, r.Int63()) })
				return n
			})
			if x, ok := failed.(*Crashed); failed != nil && (!ok || x.Msg != "panic: crash") {
				t.Errorf("ended with %#v", failed)
			}
			if n := held.Load(); n != 0 {
				t.Errorf("%d not released", n)
			}
			return unit{}
		})
	})
}

type nanoseconds struct{ n int64 }

func nanos(n int) nanoseconds { return nanoseconds{int64(n)} }
func (d nanoseconds) KelpVariant() (string, []string, []any) {
	return "Duration", []string{"nanoseconds"}, []any{d.n}
}

func TestStateStress(t *testing.T) {
	withTasks(t, func(a *H_Async) {
		r := N_Std_Prelude_runState(nil, "Int", 0, func(c *Ctx) unit {
			N_Std_Task_all(a, c, make([]int, 32), 32, func(c *Ctx, _ int) unit {
				h := Get[*H_State[int]](c, "Std.Prelude.State", "Int")
				last := -1
				for range 2000 {
					h.O_update(func(n int) int { return n + 1 })
					n := h.O_modify(func(n int) struct {
						F0 any
						F1 int
					} {
						return struct {
							F0 any
							F1 int
						}{n, n + 1}
					}).(int)
					if n <= last || h.O_get() < n {
						t.Errorf("read %d after %d", n, last)
						return unit{}
					}
					last = n
				}
				return unit{}
			})
			return unit{}
		})
		if r.F1 != 32*4000 {
			t.Errorf("total %d", r.F1)
		}
	})
}

// A State that never crosses stays a plain variable, also in a program with
// tasks.
func TestStateStaysPlain(t *testing.T) {
	withTasks(t, func(a *H_Async) {
		N_Std_Prelude_runState(nil, "Int", 0, func(c *Ctx) unit {
			h := Get[*H_State[int]](c, "Std.Prelude.State", "Int")
			if n := testing.AllocsPerRun(100, func() { h.O_update(func(n int) int { return n + 1 }) }); n != 0 {
				t.Errorf("an update of a plain cell allocates %v times", n)
			}
			if h.Share == nil {
				t.Error("the cell is shared already")
			}
			N_Std_Task_spawn(a, c, func(*Ctx) unit { return unit{} })
			if h.Share != nil || h.O_get() != 101 {
				t.Errorf("after a spawn: %d", h.O_get())
			}
			return unit{}
		})
	})
}

// A handler seen in another Go form keeps its cell and its checks.
func TestConvertedStateIsShared(t *testing.T) {
	withTasks(t, func(a *H_Async) {
		r := N_Std_Prelude_runState(nil, "Int", int64(0), func(c *Ctx) unit {
			boxed := Get[*H_State[any]](c, "Std.Prelude.State", "Int")
			add := func(n any) any { return n.(int64) + 1 }
			N_Std_Task_scope(a, c, func(c *Ctx) unit {
				for range 4 {
					N_Std_Task_spawn(inner(c), c, func(c *Ctx) unit {
						for range 500 {
							Get[*H_State[any]](c, "Std.Prelude.State", "Int").O_update(add)
						}
						return unit{}
					})
				}
				for range 500 {
					boxed.O_update(add)
				}
				return unit{}
			})
			return unit{}
		})
		if r.F1 != 2500 {
			t.Errorf("total %d", r.F1)
		}
	})
}

func TestChannelStress(t *testing.T) {
	rounds := 2000
	if testing.Short() {
		rounds = 200
	}
	withTasks(t, func(a *H_Async) {
		for i := range rounds {
			c := N_Std_Chan_make[int](a, int64(i%3))
			var sent, got atomic.Int64
			N_Std_Task_scope(a, nil, func(ctx *Ctx) unit {
				spawn := func(f func(a *H_Async)) {
					N_Std_Task_spawn(inner(ctx), ctx, func(ctx *Ctx) unit { f(inner(ctx)); return unit{} })
				}
				for k := range 4 {
					spawn(func(a *H_Async) {
						for range 5 {
							ok := false
							if k%2 == 0 {
								ok = N_Std_Chan__send(a, c, 1)
							} else {
								ok = N_Std_Chan_select(a, []Case[bool]{N_Std_Chan__onSend(c, 1, func(ok bool) bool { return ok })})
							}
							if ok {
								sent.Add(1)
							}
						}
					})
				}
				spawn(func(a *H_Async) {
					for N_Std_Chan__receive(a, c, func(n int) int { return n }, func() int { return 0 }) == 1 {
						got.Add(1)
					}
				})
				spawn(func(a *H_Async) {
					for range i % 20 {
						runtime.Gosched()
					}
					N_Std_Chan__close(a, c)
				})
				return unit{}
			})
			if sent.Load() != got.Load() {
				t.Errorf("round %d: %d sent, %d received", i, sent.Load(), got.Load())
				return
			}
		}
	})
}

// Channels seen in another form are written down only while they exist.
func TestRecastChannelsAreForgotten(t *testing.T) {
	withTasks(t, func(a *H_Async) {
		for i := range 100 {
			c := make(chan int64, 1)
			boxed := Unbox[chan any](any(c))
			if !N_Std_Chan__send(a, boxed, any(int64(i))) || <-c != int64(i) {
				t.Fatal("a send through another form")
			}
			if Unbox[chan int64](any(boxed)) != c {
				t.Fatal("not the same channel")
			}
		}
		for range 200 {
			runtime.GC()
			if recast.Load() == 0 {
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Errorf("%d channels are still written down", recast.Load())
	})
}

func TestFromGo(t *testing.T) {
	Tasks = true
	defer func() { Tasks = false }()
	// The scope of a call follows its context, and the error is the context's.
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(time.Millisecond, cancel)
	_, x := FromGo(Cross(nil, true), ctx, func(c *Ctx) int {
		N_Std_Task__sleep(inner(c), nanos(int(time.Minute)))
		return 1
	})
	if x == nil || !errors.Is(x.Err(), context.Canceled) {
		t.Fatalf("got %#v", x)
	}
	x.Raise(false) // returns
	if r := catch(func() { x.Raise(true) }); r == nil {
		t.Error("a cancelled function with a result returned without one")
	}
	// The error a Go panic was raised with can be found again.
	own := errors.New("own")
	_, x = FromGo(nil, nil, func(*Ctx) int { panic(own) })
	if x == nil || !errors.Is(x.Err(), own) || !strings.Contains(x.Err().Error(), "own") {
		t.Errorf("got %#v", x)
	}
	// A failed assertion passes through Go to the test.
	_, x = FromGo(Cross(nil, false), nil, func(*Ctx) int { panic(&AssertError{Msg: "no"}) })
	if r := catch(func() { x.Raise(true) }); r.(*AssertError).Msg != "no" {
		t.Errorf("got %#v", r)
	}
}

func TestSpawnAfterTheScope(t *testing.T) {
	withTasks(t, func(a *H_Async) {
		var old *H_Async
		N_Std_Task_scope(a, nil, func(c *Ctx) unit { old = inner(c); return unit{} })
		old = old.Rebind(a).(*H_Async)
		r := catch(func() { N_Std_Task_spawn(old, nil, func(*Ctx) unit { return unit{} }) })
		if c := crash(r); c.Msg != "Task.spawn: the scope has finished" {
			t.Errorf("got %#v", r)
		}
	})
}

func TestUsingWithoutTasks(t *testing.T) {
	var lines []string
	r := catch(func() {
		N_Std_Prelude_using(nil, func(*Ctx) int { return 1 },
			func(*Ctx, int) unit { lines = append(lines, "released"); panic("second") },
			func(*Ctx, int) int { panic("first") })
	})
	if c := crash(r); c.Msg != "panic: first" || len(lines) != 1 {
		t.Errorf("got %q after %v", c.Msg, lines)
	}
}

// Goexit in the middle of a use still releases.
func TestGoexitReleases(t *testing.T) {
	var wg sync.WaitGroup
	released := false
	wg.Add(1)
	go func() {
		defer wg.Done()
		N_Std_Prelude_using(nil, func(*Ctx) int { return 1 },
			func(*Ctx, int) unit { released = true; return unit{} },
			func(*Ctx, int) int { runtime.Goexit(); return 0 })
	}()
	wg.Wait()
	if !released {
		t.Error("not released")
	}
}

// A task that starts its successor, as a job that runs again and again does,
// passes on a context that does not grow.
func TestSuccessorsKeepTheContextSmall(t *testing.T) {
	withTasks(t, func(a *H_Async) {
		N_Std_Prelude_runState(nil, "Int", 0, func(c *Ctx) unit {
			var next func(c *Ctx, n int) unit
			next = func(c *Ctx, n int) unit {
				if n == 0 {
					length := 0
					for ; c != nil; c = c.parent {
						length++
					}
					if length > 5 {
						t.Errorf("the context has %d entries", length)
					}
					return unit{}
				}
				N_Std_Task_spawn(inner(c), c, func(c *Ctx) unit { return next(c, n-1) })
				return unit{}
			}
			return next(Push(c, AsyncEffect, "", a), 2000)
		})
	})
}

// The same where every job has a handler of its own, which its successor does
// not get as part of the row variable.
func TestSuccessorsUnderAHandlerKeepTheContextSmall(t *testing.T) {
	withTasks(t, func(a *H_Async) {
		var next func(c *Ctx, n int) unit
		next = func(c *Ctx, n int) unit {
			if n == 0 {
				length := 0
				for ; c != nil; c = c.parent {
					length++
				}
				if length > 5 {
					t.Errorf("the context has %d entries", length)
				}
				return unit{}
			}
			h := &H_Say{O_say: func(string) struct{} { return struct{}{} }}
			h.S = new(Live).Shared(nil)
			N_Std_Task_spawn(inner(c), Push(c, "Say", "", h), func(c *Ctx) unit { return next(Without(c, "Say", ""), n-1) })
			return unit{}
		}
		next(Push(nil, AsyncEffect, "", a), 2000)
	})
}
