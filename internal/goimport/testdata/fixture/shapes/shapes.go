// Package shapes is the importer's test fixture: embedded structs, pointer
// receivers, interfaces, variadics, callbacks, multiple results, named
// func types, generics and other unsupported constructs.
package shapes

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"example.com/fixture/internal/secret"
	"example.com/fixture/util"
)

// Base is embedded by value.
type Base struct {
	ID   int32
	Name string
	tag  util.Tag
}

// Describe has a value receiver.
func (b Base) Describe() string { return fmt.Sprint(b.ID, b.Name) }

// Rename has a pointer receiver.
func (b *Base) Rename(name string) { b.Name = name }

// Point is embedded by pointer.
type Point struct {
	X, Y  int64
	Label string
}

// Move has a pointer receiver promoted through *Point.
func (p *Point) Move(dx, dy int64) { p.X += dx; p.Y += dy }

// Shape is an interface.
type Shape interface {
	Area() float64
	Name() string
}

// Circle embeds Base by value and Point by pointer. Its Name method hides
// the promoted field Base.Name.
type Circle struct {
	Base
	*Point
	Radius float64
	Tag    util.Tag
}

// Area has a pointer receiver: only *Circle implements Shape.
func (c *Circle) Area() float64 { return 3 * c.Radius * c.Radius }

// Name has a value receiver.
func (c Circle) Name() string { return "circle" }

// Square implements Shape with value receivers.
type Square struct{ Side float64 }

// Area of the square.
func (s Square) Area() float64 { return s.Side * s.Side }

// Name of the square.
func (s Square) Name() string { return "square" }

// Counter implements io.Writer through a pointer receiver.
type Counter struct{ n int }

// Write counts bytes.
func (c *Counter) Write(p []byte) (int, error) { c.n += len(p); return len(p), nil }

// ShapeKind is a named integer with a method.
type ShapeKind int

// String names the kind.
func (k ShapeKind) String() string { return "kind" }

// Visitor is a named func type.
type Visitor func(s Shape) bool

// Handler is a named func type with a pointer method set.
type Handler func(w io.Writer, name string) error

// Serve calls h.
func (h Handler) Serve(w io.Writer) error { return h(w, "x") }

// Names is a named slice type.
type Names []string

// Labels is a named map type.
type Labels map[string]string

// Box is a generic type.
type Box[T any] struct{ Value T }

// IntBox is an alias of a generic instance.
type IntBox = Box[int]

// Writer is an alias of a named type.
type Writer = io.Writer

// Strings is an alias of an unnamed type.
type Strings = []string

type unexported struct{}

// NewCircle returns a pointer.
func NewCircle(r float64) *Circle { return &Circle{Radius: r, Point: &Point{}} }

// Parse has a trailing error.
func Parse(s string) (Shape, error) {
	if s == "" {
		return nil, ErrEmpty
	}
	return Square{Side: 1}, nil
}

// Split has an int parameter and a trailing error.
func Split(s string, n int) ([]string, error) { return strings.SplitN(s, ",", n), nil }

// MinMax has several results.
func MinMax(a, b int) (int, int) { return min(a, b), max(a, b) }

// Divide has several results and an error.
func Divide(a, b float64) (float64, float64, error) { return a / b, b / a, nil }

// Nothing has no parameters and no results.
func Nothing() {}

// Sum is variadic.
func Sum(xs ...int64) int64 { return 0 }

// Join has a fixed and a variadic parameter.
func Join(sep string, parts ...string) string { return strings.Join(parts, sep) }

// Printf is variadic over any.
func Printf(format string, args ...any) (int, error) { return fmt.Printf(format, args...) }

// Count has an int variadic.
func Count(xs ...int) int { return len(xs) }

// Each takes a callback whose error result stays a value.
func Each(xs []string, f func(int, string) error) error { return nil }

// Apply takes and returns a callback.
func Apply(f func(string) string) func(string) string { return f }

// Twice takes a callback that takes a callback.
func Twice(f func(g func(int32) int32) int32) int32 { return 0 }

// Walk takes a named func type.
func Walk(shapes []Shape, v Visitor) int { return 0 }

// Format takes an interface.
func Format(w io.Writer, s fmt.Stringer) error { return nil }

// Describe takes any.
func Describe(v any) string { return fmt.Sprint(v) }

// Any returns any.
func Any() any { return nil }

// Lookup takes a map and returns a pointer and a bool.
func Lookup(m map[string]*Point, key string) (*Point, bool) { p, ok := m[key]; return p, ok }

// Bytes maps []byte both ways.
func Bytes(b []byte) []byte { return b }

// Ptrs uses pointers to basic and nested pointer types.
func Ptrs(p *int64, q **Point) *string { return nil }

// NewToken returns a type from the module's internal package.
func NewToken() *secret.Token { return nil }

// Map is generic.
func Map[T any](xs []T, f func(T) T) []T { return xs }

// Chan returns a channel.
func Chan() chan int { return nil }

// Array takes an array.
func Array(a [4]byte) {}

// Ints takes []int, which has no injective Kelp type.
func Ints(xs []int) {}

// Small takes an int8.
func Small(x int8) {}

// Complex returns a complex number.
func Complex() complex128 { return 0 }

// Hidden returns an unexported type.
func Hidden() unexported { return unexported{} }

// Anon returns an unnamed struct.
func Anon() struct{ X int } { return struct{ X int }{} }

// Iface returns an unnamed non-empty interface.
func Iface() interface{ M() } { return nil }

// Funcs returns a slice of funcs.
func Funcs() []func() { return nil }

// Logf takes a variadic callback.
func Logf(f func(string, ...any)) {}

// Default is a variable of a struct type.
var Default = Square{Side: 1}

// Registry is a map variable.
var Registry map[string]Shape

// Hook is a func variable.
var Hook func(string) error

// ErrEmpty is an error variable.
var ErrEmpty = errors.New("empty")

// Pi is an untyped float constant.
const Pi = 3.14159

// Answer is an untyped integer constant.
const Answer = 42

// Big overflows int.
const Big = 1 << 70

// Greeting is an untyped string constant.
const Greeting = "hello"

// Letter is an untyped rune constant.
const Letter = 'x'

// Typed is a typed int32 constant.
const Typed int32 = 7

// Kind is a constant of a named type.
const Kind ShapeKind = 2

// Version comes from a local dependency.
const Version = util.Version
