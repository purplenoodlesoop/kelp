package rt

import (
	"reflect"
	"strconv"
)

// Go values that emitted code cannot handle with a plain Go expression.

// Fixed is a Kelp value of a fixed-size Go array of any size, Go.Array<a>.
// Nothing changes the items of one.
type Fixed[T any] []T

// Sized returns the items of a Go.Array for a Go array of size n, and stops
// the program when it has another size.
func Sized[T any](xs Fixed[T], n int) Fixed[T] {
	if len(xs) != n {
		panic(&Error{Msg: "a Go array of " + strconv.Itoa(n) + " items is needed here, and this Go.Array has " + strconv.Itoa(len(xs))})
	}
	return xs
}

// ArrayAny returns a Go.Array as the Go array it stands for, for a parameter
// of type any.
func ArrayAny[T any](xs Fixed[T]) any {
	a := reflect.New(reflect.ArrayOf(len(xs), reflect.TypeFor[T]())).Elem()
	reflect.Copy(a, reflect.ValueOf([]T(xs)))
	return a.Interface()
}

// IsNil reports whether a value of a type known only at run time is nil.
func IsNil(v any) bool {
	if v == nil {
		return true
	}
	switch r := reflect.ValueOf(v); r.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Map, reflect.Func, reflect.Chan, reflect.UnsafePointer:
		return r.IsNil()
	}
	return false
}

// Some Go types cannot be named outside their package. Emitted code holds a
// value of one, or of a type made from one, as any, and uses it through
// reflection.

// GoCall calls a function and returns its results.
func GoCall(f any, args ...any) []reflect.Value {
	fv := reflect.ValueOf(f)
	return fv.Call(goArgs(fv.Type(), args, false))
}

// GoCallSlice is GoCall for a variadic function whose last argument is the
// slice of the extra ones.
func GoCallSlice(f any, args ...any) []reflect.Value {
	fv := reflect.ValueOf(f)
	return fv.CallSlice(goArgs(fv.Type(), args, true))
}

func goArgs(t reflect.Type, args []any, slice bool) []reflect.Value {
	in := make([]reflect.Value, len(args))
	for i, a := range args {
		pt := reflect.Type(nil)
		if t.IsVariadic() && !slice && i >= t.NumIn()-1 {
			pt = t.In(t.NumIn() - 1).Elem()
		} else {
			pt = t.In(i)
		}
		in[i] = goValue(a, pt)
	}
	return in
}

// goValue gives a value the type t: that of a parameter or a field.
func goValue(v any, t reflect.Type) reflect.Value {
	out := reflect.New(t).Elem()
	reshape(reflect.ValueOf(v), out)
	return out
}

// GoMethod returns a method of a value. A pointer method is called on a copy.
func GoMethod(recv any, name string) any {
	v := reflect.ValueOf(recv)
	m := v.MethodByName(name)
	if !m.IsValid() {
		p := reflect.New(v.Type())
		p.Elem().Set(v)
		m = p.MethodByName(name)
	}
	return m.Interface()
}

// GoResult returns result i of a call.
func GoResult[T any](rs []reflect.Value, i int) T {
	t, _ := rs[i].Interface().(T)
	return t
}

// GoField reads a field of a struct, or of the struct behind a pointer.
func GoField[T any](v any, name string) T {
	t, _ := goField(v, name).Interface().(T)
	return t
}

// GoFieldAddr returns a pointer to a field of the struct behind a pointer.
func GoFieldAddr[T any](v any, name string) T {
	t, _ := goField(v, name).Addr().Interface().(T)
	return t
}

// CopySlice returns a Go slice of the items of an array.
func CopySlice[T any](xs []T) []T { return append([]T{}, xs...) }

// GoSetField sets a field of the struct behind a pointer.
func GoSetField(p any, name string, v any) {
	f := goField(p, name)
	f.Set(goValue(v, f.Type()))
}

// GoCopy returns a pointer to a copy of a struct, and GoStruct the struct
// behind such a pointer.
func GoCopy(v any) any {
	p := reflect.New(reflect.TypeOf(v))
	p.Elem().Set(reflect.ValueOf(v))
	return p.Interface()
}

func GoStruct(p any) any { return reflect.ValueOf(p).Elem().Interface() }

func goField(v any, name string) reflect.Value {
	r := reflect.ValueOf(v)
	if r.Kind() == reflect.Pointer {
		r = r.Elem()
	}
	return r.FieldByName(name)
}

// AsInt gives the Int in a Go interface value: an int64 or an int.
func AsInt(v any) (int64, bool) {
	switch n := v.(type) {
	case int64:
		return n, true
	case int:
		return int64(n), true
	}
	return 0, false
}

// AsUInt gives the UInt64 in a Go interface value: a uint64 or a uint.
func AsUInt(v any) (uint64, bool) {
	switch n := v.(type) {
	case uint64:
		return n, true
	case uint:
		return uint64(n), true
	}
	return 0, false
}
