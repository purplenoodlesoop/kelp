# Status

Last updated 2026-12-22.

`main` builds and passes every Go test, the end-to-end suite and
`nix flake check`, on Linux (x86-64 and ARM) and macOS (ARM). It
holds the full specification and a compiler that implements stages 0 and 1:
the language's current syntax, 64-bit `Int`, distinct declared types, and
typed, unboxed Go in development builds. The boxed emitter is gone.

## The plan

`SPEC.md` section 12 has the stages, what each contains and when each is done.
They are worked on in three steps:

| Step | Stages | State |
|---|---|---|
| 1. Foundation, in order | 0 and 1 | Done |
| 2. Everything else, side by side | 2 language completeness, 3 standard library, 4 Go interop, 5 concurrency, 7 tooling | Library API approved; the rest not started |
| 3. Optimizer and skills | 6 and 8 | Not started; prototype measurements in `doc/typed-representation.md` |

Section 13 lists what is planned after that: a JavaScript backend, a manifest
for third-party packages, self-hosting.

## Parsed but not built yet

The compiler reports these as "part of the language but not built yet"
(E0221):

<<<<<<< HEAD
- string interpolation, character literals and `Char`;
- creating Go structs and interfaces; converting
  to a Go type; `P.T(...value, Field = x)`;
- number types other than `Int`, `Int32` and `Float`;
||||||| 57baf52
- string interpolation, character literals and `Char`;
- guards, array patterns, `pattern as name`, alternatives in patterns;
- tests of a Go value's type; creating Go structs and interfaces; converting
  to a Go type; `P.T(...value, Field = x)`;
- number types other than `Int`, `Int32` and `Float`;
=======
- guards, array patterns, `pattern as name`, alternatives in patterns;
- tests of a Go value's type; creating Go structs and interfaces; converting
  to a Go type other than a number type; `P.T(...value, Field = x)`;
>>>>>>> s2-types
- `Lazy`, and derivation.

Also missing: functions passed to Go may require only `Go`, and a Kelp
function is rejected where Go wants a named function type
(`filepath.WalkFunc`).

## Next, in step 2

1. Derivation. With `Char`, the number types and string interpolation, which are
   done, it unblocks most of the library.
2. The standard library. The approved API is in `doc/std-api/`, and "Order of
   building" in its README splits it into rows that several people can take
   without touching the same files.
3. Complete Go interop, including the importer's
   remaining work (`kelp.facts`, purity for error results and copied slices,
   whole-program read-only variables, following function values, cache
   eviction).
4. Concurrency. What the generated code needs for it: `State` with
   compare-and-swap, a handler for `Async` that carries the scope, and `abort`
   going through the task's scope.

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
