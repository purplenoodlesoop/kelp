// Package rt is the runtime support library of emitted Kelp programs in
// the typed representation (doc/typed-representation.md). Its non-test
// sources are written to <out>/gen/rt/ next to the emitted code, which
// imports it as core.RuntimePath(genImportPath). It depends on the Go
// standard library only.
//
// Values are typed: Int is int32, Array<a> is []A, records and tuples are
// unnamed structs with exported fields (F_<label>, F<i>), variants are the
// generated types of their declaring module. A function value of Kelp type
// (A, B) -> R is func(*Ctx, A, B) R: the context carries the handlers of
// the effects the function may perform; pure function values ignore it.
// Top-level functions take typed handler pointers instead (see the
// emitter), and a *Ctx only for the tail of an open effect row.
//
// The emitter engineer owns this package.
package rt
