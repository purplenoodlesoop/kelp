// Package goside has generic types and types it does not export.
package goside

import (
	"cmp"
	"fmt"
	"strconv"
)

// Stack is a generic type with a lock-free zero value.
type Stack[T any] struct {
	Items []T
	Limit int
}

func New[T any](limit int) *Stack[T] { return &Stack[T]{Limit: limit} }

func (s *Stack[T]) Push(x T) bool {
	if len(s.Items) == s.Limit {
		return false
	}
	s.Items = append(s.Items, x)
	return true
}

func (s *Stack[T]) Pop() (x T, ok bool) {
	if len(s.Items) == 0 {
		return x, false
	}
	x = s.Items[len(s.Items)-1]
	s.Items = s.Items[:len(s.Items)-1]
	return x, true
}

// Each calls f with each item and its index.
func (s *Stack[T]) Each(f func(i int, x T) error) error {
	for i, x := range s.Items {
		if err := f(i, x); err != nil {
			return err
		}
	}
	return nil
}

// Source is a generic interface.
type Source[K cmp.Ordered, V any] interface {
	Get(key K) (V, bool)
	Keys() []K
}

// Largest reads the value of the largest key.
func Largest[K cmp.Ordered, V any](s Source[K, V]) (V, bool) {
	var max K
	for i, k := range s.Keys() {
		if i == 0 || k > max {
			max = k
		}
	}
	return s.Get(max)
}

// Kind is a string with a name.
type Kind string

// Named is a slice with a name.
type Named []string

func (n Named) Count() string { return strconv.Itoa(len(n)) }

// machine is reachable through functions only.
type machine struct {
	Name  string
	Speed int
}

type part struct{ Size int }

func NewMachine(name string) *machine          { return &machine{Name: name} }
func (m *machine) Faster(by int) *machine      { m.Speed += by; return m }
func (m *machine) Describe() (string, error)   { return m.Name + strconv.Itoa(m.Speed), nil }
func (m *machine) Parts() []part               { return []part{{1}, {2}} }
func Twice(m *machine, f func(m *machine)) int { f(m); f(m); return m.Speed }
func Total(parts ...part) (n int) {
	for _, p := range parts {
		n += p.Size
	}
	return n
}

// Shape is an unnamed interface behind a function.
func Circle(r int) interface {
	Area() int
	Grow(by int)
} {
	return &circle{r}
}

// Measure takes one.
func Measure(s interface{ Area() int }) int { return s.Area() }

type circle struct{ r int }

func (c *circle) Area() int   { return 3 * c.r * c.r }
func (c *circle) Grow(by int) { c.r += by }

// Rows holds unnamed structs and arrays.
var Rows = []struct {
	Name string
	Dims [2]int
}{{"a", [2]int{1, 2}}, {"b", [2]int{3, 4}}}

func Flip(dims *[2]int)              { dims[0], dims[1] = dims[1], dims[0] }
func Origin() (p struct{ X, Y int }) { return p }
func Shift(p struct{ X, Y int }, by [2]int) struct{ X, Y int } {
	return struct{ X, Y int }{p.X + by[0], p.Y + by[1]}
}

// Pair holds values of two types.
type Pair[A, B any] struct {
	First  A
	Second B
}

func MakePair[A, B any](first A, second B) Pair[A, B] { return Pair[A, B]{first, second} }

func (p Pair[A, B]) Text() string { return fmt.Sprint(p.First, " ", p.Second) }
