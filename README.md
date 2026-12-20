# Kelp

A pure, strict, statically typed functional language that compiles to Go,
designed to be written mainly by AI agents.

![A Kelp program: a record type, an effect, a function that lists its effects, a handler written with match, and a test](doc/kelp-example.png)

The code above is taken from [`examples/users`](examples/users); its text is in
[`doc/example.kelp`](doc/example.kelp).

## What it is

- **Haskell's semantics in a brace syntax.** Expressions only, no mutation,
  algebraic data types, pattern matching, type classes with higher-kinded
  parameters, row-polymorphic records.
- **Effects in the signature.** Everything a function needs, its effects and
  its class constraints, is listed in braces before its name. No braces means
  the function is pure. Effects are handled with `match`.
- **Go underneath.** Kelp compiles to Go source, so it gets Go's build speed,
  runtime, static binaries and goroutines. Any Go package is imported straight
  from its type information, with no hand-written bindings.
- **Fast feedback.** Modules compile separately against interfaces. On the
  example above, a rebuild after a one-line edit takes about 170 ms.
- **Instances from structure.** Equality, ordering, printing, JSON and
  database rows are derived automatically from a type's shape (designed, not
  built yet).
- **One way to write it.** Twelve keywords, one canonical format (`kelp fmt`),
  machine-readable diagnostics, and tests that are ordinary functions.
- **Nix-native.** Everything builds and is checked through Nix.

## Why

Haskell is expressive and checkable but slow and heavy to build. Go builds
fast and has the libraries, but says little in its types. Rust is fast and
verbose. Kelp aims at the gap: dense, verifiable code with a feedback loop in
milliseconds and a real ecosystem, for a world where agents write most of the
code and people read and check it.

## Status

Early. The compiler works end to end on small programs: it parses,
type-checks, emits Go, imports real Go packages and runs the result.
[`examples/`](examples) holds three programs, including an HTTP server.

The plan has nine stages, 0 to 8. Stage 0 is done; stage 1, typed code
generation, is in progress on the `wip` branch. Kelp is not ready for real
projects until stage 8. See [`doc/status.md`](doc/status.md) for exactly where
work stands and what comes next.

## Try it

```
nix develop                                   # a shell with Go and the tools
go run ./cmd/kelp run examples/hello/Main.kelp
go run ./cmd/kelp test examples/users
nix flake check                               # build, unit tests, end-to-end tests, formatting
```

## Where things are

| | |
|---|---|
| [`SPEC.md`](SPEC.md) | The language and the compiler, every design decision, the plan (section 12) and the approved limitations (section 14). The source of truth. |
| [`doc/status.md`](doc/status.md) | Where work stands and how to pick it up |
| [`doc/architecture.md`](doc/architecture.md) | The compiler's pipeline, package boundaries and conventions |
| [`doc/decisions.md`](doc/decisions.md), `doc/decisions-*.md` | Implementation decisions, one file per part of the compiler |
| [`doc/typed-representation.md`](doc/typed-representation.md) | The design for typed, unboxed code, with measurements |
| [`doc/measurements.md`](doc/measurements.md) | Build-time and run-time numbers |
| [`doc/open-questions.md`](doc/open-questions.md) | An audit of 121 undecided points, all since ruled on; kept as a record of why things are as they are |
| `cmd/kelp`, `internal/`, `rt/` | The compiler and its runtime, in Go |
| `std/` | The standard library, in Kelp |
| `examples/`, `tests/` | Example projects and end-to-end tests |
| `bench/` | Benchmarks comparing hand-written forms of generated code with idiomatic Go |

## Contributing

One rule matters more than the rest: no limitation, deferral or unsupported
case goes into the spec, the code or a brief until the project's owner has
approved it. If something cannot be supported, raise it as an open question
with what it would take. The reasoning is in `SPEC.md`, section 14.
