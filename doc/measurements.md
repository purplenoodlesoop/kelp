# Measurements

Produced by `nix run .#measure` (nix/measure.sh): `nix build` of
`examples/users` in a temporary copy. Wall-clock times of one run each, with
evaluation. The steps are Kelp and Go's compiler and linker; they run beside each
other, so all of them together can take longer than the build. What all programs
share, such as the standard library, is built before.

Machine: Darwin arm64, 10 logical CPUs, nix (Determinate Nix 3.24.3) 2.35.6.

| Build | Time | The steps together | Steps |
|---|---|---|---|
| First build of the program | 1.89 s | 1.17 s | 4 |
| Nothing changed | 0.75 s | 0.00 s | 0 |
| The errors of all modules after a one-line edit of a body in Users.kelp | 1.07 s | 0.12 s | 1 |
| The program after it | 1.30 s | 0.26 s | 2 |

## Typed code against the boxed code of stage 0

Medians of five runs of `nix run .#measure`'s steps for each compiler, taken
in turn on one machine: `main` (stage 0, boxed) and the typed emitter.

| Build | Kelp, boxed | Kelp, typed | go build, boxed | go build, typed |
|---|---|---|---|---|
| Cold: no _kelp, empty Go cache | 732 ms | 743 ms | 2667 ms | 2653 ms |
| No _kelp, warm Go cache | 16.0 ms | 27.2 ms | 63.4 ms | 63.4 ms |
| Rebuild, nothing changed | 2.6 ms | 2.6 ms | 62.6 ms | 62.8 ms |
| Rebuild after a one-line body edit of Users.kelp | 3.7 ms | 4.0 ms | 170.7 ms | 210.7 ms |

Two are slower:

- The first build of a project takes 11 ms more in the emitter. The prelude's
  Go code grew from 41 to 64 KB: every instance method is a function of its
  own, and types and classes have converters. Of the 12 ms the prelude takes,
  10 are `gofmt`. It is emitted once per project and compiler.
- A one-line edit takes 40 ms more in `go build`. Go recompiles one package
  more: `InMemory` names the Go type of `User`, so its package imports that of
  `Users` and is rebuilt when a body there changes. Boxed code named no type
  and imported nothing.

Kelp's own time for a cold build is mostly the go command loading the type
information of `fmt`; it has varied from 0.3 to 1.5 seconds between runs, for
both compilers.

## Against Go and Haskell

Produced by `nix run .#bench`: the programs of `internal/emit/testdata/bench`
next to idiomatic Go (`bench/`) and Haskell
(`bench/haskell/Main.hs`, GHC 9.12 with `-O2`). Medians of nine rounds in which
the three take turns, Apple M1 Pro, 10 logical CPUs, Go 1.27, while other work
ran on the machine, so a ratio can be off by a tenth. Allocations are exact.
Kelp / Go is to be at most 1.5; Kelp / Haskell at most 1 for the service-shaped
ones: pipeline, service, maps and JSON.

