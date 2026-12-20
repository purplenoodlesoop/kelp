package rt

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
)

// Variant is implemented by the generated type of every Kelp variant type:
// it reports the variant's name and fields, so that Equal and Show see
// variants without knowing their layout.
type Variant interface {
	KelpVariant() (name string, fields []any)
}

var variantType = reflect.TypeOf((*Variant)(nil)).Elem()

// kind classifies a Kelp record or tuple, an unnamed struct whose field
// names follow the emitter's convention.
func structKind(t reflect.Type) (record, tuple bool) {
	if t.Name() != "" || t.NumField() == 0 {
		return t.Name() == "" && t.NumField() == 0, false
	}
	f := t.Field(0).Name
	return strings.HasPrefix(f, "F_"), f == "F0"
}

// Equal reports whether two Kelp values are structurally equal: numbers,
// strings, booleans and unit by value, arrays, tuples and records element
// by element, variants by variant and fields. Functions are never equal.
// Opaque Go values are compared with == when their type is comparable and
// with reflect.DeepEqual otherwise.
func Equal(a, b any) bool { return equal(reflect.ValueOf(a), reflect.ValueOf(b)) }

func equal(a, b reflect.Value) bool {
	if !a.IsValid() || !b.IsValid() {
		return a.IsValid() == b.IsValid()
	}
	if a.Type() != b.Type() {
		return false
	}
	t := a.Type()
	if t.Implements(variantType) {
		an, af := a.Interface().(Variant).KelpVariant()
		bn, bf := b.Interface().(Variant).KelpVariant()
		if an != bn || len(af) != len(bf) {
			return false
		}
		for i := range af {
			if !equal(reflect.ValueOf(af[i]), reflect.ValueOf(bf[i])) {
				return false
			}
		}
		return true
	}
	switch t.Kind() {
	case reflect.Func:
		return false
	case reflect.Interface:
		if a.IsNil() || b.IsNil() {
			return a.IsNil() == b.IsNil()
		}
		return equal(a.Elem(), b.Elem())
	case reflect.Slice:
		if t.Name() == "" && t.Elem().Kind() != reflect.Uint8 {
			if a.Len() != b.Len() {
				return false
			}
			for i := 0; i < a.Len(); i++ {
				if !equal(a.Index(i), b.Index(i)) {
					return false
				}
			}
			return true
		}
	case reflect.Struct:
		if rec, tup := structKind(t); rec || tup {
			for i := 0; i < t.NumField(); i++ {
				if !equal(a.Field(i), b.Field(i)) {
					return false
				}
			}
			return true
		}
	}
	if t.Comparable() {
		return a.Interface() == b.Interface()
	}
	return reflect.DeepEqual(a.Interface(), b.Interface())
}

// Show renders a Kelp value in source syntax: numbers as literals, strings
// quoted, True and False, (), arrays [a, b], tuples (a, b), records
// { label = value, ... } with sorted labels, variants Name or Name(a, b).
// Functions print as <function> and opaque Go values with fmt's %v.
func Show(v any) string {
	var b strings.Builder
	show(&b, reflect.ValueOf(v))
	return b.String()
}

func show(b *strings.Builder, v reflect.Value) {
	if !v.IsValid() {
		b.WriteString("<nil>")
		return
	}
	t := v.Type()
	if t.Implements(variantType) {
		name, fields := v.Interface().(Variant).KelpVariant()
		b.WriteString(name)
		if len(fields) > 0 {
			b.WriteByte('(')
			for i, f := range fields {
				if i > 0 {
					b.WriteString(", ")
				}
				show(b, reflect.ValueOf(f))
			}
			b.WriteByte(')')
		}
		return
	}
	if t.Name() == "" || t.PkgPath() == "" {
		switch t.Kind() {
		case reflect.Int32:
			b.WriteString(strconv.FormatInt(v.Int(), 10))
			return
		case reflect.Int64:
			b.WriteString(strconv.FormatInt(v.Int(), 10))
			return
		case reflect.Float64:
			b.WriteString(showFloat(v.Float()))
			return
		case reflect.String:
			b.WriteString(Quote(v.String()))
			return
		case reflect.Bool:
			if v.Bool() {
				b.WriteString("True")
			} else {
				b.WriteString("False")
			}
			return
		case reflect.Func:
			b.WriteString("<function>")
			return
		case reflect.Interface:
			if v.IsNil() {
				b.WriteString("<nil>")
				return
			}
			show(b, v.Elem())
			return
		case reflect.Slice:
			if t.Elem().Kind() != reflect.Uint8 {
				b.WriteByte('[')
				for i := 0; i < v.Len(); i++ {
					if i > 0 {
						b.WriteString(", ")
					}
					show(b, v.Index(i))
				}
				b.WriteByte(']')
				return
			}
		case reflect.Struct:
			rec, tup := structKind(t)
			switch {
			case t.NumField() == 0:
				b.WriteString("()")
				return
			case tup:
				b.WriteByte('(')
				for i := 0; i < t.NumField(); i++ {
					if i > 0 {
						b.WriteString(", ")
					}
					show(b, v.Field(i))
				}
				b.WriteByte(')')
				return
			case rec:
				b.WriteString("{ ")
				for i := 0; i < t.NumField(); i++ {
					if i > 0 {
						b.WriteString(", ")
					}
					b.WriteString(strings.ReplaceAll(strings.TrimPrefix(t.Field(i).Name, "F_"), "__", "_") + " = ")
					show(b, v.Field(i))
				}
				b.WriteString(" }")
				return
			}
		}
	}
	fmt.Fprintf(b, "%v", v.Interface())
}
