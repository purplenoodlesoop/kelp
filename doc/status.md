# Status

Last updated 2026-12-22. Work has been paused since 2026-12-20; only the
specification has changed since.

## Branches

- `main` builds and passes `nix flake check` (checked on aarch64-darwin only;
  Linux has not been run). It holds stage 0 and the full specification.
- `wip` holds unfinished work, described below. It builds; one emitter test
  fails (`TestForeignPanicsPassThrough`, whose expected output was being
  updated for a new failure format).

## The plan

`SPEC.md` section 12 has the stages, what each contains and when each is
done. In short:

| # | Stage | State |
|---|---|---|
| 0 | Working compiler on small programs | Done |
| 1 | 64-bit `Int`, distinct records, trailing commas, the syntax revision (result type first, `()`, requirements in brackets, one form for products, `_` for private); then typed, unboxed code and the boxed emitter deleted | Typed emitter in progress on `wip`; the changes before it not started |
| 2 | Language completeness: numeric types, `Char`, derivation, guards, new patterns, laziness, literals | Not started |
| 3 | Standard library | Not started; module APIs must be drafted and approved first |
| 4 | Complete Go interop | Purity analysis done on `main`; extensions begun on `wip`; the rest not started |
| 5 | Concurrency | Not started |
| 6 | Release builds and the optimizer | Not started; prototype measurements in `doc/typed-representation.md` |
| 7 | Pure-test cache, property testing, `lib/`, per-module Nix derivations | Not started |
| 8 | Skills | Not started |

## What is on `wip`

- **Typed emitter (stage 1), partly done.** It is being built beside the
  boxed emitter, following `doc/typed-representation.md` (its stages S2 to
  S4). Core already carries what it needs: type arguments at instantiation
  sites and tables of foreign types, effects and classes.
- **Checker changes from the audit, done and tested.** Several effects of one
  name resolved by type arguments, negative literals, no warnings, `abort`
  rejected inside a lambda, constant cycles rejected, float patterns
  rejected, `Prelude.name`. Recorded in `doc/decisions-check.md`.
- **Importer extensions (stage 4), only begun.** The brief was: `kelp.facts`
  replacing `kelp.pure`, purity for error results and copied slices,
  whole-program read-only variables, following function values, cache
  eviction.

## Owed, in order

1. The three decided changes that alter what is already built, before any
   more work on the typed emitter, because all three change what it
   generates: `Int` becomes 64-bit with `Int32` explicit; declared records
   become distinct types, with `User(...record)` to convert and functions on
   anonymous record types usable where functions on declared types are
   expected; trailing commas are accepted and removed by `kelp fmt`. The
   half-built typed emitter on `wip` assumes a 32-bit `Int`.
2. Finish the typed emitter and delete the boxed one. Besides the design
   document, it must implement three things the checker now assumes:
   - an effect operation finds the innermost handler frame whose effect name
     and type arguments both match (a lookup by name and position is unsound);
   - `Num<Int>.fromInt` reports an out-of-range value at the literal's
     location;
   - `floatCmp` is a total order with NaN last.
3. Small checker follow-ups: a clearer message when `fail(42)` meets only
   `Fail<String>`; remove the unused warning helpers in `internal/diag`.
4. Draft the API of every standard-library module as a file of Kelp
   signatures with documentation comments under `doc/std-api/`, with a
   numbered list of questions, for the owner to approve before stage 3.
5. Continuous integration: a workflow running `nix flake check` on Linux and
   macOS for every pull request. Planned, not set up. Linux has never been
   run, so expect the first run to find something.
6. Stage 2 onward, as in the plan. Stage 3 ends with one small real tool
   written in Kelp in `examples/`.

## Decided, not implemented

Seven decisions taken on 2026-12-20 after outside feedback are in `SPEC.md`
but not in the code. Three change things that are already built:

- **`Int` is 64-bit and `Int32` is the explicit 32-bit type** (it was the
  other way round). Touches the checker's defaulting and range checks, the
  runtime natives, the standard library, the Go type mapping in the importer
  and every test that prints a type.
- **Declared records are distinct types; inline record types stay
  structural.** Touches the checker (aliases with `Record: true` become
  nominal, conversion to inline record types, instances on declared records,
  declaration-order field output) and the emitter's record representation.
- **Trailing commas are accepted and removed by `kelp fmt`.** Today they are
  a parse error.

The other four are additions for later stages: crashes fail the task instead
of the process, with `Task.attempt` (stage 5); `retry()` in transactions
(stage 5); cleanup runs with cancellation off (stage 5); the syntax freezes
after the first real rewrite, not at stage 8.

A second round of feedback on the same day added, also unimplemented: two
crashes that cannot be contained are listed as limitations and decoders get
a depth limit; `Task.timeout` works inside cleanup; `retry()` in a
transaction that read nothing is a crash.

A third round added, also unimplemented: shared `State` is protected by one lock
per `runState`, taken by the arms that use that state; `abort` from a task cancels its scope first; a same-fields record
update keeps the declared type; `Fail` is allowed inside `atomically` and
discards the writes; declared records may be recursive through a container
or variant (today the checker rejects any self-reference).

A fourth round added, also unimplemented: `main` and tests may require
`Async`, which only the runtime handles (today `main` must be exactly
`{ Go }` and tests may add only `Go`); a Kelp array is passed to a Go slice
parameter only when the function is proved not to write to it, otherwise a
compile error; creating a Go struct that must not be copied gives a pointer,
and `Go.update` on a pointer changes it in place.