| Benchmark | Kelp | Go | Kelp / Go | Haskell | Kelp / Haskell |
|---|---|---|---|---|---|
| List: build and fold 1e6 (Go: linked list) | 22.6 ms, 1000000 allocs | 21.6 ms, 1000000 allocs | 1.05 | 41.6 ms | 0.54 |
| Option/Result pipeline, 1e4 strings | 126 µs, 2000 allocs | 115 µs, 2000 allocs | 1.09 | 116 µs | 1.08 |
| Records: map/filter/fold, 1e4 | 6.56 µs, 0 allocs | 6.57 µs, 0 allocs | 1.00 | 95.8 µs | 0.07 |
| Records: 10 updates of 1e4 | 111 µs, 2 allocs | 80 µs, 2 allocs | 1.38 | 1.74 ms | 0.06 |
| Binary tree: 1e5 inserts + 1e5 lookups | 54.2 ms, 2057056 allocs | 59.3 ms, 2057059 allocs | 0.91 | 52.1 ms | 1.04 |
| `sum` over `Num`, 1e4 Int | 3.28 µs, 0 allocs | 3.31 µs, 0 allocs | 0.99 | 6.95 µs | 0.47 |
| `map` over `Functor`, Array of 1e4 | 10.1 µs, 2 allocs | 8.9 µs, 2 allocs | 1.13 | 6.97 µs | 1.45 |
| Effect op x 1e7, handler depth 1 | 3.28 ms, 0 allocs | 3.28 ms, 0 allocs | 1.00 | 6.6 ms | 0.50 |
| The same, depth 20 | 3.28 ms, 0 allocs | 3.29 ms, 0 allocs | 1.00 |  |  |
| Abort: 1e5 `try`, 1 in 8 failing | 70.1 µs, 0 allocs | 82.2 µs, 0 allocs | 0.85 | 132 µs | 0.53 |
| Service: decode 1000 lines, look up, respond | 124 µs, 926 allocs | 74.6 µs, 577 allocs | 1.67, a miss | 205 µs | 0.61 |
| Server with its maps in one `State`, 10,000 requests | 978 µs, 10064 allocs | 273 µs, 27 allocs | 3.6, a miss | | |
| `Array.sort`, 1e4 | 897 µs, 4 allocs | 1.2 ms, 2 allocs | 0.75 | 448 µs | 2.00 |
| `Array.filterMap`, half kept | 17.1 µs, 2 allocs | 24 µs, 14 allocs | 0.71 |  |  |
| `Monad.flatMap`, two for each | 48 µs, 5 allocs | 59.1 µs, 19 allocs | 0.81 |  |  |
| `Foldable.find` | 3.81 µs, 0 allocs | 2.54 µs, 0 allocs | 1.50 |  |  |
| Map: 10 insertions | 415 ns, 9 allocs | 338 ns, 5 allocs | 1.23 |  |  |
| Map: 1,000 insertions | 40.5 µs, 37 allocs | 45.9 µs, 22 allocs | 0.88 | 55.8 µs | 0.73 |
| Map: 100,000 insertions | 5.27 ms, 65 allocs | 3.58 ms, 532 allocs | 1.47 | 22.5 ms | 0.23 |
| Map: 1,000,000 insertions | 65 ms, 77 allocs | 59.8 ms, 8212 allocs | 1.09 |  |  |
| Map: look up 1,000 of 1,000 | 9.61 µs, 0 allocs | 6.24 µs, 0 allocs | 1.54, a miss | 13 µs | 0.74 |
| Map: look up 100,000 of 100,000 | 1.48 ms, 0 allocs | 1.13 ms, 0 allocs | 1.31 | 5.48 ms | 0.27 |
| Map: count 100,000 words with `Map.update` | 2.75 ms, 45 allocs | 1.66 ms, 48 allocs | 1.66, a miss | 14.8 ms | 0.19 |
| SortedMap: 100,000 insertions and lookups | 56.1 ms, 1643310 allocs |  |  | 55.4 ms | 1.01 |
| `Json.decode`, 1,000 records (150 KB) | 0.66 ms, 6509 allocs | 1.14 ms, 5017 allocs | 0.58 | 3.03 ms | 0.22 |
| `Json.encode`, the same | 507 µs, 2025 allocs | 500 µs, 4 allocs | 1.01 | 3.75 ms | 0.14 |

Four of 25 miss the target against Go:

- **Service, 1.7.** The Go form walks over the bytes of the body and copies
  nothing. The Kelp form makes a string of the body, splits it into lines, and
  makes a string for each line of the answer before joining them: 102 KB against
  27. Closing the gap needs `split` and `join` as parts of fused loops, or a
  program that works on `Bytes`.
- **A server with its maps in one `State`, 3.6.** Every request makes about five
  changes and lookups. The maps and the record around them change in place, which took
  the time from 7.9 ms to 1.0 and the allocations from 123,936 to 10,064. What is left is
  one array of 16 numbers copied for each request, as `getOr(Array.set(xs, i, x), xs)`
  names the old array again, with the garbage collection it causes, and the lookups below.
  Measured by itself, medians of four rounds.
- **Looking up in a small map, 1.55,** and **counting words, 1.65.** `Std.Map`
  keeps the order of insertion, so a lookup reads the slot and then the entry,
  where Go finds the key next to the slot and compares eight slots at once. In a
  large map, where memory decides, the ratio is 1.3.

`Foldable.find` and building a map of 100,000 stand at the limit, 1.50 and 1.47,
and fall on either side of it from run to run.

Against Haskell the service-shaped ones hold, except that the pipeline is even
(1.08, within what the runs differ by). `Array.sort` takes twice as long as a
merge sort on an unboxed vector: it sorts any items by a key, through a
comparison function, as Go's does.

Not in the table: `traverse` over an array with `Option` (555 µs, 30,000
allocations), which has no Go form here; it copies n log n items. A
`SortedMap` made at once takes 14 ms, against 5 ms for sorting a Go slice.

What other layouts could still give was looked at and not
built: `Option` of a pointer as a pointer that may be nil saves 8 bytes for each
in an array, and no benchmark has such an array or loses time there.

