package rt

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
)

// Variant is implemented by the generated type of every Kelp variant type:
// it reports the variant's name, the names of its fields (nil when they
// have none) and their values, so that Equal and Show see
// variants without knowing their layout.
type Variant interface {
	KelpVariant() (name string, labels []string, fields []any)
}

var (
	variantType = reflect.TypeFor[Variant]()
	charType    = reflect.TypeFor[Char]()
)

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
// by element, declared types by variant and fields. Functions are never equal.
// Opaque Go values are compared with == when their type is comparable and
// with reflect.DeepEqual otherwise. Two values of one Kelp type may differ in
// Go type where one was built by code that had to box parts of it.
func Equal(a, b any) bool { return equal(reflect.ValueOf(a), reflect.ValueOf(b)) }

func equal(a, b reflect.Value) bool {
	a, b = unwrap(a), unwrap(b)
	if !a.IsValid() || !b.IsValid() {
		return a.IsValid() == b.IsValid()
	}
	t := a.Type()
	if t.Implements(variantType) {
		if !b.Type().Implements(variantType) {
			return false
		}
		if ac, ok := contentsOf(t, a.Interface().(Variant)); ok {
			bc, ok := contentsOf(b.Type(), b.Interface().(Variant))
			return ok && equalContents(ac, bc)
		}
		an, _, af := a.Interface().(Variant).KelpVariant()
		bn, _, bf := b.Interface().(Variant).KelpVariant()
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
	if t.Kind() != b.Kind() {
		return false
	}
	switch t.Kind() {
	case reflect.Func:
		return false
	case reflect.Slice:
		if t.Name() == "" && t.Elem().Kind() != reflect.Uint8 {
			if a.Len() != b.Len() {
				return false
			}
			for i := range a.Len() {
				if !equal(a.Index(i), b.Index(i)) {
					return false
				}
			}
			return true
		}
	case reflect.Struct:
		if rec, tup := structKind(t); rec || tup {
			if t.NumField() != b.NumField() {
				return false
			}
			for i := range t.NumField() {
				if !equal(a.Field(i), b.Field(i)) {
					return false
				}
			}
			return true
		}
	}
	if t != b.Type() {
		return false
	}
	if t.Comparable() {
		return a.Interface() == b.Interface()
	}
	return reflect.DeepEqual(a.Interface(), b.Interface())
}

// unwrap returns the value inside any number of interfaces, or the zero
// Value for nil.
func unwrap(v reflect.Value) reflect.Value {
	for v.IsValid() && v.Kind() == reflect.Interface {
		v = v.Elem()
	}
	return v
}

// Show renders a Kelp value in source syntax: numbers as literals, strings
// quoted, True and False, (), arrays [a, b], tuples (a, b), records
// (label = value, ...) with sorted labels, declared types Name, Name(a) or
// Name(label = a, ...).
// Functions print as <function> and opaque Go values with fmt's %v.
func Show(v any) string {
	var b strings.Builder
	show(&b, reflect.ValueOf(v))
	return b.String()
}

// isSecret reports whether t is the prelude's Secret, which a failed test
// must not print either.
func isSecret(t reflect.Type) bool {
	return strings.HasPrefix(t.Name(), "A_Secret[") && strings.HasSuffix(t.PkgPath(), "/Std/Prelude")
}

func show(b *strings.Builder, v reflect.Value) {
	v = unwrap(v)
	if !v.IsValid() {
		b.WriteString("<nil>")
		return
	}
	list := func(open, close string, n int, item func(i int)) {
		b.WriteString(open)
		for i := range n {
			if i > 0 {
				b.WriteString(", ")
			}
			item(i)
		}
		b.WriteString(close)
	}
	t := v.Type()
	if isSecret(t) {
		b.WriteString("***")
		return
	}
	if t.Implements(variantType) {
		if c, ok := contentsOf(t, v.Interface().(Variant)); ok {
			showContents(b, c)
			return
		}
		name, labels, fields := v.Interface().(Variant).KelpVariant()
		b.WriteString(name)
		if len(fields) > 0 {
			list("(", ")", len(fields), func(i int) {
				if labels != nil {
					b.WriteString(labels[i] + " = ")
				}
				show(b, reflect.ValueOf(fields[i]))
			})
		}
		return
	}
	if t == charType {
		b.WriteString(QuoteChar(Char(v.Int())))
		return
	}
	if t.PkgPath() == "" {
		switch t.Kind() {
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			b.WriteString(strconv.FormatInt(v.Int(), 10))
			return
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			b.WriteString(strconv.FormatUint(v.Uint(), 10))
			return
		case reflect.Float32, reflect.Float64:
			b.WriteString(showFloatBits(v.Float(), t.Bits()))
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
		case reflect.Slice:
			if t.Elem().Kind() != reflect.Uint8 {
				list("[", "]", v.Len(), func(i int) { show(b, v.Index(i)) })
				return
			}
		case reflect.Struct:
			rec, tup := structKind(t)
			switch {
			case t.NumField() == 0:
				b.WriteString("()")
				return
			case tup:
				list("(", ")", t.NumField(), func(i int) { show(b, v.Field(i)) })
				return
			case rec:
				list("(", ")", t.NumField(), func(i int) {
					b.WriteString(strings.ReplaceAll(strings.TrimPrefix(t.Field(i).Name, "F_"), "__", "_") + " = ")
					show(b, v.Field(i))
				})
				return
			}
		}
	}
	fmt.Fprintf(b, "%v", v.Interface())
}
