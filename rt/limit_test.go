package rt

import (
	"context"
	"testing"
	"time"
)

// Limits that end while other goroutines move the clock: none is told after its
// end, and each says what the clock says.
func TestLimitsWhileTheClockMoves(t *testing.T) {
	rounds := 2000
	if testing.Short() {
		rounds = 200
	}
	withTasks(t, func(a *H_Async) {
		N_Std_Prelude_runState(nil, "Int", int64(0), func(c *Ctx) unit {
			N_Std_Task_all(a, c, make([]int, 4), 4, func(c *Ctx, _ int) unit {
				a, clock := inner(c), Get[*H_State[int64]](c, "Std.Prelude.State", "Int")
				for i := range rounds {
					start := clock.O_get()
					gone := func(c *Ctx) nanoseconds {
						return nanoseconds{Get[*H_State[int64]](c, "Std.Prelude.State", "Int").O_get() - start}
					}
					const limit = int64(time.Hour)
					passes := i%2 == 0
					ended := N_Std_Time__timeout(a, c, nanoseconds{limit}, gone, func(c *Ctx) unit {
						clock := Get[*H_State[int64]](c, "Std.Prelude.State", "Int")
						if passes {
							N_Std_Time__move(clock, "Int", func(now int64) int64 { return now + limit })
							inner(c).Check()
							t.Error("the limit is over, and the task goes on")
						}
						return unit{}
					}, func(unit) bool { return false }, func() bool { return true })
					if passes && !ended {
						t.Error("the limit has passed, and there is a result")
					}
				}
				return unit{}
			})
			return unit{}
		})
	})
	if n := limits.count.Load(); n != 0 || len(limits.all) != 0 {
		t.Errorf("%d limits are left", n)
	}
}

// A limit costs what Task.timeout does, nearly: go test ./rt -bench Limit.
func BenchmarkLimit(b *testing.B) {
	hour := nanoseconds{int64(time.Hour)}
	action := func(*Ctx) unit { return unit{} }
	some, none := func(unit) bool { return true }, func() bool { return false }
	runTasks(context.Background(), func(a *H_Async) {
		b.Run("Task", func(b *testing.B) {
			b.ReportAllocs()
			for range b.N {
				N_Std_Task__timeout(a, nil, hour, action, some, none)
			}
		})
		b.Run("Time", func(b *testing.B) {
			b.ReportAllocs()
			start := time.Now()
			gone := func(*Ctx) nanoseconds { return nanoseconds{int64(time.Since(start))} }
			for range b.N {
				N_Std_Time__timeout(a, nil, hour, gone, action, some, none)
			}
		})
	})
}