`nix flake check` holds the results and the allocations of these programs
(`internal/emit/testdata/bench/allocations.txt`), but not their times, which depend on
what else the machine does.

### Modules optimized one at a time

Until 2026-12-29 a release build optimized the whole program at once, and a development
build not at all. Both gave way to one that optimizes each module with what those below it
publish. The programs of `internal/emit/testdata/bench` in both, medians of 12 runs in
turns on GitHub's machines (x86-64 and ARM Linux, macOS), as the time of the new build
divided by that of the release build. The last six rows are programs of several modules. `Calc`,
`Routes` and `Life` were not looked at when the rules for what a module publishes were
chosen; `Life` calls plain functions of another module for every cell. `Ledger` has a
large value changed by a plain function of another module, which took 1.7 times as long
until such functions were published.

| Benchmark | x86-64 | ARM | macOS |
|---|---|---|---|
| List | 0.96 | 1.02 | 1.07 |
| Pipeline | 0.98 | 1.01 | 0.89 |
| Records, simulate | 1.02 | 1.01 | 1.11 |
| Service | 1.04 | 0.99 | 0.98 |
| State | 1.00 | 0.99 | 1.02 |
| JSON, decode and encode | 1.01, 1.01 | 1.00, 1.01 | 0.96, 0.95 |
| Map, 1e6 insertions | 1.01 | 1.06 | 0.94 |
| Two fields of a chat log | 1.03 | 0.99 | 0.98 |
| `Layers`: an effect through 4 modules, 20 deep | 1.00 | 1.00 | 1.07 |
| `Layers`: failures, State | 1.44, 1.03 | 0.94, 1.00 | 0.99, 0.95 |
| `Calc`: a parser over a handler | 1.01 | 0.99 | 1.07 |
| `Routes`: shortest ways over a handler | 1.00 | 0.99 | 0.91 |
| `Life` | 0.99 | 0.90 | 0.91 |
| `Ledger` | 0.94 | 0.96 | 1.15 |

Allocations are the same in all of them. The machines differ by as much from one run to
the next; loops of a few instructions, such as that of the failures, take 60 or 90 µs
depending on where they lie, in either build. The packet filter of a network program, a
library that Go calls, takes 66 ns for a packet that
leaves and 29 ns for one that arrives, where it took 66 and 30.

## Benchmarks without the optimizer

Produced by
`KELP_BENCH_BUILD=checked nix develop -c go test ./internal/emit -run TestEmittedBenchmarks -emitbench -v`:
the programs of `internal/emit/testdata/bench` compiled without the optimizer,
next to the prototype's hand-written development form and idiomatic Go.
Medians of five runs, Apple M1 Pro, 10 logical CPUs, Go 1.27, while other work
ran on the machine. `Int` is 64-bit here, and the hand-written versions were
changed to match; the prototype's table below was measured with 32-bit `Int`.

| Benchmark | Emitted | Written by hand, development form | Go | Emitted / Go |
|---|---|---|---|---|
| List: build and fold 1e6 (Go: linked list) | 19.5 ms | 20.4 ms | 20.4 ms | 0.95 |
| Option/Result pipeline, 1e4 strings | 1040 µs, 42000 allocs | 785 µs, 33000 allocs | 119 µs, 2000 allocs | 8.8 |
| Records: map/filter/fold, 1e4 | 131 µs, 1.3 MB | 67 µs, 0.7 MB | 6.6 µs | 20 |
| Records: 10 updates of 1e4 | 283 µs | 323 µs | 82 µs | 3.5 |
| Binary tree: 1e5 inserts + 1e5 lookups | 77.2 ms | 70.9 ms | 56.4 ms | 1.4 |
| `sum` over `Num`, 1e4 Int | 21.7 µs | 21.5 µs | 3.2 µs | 6.7 |
| `map` over `Functor`, Array of 1e4 | 243 µs | 210 µs | 8.8 µs | 28 |
| `map` over `Functor`, Option | 47 ns | 44 ns | | |
| Effect op x 1e7, handler depth 1, 5, 20 | 21.1 to 21.4 ms | 9.7 ms | 3.2 ms | 6.5 |
| Abort: 1e5 `try`, 1 in 8 failing | 8.6 ms, 400000 allocs | 7.4 ms, 412500 allocs | 79 µs | 108 |
| Service: decode 1000 lines, look up, respond | 186 µs, 5459 allocs | 157 µs, 4477 allocs | 69 µs, 577 allocs | 2.7 |

Against the boxed code (measured earlier, 32-bit `Int`): the list took 54 ms
with three allocations per element, now one; 1e7 effect operations took 204,
262 and 496 ms at depth 1, 5 and 20, now 21 ms at every depth.

