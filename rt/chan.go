package rt

import (
	"math/rand"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
)

// Natives of Std.Chan (std/Std/Chan.kelp).
//
// A Chan<a> is Go's chan A, so channels cross to Go and back as they are.

func N_Std_Chan_make[A any](a *H_Async, capacity int64) chan A {
	a.Check()
	return make(chan A, max(capacity, 0))
}

// N_Std_Chan__isChannel reports whether a value of type c<a> is a Go channel;
// an instance of Source or Sink may be for another type. This and the next
// two are passed the text of A (see Push), which they do not need.
func N_Std_Chan__isChannel[A any](_ string, c any) bool {
	switch c.(type) {
	case chan A, <-chan A, chan<- A:
		return true
	}
	return c != nil && reflect.TypeOf(c).Kind() == reflect.Chan
}

func N_Std_Chan__receiving[A any](_ string, c any) <-chan A {
	if c, ok := c.(chan A); ok {
		return c
	}
	return Unbox[<-chan A](c)
}

func N_Std_Chan__sending[A any](_ string, c any) chan<- A {
	if c, ok := c.(chan A); ok {
		return c
	}
	return Unbox[chan<- A](c)
}

func N_Std_Chan__send[A any](a *H_Async, c chan<- A, value A) bool {
	a.Check()
	if t := trueElem[A](word(c)); t != nil {
		i, _, sent := selectCases(a, []reflect.SelectCase{sendCase(asChan(word(c), t), value)})
		return i == 0 && sent
	}
	sent, cancelled := send(c, value, a.done())
	if cancelled {
		panic(a.cancelled())
	}
	return sent
}

func send[A any](c chan<- A, value A, done <-chan struct{}) (sent, cancelled bool) {
	stop, ok := beginSend(word(c))
	if !ok {
		return false, false
	}
	defer endSend(word(c))
	defer func() {
		if x := recover(); x != nil {
			if !sentOnClosed(x) {
				panic(x)
			}
			sent, cancelled = false, false
		}
	}()
	select {
	case c <- value:
		return true, false
	default:
	}
	select {
	case c <- value:
		return true, false
	case <-stop:
		return false, false
	case <-done:
		return false, true
	}
}

// sentOnClosed recognises the panic of a send on a closed channel.
func sentOnClosed(x any) bool {
	e, ok := x.(runtime.Error)
	return ok && strings.Contains(e.Error(), "send on closed channel")
}

func N_Std_Chan__receive[A, B any](a *H_Async, c <-chan A, some func(A) B, none func() B) B {
	a.Check()
	var v A
	var ok bool
	if t := trueElem[A](word(c)); t != nil {
		_, r, received := selectCases(a, []reflect.SelectCase{{Dir: reflect.SelectRecv, Chan: asChan(word(c), t)}})
		if ok = received; ok {
			v = Unbox[A](r.Interface())
		}
	} else {
		select {
		case v, ok = <-c:
		default:
			select {
			case v, ok = <-c:
			case <-a.done():
				panic(a.cancelled())
			}
		}
	}
	if ok {
		return some(checked(v))
	}
	return none()
}

func N_Std_Chan__close[A any](a *H_Async, c chan<- A) struct{} {
	a.Check()
	closeOnce(word(c), func() {
		defer func() {
			if x := recover(); x != nil {
				if e, ok := x.(runtime.Error); !ok || !strings.Contains(e.Error(), "close of closed channel") {
					panic(x)
				}
			}
		}()
		close(c)
	})
	return struct{}{}
}

// Case is the Go form of Chan.Case<b>.
type Case[B any] struct{ C *SelectCase }

// SelectCase is one case of a select: receiving when Dir is SelectRecv. A
// case that waits for time has no channel before the select starts.
type SelectCase struct {
	c      reflect.SelectCase
	timed  bool
	after  time.Duration
	result func(v reflect.Value, ok bool) any
}

func N_Std_Chan__onReceive[A, B any](c <-chan A, some func(A) B, none func() B) Case[B] {
	ch := reflect.ValueOf(c)
	if t := trueElem[A](word(c)); t != nil {
		ch = asChan(word(c), t)
	}
	return Case[B]{&SelectCase{
		c: reflect.SelectCase{Dir: reflect.SelectRecv, Chan: ch},
		result: func(v reflect.Value, ok bool) any {
			if !ok {
				return none()
			}
			if a, ok := v.Interface().(A); ok {
				return some(checked(a))
			}
			return some(checked(Unbox[A](v.Interface())))
		},
	}}
}

func N_Std_Chan__onSend[A, B any](c chan<- A, value A, result func(bool) B) Case[B] {
	ch := reflect.ValueOf(c)
	if t := trueElem[A](word(c)); t != nil {
		ch = asChan(word(c), t)
	}
	return Case[B]{&SelectCase{
		c:      sendCase(ch, value),
		result: func(_ reflect.Value, ok bool) any { return result(ok) },
	}}
}

func N_Std_Chan__onTimeout[D, B any](duration D, result func() B) Case[B] {
	return Case[B]{&SelectCase{
		timed:  true,
		after:  durationOf(duration),
		result: func(reflect.Value, bool) any { return result() },
	}}
}

// sendCase sends value, in the form the channel holds.
func sendCase[A any](c reflect.Value, value A) reflect.SelectCase {
	v := reflect.New(c.Type().Elem()).Elem()
	reshape(reflect.ValueOf(&value).Elem(), v)
	return reflect.SelectCase{Dir: reflect.SelectSend, Chan: c, Send: v}
}

