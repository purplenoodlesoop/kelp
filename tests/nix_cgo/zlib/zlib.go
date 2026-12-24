// Package zlib uses a C library that the Nix build gives in cgoInputs.
package zlib

/*
#cgo pkg-config: zlib
#include <zlib.h>
#include "start.h"
*/
import "C"

// Checksum is zlib's Adler-32 of a text.
func Checksum(text string) int64 {
	b := []byte(text)
	sum := C.adler32(C.START, nil, 0)
	if len(b) > 0 {
		sum = C.adler32(sum, (*C.Bytef)(&b[0]), C.uInt(len(b)))
	}
	return int64(sum)
}
