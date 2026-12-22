package purity

import (
	"errors"
	"io"
	"sort"
)

// ErrOdd is an error nobody can change from inside.
var ErrOdd = errors.New("odd")

// Half fails: the error is an ordinary result.
func Half(n int) (int, error) {
	if n%2 != 0 {
		return 0, ErrOdd
	}
	return n / 2, nil
}

// FuncVar calls a variable that holds declared functions only.
func FuncVar(n int) int {
	f := Add1
	if n > 3 {
		f = Recursive
	}
	return f(n)
}

// FuncVarBad: one of them has an effect.
func FuncVarBad(n int) int {
	f := Add1
	if n > 3 {
		f = IncBy
	}
	return f(n)
}

// FuncVarUnknown: the variable is also assigned what the caller gives.
func FuncVarUnknown(n int, h Holder) int {
	f := Add1
	if n > 3 {
		f = h.F
	}
	return f(n)
}

// FuncVarAddr: the variable changes through a pointer.
func FuncVarAddr(n int) int {
	f := Add1
	p := &f
	*p = IncBy
	return f(n)
}

var hidden = Add1

func CallHidden(n int) int { return hidden(n) }

var swapped = Add1

func Swap()                 { swapped = IncBy }
func CallSwapped(n int) int { return swapped(n) }

type loud struct{}

func (loud) Area() float64 { counter++; return 0 }

// AreaBad: one of the types has an effect.
func AreaBad(x float64) float64 {
	var s Shape = square(x)
	if x > 3 {
		s = loud{}
	}
	return s.Area()
}

// AreaUnknown: the variable is also assigned what the caller gives.
func AreaUnknown(x float64, given Shape) float64 {
	var s Shape = square(x)
	if x > 3 {
		s = given
	}
	return s.Area()
}

// What happens to a slice parameter.

func Sum(xs []int) (n int) {
	for _, x := range xs {
		n += x
	}
	return n
}
func FirstOf(xs []int) []int    { return xs[:1] }
func ViaSum(xs []int) int       { counter++; return Sum(xs) }
func Zero(xs []int)             { xs[0] = 0 }
func ZeroAlias(xs []int)        { ys := xs[1:]; ys[0] = 0 }
func ZeroResult(xs []int)       { FirstOf(xs)[0] = 0 }
func ZeroCallee(xs []int)       { sort.Ints(xs) }
func ZeroClosure(xs []int)      { func() { xs[0] = 0 }() }
func ZeroGo(xs []int)           { go func() { xs[0] = 0 }() }
func ZeroGoCall(xs []int)       { go Zero(xs) }
func Append(xs []int) []int     { return append(xs, 1) }
func Copy(xs []int)             { copy(xs, []int{1}) }
func ReadInto(b []byte)         { io.ReadFull(nil, b) }
func Give(xs []int, h Taker)    { h.Take(xs) }
func Send(xs []int, c chan any) { c <- xs }
func Keep(xs []int)             { shared = xs }
func Range(xs [][]int) {
	for _, x := range xs {
		x[0] = 1
	}
}
func RangeMap(xs []int) {
	for _, x := range map[int][]int{1: xs} {
		x[0] = 1
	}
}
func Select(xs []int, c chan int) {
	select {
	case xs[0] = <-c:
	default:
	}
}
func AsmSlice(xs []int) int { return asmSum(xs) }

type Taker interface{ Take(xs []int) }

// asmSum has no body here, so nothing is known about it.
func asmSum(xs []int) int

// Largest is generic; it writes nothing.
func Largest[S ~[]E, E int | string](xs S) (max E) {
	for i, x := range xs {
		if i == 0 || x > max {
			max = x
		}
	}
	return max
}

// SortedLen writes the slice it is given, and nothing else.
func SortedLen(xs []int) int { Zero(xs); return len(xs) }

// Whose memory a slice result is.

var ones = []int{1, 1, 1}

func Digits(n int) []int {
	var out []int
	for ; n > 0; n /= 10 {
		out = append(out, n%10)
	}
	return out
}
func DigitsOrError(n int) ([]int, error) {
	if n < 0 {
		return nil, io.EOF
	}
	return Digits(n), nil
}
func Ones(n int) []int       { return ones[:n] }
func Remembered(n int) []int { xs := Digits(n); shared = xs; return xs }
func Rows(n int) [][]int     { return [][]int{Digits(n)} }
func Counted(n int) []int    { counter++; return Digits(n) }
func WithReader(n int) ([]int, func() int) {
	xs := Digits(n)
	return xs, func() int { return xs[0] }
}

// Unchanging is what facts can call read-only: once made, nobody writes one.
type Unchanging struct{ table [4]int }

func NewUnchanging(n int) *Unchanging {
	u := new(Unchanging)
	for i := range u.table {
		u.table[i] = n * i
	}
	return u
}

func (u Unchanging) Next() *Unchanging { u.table[0]++; return &u }

func (u *Unchanging) At(i int) int { return u.table[i] }

func (u *Unchanging) Total(xs []int) int { return Sum(xs) * u.table[1] }

// Table hands out the memory itself.
func (u *Unchanging) Table(n int) []int { return u.table[:n] }

// Poke makes the fact a lie.
func (u *Unchanging) Poke(n int) { u.table[0] = n }

func PokeOwn(n int) int { u := NewUnchanging(n); u.Poke(n); return u.At(0) }

func poke(u *Unchanging, n int) { u.table[0] = n }

func PokeGiven(u *Unchanging, n int) int { poke(u, n); return n }

var Fixed = NewUnchanging(3)

func FromFixed(i int) int { return Fixed.At(i) }

// Named slices are slices.
type Numbers []int

func SumNumbers(xs Numbers) int { return Sum(xs) }

func (p Point) Scaled(xs []int) int { return p.X * Sum(xs) }