Where emitted code is behind the form written by hand:

- Pipeline and service: one more allocation per `try`. A function value finds
  its handlers in a context, where the form by hand passes it the handler
  itself (`doc/decisions-emit.md`, "Representation").
- Effects: 2.1 ns per operation, as the prototype measured with a 32-bit
  `Int`, while the form by hand now runs at 1.0. The two loops compile to the
  same loads, stores, call and arithmetic; they differ in the order of two
  stack slots and in four no-ops that Go leaves for inlined functions. Which
  of these costs the nanosecond has not been established.

The list was measured with one process per form (`KELP_BENCH='List/emitted'`
and so on): in one process, whichever form runs first is about 20% slower.

The records row was measured before `Std.Array`. `Array.filter` now allocates
once: the pipeline makes the 2 allocations and 0.7 MB of the form by hand and
took 102 µs against 85 for it.

Functions of `Std.Array` and class methods on an array of 1e4 `Int`, measured
once while other builds kept the machine very busy, so only the allocations and
rough ratios mean anything:

| Benchmark | Emitted | Go |
|---|---|---|
| `Array.sort` by the item itself | 1310 µs, 4 allocs | 1330 µs, 2 allocs |
| `Array.filterMap`, half kept | 80 µs, 2 allocs | 24 µs, 14 allocs |
| `Monad.flatMap`, two for each | 101 µs, 21 allocs | 66 µs, 19 allocs |
| `Foldable.find` | 23 µs, 0 allocs | 2.5 µs, 0 allocs |
| `Traversable.traverse` with `Option` | 6.7 ms, 200000 allocs | |

`traverse` copies n log n items, not n squared. Its cost is higher-kinded code:
the functions it keeps inside the container are converted by reflection.

### Maps and JSON

`Emitted` is without the optimizer. `In place` is what the optimizer should make
of `Std.Map` where a map is not shared (`doc/collections.md`), written by hand;
its target is 1.5 times Go. Medians of five runs, on machines that did other
work at the same time.

Building by one insertion after another, `Int` to `Int`, Apple M1 Pro:

| Entries | Emitted | `Map.fromArray` | In place | Go | In place / Go |
|---|---|---|---|---|---|
| 10 | 1.5 µs | 0.4 µs | 0.4 µs | 0.3 µs | 1.3 |
| 1,000 | 364 µs | 31 µs | 50 µs | 50 µs | 1.0 |
| 100,000 | 57 ms | 4.9 ms | 5.2 ms | 3.7 ms | 1.4 |
| 1,000,000 | 755 ms | 50 ms | 56 ms | 56 ms | 1.0 |

An insertion that has to keep the old version makes about 10 allocations and
2 KB at 100,000 entries.

The rest on the Linux build machine, Intel i5-13400F:

| Benchmark | Emitted | In place | Go | Ratio to Go |
|---|---|---|---|---|
| Look up 1,000 of 1,000 | 30 µs | 8.8 µs | 5.4 µs | 1.6, a miss |
| Look up 100,000 of 100,000 | 4.8 ms | 1.2 ms | 0.92 ms | 1.3 |
| Count 100,000 words with `Map.update` | 27.8 ms | | 1.4 ms | 19 |
| `Json.decode`, 1,000 records (about 150 KB) | 1.0 ms, 5,000 allocs | | 1.3 ms, 5,000 allocs | 0.8 |
| `Json.encode`, the same | 0.56 ms, 2,000 allocs | | 0.53 ms, 4 allocs | 1.1 |

- A lookup in a small map is above the target. Go finds the slot and the key in
  one place; `Std.Map` reads the slot, then the entry.
- Derived JSON instances read and write the text without a tree of `Json`
  values. The two JSON rows are the fastest of ten runs each, on a machine with
  twice as much other work as it has cores, so the ratios are rough; the
  allocations are exact. Through the tree it was 5.2 and 3.4 ms, with 140,000
  and 76,000 allocations, and 104,000 and 49,000 once derived instances were
  written out.

A `SortedMap` of 100,000 entries grown one by one and looked up takes 71 ms,
against 177 ms for the hand-written unbalanced tree of `bench/tree`; made at
once it takes 20 ms, against 5 ms for sorting a Go slice.

Code without the optimizer has no speed target.

### Two fields of a chat log

100 MB of JSON lines, as much in lines of 1 KB as of 2 KB and so on up to 1 MB, of which the
fields `type` and `uuid` are read: `ChatLog` of `nix run .#bench` with `KELP_BENCH_LOG=100`,
Apple M1 Pro, medians of nine.

