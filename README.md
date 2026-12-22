# Kelp

A pure, strict, statically typed functional language that compiles to Go,
designed to be written mainly by AI agents.

![A Kelp program: a record type, an effect, a function that lists its effects, a handler written with match, and a test](doc/kelp-example.png)

The code above is the language as specified in [`SPEC.md`](SPEC.md); its
text is in [`doc/example.kelp`](doc/example.kelp). Today's compiler still
accepts the previous syntax, which is what [`examples/users`](examples/users)
is written in; the differences (result type first, data in parentheses,
requirements in brackets, function types with `fn`, operations called through
their effect, underscore for private names) are listed in [`doc/status.md`](doc/status.md).

## Help wanted

**This project badly needs people to finish it.** The design is done; the
implementation is about one stage in out of nine, and it will not get finished
without other contributors.

- **Every design decision is settled** and written down in
  [`SPEC.md`](SPEC.md): syntax, semantics, Go interop, the standard library's
  conventions, build modes, and the limits the language accepts. You do not
  have to design anything to contribute.
- **The rails are laid.** There is a working compiler, an architecture
  document, a staged plan with a "done when" for each stage, end-to-end tests
  wired into `nix flake check`, and a status file saying exactly what is owed
  next.
- **The work is implementation.** Typed code generation, the standard
  library, complete Go interop, concurrency, the optimizer, per-module Nix
  builds. [`doc/status.md`](doc/status.md) lists it in order; pick the next
  item or any later stage that does not depend on it.
- **Design goes through issues; implementation is yours.** What the language
  is gets decided by the owner, so a design change starts as an issue making
  the case for it. Good ones land. How things get built is up to you: if you
  see a better way to implement something the spec asks for, do it.

## What it is

- **Haskell's semantics in a brace syntax.** Expressions only, no mutation,
  algebraic data types, pattern matching, type classes with higher-kinded
  parameters.
- **Effects in the signature.** Everything a function needs, its effects and
  its class constraints, is listed in brackets before its parameters. No brackets means
  the function is pure. Effects are handled with `match`.
- **Go underneath.** Kelp compiles to Go source, so it gets Go's build speed,
  runtime, static binaries and goroutines. Any Go package is imported straight
  from its type information, with no hand-written bindings.
- **Fast feedback.** Modules compile separately against interfaces. On the
  example above, a rebuild after a one-line edit takes about 170 ms.
- **Instances from structure.** Equality, ordering, printing, JSON and
  database rows are derived automatically from a type's shape (designed, not
  built yet).
- **One way to write it.** Thirteen keywords, one canonical format (`kelp fmt`),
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

Continuous integration is planned and not set up yet: there is no automatic
check on pull requests, and `nix flake check` has only been run on
aarch64-darwin, never on Linux. Run it locally before opening a pull request.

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

Start with [`doc/status.md`](doc/status.md), then the part of `SPEC.md` your
piece implements and [`doc/architecture.md`](doc/architecture.md).

Two rules:

- **The spec is the contract.** Build what it says. Where it is silent or
  contradicts itself, do not guess and do not decide: open an issue with the
  question and what each answer would take.
- **No limitation without approval.** No "unsupported", "not yet" or
  "out of scope" goes into the code, the spec or a pull request until the
  owner has approved it. This rule exists because quiet scope cuts nearly
  sank the design twice; `SPEC.md` section 14 lists every limit that was
  approved.

Everything else, how the code is structured, which algorithm, what to test
first, is up to whoever does the work, as long as `nix flake check` is green.

## License

MIT. See [`LICENSE`](LICENSE).
