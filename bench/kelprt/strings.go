package kelprt

import (
	"strconv"
	"strings"
)

// Typed string and map natives assumed by the service benchmark. They are
// design-time additions to Std (doc/typed-representation.md, "Natives").

func StringSplit(s, sep string) []string { return strings.Split(s, sep) }
func StringIndexFrom(s, sub string, from int32) int32 {
	i := strings.Index(s[from:], sub)
	if i < 0 {
		return -1
	}
	return from + int32(i)
}
func StringSlice(s string, from, to int32) string { return s[from:to] }
func StringJoin(xs []string, sep string) string   { return strings.Join(xs, sep) }
func StringLength(s string) int32                 { return int32(len(s)) }
func IntShow(v int32) string                      { return strconv.FormatInt(int64(v), 10) }

// MapGet returns (found, value): natives return tuples, not variants.
func MapGet[K comparable, V any](m map[K]V, k K) T2[bool, V] {
	v, ok := m[k]
	return T2[bool, V]{F0: ok, F1: v}
}

func ArrayFlatMap[A, B any](ctx *Ctx, xs []A, fn func(*Ctx, A) []B) []B {
	var out []B
	for _, x := range xs {
		out = append(out, fn(ctx, x)...)
	}
	if out == nil {
		out = []B{}
	}
	return out
}
