// Package memory tells how much of it is in use.
package memory

import "runtime"

// Held is how many bytes are still reachable.
func Held() int {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return int(m.HeapAlloc)
}
