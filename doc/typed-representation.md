# Typed representation (milestone 2 design)

This document designs the typed, unboxed Go representation that replaces
the uniform boxed one of milestone 1 (SPEC.md section 10, "Build modes" and
"Performance requirements"; section 12). The design is backed by a
measurement prototype in `bench/`: for seven programs, Go code written by
hand according to the rules below (development and release forms) next to
idiomatic Go, measured with `testing.B`. The numbers are in
`doc/measurements.md`, section "Typed representation prototype".

Status: proposal. Nothing here is implemented in `internal/emit`, `rt` or
`internal/core` yet. The core additions in section 11 are a proposal to the
contract owner.

Rules are named so that the prototype's comments can cite them: `T` for type
mapping, `L` for variant layouts, `D` for development builds, `R` for
release-build optimizations, `G` for Go interop, `B` for behavioural
identity.

## 1. What the measurements say

Medians of five serial runs on an arm64 laptop with 10 cores, Go 1.27.
Ratios are against idiomatic Go. Absolute numbers are in
`doc/measurements.md`.

| Program | Boxed (m1) | Typed dev | Typed release | Notes |
|---|---|---|---|---|
| List build and fold, 1e6 | 2.9x | 0.96x | 0.93x | against a Go linked list; 19x and 18x against a Go slice, see section 13 |
| Option/Result pipeline | | 6.6x | 1.02x | dev: `try` allocates and aborts by panic |
| Records: map/filter/fold | | 7.5x (11.8x open row) | 1.00x fused | dev builds two intermediate arrays |
| Records: repeated update | | 2.9x | 2.7x copying, 0.98x in place | in-place update is the whole difference |
| Binary tree, 1e5 insert + 1e5 lookup | | 1.16x | 1.01x | allocation-bound |
| `sum` over `Num`, Int / Float | | 6.3x / 2.3x | 0.99x / 1.01x | dictionary and closure calls |
| `map` over `Functor`, Array | | 29x | 1.01x | higher kind: boxed in dev |
| Effect op, 1e7, depth 1 / 5 / 20 | 64x / 82x / 155x | 6.5x at every depth | 1.00x | typed handlers make depth irrelevant |
| Abort: `try` + `fail`, 1e5 | | 91x | 0.71x | dev aborts by panic, release by branch |
| Service: decode, look up, respond | | 2.15x | 1.11x | release pays one `string(body)` copy |

The release forms meet the spec's target (within 1.5x of Go) on every
benchmark except the list against a Go slice, which is a different data
structure (section 13). Development forms run between 1.0x and 29x of Go
(91x for aborts). The spec
sets no target for them, but they show where development builds hurt:
higher kinds, aborts, closures passed to natives, and dictionaries.

## 2. Type forms

| Kelp | Development | Release |
|---|---|---|
| `Int`, `Int64`, `Float`, `String`, `Bool` | `int32`, `int64`, `float64`, `string`, `bool` | same |
| `Unit` | `struct{}` as a value; a function returning `Unit` has no Go result (T1) | same |
| `Array<a>` | `[]A`, never mutated except by R8 (T2) | same |
| tuple `(a, b)` | `kelprt.T2[A, B]` struct by value; T3, T4 ... likewise (T5) | same |
| closed record `{ T1 l1, ... }` | the shared shape struct `rec.R_<labels>[T1, ...]` by value (T4) | same |
| open record `{ T l \| r }` in a signature | a type parameter `R` plus one `kelprt.Field[R, T]` evidence value per label used (D6) | specialized to the concrete record (R1) |
| variant type | by layout, section 3 (T6) | by layout, with exact sizes |
| function `(A) -> B` | `func(A) B` when pure; hidden handler parameters per section 6 (T3) | same, fewer hidden parameters after R1/R4 |
| type variable of kind `*` | Go type parameter (D1) | the concrete type (R1) |
| type variable of higher kind | `any` at the boundary, elements boxed (D8) | the concrete type (R1) |
| `Go.Ptr<T>`, Go named types | the Go type itself (`*pkg.T`) (G1) | same |
| `Go.Error`, `Go.Any` | `error`, `any` | same |
| `Go.Slice<T>`, `Go.Map<K, V>`, `Go.Bytes`, `Go.Int` | `[]T`, `map[K]V`, `[]byte`, `int` | same |
| class constraint | a typed dictionary pointer `*D_C[A]` (D2) | gone (R1) |

