// Package rt is the runtime support library of emitted Kelp programs. Its
// non-test sources are embedded in the compiler (kelp.RuntimeFS) and
// written to <out>/gen/rt/ next to the emitted code, which imports it as
// core.RuntimePath(genImportPath). It must therefore depend on the Go
// standard library only, and must stay gofmt-clean and vet-clean.
//
// The emitter engineer owns this package. It provides the following;
// doc/architecture.md fixes the protocols that cross the boundary to
// emitted code and to the driver, and doc/decisions-emit.md records the
// representation choices.
//
// # Values
//
// A Kelp value is a Go any: Int is int32, Int64 is int64, Float is
// float64, String is string, Bool is bool, Unit is struct{}{}, Array<a> is
// []any treated as immutable, a variant value is a pointer to its
// generated struct (C_Some{F0, ...}) or, for a variant without fields, the
// zero-size struct value itself (C_None{}), an opaque Go value is itself. A
// function of arity n is func(*Ctx, any, ..., any) any with n value
// parameters. rt provides:
//
//   - Tuple ([]any): a tuple of n >= 2 values;
//   - Record (*Record): labels sorted and shared per literal, values in
//     label order; Get by label, Copy and Set for update;
//   - Lazy: a top-level constant computed on first use;
//   - Call: calls a function value of any arity (emitted code calls known
//     arities directly);
//   - Variant: the interface every generated variant struct implements
//     (KelpVariant), used by Equal and Show.
//
// # Effects and handlers
//
//   - Ctx: an immutable linked list of handler frames, passed as the first
//     argument of every function. The empty context is the root.
//   - A frame is a *Ctx node: NewFrame(outer) creates the frame of one
//     handling match (core.Handle), On(effectKey, clauses...) registers one
//     clause function per operation index for each handled effect (keyed
//     by core.EffectKey, the effect's canonical QName string), and the
//     node's pointer is the identity used by abort.
//   - Perform0 ... Perform3(ctx, effectKey, opIndex, args...) and Lookup:
//     find the innermost frame handling effectKey and call its clause with
//     the frame's outer context; panic with an *Error if none (the checker
//     makes that unreachable).
//   - (*Ctx).Handle(body, ret): run a body (the scrutinee of a handling
//     match) under the frame, recovering the abort panic that carries that
//     frame's identity (and only that one; other panics are not even
//     recovered), and applying the return clause (the match's result arms)
//     to a normal result.
//   - Abort(frame, value): unwind to the frame's Handle with a Go panic
//     carrying the frame identity and the value.
//   - N_Std_Prelude_runState: the native State<s> handler (SPEC.md section
//     7), a frame for "Std.Prelude.State" whose get/put clauses read and
//     write a cell, returning the tuple (result, final state).
//
// # Natives
//
// Every native value of the standard library (a signature without a
// definition in std/) is implemented here as N_<Module with dots as
// underscores>_<name>, the name types.NativeName gives, with the ordinary
// calling convention. Natives never take dictionaries.
//
// # Go interop
//
//   - NilResult(what string): stop the program with a message naming the
//     Go function, method, field or variable when a Go result the checker
//     trusted to be non-nil is nil (SPEC.md "Trusting nil"). Emitted code
//     tests the typed Go value (r == nil) before calling it, so a nil
//     pointer is caught before it is boxed; NilCheck(v any, what) is the
//     reflective equivalent for values already boxed.
//   - wrappers used by the conversions of doc/architecture.md "Go calls"
//     where a direct expression is not enough (wrapping Kelp functions as
//     Go funcs of a given signature is emitted inline; rt may offer
//     reflection-free helpers for common shapes).
//   - the error value carried by Fail<Go.Error> is the Go error itself.
//
// # Programs and tests
//
//   - Main(f): run the entry function with the root context; an uncaught
//     panic prints a message and exits with status 1.
//   - Unreachable(where string): the panic at the end of a compiled match.
//   - RunTests: run test functions (zero-parameter functions) in order,
//     each isolated with recover and called with TestFrame(), a context
//     whose root frame handles "Std.Prelude.Test": assert (op 0) and
//     assertEqual (op 1). Each
//     operation receives one extra trailing argument from the emitter, the
//     call site as a Span; a failure ends the test and reports that span.
//     Report each test as one JSON line on stdout with the fields of
//     driver.TestResult (module, test, pure, status, message, span). Exit
//     status 1 if any test failed.
//   - Equal(a, b any) bool and Show(v any) string: structural equality and
//     a generic printer for Kelp values (primitives, strings quoted,
//     arrays, tuples, records with sorted labels, variants as Name(args)),
//     used by assertEqual.
package rt
