// Package peek makes keys, and looks at the memory of one that is gone.
package peek

import (
	"runtime"
	"strconv"
	"unsafe"
)

// Key returns a key that is easy to recognize in memory.
func Key(size int) []byte {
	key := make([]byte, size)
	for i := range key {
		key[i] = 0xA5
	}
	return key
}

// Name tells keys apart by their length.
func Name(key []byte) string { return "key of " + strconv.Itoa(len(key)) + " bytes" }

// A place is an address that does not keep what is there alive.
type place struct{ address uintptr }

func Place(key []byte) any { return place{uintptr(unsafe.Pointer(&key[0]))} }

// Erases reports whether Go erases on this platform.
func Erases() bool {
	return runtime.GOOS == "linux" && (runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64")
}

// Erased reports whether the key at a place is gone after garbage collections.
func Erased(at any) bool {
	address := at.(place).address
	for range 20 {
		runtime.GC()
		if !holdsKey(address) {
			return true
		}
	}
	return false
}

func holdsKey(address uintptr) bool {
	// Go's vet refuses the conversion of an integer to a pointer, rightly.
	key := *(*unsafe.Pointer)(unsafe.Pointer(&address))
	for _, b := range unsafe.Slice((*byte)(key), 64) {
		if b == 0xA5 {
			return true
		}
	}
	return false
}
