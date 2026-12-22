package rt

import (
	"context"
	"sync"
	"sync/atomic"
)

// A library that Go calls (SPEC.md section 9, "Kelp called from Go"). It is
// made on the first call of any of its functions, once, and lives as long as
// the process.

// published are the functions of the library by their Kelp names, each a Go
// func of the type it has in the generated package.
var published = map[string]any{}

// Publish is what the start function of a library calls for each function.
func Publish(name string, f any) { published[name] = f }

// Published returns a function for the generated package.
func Published[F any](name string) F { return published[name].(F) }

// Library makes the library when it is first needed. T holds its functions.
type Library[T any] struct {
	once      sync.Once
	begin     func()
	functions T
	// failed is set when there is no library: making it failed, or a task it
	// started crashed later.
	failed atomic.Pointer[Failed]
}

// NewLibrary describes a library. start is its start function, and functions
// collects what that published. projectFromGen is as in Main.
func NewLibrary[T any, S func() struct{} | func(*H_Async) struct{}](projectFromGen string, start S, functions func() T) *Library[T] {
	// Go may call from any goroutine.
	Tasks = true
	setProject(projectFromGen)
	l := &Library[T]{}
	l.begin = func() {
		l.failed.Store(&Failed{exited()}) // stays when Go code ends the goroutine
		if f, ok := any(start).(func(*H_Async) struct{}); ok {
			// The scope is never waited for: it is there until the process ends.
			s := open(context.Background())
			if _, x := attempt(func() struct{} { return f(s.async) }); x != nil {
				s.fail(x)
				l.failed.Store(s.ended())
				return
			}
			go func() {
				<-s.async.done
				l.failed.Store(s.ended())
			}()
		} else if _, x := attempt(any(start).(func() struct{})); x != nil {
			l.failed.Store(&Failed{x})
			return
		}
		l.functions = functions()
		l.failed.Store(nil)
	}
	return l
}

// Get returns the functions, or why there are none.
func (l *Library[T]) Get() (*T, *Failed) {
	l.once.Do(l.begin)
	if f := l.failed.Load(); f != nil {
		return nil, f
	}
	return &l.functions, nil
}

// ended is why a scope that was to last for ever is over.
func (s *scope) ended() *Failed {
	s.mu.Lock()
	defer s.mu.Unlock()
	return &Failed{s.outcome()}
}

// NilText is the crash of a function that C calls with NULL for a text.
func NilText(what string) error {
	return &Error{Msg: "C gave NULL as " + what + ", which takes a text"}
}
