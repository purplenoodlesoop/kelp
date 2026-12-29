// Package opt is the release optimizer: it takes the core of a whole
// program and returns the core of an equal one that runs faster
// (doc/typed-representation.md, sections 5 and 8). Every pass goes from core to
// core and can be run and tested by itself; Verify checks the types of what a
// pass returns.
//
// The result behaves like the development build of the program: the same
// output, the same crashes with the same messages and locations, the same
// order of evaluation, and tail calls that do not grow the stack.
package opt

import (
	"fmt"
	"os"
	"strconv"

	"kelp/internal/core"
	"kelp/internal/types"
)

// ProgramModule is the name of the module that Program returns.
const ProgramModule = "Program"

// Config says what to optimize for.
type Config struct {
	// Entry is the module whose main is the program's; empty for a test
	// binary, which runs the tests of the modules in Tests.
	Entry string
	Tests []string
	// Benches are the modules whose benchmarks the binary runs.
	Benches []string
	// Roots are further definitions to keep, functions without type
	// parameters: benchmarks call them from Go.
	Roots []types.QName
	// Specialize stops after specialization, for tests.
	Specialize bool
	// Large are the types whose values are behind a pointer (emit.LargeTypes).
	// Without them only arrays are changed in place, and no records.
	Large map[types.QName]bool
	// Verify checks the program after every pass.
	Verify bool

	// Needed names, as in Go, functions of a module (Module) that Go code made
	// elsewhere calls: that of its api package.
	Needed map[string]bool

	// home is the module that Module makes; nil for a whole program.
	home *core.Module
}

// Program optimizes a program given as the core of all its modules. The
// modules are not changed. The error is an internal compiler error.
func Program(mods []*core.Module, cfg Config) (m *core.Module, err error) {
	defer func() {
		if r := recover(); r != nil {
			f, ok := r.(failure)
			if !ok {
				panic(r)
			}
			m, err = nil, fmt.Errorf("optimizer: %s", f.msg)
		}
	}()
	core.KnowAllFields(mods)
	m = specialize(mods, cfg)
	if cfg.Verify {
		if err := Verify(m); err != nil {
			return nil, fmt.Errorf("optimizer: after specialization: %w", err)
		}
	}
	if cfg.Specialize {
		return m, nil
	}
	m, ids := reduce(m)
	if cfg.Verify {
		if err := Verify(m); err != nil {
			return nil, fmt.Errorf("optimizer: after reduction: %w", err)
		}
	}
	updateInPlace(m, ids, cfg.Large)
	tidy(m)
	joinStrings(m)
	if os.Getenv("KELP_DUMP_CORE") != "" {
		core.Dump(os.Stderr, m, core.DumpOptions{Width: 120, Types: true})
	}
	if cfg.Verify {
		if err := Verify(m); err != nil {
			return nil, fmt.Errorf("optimizer: after in-place update: %w", err)
		}
	}
	m.GoImports = goImports(mods)
	return m, nil
}

// goImports lists the Go packages of all modules: one may do its work by being
// imported, whatever the program uses of it. They have no names here, since two
// modules can give the same one to different packages.
func goImports(mods []*core.Module) []core.GoImport {
	var out []core.GoImport
	seen := map[string]bool{}
	for _, m := range mods {
		for _, g := range m.GoImports {
			if !seen[g.Path] {
				seen[g.Path] = true
				out = append(out, core.GoImport{Path: g.Path, Span: g.Span})
			}
		}
	}
	return out
}

// MainName is the name of the program's entry function in the result.
func MainName(entry string) types.QName { return types.QName{Module: entry, Name: "main"} }

type failure struct{ msg string }

func fail(format string, args ...any) { panic(failure{fmt.Sprintf(format, args...)}) }

func itoa(n int) string { return strconv.Itoa(n) }
