package rt

import (
	"reflect"
	"unsafe"
)

// Unbox returns the value of type T that v holds.
//
// Code that knows only part of a Kelp type boxes the rest, so a value may
// arrive in another form than the one asked for: a pair of Ints as
// struct{ F0, F1 any } instead of struct{ F0, F1 int64 }, an Option<Int> as
// A_Option[any]. Unbox then converts it, whatever the depth.
func Unbox[T any](v any) T {
	if t, ok := v.(T); ok {
		return t
	}
	if s, ok := v.(interface{ share() }); ok {
		// The copy has functions of its own, which a later change of the
		// original would not reach.
		s.share()
	}
	return reshapeTo[T](v)
}

func reshapeTo[T any](v any) T {
	var out T
	reshape(reflect.ValueOf(v), reflect.ValueOf(&out).Elem())
	return out
}

var ctxType = reflect.TypeFor[*Ctx]()

// reshape stores v in out, whose type is another Go form of the same Kelp
// type. An invalid v is nil, and leaves out as it is.
func reshape(v, out reflect.Value) {
	v = unwrap(v)
	if !v.IsValid() {
		return
	}
	t := out.Type()
	if v.Type().AssignableTo(t) {
		out.Set(v)
		return
	}
	if v.Kind() != t.Kind() {
		badForm(v, t)
	}
	switch t.Kind() {
	case reflect.Slice:
		if v.IsNil() {
			return
		}
		s := reflect.MakeSlice(t, v.Len(), v.Len())
		for i := range v.Len() {
			reshape(v.Index(i), s.Index(i))
		}
		out.Set(s)
	case reflect.Map:
		if v.IsNil() {
			return
		}
		m := reflect.MakeMapWithSize(t, v.Len())
		for it := v.MapRange(); it.Next(); {
			k, x := reflect.New(t.Key()).Elem(), reflect.New(t.Elem()).Elem()
			reshape(it.Key(), k)
			reshape(it.Value(), x)
			m.SetMapIndex(k, x)
		}
		out.Set(m)
	case reflect.Struct:
		if v.NumField() != t.NumField() {
			badForm(v, t)
		}
		for i := range t.NumField() {
			reshape(v.Field(i), out.Field(i))
		}
	case reflect.Pointer:
		if v.IsNil() {
			return
		}
		if t.Elem().Kind() != reflect.Struct || v.Type().Elem().Kind() != reflect.Struct {
			// A Go pointer inside code that knows it only as Go.Ptr<a>, which
			// carries it around and never follows it.
			out.Set(reflect.NewAt(t.Elem(), unsafe.Pointer(v.Pointer())))
			return
		}
		p := reflect.New(t.Elem())
		if t.Implements(cellsType) {
			p.Interface().(cellsForm).fill(v.Interface().(cellsForm))
			out.Set(p)
			return
		}
		reshape(v.Elem(), p.Elem())
		out.Set(p)
	case reflect.Func:
		if !v.IsNil() {
			out.Set(reshapeFunc(v, t))
		}
	case reflect.Chan:
		out.Set(reshapeChan(v, t))
	default:
		badForm(v, t)
	}
}

// reshapeFunc wraps a function. One of the two forms may take a *Ctx that the
// other does not.
func reshapeFunc(f reflect.Value, t reflect.Type) reflect.Value {
	from := f.Type()
	hasCtx := func(t reflect.Type) int {
		if t.NumIn() > 0 && t.In(0) == ctxType {
			return 1
		}
		return 0
	}
	fc, tc := hasCtx(from), hasCtx(t)
	if from.NumIn()-fc != t.NumIn()-tc || from.NumOut() != t.NumOut() {
		badForm(f, t)
	}
	return reflect.MakeFunc(t, func(in []reflect.Value) []reflect.Value {
		args := make([]reflect.Value, from.NumIn())
		if fc == 1 {
			args[0] = reflect.Zero(ctxType)
			if tc == 1 {
				args[0] = in[0]
			}
		}
		for i := fc; i < len(args); i++ {
			args[i] = reflect.New(from.In(i)).Elem()
			reshape(in[i-fc+tc], args[i])
		}
		rs := f.Call(args)
		for i := range rs {
			r := reflect.New(t.Out(i)).Elem()
			reshape(rs[i], r)
			rs[i] = r
		}
		return rs
	})
}

func badForm(v reflect.Value, t reflect.Type) {
	panic(&Error{Msg: "internal error: a value of type " + v.Type().String() + " where " + t.String() + " is expected"})
}