Records (T4). A record type is structural: `{ String name, Int age }`
written in two modules is one type. So each label set has one Go struct,
generic over its field types, declared once in a shared generated package
(`gen/rec`, one file per label set). Field names are `F_<label>`.
`rec.R_age_name[int32, string]` is then the same Go type in every module. A
module adds the shape files it needs; files with the same name have the
same content, so the driver can write them idempotently. Generic structs cost
nothing at run time: field access on an instantiated generic struct
compiles to a plain offset, and the prototype's record benchmarks run at the
speed of a named struct.

Tuples (T5) are the same idea with positional fields, in the runtime package.

Unit (T1). Functions returning Unit have no Go result, and a Unit
parameter is dropped. Inside data, Unit is `struct{}`, which takes no space.

## 3. Variant layouts

The emitter chooses one of four layouts per variant type. In a release build
it chooses per instantiation; in a development build per declaration, where
a field of a type-parameter type counts as 16 bytes.

| Layout | When | Go form |
|---|---|---|
| L1 small integer | every variant has no fields | `type Color uint8` (uint16 above 256 variants); variants are constants |
| L2 nil-able pointer | `Option<T>` where T's Go form is a pointer, func, map, chan or interface that Kelp never makes nil; release builds only (D7) | `None` is `nil`, `Some(x)` is `x` |
| L3 tagged struct by value | not recursive, and the struct is at most 64 bytes | `struct { Tag uint8; <Variant>_<i> T; ... }` holding every variant's fields; no tag when there is one variant |
| L4 pointer to tagged struct | recursive (directly or through other variants), or larger than 64 bytes | `*struct{ ... }` as L3; one variant without fields is `nil`; several are shared static values; no tag when one variant has fields and at most one has none |

L2 and the exact sizes of release builds were not built: no benchmark loses time
or memory there, so both kinds of build use the layouts of development builds
(SPEC.md section 10).

Evidence (`bench/layout`; ns per construct-and-consume across a call
boundary unless noted):

- L1 against an interface of zero-size structs: 2.1 against 2.5 ns, and 1
  byte against 16 bytes per element in arrays. A pointer to a static tagged
  struct costs 2.4 ns. Integers win on speed and density.
- L3 against the milestone-1 interface layout (`Shape`, 32 bytes): 3.4
  against 7.1 ns, and over a 1024-element array 5.4 against 9.0 µs with
  683 allocations against none. A pointer to a tagged struct is the worst of
  the three (8.0 ns).
- Size sweep, by value against behind a pointer:
  - Constructing and consuming favours by-value at every size measured,
    16 to 512 bytes, about 2x. The pointer pays for allocation and
    zeroing.
  - Filling and scanning an array favours by-value by 2x at every size.
  - Relaying one value unchanged through eight calls is where the pointer
    wins: by value is faster up to 32 bytes, even at 64 bytes (21.9 against
    20.1 ns), and loses beyond (128 bytes: 37 against 34; 512 bytes: 132
    against 88).
- Recursive type with one variant without fields: `nil` traverses 14%
  faster than a static sentinel with a tag check (1.05 against 1.22 ms for 1e6
  cells), and builds at the same cost.
- `Option<pointer>`: nil-able pointer, tagged struct and interface cost the
  same across a call (2.1 ns); a 16-byte struct is returned in registers.
  L2 buys density (8 against 16 bytes in arrays and fields), not call
  speed.

