# Status

Last updated 2026-12-22.

`main` is updated from `step-2` when its checks pass on Linux (x86-64 and ARM)
and macOS (ARM). It has the whole language in development builds, the standard
library, Go interop, concurrency, the tools and release builds.

## The plan

`SPEC.md` section 12 has the stages, what each contains and when each is done.
They are worked on in three steps:

| Step | Stages | State |
|---|---|---|
| 1. Foundation, in order | 0 and 1 | Done |
| 2. Everything else, side by side | 2 language completeness, 3 standard library, 4 Go interop, 5 concurrency, 7 tooling | Built, except what is listed below |
| 3. Optimizer and skills | 6 and 8 | Release builds work; more optimization and the skills are in progress |

Section 13 lists what is planned after that: a JavaScript backend, a manifest
for third-party packages, self-hosting.

## Parsed but not built yet

Nothing: everything the parser accepts is built, except what the last section of
`doc/decisions-goimport.md` lists for Go interop.

## Being built

- Kelp code as a library that Go and C programs call.
- The optimizer: joining array operations, updating in place, data layouts.
- Wrappers for WireGuard, network interfaces and the firewall; RPC methods whose
  caller sends a stream, and JSON messages.
- Better error messages, and the skills that document the language for agents.
- Leaving to Nix what the tools still do themselves.

Concurrency (stage 5) is built: tasks and scopes, cancellation, atomic `State`,
channels, `using`, and functions passed to Go that perform effects. Its
programs run under Go's race detector. How it works is in
`doc/decisions-emit.md`, "Concurrency".

`doc/spec-consolidation.md` records how the specification came to be what it
is, with before and after for each change.

## Working conventions

- The README is the project's public status. Whoever merges a piece updates its
  status table and date in the same merge, and its sample and picture when the
  syntax or a feature the sample could show changes: edit
  `examples/readme/Plans.kelp` and follow `doc/render-sample.py`.
- Go is not installed globally; use the flake's dev shell (`nix develop`).
- Flake commands only see files git tracks; stage new files before running
  them.
- Each part of the compiler records its decisions in `doc/decisions-*.md`.
  Shared packages (`internal/core`, `internal/types`, `internal/iface`,
  `internal/syntax`'s AST) change additively.
- Every stage carries its own tests and fuzzing and ends with
  `nix flake check` green.
- Nothing is limited or deferred without the owner's approval (`SPEC.md`
  section 14).
