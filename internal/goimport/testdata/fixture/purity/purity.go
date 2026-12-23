// Package purity holds adversarial cases for the purity analysis. Each
// function's comment states the expected verdict; purity_test.go checks
// them.
package purity

import (
	"errors"
	"math/rand"
	"os"
	"reflect"
	"strings"
	"sync"
	"time"
	"unsafe"
)

var counter int                // written by Inc: mutable
var table = [4]int{1, 2, 3, 4} // never written: read-only
var shared = []int{1, 2, 3}    // written through an alias by Corrupt
var tableAlias = [3]int{}      // written through a slice by LeakArray
var viaFill = []int{0, 0}      // written by FillShared through a helper

// Exported can be assigned by any importer.
var Exported = 3

// Add is pure.
func Add(a, b int) int { return a + b }

// ReadTable is pure: table is never written.
func ReadTable(i int) int { return table[i&3] }

// Inc writes a package variable.
func Inc() int { counter++; return counter }

// ReadCounter reads a mutable package variable.
func ReadCounter() int { return counter }

// ReadExported reads an exported variable.
func ReadExported() int { return Exported }

func setCounter(v int) { counter = v }

// ViaHelper writes a package variable through a helper.
func ViaHelper(v int) int { setCounter(v); return v }

// Corrupt writes shared through a local alias.
func Corrupt() int { s := shared; s[0] = 9; return 0 }

// ReadShared reads a variable that Corrupt mutates.
func ReadShared(i int) int { return shared[i&1] }

// LeakArray writes tableAlias through a slice of it.
func LeakArray() int { s := tableAlias[:]; s[0] = 1; return 0 }

// ReadAlias reads a variable that LeakArray mutates.
func ReadAlias() int { return tableAlias[0] }

func fill(dst []int) {
	for i := range dst {
		dst[i] = 7
	}
}

// UseFill is pure: fill writes only the fresh slice.
func UseFill(n int) int { b := make([]int, n&15); fill(b); return len(b) + b[0] }

// FillShared writes viaFill through fill.
func FillShared() int { fill(viaFill); return 0 }

// ReadViaFill reads a variable that FillShared mutates.
func ReadViaFill() int { return viaFill[0] }

// LocalMutation is pure: it mutates only memory it allocates.
func LocalMutation(n int) int {
	b := make([]int, n&15)
	for i := range b {
		b[i] = i
	}
	s := 0
	for _, x := range b {
		s += x
	}
	return s
}

// Alias is pure: q aliases a fresh value.
func Alias(n int) int { p := &Point{n, n}; q := p; q.X = 5; return p.X }

// Closure is pure: the closure mutates a local.
func Closure(n int) int {
	c := 0
	inc := func() { c++ }
	for i := 0; i < n; i++ {
		inc()
	}
	return c
}

// ClosureGlobal writes a package variable from a closure.
func ClosureGlobal() int { f := func() { counter++ }; f(); return 0 }

// Point is an immutable value type.
type Point struct{ X, Y int }

// Sum is pure: value receiver of an immutable type.
func (p Point) Sum() int { return p.X + p.Y }

// Move has a pointer receiver.
func (p *Point) Move(d int) { p.X += d }

// MethodValue calls a method value, which the analysis does not follow.
func MethodValue(n int) int { p := Point{n, n}; f := p.Sum; return f() }

// Recursive is pure.
func Recursive(n int) int {
	if n <= 1 {
		return 1
	}
	return n * Recursive(n-1)
}

// Even is pure (mutual recursion).
func Even(n int) bool {
	if n <= 0 {
		return true
	}
	return Odd(n - 1)
}

// Odd is pure (mutual recursion).
func Odd(n int) bool {
	if n <= 0 {
		return false
	}
	return Even(n - 1)
}

// EvenBad writes a package variable at the bottom of a mutual recursion.
func EvenBad(n int) bool {
	if n <= 0 {
		counter++
		return true
	}
	return OddBad(n - 1)
}

// OddBad inherits EvenBad's effect.
func OddBad(n int) bool {
	if n <= 0 {
		return false
	}
	return EvenBad(n - 1)
}

// Shape is an interface.
type Shape interface{ Area() float64 }

type square float64

func (q square) Area() float64 { return float64(q * q) }

// AreaOf calls an interface method.
func AreaOf(x float64) float64 { var s Shape = square(x); return s.Area() }

// Generic is generic.
func Generic[T int | float64](a, b T) T { return a + b }