| | Kelp | Go |
|---|---|---|
| `file.lines()`, then `String.fromBytes` and `Json.decode` to a type of two fields | 147 ms, 36 MB, 66486 allocs | 287 ms, 1.1 MB, 33292 allocs |
| Every place of a part with `Bytes.findIndex` | 37 ms, 0 allocs | 37 ms, 0 allocs |

`Json.decode` keeps 16 bytes for every value of the text while it reads, which is the 36 MB.
Until 2026-12-25 it kept 48, with a copy of every string that had an escape: another such log of
106 MB took 283 ms, 824 MB and 1.8 million allocations, and now takes 159 ms, 25 MB and 2,716.
To `Json` it takes 346 ms, 296 MB and 3 million. The 1,000 records of the first table,
150 KB, took 1.04 ms and take 0.66. The texts in the result are copies, which is 2% of the time for
two fields and 3% for a tree.

Writing looks at eight bytes at once for what has to be escaped: 116 MB of texts of 1 to 180 KB
in records take 80 ms, where byte by byte took 104.

### What concurrency costs code without `Async`

The same programs, emitted before and after stage 5 and run in turn as short
runs of 150 ms, on the same machine while other work ran on it. The generated
code of all but the effects program is the same, byte for byte. The ratios are
after / before.

| Benchmark | Fastest run | Lower quartile | Runs of each |
|---|---|---|---|
| Abort: `try` | 0.99 | 0.98 | 20 |
| Option/Result pipeline (uses `try`) | 0.95 | 0.96 | 20 |
| Service | 0.99 | 0.97 | 20 |
| Effect op, depth 5 | 1.00 | 1.00 | 20 |
| `sum` over `Num` | 1.00 | 1.01 | 14 |
| Binary tree | 1.02 | 1.01 | 14 |
| List | 1.04 | 0.97 | 14 |
| Records: map/filter/fold, repeated update | 1.01, 0.84 | 0.92, 1.08 | 14 |
| `map` over `Functor`: Array, Option | 0.97, 1.01 | 0.96, 1.00 | 14 |

The spread of the lines whose code did not change is the noise. A handler and
an abort frame have a field more each, which made `try` 12% slower until the
two were allocated together.

## Typed representation prototype (milestone 2)

This section belongs to the typed-representation work; the section above
belongs to the driver. Produced by
`nix develop -c go -C bench test -p 1 -run '^$' -bench . -benchmem -count 5 ./...`
(the list package with `-count 10`); medians. Machine: an arm64 laptop, 10
logical CPUs, Go 1.27, with a 32-bit `Int`. Design and rules:
`doc/typed-representation.md`.

"Boxed" is the milestone-1 emitter, measured earlier on the same machine
where a number exists. "Dev" and "release" are the Go that the typed emitter
would generate in each build mode, written by hand by the stated rules.
"Go" is idiomatic hand-written Go. Times are per operation; the ratio is
against Go.

| Benchmark | Boxed | Typed dev | Typed release | Go | Release / Go |
|---|---|---|---|---|---|
| List: build and fold 1e6 Int (vs Go linked list) | 54 ms, 3.0M allocs | 17.8 ms, 1.0M allocs | 17.4 ms, 1.0M allocs | 18.6 ms, 1.0M allocs | 0.93 |
| List: same, vs a Go slice | | | | 0.95 ms, 1 alloc | 18.2 (miss) |
| Option/Result pipeline, 1e4 strings | | 712 µs, 33000 allocs | 110 µs, 2000 allocs | 108 µs, 2000 allocs | 1.02 |
| Records: map/filter/fold, 1e4 | | 48 µs (open row: 75 µs), 2 allocs | 6.4 µs fused, 0 allocs | 6.4 µs, 0 allocs | 1.00 |
| Records: 10 updates of 1e4 | | 282 µs, 2.7 MB | 268 µs copying; 96 µs in place | 98 µs | 0.98 in place |
| Binary tree: 1e5 inserts + 1e5 lookups | | 69.6 ms | 60.5 ms | 60.1 ms | 1.01 |
| `sum` over `Num`, 1e4 Int | | 20.4 µs (as Go type parameter: 20.6) | 3.2 µs | 3.3 µs | 0.99 |
| `sum` over `Num`, 1e4 Float | | 21.5 µs | 9.5 µs | 9.5 µs | 1.01 |
| `map` over `Functor`, Array of 1e4 | | 187 µs, 19494 allocs (boxed: higher kind) | 6.5 µs, 1 alloc | 6.4 µs, 1 alloc | 1.01 |
| `map` over `Functor`, Option | | 30.8 ns, 2 allocs | 0.5 ns | | |
| Effect op x 1e7, handler depth 1 | 204 ms | 20.7 ms | 3.20 ms | 3.19 ms | 1.00 |
| Effect op x 1e7, handler depth 5 | 262 ms | 20.4 ms | 3.16 ms | 3.19 ms | 0.99 |
| Effect op x 1e7, handler depth 20 | 496 ms | 20.9 ms | 3.20 ms | 3.18 ms | 1.01 |
| Abort: 1e5 `try`, 1 in 8 failing | | 7.1 ms, 412500 allocs | 56 µs, 0 allocs | 79 µs (error returns) | 0.71 |
| Service: decode 1000 lines, look up, respond | | 153 µs, 4477 allocs | 79 µs, 578 allocs | 71 µs, 577 allocs | 1.11 |

