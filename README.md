# Kelp

A pure, strict, statically typed functional language that compiles to Go,
designed to be written mainly by AI agents.

![A Kelp program: two types, an effect, a function that lists what it needs, a handler written with match, and a test](doc/kelp-example.png)

This is a real program, [`examples/readme/Plans.kelp`](examples/readme/Plans.kelp),
and its test runs on every change. The language is specified in
[`SPEC.md`](SPEC.md).

## Status

As of 2026-12-22. The foundation is done, the rest is being built side by side,
and Kelp is not ready for real projects yet.

| | | |
|---|---|---|
| **Language** | Types, matching, effects and handlers, type classes, tail calls | Works |
| | Strings with `${...}`, characters, all number types | Works |
| | Guards, array patterns, alternatives | Works |
| | Derived equality, ordering, hashing, printing; `Each` | Works |
| | Typed, unboxed Go output; incremental builds | Works |
| **Go** | Any package without bindings: calls, structs, interfaces, callbacks, generics, channels, contexts, cgo | Works |
| | Kelp libraries that Go and C programs call | Works |
| **Concurrency** | Tasks in scopes, one atomic `State`, channels, cancellation, clean shutdown | Works |
| **Library** | Text, numbers, arrays, maps, sets, JSON, time, dates, files, random, logging, tests | Works |
| | Wrappers of Go packages: cryptography, SSH, Protocol Buffers, RPC, SQLite, WireGuard, network and firewall, certificates | Works |
| **Tools** | `check`, `build`, `run`, `test`, `fmt`, `doc`, `bench`, `emit` | Works |
| | Property tests with shrinking and replay; a Nix check per pure test | Works |
| | A project as one Nix call: per-module builds, checks, shell; packages are flake inputs | Works |
| **Release builds** | Whole-program compilation: `build --release`; not yet right for concurrent programs | In progress |
| | Joining array operations, updating in place | In progress |
| **Skills** | The language's documentation, for agents | Works |
| **In use** | [`examples/todo`](examples/todo), a small tool; [`kelp-island`](https://github.com/island-protocol/kelp-island), the backend of a mesh network being rewritten | In progress |

After that: a JavaScript backend, and a compiler written
in Kelp. Every change is checked on Linux (x86-64 and ARM) and macOS.
[`doc/status.md`](doc/status.md) has the details and what comes next.

## Help wanted

**This project badly needs people to finish it.** The design is done; the
implementation is well under way but far from complete, and it will not get
finished without other contributors.

- **Every design decision is settled** and written down in
  [`SPEC.md`](SPEC.md): syntax, semantics, Go interop, the standard library's
  conventions, build modes, and the limits the language accepts. You do not
  have to design anything to contribute.
- **The rails are laid.** There is a working compiler, an architecture
  document, a staged plan with a "done when" for each stage, end-to-end tests
  wired into `nix flake check`, and a status file saying exactly what is owed
  next.
- **The work is implementation.** The rest of the language, the standard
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
  its class constraints, is listed in brackets before its parameters. No
  brackets means the function is pure. Effects are handled with `match`, so a
  test swaps the database for three lines of code.
- **Go underneath.** Kelp compiles to Go source, so it gets Go's build speed,
  runtime, static binaries and green threads. Any Go package is imported straight
  from its type information, with no hand-written bindings.
- **Fast feedback.** Modules compile separately against interfaces. On the
  example above, a rebuild after a one-line edit takes about 210 ms.
- **Instances from structure.** Equality, ordering, printing, JSON and
  database rows are derived automatically from a type's shape (the mechanism
  works; the JSON and database libraries are next).
- **Simple concurrency.** Tasks in scopes, immutable data, one atomic state
  cell and channels. No locks, no data races, cancellation without writing it
  (being built).
- **One way to write it.** Thirteen keywords, one canonical format (`kelp fmt`),
  machine-readable diagnostics, and tests that are ordinary functions.
- **Nix-native.** Everything builds and is checked through Nix.

## Why

Haskell is expressive and checkable but slow and heavy to build. Go builds
fast and has the libraries, but says little in its types. Rust is fast and
verbose. Kelp aims at the gap: dense, verifiable code with a feedback loop in
milliseconds and a real ecosystem, for a world where agents write most of the
code and people read and check it.

## Try it

Nix is the only supported way to get and to use Kelp. A project is a flake:

```
nix flake init -t github:purplenoodlesoop/kelp
nix develop                 # a shell with kelp and Go, for the edit loop
kelp run Main.kelp
kelp test
nix run .#deps              # after importing a new Go package or wrapper library
nix build                   # the program, as ./result
nix flake check             # types, every test, formatting
```

In this repository:

```
nix run . -- -C examples/hello run Main.kelp
nix run . -- -C examples/todo run Main.kelp -- add "buy milk" --due 2026-12-24
nix develop                 # Go and the tools; go run ./cmd/kelp is the compiler as it stands
nix flake check             # everything CI checks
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
