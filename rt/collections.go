package rt

import (
	"reflect"
	"strings"
)

// N_Std_SortedMap__list lists what item makes of the nodes of a binary tree, in
// order.
func N_Std_SortedMap__list[T, B any](tree T, count int64, isLeaf func(T) bool, left, right func(T) T, item func(T) B) []B {
	out := make([]B, 0, count)
	var walk func(t T)
	walk = func(t T) {
		for !isLeaf(t) {
			walk(left(t))
			out = append(out, item(t))
			t = right(t)
		}
	}
	walk(tree)
	return out
}

// contents is what Equal and Show see of a map or a set of the standard
// library instead of its structure, which differs between equal ones.
type contents struct {
	module       string
	keys, values []any // values is nil for a set
	sorted       bool
}

// stdType returns the module of the standard library, without "Std.", that
// declares the generic type t, and the type's name there; "" for other types. A
// release build has all types in one package, whose names say the module.
func stdType(t reflect.Type) (module, name string) {
	name, _, isGeneric := strings.Cut(t.Name(), "[")
	name, isKelp := strings.CutPrefix(name, "A_")
	if !isGeneric || !isKelp {
		return "", ""
	}
	if _, module, ok := strings.Cut(t.PkgPath(), "/gen/Std/"); ok {
		return module, name
	}
	if rest, ok := strings.CutPrefix(name, "Std_"); ok && strings.HasSuffix(t.PkgPath(), "/gen/Program") {
		module, name, _ = strings.Cut(rest, "_")
		return module, name
	}
	return "", ""
}

// contentsOf looks into v, a value of a declared type, if it is a collection.
func contentsOf(t reflect.Type, v Variant) (c contents, ok bool) {
	module, name := stdType(t)
	if module == "" || module != name {
		return c, false
	}
	c.module = module
	_, labels, fields := v.KelpVariant()
	switch module {
	case "Map":
		c.values = []any{}
		for i, l := range labels {
			if cells, ok := fields[i].(cellsForm); ok && l == "entries" {
				for at := range cells.size() {
					if _, _, kv := cells.at(at).(Variant).KelpVariant(); len(kv) == 2 {
						c.keys, c.values = append(c.keys, kv[0]), append(c.values, kv[1])
					}
				}
			}
		}
	case "SortedMap":
		c.values, c.sorted = []any{}, true
		var walk func(tree any)
		walk = func(tree any) {
			if _, _, n := tree.(Variant).KelpVariant(); len(n) == 5 {
				walk(n[3])
				c.keys, c.values = append(c.keys, n[1]), append(c.values, n[2])
				walk(n[4])
			}
		}
		walk(fields[0])
	case "Set", "SortedSet":
		c, ok = contentsOf(reflect.TypeOf(fields[0]), fields[0].(Variant))
		c.module, c.values = module, nil
		return c, ok
	default:
		return c, false
	}
	return c, true
}

// equalContents compares collections of one type; hashed ones may have their
// entries in different orders.
func equalContents(a, b contents) bool {
	if a.module != b.module || len(a.keys) != len(b.keys) {
		return false
	}
	same := func(i, j int) bool {
		return Equal(a.keys[i], b.keys[j]) && (a.values == nil || Equal(a.values[i], b.values[j]))
	}
	if a.sorted {
		for i := range a.keys {
			if !same(i, i) {
				return false
			}
		}
		return true
	}
	at := map[string][]int{}
	for j, k := range b.keys {
		s := Show(k)
		at[s] = append(at[s], j)
	}
next:
	for i, k := range a.keys {
		for _, j := range at[Show(k)] {
			if same(i, j) {
				continue next
			}
		}
		return false
	}
	return true
}

func showContents(b *strings.Builder, c contents) {
	b.WriteString(c.module + ".fromArray([")
	for i, k := range c.keys {
		if i > 0 {
			b.WriteString(", ")
		}
		if c.values == nil {
			show(b, reflect.ValueOf(k))
			continue
		}
		b.WriteByte('(')
		show(b, reflect.ValueOf(k))
		b.WriteString(", ")
		show(b, reflect.ValueOf(c.values[i]))
		b.WriteByte(')')
	}
	b.WriteString("])")
}