Variant layouts (`bench/layout`, ns per construct + consume across a call):

| Shape | Small int | Interface (m1) | Tagged struct by value | Pointer to tagged struct |
|---|---|---|---|---|
| Enum of 3 | 2.1 | 2.5 | | 2.3 |
| Shape (3 variants, 32 B) | | 7.1 | 3.4 | 7.8 |
| Shape, fill + scan 1024 | | 9.1 µs, 683 allocs | 5.4 µs, 0 allocs | 10.0 µs, 683 allocs |

| Payload size | Value | Pointer | Value, relayed 8 calls | Pointer, relayed 8 calls |
|---|---|---|---|---|
| 16 B | 2.0 | 7.5 | 10.5 | 15.9 |
| 32 B | 4.2 | 9.4 | 15.1 | 16.7 |
| 64 B | 7.3 | 14.4 | 21.7 | 19.5 |
| 128 B | 12.3 | 25.1 | 37.3 | 32.5 |
| 256 B | 23.7 | 42.6 | 68.6 | 50.9 |
| 512 B | 44.4 | 80.6 | 129.0 | 86.1 |

Recursive type with one variant without fields: `nil` traverses 1e6 cells
in 1.03 ms, a tagged static sentinel in 1.22 ms. `Option` of a pointer:
2.1 ns for a nil-able pointer, a tagged struct or an interface.

Misses against the release target (within 1.5x of Go):

- The list program against a Go slice (18x). It is a different data
  structure: against the same algorithm in Go it is at 0.93x. See
  `doc/typed-representation.md` section 13 for the recommended benchmark
  change.

## Go coverage: the corpus

Produced on 2026-12-31 on darwin/arm64 with Go 1.27.4 by
`nix develop -c go test ./tests/corpus -v -run '^TestCorpus$'`, after
`nix develop -c go -C tests/corpus/modules mod download`: every exported member
of the importable packages of the standard library and of the packages of widely used modules listed in
`tests/corpus/modules/corpus.go`, with the fields and methods of their types,
that Kelp cannot use, by reason. `nix flake check` runs the same with the
modules vendored by hash.

| | Packages | Members, fields, methods | Unavailable at first | Unavailable now |
|---|---|---|---|---|
| Standard library | 180 | 14525 | 1544 | 2 |
| Modules | 66 | 31965 | 2159 | 7 |
| Together | 246 | 46490 | 3703 | 9 |

On Linux (x86-64) the standard library has 14862 members, which makes 46827, and the
same nine are unavailable. The first count was of 61 packages of modules, and left out
the methods and fields of generic types.

The nine are nothing that a program could use as a value: eight constraints, which only
limit type arguments (`cmp.Ordered`, zap's `ObjectMarshalerPtr` and the six of
`golang.org/x/exp/constraints`), and `unsafe.Offsetof`, which takes a selector.

At first, by reason: number types 1226 and 1469, generic functions 78 and 409, fixed-size
arrays 87 and 17, types of internal packages 55 and 57, generic types 46 and
50, unexported types 15 and 55, channels 12 and 64, function types inside a
container 2 and 13, variadic callbacks 1 and 10, `unsafe.Pointer` 10, builtins
of `unsafe` 8, anonymous interfaces 7, anonymous structs 7, constants out of
range 4 and 1.

A second test, `TestCorpusCompiles`, writes Kelp that uses the available
members of the corpus (functions and methods as values, fields read and set,
structs and interfaces made) and checks that Go accepts the generated code. It
leaves out types that cannot be named, and generic members whose constraints
have methods.

## First check of a program