A fifth round added, also unimplemented: a function passed to Go may require
`Async`, inherits the handlers in scope like a task, and runs each call in
its own scope (`Task.withContext` ties one to a Go context); a crash inside
it becomes an `error` where the Go type allows, otherwise a Go panic;
`kelp.facts` gains a read-only-parameter fact. Such a function may
require any effect except `State` directly, opens a scope only when it
requires `Async`, and crashes if it reaches a handler that has finished.

A sixth round, on 2026-12-21, changed the surface syntax, also unimplemented:
the result type comes first and is omitted when a function returns nothing
(`User { UsersRepository, Fail<String> } rename(String id, String name)`,
`{ Go, Async } main()`), with no trailing `-> Type`; `()` replaces `Unit`;
named fields go in parentheses (`type User(String id, String name)`, built as
`User(id = "1", name = "Ann")`, `Http.Server(Addr = ":8080")` for Go
structs); a top-level name that begins with `_` is private and every other
name is visible, so `export` remains only in `export import`; the sample
effect is `UsersRepository`. The compiler, `std/`, `examples/`, `tests/`,
all still use the previous syntax (the README image and `doc/example.kelp` were updated to the new syntax on 2026-12-21 and do not compile today).
This work belongs at the front of stage 1, with the other decided changes.
The owner's rulings on the open points of that revision, the same day, are
part of it. Among them, a brace literal always makes an inline record and a
declared record is built only with `User(id = "1", name = "Ann")`, which
changes the earlier plan for distinct records: no literal converts on its
own.

A seventh round, on 2026-12-22, replaced the several ways of writing data with
one, also unimplemented (`SPEC.md` section 4, "Products", and section 6,
"Building, updating and matching"). Where it differs from the rounds above, it
wins:

- a product is a list of fields in parentheses, with or without a type name:
  tuples, anonymous records `(id = "1")`, `User(id = "1")`, `Email("a")`;
  braces no longer hold data;
- `type User(...)` declares one variant of the same name, so records and
  newtypes are ordinary one-variant types; `opaque type Email(String)`;
- named fields always go by name, unnamed ones by position, and a bare `name`
  means `name = name` both when building and when matching;
- `...` is the rest: `User(...user, name)` updates, `User(...plain)` converts,
  `Circle(...)` skips fields in a pattern, and leaving fields out without it
  is an error;
- a product has the type it is written with, so an update names its type.

The three questions it raised were ruled on the same day: a type whose
one variant has a single unnamed field encodes to JSON as that field alone; a Go struct held by value is
updated with `P.T(...value, Field = x)` and `Go.update` is for pointers only;
a constructor with named fields is not a function value.

An eighth round, the same day, moved requirements from braces before the name
to brackets before the parameters, also unimplemented and also winning over
the rounds above: `User rename[UsersRepository, Fail<String>](String id,
String name)`, `main[Go, Async]()`, `class Ord<a>[Eq<a>]`, `instance
Show<Option<a>>[Show<a>]`, function types `[Go, r] (a) -> b`, a pure function
parameter `[] (a) -> b`, and aliases `type App = [UsersRepository, Go]`.

A ninth round, the same day, took braces out of type declarations, also
unimplemented: `type Plan = Free | Paid(Int seats)`, on several lines with a
leading `|` on each; `type User(...)` stays as it is and is the only form for
one variant.

A tenth round, the same day, also unimplemented: a declared type or variant
may leave its field unnamed only when it has exactly one; with two or more,
all are named. In JSON an unnamed field is its value alone, `{"Some": 1}`, and
only tuples become arrays.

An eleventh round, the same day, also unimplemented, and winning over every
round above where they differ:

- operations are always called through their effect, `UsersRepository.find(id)`,
  in calls and in handler arms; the failure operation is `Fail.raise`, and
  `fail(x)` is a prelude function;
- class methods are always called through their class, `Functor.map`, with no
  second copy such as `Array.map`; functions always through their module,
  `Map.insert`, so an import list names only types, classes and effects;
- function types are a declaration with `fn` for the name, `b fn[r](a)`; `fn`
  is the thirteenth keyword and `->` is left to lambdas and match arms;
- no brackets always means pure, also for a function parameter, so a function
  that runs its argument's effects names a row variable;
- open record types and automatic conversions are gone; `...` converts;
  external names are stated only in declared types;
- concurrency is tasks, `State` and channels. `State` has atomic `get`,
  `update` and `modify`, crosses tasks and may be used by functions passed to
  Go. The state locks of the third round, `Atom`, transactions, `retry()` and
  `finally` are gone; `using` is the one form of cleanup;
- partial application with `_` is gone; write a lambda.

`doc/typed-representation.md` still covers open records (D6); that part no
longer applies. The checker's row polymorphism for records can be removed.

## The spec was consolidated

`SPEC.md` was rewritten on 2026-12-20 so that each subject has one account:
the appended "Further rules" and "Approved designs" are merged into the
sections they changed, and concurrency, the standard library and tooling have
sections of their own (15 to 17). No decision changed.
`doc/spec-consolidation.md` records every passage removed as superseded and
lists ten points the consolidation could not resolve, for the owner to rule
on.

## Working conventions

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
