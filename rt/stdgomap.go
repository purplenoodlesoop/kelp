package rt

import (
	"fmt"
	"reflect"
)

// Natives of Std.Go for maps and fixed-size arrays.
//
// Go wants to know that the keys of a map can be compared, which the type
// parameters of generic Kelp code do not say. So generic code holds a Go.Map
// as any, and these work through reflection, with short cuts for the usual
// keys.

func N_Std_Go_arrayToMap[K, V any](entries []struct {
	F0 K
	F1 V
}) any {
	m := reflect.MakeMapWithSize(reflect.MapOf(reflect.TypeFor[K](), reflect.TypeFor[V]()), len(entries))
	for i := range entries {
		m.SetMapIndex(itemOf(&entries[i].F0), itemOf(&entries[i].F1))
	}
	return m.Interface()
}

// itemOf returns the reflect.Value of a variable, also when it holds a nil
// interface.
func itemOf[T any](p *T) reflect.Value { return reflect.ValueOf(p).Elem() }

func valueOf[T any](v reflect.Value) T {
	t, _ := v.Interface().(T)
	return checked(t)
}

func N_Std_Go_mapToArray[K, V any](m any) []struct {
	F0 K
	F1 V
} {
	r := reflect.ValueOf(m)
	out := make([]struct {
		F0 K
		F1 V
	}, 0, r.Len())
	if t := r.Type(); t.Key() == reflect.TypeFor[K]() && t.Elem() == reflect.TypeFor[V]() {
		// Written in place, which allocates nothing for an entry.
		for it := r.MapRange(); it.Next(); {
			out = append(out, struct {
				F0 K
				F1 V
			}{})
			e := &out[len(out)-1]
			reflect.ValueOf(&e.F0).Elem().SetIterKey(it)
			reflect.ValueOf(&e.F1).Elem().SetIterValue(it)
			e.F0 = checked(e.F0)
			e.F1 = checked(e.F1)
		}
		return out
	}
	for it := r.MapRange(); it.Next(); {
		out = append(out, struct {
			F0 K
			F1 V
		}{valueOf[K](it.Key()), valueOf[V](it.Value())})
	}
	return out
}

func N_Std_Go_mapKeys[K, V any](m any) []K {
	r := reflect.ValueOf(m)
	out := make([]K, 0, r.Len())
	for it := r.MapRange(); it.Next(); {
		out = append(out, valueOf[K](it.Key()))
	}
	return out
}

func N_Std_Go_mapLength[K, V any](m any) int64 { return int64(reflect.ValueOf(m).Len()) }

func N_Std_Go__mapHas[K, V any](m any, k K) bool {
	_, ok := lookup[K, V](m, k)
	return ok
}

func N_Std_Go__mapAt[K, V any](m any, k K) V {
	v, _ := lookup[K, V](m, k)
	return v
}

func lookup[K, V any](m any, k K) (v V, ok bool) {
	switch key := any(k).(type) {
	case string:
		if m, isMap := m.(map[string]V); isMap {
			v, ok = m[key]
			return checked(v), ok
		}
	case int64:
		if m, isMap := m.(map[int64]V); isMap {
			v, ok = m[key]
			return checked(v), ok
		}
	}
	if r := reflect.ValueOf(m).MapIndex(itemOf(&k)); r.IsValid() {
		return valueOf[V](r), true
	}
	return v, false
}

func N_Std_Go_mapSet[K, V any](m any, k K, v V) struct{} {
	r := reflect.ValueOf(m)
	if r.IsNil() {
		panic(&Error{Msg: fmt.Sprintf("Go.mapSet: the Go map of type %T is nil, and nothing can be put in it; make one with Go.arrayToMap", m)})
	}
	r.SetMapIndex(itemOf(&k), itemOf(&v))
	return struct{}{}
}

func N_Std_Go_mapRemove[K, V any](m any, k K) struct{} {
	reflect.ValueOf(m).SetMapIndex(itemOf(&k), reflect.Value{})
	return struct{}{}
}

func N_Std_Go_mapForEach[K, V any](ctx *Ctx, m any, action func(*Ctx, K, V) struct{}) struct{} {
	for it := reflect.ValueOf(m).MapRange(); it.Next(); {
		action(ctx, valueOf[K](it.Key()), valueOf[V](it.Value()))
	}
	return struct{}{}
}

func N_Std_Go_fixedToArray[A any](xs Fixed[A]) []A { return checkedItems(append([]A{}, xs...)) }
func N_Std_Go_arrayToFixed[A any](xs []A) Fixed[A] { return xs }
