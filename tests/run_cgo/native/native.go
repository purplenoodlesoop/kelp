// Package native calls C.
package native

/*
#include <stdint.h>

static int64_t cube(int64_t n) { return n * n * n; }
typedef struct { int width; } box;
*/
import "C"

// Cube is computed by C.
func Cube(n int64) int64 { return int64(C.cube(C.int64_t(n))) }

// Box holds a C struct behind its own methods.
type Box struct{ b C.box }

func (b *Box) Widen(by int) int {
	b.b.width += C.int(by)
	return int(b.b.width)
}