So "small" is: **the L3 struct's size, as `unsafe.Sizeof` would compute it,
is at most 64 bytes.** At that size, building and scanning still win
clearly and relaying is even. Above it, values copied through many calls
start to lose. The sweep passes payloads as arrays, which Go never puts in
registers, so it is pessimistic for real variant structs (whose individual
fields can go in registers). 64 bytes is a conservative threshold.

The emitter computes sizes from the Go types: int32 4, int64 and float64
8, string 16, slice 24, interface 16, pointer, map and func 8, nested L3
variants and records by their own size, with Go's alignment rules.

## 4. Polymorphism in development builds

A development build compiles one module at a time against interfaces, so
a polymorphic function must have one compiled form that every caller can
use.

- D1. A type variable of kind `*` becomes a Go type parameter, constrained
  by `any`. That covers rank-1 polymorphism over values, arrays, records,
  tuples, functions and variants of the variable. Go generics express all of
  that: the prototype's generic natives (`kelprt.ArrayFold[A, B]`) compile
  to code as fast as hand-written loops apart from the closure call.
- D2. A class constraint becomes a parameter of type `*D_C[A]`, a struct of
  typed method fields. Superclasses are fields too; default methods are
  generic functions taking the dictionary. Every instance method is also a
  top-level Go function (`Num_Int_add`), so **a method of a statically known
  instance is a direct call** of that function. Go inlines it across
  packages (`-gcflags=-m` shows `inlining call to std.Num_Int_add` at every
  use). This one rule turns every monomorphic operator into plain Go
  arithmetic, which is why the list and tree benchmarks are close to Go in
  development builds.

  The alternative of the dictionary as a Go type parameter with zero-size
  instance types (`sumAll[A any, D Num[A]]`) measured the same (20.6 against
  20.4 µs). Go stencils by GC shape, so the method calls stay indirect
  either way. Dictionary pointers are simpler and work across modules
  without instantiating callee code, so they are the choice.
- D6. An open record row becomes a type parameter `R` for the record, and
  the function receives a `kelprt.Field[R, T]` (a getter and a setter) for
  every label it reads or updates. Labels are sorted to fix parameter order.
  The caller passes static evidence values for its concrete record type.
  That is not boxing: no allocation, and field access costs one indirect
  call (records pipeline: 75 against 48 µs with closed access). Record
  update never extends a record (decisions.md), so a getter and a setter are
  all an open row ever needs. This refines the spec's "boxed where generics
  cannot", because generics plus evidence can.
- D8. A type variable of higher kind cannot be a Go type parameter: Go has no
  type-constructor parameters, and a dictionary of `map` for every `a, b` is
  a generic function value, which Go does not have. Inside a function
  polymorphic over `f`, `f<t>` is `any`, and so is every type that occurs
  only under `f` (the element types the methods see). The caller converts its
  typed value at the boundary: O(1) for an L3 variant, O(n) for an array.
  This is the most expensive rule of development builds (29x on `map` over
  an array); release builds remove it entirely. The cheaper alternative, a
  summary of each function's instantiations of `f` in its module
  interface, would break the rule that interfaces come from the parse tree
  alone. It is not worth that for development builds.
- D7. In a development build the Prelude's `Option` keeps L3 even when its
  argument is pointer-like. Generic code (`Option<a>`) and monomorphic code
  (`Option<Go.Ptr<T>>`) must agree on one Go type, and a conversion inside
  containers would be O(n).
- D3. Array natives are generic Go functions taking the lambda. Go inlines
  the native into the caller but never inlines the lambda into the inlined
  loop: the closure call remains (`-gcflags=-m`: `inlining call to
  kelprt.ArrayFold`, while the lambda body stays a separate function). This
  costs about 1 ns per element (sum: 9.6 µs with a loop, 20.4 µs through
  `arrayFold`). Expanding natives with lambda literals into loops is a local
  rewrite that development builds could adopt cheaply (stage S3b below).

## 5. Polymorphism in release builds

A release build sees the whole program (`emit.Program`, section 11).

