// Package check is name resolution, kind and type inference, type classes,
// effects and exhaustiveness (SPEC.md sections 3 to 9). It turns one
// module's AST plus the interfaces of its dependencies into the module's
// interface and its typed core.
//
// Separate compilation: the checker takes interfaces of imported modules
// (internal/iface), never their ASTs or cores. Everything it needs to know
// about another module must be in that module's interface.
//
// The checker engineer owns this package and the behaviour of the
// unification functions in internal/types.
//
// Layout of the package:
//
//	check.go     entry points and checker state
//	scope.go     imports, namespaces, name lookup, printing qualifiers
//	each.go      Each, also of a type that is not known
//	typeconv.go  syntax types to types.Type, with kind inference
//	decls.go     declarations: aliases, data, effects, classes, instances,
//	             signatures; the module interface
//	finite.go    declared types without a finite value
//	exports.go   visible declarations that mention private names
//	defs.go      top-level definitions,
//	             instances, class defaults, tests, core assembly
//	infer.go     expressions
//	fields.go    building products: constructors, records, "...value"
//	coerce.go    functions given where more requirements are expected
//	select.go    selections, and decisions that wait for a type
//	pattern.go   patterns
//	effects.go   effect rows at call sites, handle
//	goapi.go     Go interop
//	solve.go     class constraints and dictionaries
//	exhaust.go   exhaustiveness and redundancy of matches
//	finish.go    zonking and final rewriting of core
//	errors.go    diagnostics helpers
//	lack.go      what is known about an effect that a function lacks
//	inside.go    messages about an Option, a Result or a task in place of its value
//	way.go       messages that need several modules, and fixes that are tried
package check

import (
	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/goimport"
	"kelp/internal/iface"
	"kelp/internal/syntax"
)

// Config is the context of one module check.
type Config struct {
	// Module is the module path of the file being checked ("Main",
	// "Std.Prelude"), derived by the driver from the file's path.
	Module string

	// Std is set for modules of the embedded standard library. Only they
	// may declare natives (value signatures without a definition).
	Std bool

	// Deps gives the interfaces of the modules the file depends on,
	// transitively: the direct imports, unless Module is Std.Prelude
	// Std.Prelude, and what they need. Names are resolved only through direct
	// imports (and the implicit Prelude); instances are visible from every
	// module, because coherence makes them global. Deps remembers what it was
	// asked, and a check depends on nothing else of other modules.
	Deps *iface.Reader

	// Go answers questions about Go packages imported with "import go". It
	// is shared between parallel checks. It may be nil when the module has
	// no Go imports.
	Go goimport.Importer

	// Entry is set when the module is the program's entry module (the one
	// of a program). Only there is main required to be
	// `main[Go, Async]()` or to require less (E0209); elsewhere a function called
	// main is an ordinary function.
	Entry bool

	// Reduced is set when bodies were left out of the module, with which its
	// imports may have been used.
	Reduced bool

	// Library is set instead of Entry for the entry module of a library
	// that Go calls: its function library is then checked (E0223), and the core
	// gets Module.Library and the function core.LibraryStart.
	Library bool

	// loose is set where effects that are not needed are no error: in the trial of a module that
	// this package has changed (unneeded.go), and in tests of something else.
	loose bool
}

// Interface computes a module's interface from its AST and its
// dependencies' interfaces, without checking any definition body: visible
// types, aliases, data types and constructors, effects, classes (with
// inferred kinds), instances, and the written signatures of visible
// values. It is cheap, so the driver can compute interfaces in dependency
// order and then run Check on all modules in parallel.
//
// Diagnostics are reported only for problems visible in declarations
// (unknown type names, kind errors, an exported value without a
// signature); Check reports them again identically, so the driver
// deduplicates by keeping Check's diagnostics when it runs both. The
// returned interface is never nil; on errors it holds what could be
// derived.
func Interface(cfg *Config, m *syntax.Module) (*iface.Interface, []diag.Diagnostic) {
	c := newChecker(cfg, m)
	c.declare()
	c.fields.Set(nil) // an importer knows the fields itself
	return c.iface, c.sortedDiags()
}

// Result is the output of Check.
type Result struct {
	// Interface equals what Interface returns for the same inputs.
	Interface *iface.Interface
	// Core is the typed core of the module. It is nil if any error was
	// reported; the emitter never sees core from a module with errors.
	Core *core.Module
}

// Check fully checks a module: every definition, instance and test body.
// All errors it can find are reported in one run. The returned Result is
// never nil.
func Check(cfg *Config, m *syntax.Module) (*Result, []diag.Diagnostic) {
	c := newChecker(cfg, m)
	c.declare()
	mod := c.checkBodies()
	c.noPipes()
	mod.KnowFields(mod)
	if b := c.unreported; b != nil && !diag.HasErrors(c.diags) {
		span := diag.Span{File: c.file}
		if b.owner != nil {
			span = b.owner.span
		}
		c.add(diag.Errorf(codeBug, span, "internal compiler error: a type here could not be worked out, and nothing says why").
			WithNote("this is a bug in the compiler, not in your program; please report it with the program"))
	}
	if !c.cfg.Reduced && !diag.HasErrors(c.diags) {
		c.unneededEffects()
		c.unusedImports()
	}
	ds := c.sortedDiags()
	res := &Result{Interface: c.iface}
	if !diag.HasErrors(ds) {
		res.Core = mod
	}
	return res, ds
}
