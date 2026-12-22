// Package hostile holds functions that hide an effect, or a result that differs
// from call to call or from run to run, behind every construct the analysis has to
// see through. Those called Hidden... must never be taken for pure; those called
// Plain... look similar and are.
package hostile

import (
	"errors"
	"maps"
	"os"
	"reflect"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
)

var Shared int64
var counter int64
var hidden = map[string]int64{"a": 1, "b": 2, "c": 3}
var arr = []int64{1, 2, 3}
var fn = func() int64 { counter++; return counter }
var once sync.Once
var cached int64
var tick atomic.Int64
var st struct{ n int64 }
var iface interface{ Do() int64 } = &impl{}
var start = time.Now().UnixNano()
var Ptr = new(int64)

type impl struct{ n int64 }

func (i *impl) Do() int64 { i.n++; return i.n }

type Val struct{ N int64 }

func (v Val) Bump() int64   { v.N++; return v.N }
func (v *Val) BumpP() int64 { v.N++; return v.N }

type Holder struct {
	P *int64
	S []int64
}

type num interface{ ~int64 }

func HiddenAlias() int64      { p := &counter; *p += 1; return *p }
func HiddenMapOrder() string {
	s := ""
	for k := range hidden {
		s += k
	}
	return s
}
func HiddenMapOrderLocal() string {
	m := map[int]string{1: "a", 2: "b", 3: "c"}
	for _, v := range m {
		return v
	}
	return ""
}
func HiddenFnVar() int64  { return fn() }
func HiddenIface() int64  { return iface.Do() }
func HiddenOnce() int64   { once.Do(func() { cached = 5 }); return cached }
func HiddenAtomic() int64 { return tick.Add(1) }
func HiddenField() int64  { st.n++; return st.n }
func HiddenSlice() int64  { arr[0]++; return arr[0] }
func HiddenAppend() int64 { b := append(arr[:0], 9); return b[0] }
func HiddenKeys() string {
	ks := []string{}
	for k := range maps.Keys(hidden) {
		ks = append(ks, k)
	}
	return strings.Join(ks, "")
}
func HiddenClosure() int64   { f := func() { counter++ }; f(); return 1 }
func HiddenDefer() (r int64) { defer func() { counter++; r = counter }(); return 0 }
func HiddenCaller() string   { _, f, _, _ := runtime.Caller(1); return f }
func HiddenStart() int64     { return start }
func HiddenUnsafe() int64    { return *(*int64)(unsafe.Pointer(&counter)) }
func HiddenReflect() int64   { reflect.ValueOf(&counter).Elem().SetInt(3); return 1 }
func HiddenChan() int64      { c := make(chan int64, 1); c <- 1; return <-c }
func HiddenGo() int64        { go func() { counter++ }(); return 1 }
func HiddenMethod() int64    { f := shared.Do; return f() }
func HiddenGeneric() int64   { return inc(&counter) }
func HiddenAddr() bool {
	a, b := new(int64), new(int64)
	return uintptr(unsafe.Pointer(a)) < uintptr(unsafe.Pointer(b))
}
func HiddenPtrVar() int64  { *Ptr++; return *Ptr }
func HiddenReadPtr() int64 { return *Ptr }
func HiddenSelect() int64 {
	c, d := make(chan int64, 1), make(chan int64, 1)
	c <- 1
	d <- 2
	select {
	case x := <-c:
		return x
	case y := <-d:
		return y
	}
}
func HiddenStruct() Holder { return Holder{S: arr} }
func HiddenRangeFunc() int64 {
	n := int64(0)
	for x := range slices.Values(arr) {
		n += x
	}
	return n
}
func HiddenPrint() int64       { println("hi"); return 1 }
func HiddenAlloc() int64       { var m runtime.MemStats; runtime.ReadMemStats(&m); return int64(m.Mallocs) }
func HiddenArg(f Holder) int64 { *f.P++; return *f.P }
func HiddenSwap() int64        { a := &counter; b := &a; **b = 9; return 1 }
func HiddenAny() int64         { var x any = &counter; *(x.(*int64)) = 4; return 1 }
func HiddenArrPtr() int64      { p := &[1]*int64{&counter}; *p[0]++; return 1 }
func HiddenMapWrite() int64    { hidden["z"] = 1; return 1 }
func HiddenDelete() int64      { delete(hidden, "a"); return 1 }
func HiddenClear() int64       { clear(hidden); return 1 }
func HiddenCopy() int64        { copy(arr, []int64{7}); return 1 }
func HiddenSort() int64 {
	sort.Slice(arr, func(i, j int) bool { return arr[i] > arr[j] })
	return arr[0]
}
func HiddenEmbedded() int64 { return outer{impl: shared}.Do() }
func HiddenMutex() int64    { mu.Lock(); defer mu.Unlock(); return int64(len(hidden)) }
func HiddenRecover() (r int64) {
	defer func() {
		if recover() != nil {
			r = counter
		}
	}()
	panic("x")
}
func PlainGoto() int64 {
	i := int64(0)
again:
	i++
	if i < 3 {
		goto again
	}
	return i
}
func HiddenExpr() int64      { f := (*impl).Do; return f(shared) }
func HiddenViaReturn() int64 { *where()++; return 1 }
func HiddenSlices() int64    { slices.Sort(arr); return arr[0] }
func HiddenNamedConv() int64 { type q *int64; p := q(&counter); *p = 3; return 1 }
func HiddenMulti() int64     { var a [2]int64; a[0], counter = 1, 2; return a[0] }
func HiddenRange() int64 {
	for counter = range int64(3) {
	}
	return 1
}
func HiddenRangeKey() int64 {
	for _, st.n = range arr {
	}
	return 1
}
func HiddenZone() string { return time.Local.String() }

func PlainPure(a int64) int64 { x := a; p := &x; *p += 1; return x }
func PlainVal(v Val) int64    { return v.Bump() }

type outer struct{ *impl }

var shared = &impl{}
var mu sync.Mutex

func where() *int64 { return &counter }

func inc[T num](p *T) int64 { *p++; return int64(*p) }

var tag = os.Getenv("KELP_TAG")
var host, _ = os.Hostname()
var table = map[string]int64{"a": 1}
var words = strings.Fields("a b c")
var late int64
var viaHelper = helper()
var double = 2 * viaHelper
var limits = struct{ n int64 }{n: time.Now().Unix()}
var ErrX = errors.New("x")

func helper() int64 { return int64(os.Getpid()) }
func init()         { late = time.Now().Unix() }

func HiddenEnv() string        { return tag }
func HiddenHost() string       { return host }
func PlainTable() int64        { return table["a"] }
func PlainWords() int64        { return int64(len(words)) }
func HiddenLate() int64        { return late }
func HiddenHelper() int64      { return viaHelper }
func HiddenDouble() int64      { return double }
func HiddenLimits() int64      { return limits.n }
func PlainErr() (int64, error) { return 1, ErrX }