- R1. Specialization: one copy of each function per tuple of concrete type
  arguments, dictionary arguments (dictionaries disappear), statically known
  handler arguments, and statically known function arguments with no free
  variables. Specialization runs to a fixpoint over the call graph from
  `main` and the tests. Polymorphic recursion (rare, and impossible to
  specialize finitely) is detected by a growth bound and falls back to the
  development form for that function. That is why release builds keep the
  development representation available.
- Higher kinds and open rows vanish under R1: every `f<t>` and every record
  type is concrete.

## 6. Effects and calling conventions

A function takes hidden parameters only for effects it can perform:

| Requirements | Go parameters before the declared ones |
|---|---|
| none (pure), or only `Go` | none |
| a closed row `{ E1, ..., En }` | one typed handler pointer `*H_Ei` per label other than `Go`, in row order |
| a row with a variable `{ E1, ..., r }` | the typed handlers for the named labels, then one `*kelprt.Ctx` for the tail |

- D4. A handler is a struct of clause fields typed from the effect's
  operations (`type H_Tick struct { Tick func() int32 }`), declared in the
  effect's module. A perform is a call of the field: `hTick.Tick()`. An
  operation whose result type is one of its own type variables (`fail(e) ->
  a`) can never return normally, so its clause has no result and the call
  is followed by `kelprt.Unreachable()`.
- The row tail `Ctx` holds the innermost handler per label, not the chain of
  frames. A function that calls a row-polymorphic function builds it from
  its own typed handlers, once per call. A lambda receiving a `Ctx` looks up
  its effects there, which walks the labels of the row, never the
  handler depth. Measured: an effect operation costs 2.1 ns at depth 1, 5
  and 20 with typed handlers, and the same through a `Ctx`. The boxed
  runtime cost 20, 26 and 50 ns; release builds cost 0.32 ns, as Go does.
- D9. A handling `match` whose clauses never `abort` creates the handler
  struct and calls the body directly: no frame, no `defer`, no `recover`.
  Go keeps such handler structs on the stack (no `escapes to heap` for
  `&H_Tick{...}` in the prototype). A match with an aborting clause also
  creates a `kelprt.Frame` and runs the body under `kelprt.Handle`, which
  recovers only that frame's abort.
- Abort by panic is the main development-build cost of `Fail`: 7.1 ms per
  1e5 `try` calls with one in eight failing, 71 ns per call (91x of Go's
  error returns),
  and 4 allocations per `try` (the frame, the handler and the closures
  escape). The release build removes it (R4 below). An alternative for
  development builds, propagating aborts as a returned flag through every
  function whose row contains an aborting handler, trades a branch per call
  for cheap aborts. It is not proposed for milestone 2; revisit it if
  development-build `Fail` costs matter in practice.
- R4. When specialization makes a handler statically known at a perform (the
  handler argument is a known struct of known closures), the perform is a
  direct call of the clause, then inlined like any call. An `abort` in a
  clause inlined into the function that entered the handler is a jump to the
  handler's exit: `try(() -> Strconv.Atoi(s))` becomes the `if err != nil`
  branch a Go programmer writes. Measured: release `try` is faster than Go's
  error returns (56 against 79 µs), because the Result is never built.
- Function values carry their hidden parameters in their Go type
  (`func(*H_Tick, int32) int32`). A function value of a different shape
  (a pure function stored in a record, passed where an effect-polymorphic
  parameter is expected) is adapted by a closure at the point of use. That
  costs one allocation if it captures, and R1 removes it when the callee is
  specialized.

## 7. Go calls and callbacks

Typed code removes most of the conversion table of milestone 1:

- G1. `ConvNone` and `ConvAssert` become nothing: the Kelp value already has
  the Go type. `ConvIntToGo` and `ConvIntFromGo` remain as `int(x)` and
  `int64(r)`.