Taken with `kelp check --no-cache`, a command that is gone, on the shared Linux build machine
(x86-64, under load, so the
small numbers matter less than the ratios): medians of five runs, cold with an empty
import cache and warm with a filled one. Under Nix one step looks at the Go packages of a
project and another checks it; `sh nix/firstbuild.sh examples/hello examples/users
examples/http` times both.
"Before" is `main` before Go interop was completed; its cold time was the
purity analysis of the standard library.

| Example | Cold, before | Cold, now | Warm, before | Warm, now |
|---|---|---|---|---|
| hello | 922 ms | 9 ms | 8 ms | 9 ms |
| users | 914 ms | 10 ms | 10 ms | 10 ms |
| http (one third-party module) | 2034 ms | 694 ms | 70 ms | 71 ms |

The compiler carries what it needs to know about the standard library
(`internal/goimport/shipped.go`), which adds 1.3 MB to it. A compiler built
with plain `go build` does not, and is as slow as before the first time.

## Per-module Nix builds

Produced by `gh workflow run measure.yml -f modules=2000` (nix/measure-modules.sh):
a synthetic program of modules of about 60 lines in layers of 50, each importing
four modules of the layer below; with `-f shape=flat` each imports four modules of the
lowest layer instead. GitHub's x86-64 machines with 4 cores, one run each, on machines
of different speed: `kelp build`, a command that built a program as a whole, is there to
compare them by. Times include evaluation.

"Before" is when a step was given the interfaces of everything below its module, "now"
when it is given what `nix/steps.nix` says. The edited signature is of a function in a
module of the middle layer that only the module itself uses. The seven derivations now
are the module's two, the implementations of its four importers, and the program.

| Modules | Cold build, before | now | The steps themselves on 4 cores, before | now | `kelp build` cold on that machine, before | now |
|---|---|---|---|---|---|---|
| 250 | 9.7 s | 11.2 s | 5.3 s | 6.3 s | 4.4 s | 5.0 s |
| 500 | 39.0 s | 27.9 s | 16.8 s | 14.9 s | 10.8 s | 9.4 s |
| 1,000 | 142.3 s | 57.2 s | 32.1 s | 28.5 s | 12.4 s | 17.1 s |
| 2,000 | 948.9 s | 159.9 s | 195.4 s | 66.9 s | 45.1 s | 46.1 s |
| 2,000, flat | 126.2 s | 150.4 s | 37.2 s | 72.6 s | 24.8 s | 42.7 s |

| Modules | Edited signature, before | derivations | now | derivations |
|---|---|---|---|---|
| 250 | 1.8 s | 29 | 1.6 s | 7 |
| 500 | 6.2 s | 85 | 2.1 s | 7 |
| 1,000 | 46.0 s | 365 | 2.8 s | 7 |
| 2,000 | 544.4 s | 1,329 | 5.7 s | 7 |
| 2,000, flat | 5.6 s | 5 | 7.6 s | 4 |

The rest with 2,000 modules in layers:

| Step | Before | derivations | Now | derivations |
|---|---|---|---|---|
| First evaluation, which writes the derivations | 4.7 s | | 5.1 s | |
| Evaluation again | 2.3 s | | 2.8 s | |
| Build, nothing changed | 2.4 s | 0 | 2.8 s | 0 |
| One-line edit of a body in a module of the lowest layer | 5.4 s | 2 | 5.6 s | 2 |
| A new constant in a module of the highest layer | 8.0 s | 5 | 6.1 s | 4 |
| `kelp build`, a body in a module of the lowest layer | 2.2 s | | 1.5 s | |

Reading the sources more closely costs 0.3 s of processor time on an Apple laptop: 2.4
to 2.8 s instead of 2.2 to 2.3 s for an evaluation of 2,000 modules.

What all programs share, Go's standard library above all, is built once per
version of the compiler: 70 to 110 s there.

No signature of the synthetic codebase mentions a type of another module, which is the
best case for steps that follow mentions. Real code is less kind. The two backend
programs of kelp-island (`-f shape=island`, its commit cb92331; before is Kelp's
bfd7aa5, now is 34b0cec), on two machines that were equally fast:

| Edit in kelp-island | Before | derivations | Now | derivations |
|---|---|---|---|---|
| Cold build | 144.1 s | 249 | 139.7 s | 249 |
| The name of a function that one module uses, `Candidates.usableSighting` | 32.5 s | 52 | 6.4 s | 8 |
| A private function's signature in a module that 30 import, `Roster._isNext` | 57.8 s | 95 | 56.4 s | 95 |
| A new constant in the same module | 58.1 s | 95 | 56.4 s | 95 |