func N_Std_Chan_select[B any](a *H_Async, cases []Case[B]) B {
	a.Check()
	cs := make([]reflect.SelectCase, len(cases))
	for i, c := range cases {
		cs[i] = c.C.c
		if c.C.timed {
			timer := time.NewTimer(c.C.after)
			defer timer.Stop()
			cs[i] = reflect.SelectCase{Dir: reflect.SelectRecv, Chan: reflect.ValueOf(timer.C)}
		}
	}
	i, v, ok := selectCases(a, cs)
	if cases[i].C.timed {
		// Time counts only when nothing else can go ahead, and Go chooses at random.
		var others []reflect.SelectCase
		var at []int
		for j, c := range cases {
			if !c.C.timed {
				others, at = append(others, cs[j]), append(at, j)
			}
		}
		others = append(others, reflect.SelectCase{Dir: reflect.SelectDefault})
		if j, w, sent := selectCases(a, others); j < len(at) {
			i, v, ok = at[j], w, sent
		}
	}
	return Unbox[B](cases[i].C.result(v, ok))
}

// selectCases waits until one of the cases can go ahead, and does it. ok is
// false when its channel was closed.
func selectCases(a *H_Async, cases []reflect.SelectCase) (i int, v reflect.Value, ok bool) {
	n := len(cases)
	all := append(make([]reflect.SelectCase, 0, n+1), cases...)
	all = append(all, reflect.SelectCase{Dir: reflect.SelectRecv, Chan: reflect.ValueOf(a.done())})
	for i, c := range cases {
		if c.Dir != reflect.SelectSend {
			continue
		}
		stop, ok := beginSend(c.Chan.UnsafePointer())
		if !ok {
			return i, reflect.Value{}, false
		}
		defer endSend(c.Chan.UnsafePointer())
		if stop != nil {
			all = append(all, reflect.SelectCase{Dir: reflect.SelectRecv, Chan: reflect.ValueOf(stop)})
		}
	}
	i, v, ok, closed := trySelect(all)
	switch {
	case closed || i > n:
		return closedSend(cases)
	case i == n:
		panic(a.cancelled())
	}
	return i, v, ok || cases[i].Dir == reflect.SelectSend
}

// trySelect is reflect.Select, with closed set instead of the panic when it
// chose a send on a closed channel.
func trySelect(cases []reflect.SelectCase) (i int, v reflect.Value, ok, closed bool) {
	defer func() {
		if x := recover(); x != nil {
			if !sentOnClosed(x) {
				panic(x)
			}
			closed = true
		}
	}()
	i, v, ok = reflect.Select(cases)
	return i, v, ok, false
}

// closedSend finds a send whose channel is closed: Go does not say which one
// it was. A send that can go ahead by now is as good.
func closedSend(cases []reflect.SelectCase) (int, reflect.Value, bool) {
	for _, i := range rand.Perm(len(cases)) {
		if cases[i].Dir != reflect.SelectSend {
			continue
		}
		if sendStopped(cases[i].Chan.UnsafePointer()) {
			return i, reflect.Value{}, false
		}
		j, _, _, closed := trySelect([]reflect.SelectCase{cases[i], {Dir: reflect.SelectDefault}})
		if closed || j == 0 {
			return i, reflect.Value{}, !closed
		}
	}
	panic(&Error{Msg: "internal error: no closed channel in a select"})
}

// Channels in another form.
//
// Code that knows only part of a type boxes the rest (see Unbox), and may
// hold a chan int64 as a chan any. Unlike other values a channel cannot be
// copied into that form. It is carried as the same pointer under the other
// type, the type it was made with is written down, and the operations above
// look it up. Only channels that went through such code are ever written
// down, and only while they exist.

var (
	recast  atomic.Int64 // the number of entries of madeAs
	madeAs  = map[uintptr]reflect.Type{}
	recastM sync.RWMutex
)

// word is the pointer a channel is.
func word[C any](c C) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&c)) }

// trueElem returns the element type of the channel when it is not A.
func trueElem[A any](c unsafe.Pointer) reflect.Type {
	if recast.Load() == 0 {
		return nil
	}
	recastM.RLock()
	t := madeAs[uintptr(c)]
	recastM.RUnlock()
	if t == nil || t == reflect.TypeFor[A]() {
		return nil
	}
	return t
}

// asChan is the channel with element type t.
func asChan(c unsafe.Pointer, t reflect.Type) reflect.Value {
	return reflect.NewAt(reflect.ChanOf(reflect.BothDir, t), unsafe.Pointer(&c)).Elem()
}

// reshapeChan returns channel v under the channel type t.
func reshapeChan(v reflect.Value, t reflect.Type) reflect.Value {
	c := v.UnsafePointer()
	if c != nil && v.Type().Elem() != t.Elem() {
		recastM.Lock()
		if key := uintptr(c); madeAs[key] == nil {
			madeAs[key] = v.Type().Elem()
			recast.Add(1)
			runtime.SetFinalizer((*byte)(c), func(*byte) {
				recastM.Lock()
				delete(madeAs, key)
				recast.Add(-1)
				recastM.Unlock()
			})
		}
		recastM.Unlock()
	}
	return reflect.NewAt(t, unsafe.Pointer(&c)).Elem()
}