- `ConvWrapKelpFunc` is the identity when the callback's Kelp type maps
  one-to-one to the Go func type (strings, bools, floats, int32, Go types)
  and requires only `Go`, which has no handler: a Kelp `{ Go } (String) ->
  Bool` is a Go `func(string) bool`. A wrapper is still needed for `int`
  conversions and tuple results. `ConvWrapGoFunc` is the same in reverse.
- G2. An `error` result calls the `Fail` clause of the typed handler in
  scope: `hFail.Fail(err)` (development), the inlined handler body
  (release).
- G3. Nil checks stay, on the typed result. In release builds they
  disappear when the value flows from a container that was checked when it
  entered Kelp (the pipeline benchmark).
- Go generic functions remain out of reach in v0, but typed code makes them
  feasible later, since the emitter knows the Go type arguments.

## 8. The release optimizer

The optimizer works on core, between checking and emission, over the whole
program. Purity and tracked effects give it a licence Go's own optimizer
lacks: it may inline, reorder and duplicate pure expressions, and fuse array
pipelines. Order, iterated where stated:

1. R1 Specialization (section 5), with handler and function arguments as
   specialization keys.
2. R2 Inline known instance methods and the Prelude's primitive natives
   (`intAdd` becomes `+`).
3. R3 Inlining of small functions and of functions called once, with a
   size budget per caller, bottom-up over the call graph.
4. R5 Simplification:
   - beta reduction;
   - case of known variant;
   - case of case;
   - let floating;
   - dead pure bindings, which may be removed only when they are total
     (B1).
5. R4 Handler resolution: perform of a known handler becomes a direct call;
   an abort to the enclosing handler becomes a branch.
6. Repeat 3 to 5 until nothing changes or the budget is spent.
7. R7 Fusion of pure array pipelines:
   - producers: array literals, `arrayMap`, `arrayFilter`, `stringSplit`, a
     `flatMap` whose function returns literals of at most one element, and
     integer ranges;
   - consumers: `arrayFold`, `stringJoin`, `arrayLength`, and materialization
     into an array.
   A chain from producer to consumer becomes one loop with no intermediate
   arrays (records pipeline: 6.4 µs fused against 48 µs naive, Go 6.4).
8. R8 In-place update of arrays proved unique (section 9).
9. R6 Loops: self tail calls, folds and maps over arrays as Go `for` loops.
10. Emission. Go then does register allocation, bounds-check elimination
    and its own small-function inlining.

The prototype's release forms apply exactly these rules (each `rel`
package's comment lists them). Nothing in them is tuned beyond the rules.

## 9. Uniqueness for in-place update

In-place update matters for arrays. Records and L3 variants are values,
already copied by assignment. A pure "update" of an array that is not shared
can reuse its storage (records: 96 µs in place against 268 µs copying, Go
98 µs).

What must be proved at an update site: no other live reference to the
array can observe it afterwards. A conservative first version, intraprocedural
with call-site summaries:

- A value is fresh if it comes from an allocation in this function (an
  array literal, `arrayMap` and friends, a native documented as returning a
  fresh array) or from a call whose summary says its result is fresh.
- A local is unique at a program point if it is bound to a fresh value or
  to a unique parameter, and it is used at most once on every path from
  that point. The one use must be the update site, or a pass to a parameter
  the callee consumes.
- Uniqueness is lost when the value is:
  - captured by a lambda;
  - stored in a record, tuple, variant or array;
  - bound again by a pattern;
  - passed to Go, a native not marked as consuming, or a handler clause;
  - returned while also used.