// UseGeneric is pure: the generic body is analysed.
func UseGeneric(a, b int) int { return Generic(a, b) }

type lesser[T any] interface{ Less(T) bool }

func maxOf[T lesser[T]](a, b T) T {
	if a.Less(b) {
		return b
	}
	return a
}

type num int

func (n num) Less(m num) bool { return n < m }

// UseMax calls a method through a type parameter.
func UseMax(a, b int) int { return int(maxOf(num(a), num(b))) }

// Goroutine starts a goroutine.
func Goroutine() int { go func() {}(); return 0 }

// Channel uses a channel.
func Channel() int { ch := make(chan int, 1); ch <- 1; return <-ch }

var mu sync.Mutex

// Locked uses a package-level mutex.
func Locked() int { mu.Lock(); defer mu.Unlock(); return 1 }

// LocalMutex uses sync on a local mutex.
func LocalMutex() int { var m sync.Mutex; m.Lock(); m.Unlock(); return 1 }

// Recover uses recover.
func Recover() (r int) {
	defer func() {
		if recover() != nil {
			r = -1
		}
	}()
	return 1
}

// Reflect uses reflection.
func Reflect(x int) string { return reflect.TypeOf(x).String() }

// MapOrder depends on map iteration order.
func MapOrder() string {
	m := map[int]string{1: "a", 2: "b"}
	s := ""
	for _, v := range m {
		s += v
	}
	return s
}

// MapLookup is pure.
func MapLookup(k int) string { m := map[int]string{1: "a"}; return m[k] }

// Unsafe reinterprets memory.
func Unsafe(x float64) int64 { return *(*int64)(unsafe.Pointer(&x)) }

// Asm has no Go body.
func Asm(a, b int) int

// CallAsm calls a function without a Go body.
func CallAsm(a, b int) int { return Asm(a, b) }

// Panics is pure: it can only fail by panicking.
func Panics(n int) int {
	if n < 0 {
		panic("negative")
	}
	return n
}

// MakeError has a pure body but returns an interface.
func MakeError(s string) error { return errors.New(s) }

// Join is pure: a variadic parameter is a fresh slice per Kelp call.
func Join(parts ...string) string { return strings.Join(parts, "-") }

// SumAll is pure although it writes its variadic slice.
func SumAll(xs ...int) int {
	s := 0
	for i, x := range xs {
		s += x
		xs[i] = 0
	}
	return s
}

// Ints takes a slice that the caller may share.
func Ints(xs []int) int { return len(xs) }

// Rand uses randomness.
func Rand() int { return rand.Int() }

// Clock reads the clock.
func Clock() int64 { return time.Now().UnixNano() }

func apply(f func(int) int, x int) int { return f(x) }

// Add1 is pure.
func Add1(x int) int { return x + 1 }

// IncBy writes a package variable.
func IncBy(x int) int { counter += x; return counter }

// Callback is pure: the literal passed to apply is pure.
func Callback(n int) int { return apply(func(x int) int { return x + 1 }, n) }

// CallbackStatic is pure: apply calls a pure function.
func CallbackStatic(n int) int { return apply(Add1, n) }

// CallbackEffectful passes an effectful function to apply.
func CallbackEffectful(n int) int { return apply(IncBy, n) }

// Holder holds a function.
type Holder struct{ F func(int) int }

// FieldCall calls a function stored in a field.
func FieldCall(n int) int { h := Holder{F: Add1}; return h.F(n) }

// Global func variable, assignable by anyone.
var Hook = func(x int) int { return x }

// CallHook calls a package-level function variable.
func CallHook(n int) int { return Hook(n) }

// Spread passes a multi-result call as arguments.
func Spread(n int) int { return sum2(pair(n)) }

func pair(n int) (int, int) { return n, n + 1 }
func sum2(a, b int) int     { return a + b }

// Builder uses strings.Builder on a local value.
func Builder(n int) string {
	var b strings.Builder
	for i := 0; i < n&7; i++ {
		b.WriteString("x")
	}
	return b.String()
}

// Values found out when the program starts differ from run to run.
var (
	tag     = os.Getenv("TAG")
	host, _ = os.Hostname()
	twice   = 2 * pid()
	started int64
	words   = strings.Fields("a b c")
)

func init() { started = time.Now().Unix() }

func pid() int { return os.Getpid() }

func ReadTag() string    { return tag }
func ReadHost() string   { return host }
func ReadTwice() int     { return twice }
func ReadStarted() int64 { return started }

// CountWords reads a value that is computed.
func CountWords() int { return len(words) }
