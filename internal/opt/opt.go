// Package opt is the optimizer: it takes the core of a module, with what the modules
// below it publish, and returns the core of an equal one that runs faster
// (module.go, and doc/typed-representation.md, sections 5 and 8). Every pass goes from
// core to core and can be run and tested by itself; Verify checks the types of what a
// pass returns.
//
// The result behaves like the code as it was checked: the same output, the same
// crashes with the same messages and locations, the same order of evaluation, and
// tail calls that do not grow the stack.
package opt

import (
	"fmt"
	"strconv"

	"kelp/internal/types"
)

// Config says what to optimize for.
type Config struct {
	// Large are the types whose values are behind a pointer (emit.LargeTypes).
	// Without them only arrays are changed in place, and no records.
	Large map[types.QName]bool
	// Verify checks the module after every pass.
	Verify bool
	// Needed names, as in Go, functions of the module that Go code made elsewhere
	// calls: that of its api package.
	Needed map[string]bool
}

type failure struct{ msg string }

func fail(format string, args ...any) { panic(failure{fmt.Sprintf(format, args...)}) }

func itoa(n int) string { return strconv.Itoa(n) }
