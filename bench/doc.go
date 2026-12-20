// Package kelpbench is the measurement prototype of Kelp's typed
// representation (milestone 2, doc/typed-representation.md). Each
// benchmark directory holds the Kelp program as a comment, the Go code the
// typed emitter would generate for it in a development build (dev/) and in
// a release build (rel/), an idiomatic hand-written Go version, and
// testing.B benchmarks comparing them. std/ and kelprt/ stand in for the
// generated Std.Prelude package and the typed runtime.
//
// Run from the repository root:
//
//	nix develop -c go -C bench test -run '^$' -bench . -benchmem ./...
//
// The module is standard library only and is not part of the compiler's
// build.
package kelpbench
