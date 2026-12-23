// Package goside hands out text that is not UTF-8, runes, and the number
// types only Go has.
package goside

import "errors"

const Bad = "a\xffb"

type Note struct{ Text string }

type Pair struct {
	Left, Right string
}

func Text() string                        { return Bad }
func Texts() []string                     { return []string{"ok", Bad} }
func ByName() map[string]string           { return map[string]string{"k": Bad} }
func Point() *string                      { s := Bad; return &s }
func Fixed() [2]string                    { return [2]string{Bad, "ok"} }
func Unnamed() struct{ Name string }      { return struct{ Name string }{Bad} }
func Any() any                            { return Bad }
func Fail() error                         { return errors.New(Bad) }
func Call(f func(s string) string) string { return f(Bad) }
func Maker() func() string                { return func() string { return Bad } }
func First[T any](xs []T) T               { return xs[0] }
func Same(s string) bool                  { return s == "a\uFFFDb" }
func Runes() []rune                       { return []rune("é!") }
func Shift(r rune) rune                   { return r + 1 }
func Each(rs []rune, f func(r rune) bool) {
	for _, r := range rs {
		if !f(r) {
			return
		}
	}
}
func Channel() <-chan string {
	c := make(chan string, 3)
	c <- Bad
	c <- Bad
	c <- Bad
	close(c)
	return c
}
func Address() uintptr             { return 1 << 40 }
func Addresses() []uintptr         { return []uintptr{7, 8} }
func Double(p uintptr) uintptr     { return 2 * p }
func Square(c complex64) complex64 { return c * c }
func Parts() []complex64           { return []complex64{complex(1, 2)} }
func Turn(c complex128) complex128 { return c * 1i }
func Hash(data [4]byte) (sum uint) {
	for _, b := range data {
		sum += uint(b)
	}
	return sum
}
