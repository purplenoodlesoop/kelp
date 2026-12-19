package rt

import (
	"reflect"
	"strconv"
	"sync"
	"sync/atomic"
)

// Unit is the value of type Unit.
var Unit any = struct{}{}

// Tuple is a tuple of two or more values.
type Tuple []any

// Record is an immutable record. Labels are sorted and shared by every
// record built from the same literal; Values are in label order. Emitted
// code indexes Values directly when it knows the record's closed type and
// uses Get otherwise (row-polymorphic access).
type Record struct {
	Labels []string
	Values []any
}

// Get returns the field with the given label.
func (r *Record) Get(label string) any {
	return r.Values[r.index(label)]
}

func (r *Record) index(label string) int {
	for i, l := range r.Labels {
		if l == label {
			return i
		}
	}
	panic(&Error{Msg: "record has no field " + strconv.Quote(label)})
}

// Copy returns a copy of r whose Values may be replaced (record update).
func (r *Record) Copy() *Record {
	v := make([]any, len(r.Values))
	copy(v, r.Values)
	return &Record{Labels: r.Labels, Values: v}
}

// Set replaces the field with the given label. It is only used on a fresh
// Copy.
func (r *Record) Set(label string, v any) { r.Values[r.index(label)] = v }

// Lazy holds a top-level value, computed on first use. Top-level values
// are pure (checker rule E0406), so they are computed with the root
// context.
type Lazy struct {
	done atomic.Bool
	mu   sync.Mutex
	v    any
}

// Get returns the value, computing it with init on first use.
func (l *Lazy) Get(init func(*Ctx) any) any {
	if l.done.Load() {
		return l.v
	}
	return l.slow(init)
}

func (l *Lazy) slow(init func(*Ctx) any) any {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.done.Load() {
		l.v = init(nil)
		l.done.Store(true)
	}
	return l.v
}

// Call calls the Kelp function value f with args. Emitted code calls known
// arities directly; Call serves natives and unusual arities.
func Call(ctx *Ctx, f any, args ...any) any {
	switch len(args) {
	case 0:
		return f.(func(*Ctx) any)(ctx)
	case 1:
		return f.(func(*Ctx, any) any)(ctx, args[0])
	case 2:
		return f.(func(*Ctx, any, any) any)(ctx, args[0], args[1])
	case 3:
		return f.(func(*Ctx, any, any, any) any)(ctx, args[0], args[1], args[2])
	case 4:
		return f.(func(*Ctx, any, any, any, any) any)(ctx, args[0], args[1], args[2], args[3])
	}
	in := make([]reflect.Value, len(args)+1)
	in[0] = reflect.ValueOf(ctx)
	for i := range args {
		in[i+1] = reflect.ValueOf(&args[i]).Elem()
	}
	return reflect.ValueOf(f).Call(in)[0].Interface()
}
