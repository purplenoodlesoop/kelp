// Package rt is the runtime support library of emitted Kelp programs in
// the typed representation (doc/typed-representation.md). Its non-test
// sources are written to <out>/gen/rt/ next to the emitted code, which
// imports it as core.RuntimePath(genImportPath). It depends on the Go
// standard library only.
//
// Values are typed: Int is int64, Array<a> is []A, anonymous records and
// tuples are unnamed structs with exported fields (F_<label>, F<i>), declared
// types are the generated types of their module. A function value
// B fn[...](A) is func(A) B when it performs nothing that has a handler, and
// func(*Ctx, A) B otherwise: the context carries the handlers. Top-level
// functions take typed handler pointers instead, and a *Ctx only for a row
// variable (see internal/emit).
//
// The emitter engineer owns this package.
package rt