- A parameter is unique if every call site in the program passes a unique
  argument (whole program, so this can be checked). Summaries ("consumes
  parameter i", "returns fresh") are computed bottom-up to a fixpoint;
  recursion starts optimistic and is checked.
- A self tail call that passes the updated array keeps it unique, so
  `simulate(step(items), k - 1)` updates in place on every iteration.

Development builds never update in place. Mutation of provably unshared
values is unobservable, so the two modes agree (B3).

## 10. Behavioural identity of development and release builds

- B1. The optimizer never removes, duplicates or reorders an expression
  that performs an effect, and it removes a pure expression only if it is
  total. Partial natives are not total: integer division and remainder by
  zero, `arrayGet` out of range, string slicing, `Unreachable`. Dropping an
  unused `arrayGet(xs, 100)` would otherwise turn a crash into success.
- B2. Every Float multiplication is emitted as `float64(x * y)`. Go may fuse
  `x * y + z` into an FMA instruction whenever they meet in one expression,
  which inlining makes depend on the build mode. An explicit conversion
  forbids fusion (Go specification, "Floating-point operators"), so both
  modes round identically.
- B3. In-place update only of values proved unique (section 9).
- B4. Native maps and sets iterate in a deterministic order in both modes.
  Go's map iteration is random.
- B5. Differential testing: every end-to-end test runs in both modes and
  must produce identical output, test results included.

## 11. Proposed additions to `internal/core`

All of these are additive, and all are produced by the checker. The
optimizer annotations are produced by the optimizer and default to "not
known".

1. Type arguments at instantiation sites, in the order of the referenced
   scheme's `Vars`:
   - `Global.TypeArgs []types.Type`;
   - `Construct.TypeArgs` and `PCtor.TypeArgs` (the data type's
     parameters);
   - `Perform.TypeArgs` (the effect's parameters, then the operation's own
     variables);
   - `Method.TypeArgs` (the method's own variables);
   - `DictInst.TypeArgs` (the instance's variables).

   Development builds need them for Go type arguments, release builds to
   specialize.
2. A guarantee that every `Info.Type`, `Var.Type` and `TypeArgs` entry is
   fully zonked with no unsolved metas. The checker defaults leftover metas
   (to `Unit`, or to `Int` for literals).
3. Data descriptors for every variant type the module mentions:
   `Construct.Data` and `PCtor.Data` become, additively, pointers to
   `*types.DataInfo` (fields `DataInfo`), or a module table
   `Module.ForeignData []*types.DataInfo`. The emitter computes the layout
   from them, and layout must be identical in every module, so the layout
   function is a pure function of the descriptor and the type arguments
   (in `internal/emit`, for both modes).
4. The same for effects and classes from other modules:
   `Module.ForeignEffects []*types.EffectInfo` and `Module.ForeignClasses
   []*types.ClassInfo`. The emitter types handler structs and dictionary
   fields from them.
5. Optional optimizer facts, written only by the release optimizer:
   - `Call.Unique []bool` per argument and `Update.InPlace bool` (R8);
   - `Def.Inline bool`;
   - `Def.Total bool` (B1).
6. A new boundary in `emit`, `Program(mods []*core.Module, opt Options)
   ([]File, error)`, for release builds over the whole program, next to the
   per-module `Module`. It needs no further core change, since the release
   build has every module's core.

Nothing else is needed. Arity and dictionary counts are already copied
into `Global`, and the instantiated effect row of a call is in
`Info.Type` of the callee expression.

## 12. Implementation plan

Each stage keeps every test passing; the boxed emitter stays the default
until stage S4 replaces it.

- S1. Core additions 1 to 4, produced by the checker and ignored by the
  emitter. A core test checks that `TypeArgs` are present and zonked.
- S2. Typed emitter, monomorphic subset, behind `emit.Options.Typed` and a
  hidden driver flag. Primitives, arrays, tuples, records (the shared `rec`
  package), variants in L1, L3 and L4, pure functions. The whole program is
  emitted in one mode, so mixed modules never meet. End-to-end tests whose
  programs are in the subset run in both modes and must agree.
- S3. Development-build polymorphism: D1, D2 (direct calls of known
  instance methods), D6, D7, D8; typed generic natives in a new `rt`
  (kept alongside the boxed one). S3b, optional: expand natives with
  lambda-literal arguments into loops (D3).
- S4. Typed effects: D4 and D9, `kelprt.Ctx` for row tails, typed `Fail`,
  `State` and `Test` handlers. Go calls under typed code (G1 to G3). The
  whole end-to-end suite passes in typed mode; typed becomes the default
  and the boxed emitter and runtime are deleted.
- S5. `emit.Program` and the optimizer package (`internal/opt`) with R1,
  R2, R3 and R5. `kelp build --release` runs it. B5 differential testing
  over all end-to-end tests. Release enables L2.
- S6. R4 handler resolution, R6 loops, R7 fusion.
- S7. R8 uniqueness and in-place update.
- S8. The benchmark suite moves into `nix flake check`, with the Go and
  Haskell counterparts and thresholds. A miss fails with a pointer to the
  explanation in `doc/measurements.md`.

## 13. Where the targets look unreachable

- The list benchmark against a Go slice: 18x (release) and 19x (dev)
  slower. The Kelp program builds a linked list, and the Go reference uses a
  slice. Against the same algorithm in Go (a linked list) release is at
  1.0x. Reaching the slice would need deforestation of user-written
  recursive producers and consumers (`sum(build(n, Nil), 0)` into one
  loop), which is beyond a first optimizer. If the benchmark is meant to be
  "idiomatic Go for the task", Kelp's idiomatic version should use
  `Array<Int>` and an integer range, which R7 fuses into a loop. I recommend
  rewriting the Kelp benchmark that way and keeping the list version as an
  allocation benchmark against the Go linked list.
- Allocation-heavy persistent structures against GHC (list, tree):
  GHC's generational collector makes short-lived allocation cheaper than
  Go's non-generational one, so `-O2` Haskell likely beats Kelp there.
  The spec only requires parity with Haskell on service-shaped benchmarks,
  so this is not a failure, but expect it.
- Mutation-heavy maps: a service that builds a large map by repeated
  insertion is O(log n) allocation per insert with a persistent map against
  amortized O(1) in a Go map. Uniqueness (R8) extended to a native
  mutable map type (`Std.Map` over a Go map when unique) can close it;
  without that the 1.5x target is out of reach for such a benchmark.
- Byte-level parsing: Kelp has `String` but no byte-slice processing
  natives, so `Go.bytesToString` copies the input. The service benchmark's
  release form is at 1.11x, and that copy accounts for its extra 24 KB per
  request (52 against 27 KB). A small set of `Go.Bytes` natives (index, slice,
  parse) would reach parity.
- Development builds miss 1.5x widely by design: higher kinds (29x), aborts
  (91x), dictionaries and closures through natives (6x). Only release
  builds are targeted.

## 14. Go's optimizer: where it helps and where it does not

From `go build -gcflags=-m` over the prototype:

- Helps:
  - cross-package inlining of small functions, including generic ones:
    every instance method function and every generic array native is
    inlined at its call sites;
  - stack allocation of handler structs that are passed down but not
    stored (D9);
  - devirtualization of an interface when the concrete type is visible.
    The idiomatic Go effect loop runs at release speed for that reason.
- Defeats:
  - a closure passed to an inlined generic function is still called
    indirectly (D3);
  - a dictionary's method field is never devirtualized, even when the
    dictionary is a package-level variable;
  - generic functions over pointer types share one GC-shape instantiation
    (`go.shape.*uint8`) and use runtime dictionaries;
  - every closure that escapes into a handler or a frame is heap-allocated
    (`try`: `&kelprt.Frame{} escapes to heap`, `func literal escapes to
    heap`);
  - fusion is out of reach for Go: each native call materializes its
    result.

  Kelp's own release optimizer exists to do exactly these four things
  before Go sees the code.

## 15. Haskell counterparts needed

The spec requires a Haskell (GHC `-O2`) version of every benchmark. The
comparison is binding for the service-shaped ones, so those come first:

- binding: `service`, `pipeline` (parsing with failures), `tree` (map-like
  lookups);
- informative: `list`, `records`, `poly`, `effects` (as a reader or state
  monad loop, and with exceptions for the abort case).

`layout` has no Haskell counterpart: it compares Go layouts with each
other.
