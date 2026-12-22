package rt

import (
	"context"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

// A library that Go calls (SPEC.md section 9, "Kelp called from Go"): a Kelp
// function library that handles an effect, whose operations Go calls. The first
// call of any of them runs library, once, on a goroutine of its own. The
// function serve that it is given publishes the operations and then waits, so
// the handlers around it live as long as the process, or until library ends.

// serving is what the generated start function and the package share.
var serving struct {
	// functions are the operations by their Kelp names, each a Go func of the
	// type it has in the package.
	functions map[string]any
	begun     atomic.Bool
	// ready says that all are there.
	ready func()
}

// Serving begins a call of serve.
func Serving() {
	if !serving.begun.CompareAndSwap(false, true) {
		panic(&Error{Msg: "library called serve a second time: serve lasts as long as the library"})
	}
	serving.functions = map[string]any{}
}

// Publish hands over one operation.
func Publish(name string, f any) { serving.functions[name] = f }

// Serve lets Go call the operations and waits until the library is cancelled.
func Serve(ctx context.Context) {
	serving.ready()
	<-ctx.Done()
	panic(&cancellation{cause: context.Cause(ctx), err: ctx.Err()})
}

// ServeAlways is Serve for a library that requires no Async, which nothing can
// cancel.
func ServeAlways() {
	serving.ready()
	select {}
}

// Published returns an operation for the generated package.
func Published[F any](name string) F { return serving.functions[name].(F) }

// Library is what the generated package holds. T is a struct of the operations.
type Library[T any] struct {
	name  string
	start sync.Once
	run   func()
	// maker is the goroutine that runs library.
	maker atomic.Int64
	// running holds the operations while Go can call them.
	running atomic.Pointer[T]
	settled chan struct{} // closed when running or ended is set
	ended   atomic.Pointer[Failed]
}

// NewLibrary describes the library of the Kelp module called name. start is its
// start function, and functions collects what that publishes. projectFromGen
// is as in Main.
func NewLibrary[T any, S func() struct{} | func(*H_Async) struct{}](name, projectFromGen string, start S, functions func() T) *Library[T] {
	// Go may call from any goroutine.
	Tasks = true
	setProject(projectFromGen)
	l := &Library[T]{name: name, settled: make(chan struct{})}
	var settle sync.Once
	serving.ready = func() {
		fs := functions()
		l.running.Store(&fs)
		settle.Do(func() { close(l.settled) })
	}
	l.run = func() {
		l.maker.Store(goroutine())
		why := exited()
		defer func() {
			l.end(why)
			settle.Do(func() { close(l.settled) })
		}()
		_, why = attempt(func() struct{} {
			if f, ok := any(start).(func(*H_Async) struct{}); ok {
				s := open(context.Background())
				return run(s, nil, func(*Ctx) struct{} { return f(s.async) })
			}
			return any(start).(func() struct{})()
		})
	}
	return l
}

// end records why the library is over.
func (l *Library[T]) end(why any) {
	msg := "it returned"
	if !serving.begun.Load() {
		msg = "it returned without calling serve"
	}
	if why != nil {
		msg = crash(why).Error()
	}
	l.ended.Store(&Failed{&Crashed{Msg: "the library " + l.name + " is not running: " + msg, Value: why}})
	l.running.Store(nil)
}

// Get returns the operations, or why there are none. The first call makes the
// library, and those that come meanwhile wait for it.
func (l *Library[T]) Get() (*T, *Failed) {
	if fs := l.running.Load(); fs != nil {
		return fs, nil
	}
	l.start.Do(func() { go l.run() })
	select {
	case <-l.settled:
	default:
		if l.maker.Load() == goroutine() {
			return nil, &Failed{&Crashed{Msg: "the library " + l.name + " was called by its own function library before that called serve, and would wait for itself"}}
		}
		<-l.settled
	}
	if fs := l.running.Load(); fs != nil {
		return fs, nil
	}
	return nil, l.ended.Load()
}

// goroutine is the number of the calling goroutine. Go gives it only in the
// text of a stack, which takes about a microsecond, so it is asked for only by
// calls that wait for a library to start.
func goroutine() int64 {
	var buf [40]byte
	text := strings.TrimPrefix(string(buf[:runtime.Stack(buf[:], false)]), "goroutine ")
	number, _, _ := strings.Cut(text, " ")
	n, err := strconv.ParseInt(number, 10, 64)
	if err != nil {
		return -1
	}
	return n
}

// NilText is the crash of a function that C calls with NULL for a text.
func NilText(what string) error {
	return &Error{Msg: "C gave NULL as " + what + ", which takes a text"}
}
