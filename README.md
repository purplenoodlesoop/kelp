<img src="website/public/icon.svg" alt="" width="96" height="96">

# Kelp

**Kelp** is a general-purpose, statically typed, purely functional programming
language with type inference and strict evaluation. It compiles to Go and is
designed for AI agents to write and to read. A function's signature lists every
effect that the function may have, such as reading files or using the network, and
the compiler checks that list. Kelp combines algebraic effects and handlers with type
classes, algebraic data types and pattern matching, and imports Go packages without
hand-written bindings.

Its semantics are based on those of Haskell, with two main differences: evaluation is
strict instead of lazy, and side effects are algebraic effects instead of monadic
input and output. The syntax follows the C family, with braces and the type before the
name. Programs are built, checked and tested through Nix.

**[kelp.love](https://kelp.love)** explains it from the start.

![A Kelp program: two types, an effect, a function that lists what it needs, a handler written with match, and a test](doc/kelp-example.png)

This is a real program, [`examples/readme/Plans.kelp`](examples/readme/Plans.kelp),
and its test runs on every change. The language is specified in
[`SPEC.md`](SPEC.md).

## What it is

- **Every signature tells the truth.** Everything a function can touch, its
  effects and its class constraints, stands in brackets before its parameters,
  and the compiler checks the list. No brackets means the function is pure.
- **Haskell's semantics in a brace syntax.** Expressions only, no mutation, no
  null, algebraic data types, pattern matching that covers every case, type
  classes with higher-kinded parameters, algebraic effects.
- **Effects you can answer.** A handler is a `match`: a file in production,
  three lines in a test, and the function between them does not know.
- **The speed of Go.** Every module is optimized with the code of those below it. Over 25
  [benchmarks](doc/measurements.md) the median is 1.05 times the time of
  idiomatic Go, and about half that of Haskell in the 19 written in both. Ten
  million calls of an effect take as long as the same loop in plain Go.
- **All of Go's libraries, without bindings.** A package is imported straight
  from its type information. Of 246 packages with about 47,000 functions, types
  and fields, all but nine work.
- **Instances from structure.** Equality, ordering, printing, JSON, command
  lines, web requests and database tables come from a type's shape.
- **No SQL, paths or addresses as text.** The wrapper libraries are typed data:
  a query on a column that is not there does not compile. The
  [list of them](https://kelp.love/docs/libraries) is made from their sources.
- **Concurrency without the traps.** Tasks in scopes, immutable data, one atomic
  state cell and channels. No locks, no data races, no task that outlives its
  scope, cancellation without writing it.
- **An answer in about a second.** Modules compile separately against interfaces, and
  Nix runs again only what an edit reaches.
- **One way to write it.** Thirteen keywords, one canonical format (`kelp fmt`),
  machine-readable diagnostics that often carry the fix, and tests that are
  ordinary functions.
- **Nix-native.** Everything builds and is checked through Nix, every pure test
  as a check by name.

## Why

Haskell is expressive and checkable but slow and heavy to build. Go builds
fast and has the libraries, but says little in its types. Rust is fast and
verbose. Kelp aims at the gap: dense, verifiable code with a short feedback
loop and a real ecosystem, for a world where agents write most of the
code, and also read most of it.

An agent starts every task by reading code it does not remember. What helps it:

- **The signature is enough.** It lists everything a function can touch, and the
  compiler checks the list. An agent that changes one function need not open the
  ten it calls to know what they do to the world.
- **Mistakes come back at once.** A missed case, a dropped result or an effect
  nobody asked for is a compile error with a place and often the fix, in
  machine-readable form.
- **Less to hold in mind.** Nothing changes behind its back, there is one way to
  write a thing, and code is short.

People gain from the same: whoever says yes to a change can look at the
signatures first. Measuring what agents gain in mistakes, time and tokens is
[issue 5](https://github.com/purplenoodlesoop/kelp/issues/5).

## Have an agent write it

Kelp's skills teach a coding agent the language, its style and its libraries, and every
example in them is compiled on every change. In Claude Code:

```
/plugin install kelp --marketplace purplenoodlesoop/kelp
```

A project made from the template asks for them by itself. Other agents find the way
through its `AGENTS.md`, or read [`skills/kelp/SKILL.md`](skills/kelp/SKILL.md).

## Where it stands

The first commit is from 2026-12-19, and this is **0.3**: it is used for real, and it
still changes. A new version may ask you to change a program, and the
[release notes](https://github.com/purplenoodlesoop/kelp/releases) say what and how. To stay
on a version, name it in your flake: `github:purplenoodlesoop/kelp/v0.3.0`.

[`island`](https://github.com/purplenoodlesoop/island) runs on Kelp: a private mesh
network whose servers, agents and command line are in Kelp, with 409 tests and
machine tests that put it on virtual machines which sleep, wake and lose their
network.

| | | |
|---|---|---|
| **Language** | Types, matching, effects and handlers, `with`, type classes, tail calls | Works |
| | Strings with `${...}`, characters, all number types | Works |
| | Guards, array patterns, alternatives | Works |
| | Derived equality, ordering, hashing, printing; `Each` | Works |
| | Typed, unboxed Go output; incremental builds | Works |
| **Go** | Any package without bindings: calls, structs, interfaces, callbacks, generics, channels, contexts, cgo | Works |
| | Kelp libraries that Go and C programs call | Works |
| **Concurrency** | Tasks in scopes, one atomic `State`, channels, cancellation, clean shutdown | Works |
| **Library** | Text, numbers, logarithms and angles, arrays, maps, sets, JSON, time, dates, files, random, logging, tests | Works |
| | Wrappers of Go packages, whose interfaces are typed data, without SQL, paths or addresses as text: HTTP and web addresses, regular expressions, SQLite, documents (HTML, XML, Markdown, YAML, Zip), command lines, RPC and Protocol Buffers, cryptography, certificates, SSH, WireGuard, network and firewall, the system bus of Linux, sockets, other programs | Works |
| **Tools** | Checking, building, running, testing, benchmarks and documentation, all through Nix; `kelp fmt` and `kelp highlight` | Works |
| | Property tests with shrinking and replay; a Nix check for each pure test | Works |
| | A project as one Nix call: per-module builds, checks, shell; packages are flake inputs | Works |
| **Optimizer** | One kind of build, module by module and as fast as if the whole program were compiled at once; random programs behave the same with it and without | Works |
| **Skills** | The language's documentation, for agents | Works |
| **In use** | [`examples/todo`](examples/todo), a small tool; [`island`](https://github.com/purplenoodlesoop/island), a mesh network whose servers and command line are in Kelp: it runs a real network; [`loop`](https://github.com/purplenoodlesoop/loop), which gives tickets on a board to coding agents | Works |

The [roadmap](https://github.com/purplenoodlesoop/kelp/milestones) says what is
being worked on now, what comes next and what later. What is labelled
[`proposal`](https://github.com/purplenoodlesoop/kelp/issues?q=is%3Aissue+is%3Aopen+label%3Aproposal) there is still under discussion.
Every change is checked on Linux (x86-64 and ARM) and macOS.
[`doc/status.md`](doc/status.md) has the details.

## Try it

Nix is the only supported way to get and to use Kelp. A project is a flake:

```
nix flake init -t github:purplenoodlesoop/kelp
git init && git add .               # Nix sees the files that git knows
nix run . -- Ann                    # the program, with an argument
nix build -L .#check                # every error of the project
nix build -L .#test.GreetingTests   # the tests of a module
nix fmt                             # the one layout
nix run .#deps                      # after importing a new Go package or wrapper library
nix build                           # the program, as ./result
nix flake check                     # types, every test, formatting
```

In this repository:

```
nix run ./examples/hello --override-input kelp .
nix run ./examples/todo --override-input kelp . -- add "buy milk" --due 2026-12-24
nix develop                 # Go and the tools; go run ./cmd/kelp is the compiler as it stands
nix flake check             # everything CI checks
```

## Where things are

| | |
|---|---|
| [`SPEC.md`](SPEC.md) | The language and the compiler, every design decision, the stages (section 12) and the approved limitations (section 14). The source of truth. |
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

Everything planned or under discussion is an [issue](https://github.com/purplenoodlesoop/kelp/issues), and nothing is kept in
another list. Changes to the language start as an issue that makes the case for
them; the owner decides. Two rules for the implementation:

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
