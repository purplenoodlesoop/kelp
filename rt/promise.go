package rt

import (
	"os"
	"sync"
	"time"
)

// Go.pure is a promise that the result depends only on what the code is given.
// A test binary run with KELP_CHECK_PROMISES holds every call to it: it runs the
// code again, with another environment and another time zone, and crashes when the
// results differ. What hangs on the order of a map, the clock,
// chance or the machine shows that way. Programs do not contain the check: only
// RunTests turns it on.
const promisesEnv = "KELP_CHECK_PROMISES"

var checkPromises bool

// N_Std_Go_pure runs the action: the reason is for the compiler and for people.
func N_Std_Go_pure[A any](ctx *Ctx, reason string, action func(*Ctx) A) A {
	if checkPromises {
		return repeated(reason, func() A { return action(ctx) })
	}
	return action(ctx)
}

func repeated[A any](reason string, run func() A) A {
	first, failed := attempt(run)
	one := agreed(first, failed)
	// Several times, since two walks through a small map are often alike.
	for range 5 {
		var again A
		var failedToo any
		elsewhere(func() { again, failedToo = attempt(run) })
		two := agreed(again, failedToo)
		// Two errors that Go made are the same when they say the same.
		if Equal(one, two) || failed != nil && failedToo != nil && Show(one) == Show(two) {
			continue
		}
		panic(&Error{Msg: "Go.pure does not keep its promise, \"" + reason + "\": the same call gave\n  " + Show(one) + "\nand then\n  " + Show(two)})
	}
	if failed != nil {
		panic(failed)
	}
	return first
}

// agreed is what two runs have to agree on.
func agreed(result, failed any) any {
	switch x := failed.(type) {
	case nil:
		return result
	case interface{ held() any }:
		return x.held()
	case error:
		return x.Error()
	}
	return "failed"
}

func (f *Frame[R]) held() any   { return f.Value }
func (a *aborted[R]) held() any { return a.value }

var moved sync.Mutex

// elsewhere runs f as if the program had been started on another machine.
// Where that is under way already, f runs in it.
func elsewhere(f func()) {
	if !moved.TryLock() {
		f()
		return
	}
	defer moved.Unlock()
	for name, value := range map[string]string{"TZ": "Pacific/Chatham", "LANG": "tr_TR.UTF-8", "LC_ALL": "tr_TR.UTF-8", "HOME": "/elsewhere", "USER": "nobody", "GODEBUG": "elsewhere=1"} {
		old, was := os.LookupEnv(name)
		os.Setenv(name, value)
		defer func() {
			if was {
				os.Setenv(name, old)
			} else {
				os.Unsetenv(name)
			}
		}()
	}
	local := time.Local
	time.Local = time.FixedZone("elsewhere", 12*3600+45*60)
	defer func() { time.Local = local }()
	f()
}
