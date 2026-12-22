// Package use calls the libraries of this directory as a Go program does. It is
// run by tests/library_test.go, once they are built.
package use

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"example.org/e2e/library/device"
	"example.org/e2e/library/double"
	"example.org/e2e/library/early"
	"example.org/e2e/library/filter"
	"example.org/e2e/library/own"
	"example.org/e2e/library/silent"
	"example.org/e2e/library/stopping"
)

func equal[T comparable](t *testing.T, want, got T) {
	t.Helper()
	if want != got {
		t.Errorf("want %v, got %v", want, got)
	}
}

// crash is what a call panics with.
func crash(f func()) (text string) {
	defer func() {
		if x := recover(); x != nil {
			text = fmt.Sprint(x)
		}
	}()
	f()
	return ""
}

// ending reports whether a call came while the library was coming to its end.
func ending(why string) bool {
	return strings.Contains(why, "after its handler had finished") || strings.HasPrefix(why, "cancelled")
}

func text(err error) string { return fmt.Sprint(err) }

func packet(first, second byte) []byte {
	p := make([]byte, 60)
	p[12], p[13] = first, second
	return p
}

const offset = 16

func buffers(n int) ([][]byte, []int) {
	bs := make([][]byte, n)
	for i := range bs {
		bs[i] = make([]byte, 1500)
	}
	return bs, make([]int, n)
}

func TestValues(t *testing.T) {
	n, err := filter.Divide(8, 2)
	equal(t, 4, n)
	equal(t, nil, err)
	equal(t, true, filter.Both(true, 0.5, 200))
	number, word := filter.Pair()
	equal(t, 1, number)
	equal(t, "one", word)
	equal(t, 23, filter.Twice(func(n int64) int64 { return n * 1 }, 11))
}

// A failure is an error, and so is a crash of an operation that returns one.
// Any other crash is a panic, and the library runs on.
func TestFailures(t *testing.T) {
	_, err := filter.Divide(1, 0)
	equal(t, "no number divides by zero", text(err))
	_, err = filter.Divide(7, 1)
	if !strings.HasSuffix(text(err), "integer divide by zero") || !strings.HasPrefix(text(err), "Filter.kelp:") {
		t.Errorf("%v", err)
	}
	equal(t, "no word", text(filter.Check("")))
	equal(t, nil, filter.Check("word"))
	if got := crash(filter.Crash); !strings.HasPrefix(got, "Filter.kelp:") || !strings.HasSuffix(got, ": as asked") {
		t.Errorf("%s", got)
	}
	equal(t, true, filter.Both(true, 0.5, 200))
}

// A Go interface made in Kelp, on the caller's buffers, with the State of the
// library.
func TestGuard(t *testing.T) {
	loop := &device.Loop{Packets: [][]byte{packet(10, 20), packet(10, 21), packet(192, 168)}, End: errors.New("closed")}
	d := filter.Guard(loop)
	bs, sizes := buffers(8)
	read := func() string {
		n, err := d.Read(bs, sizes, offset)
		return fmt.Sprint(n, sizes[:n], err)
	}
	equal(t, "10.20", filter.Network())
	equal(t, "3 [60 0 0] <nil>", read())
	equal(t, false, filter.SetNetwork("everywhere"))
	equal(t, true, filter.SetNetwork("192.168"))
	equal(t, "3 [0 0 60] <nil>", read())
	equal(t, true, filter.SetNetwork("10.20"))
	loop.Packets = nil
	equal(t, "0 [] closed", read())
	if _, err := d.Read(bs, sizes, offset); err != loop.End {
		t.Errorf("the error is another value: %v", err)
	}
	name, err := d.Name()
	equal(t, "loop", name)
	equal(t, nil, err)
}

func TestPacketsAllocateNothing(t *testing.T) {
	d := filter.Guard(&device.Loop{Packets: [][]byte{packet(10, 20), packet(10, 21)}})
	bs, sizes := buffers(2)
	for name, f := range map[string]func(){
		"Read":  func() { d.Read(bs, sizes, offset) },
		"Write": func() { d.Write(bs, offset) },
		"Both":  func() { filter.Both(true, 0.5, 200) },
	} {
		if n := testing.AllocsPerRun(1000, f); n != 0 {
			t.Errorf("%s allocates %v times", name, n)
		}
	}
}