`Roster` has types that the signatures of most modules above it mention, themselves or
through others, so all that was rebuilt before still is. `kelp build` checks one module
again after the last two edits. Counted by evaluation over all 226 modules of
kelp-island, an interface step has 10.4 of them below it on average where it had 17.0, an
implementation step 14.3. Its cold build is not held up by Nix: a step takes 2 s of
processor time, and the project is not deep.
Since 2026-12-29 every module is optimized with code that others publish. That costs a
step for each module that others take code of, and an edit of such code reaches those who
take it. 2,000 modules in layers, before and after, two runs of each on GitHub's machines.
These differ much in speed: all tests of the modules, much the same work, took 454 and
334 s before, and 356 and 447 s now. Corrected for that, a cold build takes 1.7 to 1.9
times as long.

| Step | Before | derivations | Now | derivations |
|---|---|---|---|---|
| Cold build | 202 s, 144 s | 4,403 | 262 s, 376 s | 6,403 |
| Evaluation again | 3.4 s, 2.1 s | | 6.3 s, 6.2 s | |
| One-line edit of a body in a module of the lowest layer | 6.7 s, 3.8 s | 2 | 8.7 s, 10.0 s | 15 |
| A new constant in a module of the highest layer | 6.9 s, 4.1 s | 4 | 8.5 s, 9.7 s | 5 |
| Program with no edit | 3.6 s, 2.2 s | 0 | 5.8 s, 6.2 s | 0 |

An implementation step takes 100 ms where it took 77, a step that publishes 14 ms.
Counted by evaluation over a network program of 242 modules and 1,639 functions, an
edited function makes 11 modules again on average, of the 17 above it, and 1 before;
its evaluation takes 1.2 s instead of 0.7 on an Apple laptop. A module is also given
the generic functions that the code it takes of others leads to, which adds 0.1 to those 11, and 0.2 to
the 21.6 of a program of 444 modules. A test module that holds
that whole program compiles in 14 s with 2 GB at the peak; the release build of it took
112 s and 3.4 GB.

### A project of 8,000 lines

Produced on 2026-12-31 by `nix run .#measure-modules -- 155`: the synthetic program
with 155 modules, 156 files and 7,832 lines, tests included. Medians of seven runs, with the
fastest and the slowest, on an Apple M1 Pro with 10 logical CPUs and Nix 2.35.6, while other
work ran on the machine. Times include evaluation.

| Step | Median | Fastest and slowest | Derivations |
|---|---|---|---|
| Cold build | 4.7 s | 4.2 to 5.0 s | 111 |
| Build, nothing changed | 0.8 s | 0.7 to 0.9 s | 0 |
| The errors of all modules after a one-line edit of a body in a module of the lowest layer | 0.8 s | 0.7 to 1.0 s | 1 |
| The program after it | 1.4 s | 1.4 to 1.5 s | 8 |
| A changed signature in a module of the middle layer | 1.4 s | 1.3 to 1.6 s | 5 |

Nearly all of the 0.8 s is evaluation.

## A library that Go calls

`go test ./tests -run 'TestLibrary$' -librarybench -v` on an Apple M1 Pro, Go
1.27.4: the filter of `tests/library`, a Go interface made in Kelp that reads the
`State` of the library and compares two bytes of each packet in place. Medians of 7
runs, in ns for a packet; the machine had other work. `Device` is the test device
alone, and `Go` the same filter written in Go with a read lock. None of them
allocates; before `rt.CrossFailing` each call of a function that may fail
allocated 4 times (136 bytes).

| Packets in a call | Device | Go | Kelp |
|---|---|---|---|
| 1 | 4.9 | 18.9 | 31.7 |
| 32 | 3.0 | 4.4 | 7.5 |

## A service over HTTP

`tests/load/each.sh`: what one request costs the server of `examples/uptime`, and
the same service written in plain Go (`tests/load/plain`), over 16 connections on
an M-series Mac that did other work too, on 2026-12-29. Bytes and
number of allocations, and processor time.

| | Kelp | Go |
|---|---|---|
| `/health` | 8.2 kB, 94, 44 us | 3.6 kB, 34, 32 us |
| `DELETE`, through the owner task | 10.6 kB, 135, 63 us | 3.8 kB, 37, 35 us |
| `/sites`, 100 sites as JSON | 111 kB, 422, 385 us | 53 kB, 636, 283 us |

Before handlers were rebound at their lookup (`doc/decisions-emit.md`, "Handlers
that cross") a request for `/health` allocated 452 times. Before JSON wrote into a buffer that is used again, and a text shared its
bytes, `/sites` took 182 kB. Processor times vary by about a fifth between runs;
the allocations do not. The Go service uses `encoding/json` as it comes.
