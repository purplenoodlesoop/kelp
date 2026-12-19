package rt

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
)

// Variant is implemented by the generated struct type of every variant
// (constructor) of a Kelp type: it reports the variant's name and fields,
// which lets Equal and Show handle variant values without reflection on
// mangled names.
type Variant interface {
	KelpVariant() (name string, fields []any)
}

// Equal reports whether two Kelp values are structurally equal: numbers,
// strings, booleans and unit by value, arrays, tuples and records element
// by element, variants by variant and fields. Functions are never equal.
// Opaque Go values are compared with == when their type is comparable and
// with reflect.DeepEqual otherwise.
func Equal(a, b any) bool {
	switch x := a.(type) {
	case nil:
		return b == nil
	case int32, int64, float64, string, bool, struct{}:
		return a == b
	case []any:
		y, ok := b.([]any)
		return ok && equalAll(x, y)
	case Tuple:
		y, ok := b.(Tuple)
		return ok && equalAll(x, y)
	case *Record:
		y, ok := b.(*Record)
		if !ok || len(x.Labels) != len(y.Labels) {
			return false
		}
		for i, l := range x.Labels {
			if y.Labels[i] != l {
				return false
			}
		}
		return equalAll(x.Values, y.Values)
	case Variant:
		y, ok := b.(Variant)
		if !ok || reflect.TypeOf(a) != reflect.TypeOf(b) {
			return false
		}
		_, xf := x.KelpVariant()
		_, yf := y.KelpVariant()
		return equalAll(xf, yf)
	}
	ta, tb := reflect.TypeOf(a), reflect.TypeOf(b)
	if ta != tb || ta.Kind() == reflect.Func {
		return false
	}
	if ta.Comparable() {
		return a == b
	}
	return reflect.DeepEqual(a, b)
}

func equalAll(xs, ys []any) bool {
	if len(xs) != len(ys) {
		return false
	}
	for i := range xs {
		if !Equal(xs[i], ys[i]) {
			return false
		}
	}
	return true
}

// Show renders a Kelp value in source syntax: numbers as literals, strings
// quoted, True and False, (), arrays [a, b], tuples (a, b), records
// { label = value, ... } with sorted labels, variants Name or Name(a, b).
// Functions print as <function> and opaque Go values with fmt's %v.
func Show(v any) string {
	var b strings.Builder
	show(&b, v)
	return b.String()
}

func show(b *strings.Builder, v any) {
	switch x := v.(type) {
	case nil:
		b.WriteString("<nil>")
	case int32:
		b.WriteString(strconv.FormatInt(int64(x), 10))
	case int64:
		b.WriteString(strconv.FormatInt(x, 10))
	case float64:
		b.WriteString(showFloat(x))
	case string:
		b.WriteString(Quote(x))
	case bool:
		if x {
			b.WriteString("True")
		} else {
			b.WriteString("False")
		}
	case struct{}:
		b.WriteString("()")
	case []any:
		showList(b, "[", x, "]")
	case Tuple:
		showList(b, "(", x, ")")
	case *Record:
		if len(x.Labels) == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteString("{ ")
		for i, l := range x.Labels {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(l + " = ")
			show(b, x.Values[i])
		}
		b.WriteString(" }")
	case Variant:
		name, fields := x.KelpVariant()
		b.WriteString(name)
		if len(fields) > 0 {
			showList(b, "(", fields, ")")
		}
	default:
		if reflect.TypeOf(v).Kind() == reflect.Func {
			b.WriteString("<function>")
			return
		}
		fmt.Fprintf(b, "%v", v)
	}
}

func showList(b *strings.Builder, open string, xs []any, close string) {
	b.WriteString(open)
	for i, x := range xs {
		if i > 0 {
			b.WriteString(", ")
		}
		show(b, x)
	}
	b.WriteString(close)
}