// The first calls make the library, once, and wait for it. Then calls run at
// the same time.
func TestManyGoroutines(t *testing.T) {
	var all sync.WaitGroup
	var mu sync.Mutex
	seen := map[int64]bool{}
	for range 200 {
		all.Add(1)
		go func() {
			defer all.Done()
			n := stopping.Calls()
			mu.Lock()
			defer mu.Unlock()
			seen[n] = true
		}()
	}
	all.Wait()
	equal(t, 200, len(seen))
	equal(t, 1, device.Started.Load())

	if got := crash(func() { stopping.Leave() }); !strings.Contains(got, "an abort cannot leave a function that Go called") {
		t.Errorf("%s", got)
	}
	equal(t, 201, stopping.Calls())

	// A crash in a task of the library ends it. What it holds is released, and
	// calls then say why there is no library.
	stopping.Stop()
	why := ""
	for why == "" {
		why = crash(func() { stopping.Calls() })
		if ending(why) {
			why = ""
		}
	}
	if !strings.HasPrefix(why, "the library Stopping is not running: Stopping.kelp:") || !strings.HasSuffix(why, ": a task of the library") {
		t.Errorf("%s", why)
	}
	equal(t, 1, device.Released.Load())
	equal(t, 1, device.Started.Load())
}

func TestWithoutALibrary(t *testing.T) {
	const crashed = "the library Early is not running: Early.kelp:12:13: no configuration"
	for range 2 {
		_, err := early.Number()
		equal(t, crashed, text(err))
		equal(t, crashed, crash(func() { early.Plain() }))
	}
	equal(t, "the library Silent is not running: it returned without calling serve", crash(func() { silent.Number() }))
	// It may have answered before the first serve ended.
	for {
		got := crash(func() { double.Number() })
		if got == "" || ending(got) {
			continue
		}
		if !strings.Contains(got, "library called serve a second time") {
			t.Errorf("%s", got)
		}
		return
	}
}

// A library that calls itself while it starts would wait for ever.
func TestCallsItself(t *testing.T) {
	device.Early = own.Touch
	equal(t, "the library Own was called by its own function library before that called serve, and would wait for itself", own.Early())
	equal(t, nil, own.Touch())
}

func read(b *testing.B, packets int, guard func(device.Device) device.Device) {
	loop := &device.Loop{}
	for i := range packets {
		loop.Packets = append(loop.Packets, packet(10, byte(20+i%2)))
	}
	d := guard(loop)
	bs, sizes := buffers(packets)
	b.ReportAllocs()
	for b.Loop() {
		d.Read(bs, sizes, offset)
	}
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*packets), "ns/packet")
}

func none(d device.Device) device.Device { return d }

// inGo is the filter as a Go programmer writes it, with a network that can
// change.
type inGo struct {
	device.Device
	network *[2]byte
	mu      *sync.RWMutex
}

func (d inGo) Read(bs [][]byte, sizes []int, offset int) (int, error) {
	n, err := d.Device.Read(bs, sizes, offset)
	d.mu.RLock()
	defer d.mu.RUnlock()
	for i := range n {
		if p := bs[i]; len(p) < offset+14 || p[offset+12] != d.network[0] || p[offset+13] != d.network[1] {
			sizes[i] = 0
		}
	}
	return n, err
}

func BenchmarkRead(b *testing.B) {
	for _, n := range []int{1, 32} {
		b.Run(fmt.Sprintf("Unfiltered%d", n), func(b *testing.B) { read(b, n, none) })
		b.Run(fmt.Sprintf("Go%d", n), func(b *testing.B) {
			read(b, n, func(d device.Device) device.Device { return inGo{d, &[2]byte{10, 20}, &sync.RWMutex{}} })
		})
		b.Run(fmt.Sprintf("Kelp%d", n), func(b *testing.B) { read(b, n, filter.Guard) })
	}
}
