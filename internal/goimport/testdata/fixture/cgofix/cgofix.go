// Package cgofix calls C.
package cgofix

/*
static int add(int a, int b) { return a + b; }
*/
import "C"

// Add calls a C function.
func Add(a, b int) int { return int(C.add(C.int(a), C.int(b))) }
