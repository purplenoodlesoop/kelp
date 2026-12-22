# Standard library API

Signatures and documentation only; the modules are in `std/`, and a test keeps the two the same. The owner approved it on 2026-12-22, and
section 16 of `SPEC.md` refers to it. Each file is one module of `Std`, and `samples/`
holds three programs written only against it.

## Modules

"Count" is functions and constants, without class methods and effect operations. "Made of" says how
a module is meant to be built; Go functions are wrapped where the purity rule allows, and a native is
a small runtime function where neither Kelp nor a wrapper can do it.

| Module | Count | What it holds | Made of |
|---|---|---|---|
| `Prelude` | 12 | Effects, `Option`, `Result`, `Lazy`, `Secret`, `Bench`, 15 classes, the few bare functions | Kelp. Native: `State`, `using`, what `lazy` remembers, `unreachable`, the operations of built-in types, `Fractional` included |
| `Array` | 19 | Immutable sequences | Kelp on natives for length, reading, slicing, building; the sort is a native that takes a comparing function |
| `Map` | 13 | Hash map in insertion order | Kelp on one native array primitive |
| `SortedMap` | 15 | Map ordered by key | Kelp |
| `Set` | 11 | Hash set in insertion order | Kelp, on `Map` |
| `SortedSet` | 14 | Set ordered by item | Kelp, on `SortedMap` |
| `String` | 24 | Text, counted in characters | Go: `strings`, `unicode/utf8`. Native where Go returns a slice (`split`, `toArray`). Kelp: the rest |
| `Char` | 8 | Single characters | Go: `unicode` |
| `Bytes` | 7 | Immutable bytes | Native |
| `Int` | 11 | Parsing, safe division, conversions to `Int` | Go: `strconv`. Native: conversions. Kelp: division |
| `Int8` `Int16` `Int32` `UInt8` `UInt16` `UInt32` | 3 each | Conversion from `Int`, safe division | As `Int` |
| `UInt64` | 4 | The same, and parsing | As `Int` |
| `Float` | 7 | Parsing, formatting, conversions, `nan`, `infinity` | Go: `strconv`, `math` |
| `Float32` | 1 | Conversion from `Float` | Native |
| `Bits` | 0 | The class `Bits`, 7 methods | Native |
| `Json` | 7 | `decode`, `encode`, options, the `Json` tree, 3 classes | Kelp. Native: reading tokens. Go: `strconv` for numbers |
| `Task` | 9 | Scopes, tasks, timeouts, isolation | Native: `scope`, `spawn`, `await`, `attempt`, `sleep`, `withContext`. Kelp: `all`, `race`, `timeout`. Go: `context` |
| `Chan` | 8 | Channels and `select` | Native; Kelp: `forEach` |
| `Test` | 5 | Property testing | Kelp. Native: the seed |
| `Process` | 7 | Arguments, environment variables, console, exit | Go: `os`, `bufio` |
| `Debug` | 1 | `log` | Native |
| `Go` | 32 | Pointers, nil, and Go's numbers, bytes, slices, maps, arrays | Native; `update`, `nil` and `optional` are known to the compiler |
| `Time` | 12 | `Duration`, `Instant`, the effect `Clock` | Go: `time` for the clock and RFC 3339. Kelp: the rest |
| `File` | 11 | Reading, writing, listing, removing, `FileError` | Go: `os`. Kelp: errors, `temporary` |
| `Random` | 4 | The effect `Random`, a secure and a seeded handler | Go: `crypto/rand`, `math/rand/v2`. Kelp: `pick`, `shuffle` |
| `Log` | 5 | The effect `Log`, four levels, a JSON-lines handler | Kelp, on `Json`, `Time` and `Process` |

## Conventions

- The subject comes first. A function that runs an action takes the action last.
- One idea has one name everywhere: `length`, `isEmpty`, `get`, `contains`, `insert`, `remove`,
  `update`, `filter`, `slice`, `first`, `last`, `fromArray`, `toArray`, `parse`, `format`,
  `errorMessage`, `forEach`.
- A range is `start` and `end`, the start included and the end not.
- Missing gives `Option`. Positions outside a range are cut to it, never an error.
- `parse` gives an `Option`; what can fail for several reasons uses `Fail` with an error type.
  `orFail` turns the first into the second.
- `...With` is the same function with its settings stated: `Json.decodeWith`, `Test.forAllWith`.
- A conversion is in the module of the type it makes: `Int.fromChar`, `String.fromBytes`.
- A function that takes a function names a row variable, unless it must be pure.
- A function that can wait for something requires `Async`, so that it can be cancelled:
  `Process.readLine`, `Chan.receive`, `Task.sleep`. Reading a file ends by itself and does not.
- A row counts `Go` and `Async` once, so a function that requires one of them and also runs the
  caller's function names it once: `a runClock[Go, r](a fn[Clock, r]() action)`. `Fail` counts every
  time, so `mapError` and `File.temporary` name it in both places.
- The handler that runs an effect for real is `run` in its module, `Random.run`, `Log.run`, and
  `Time.runClock` for `Clock`. A test handles the effect with a `match`, or with `runSeeded`.
- Instance methods cannot be written without bodies, so instances are listed in a comment at the end
  of a file. Derived ones are not listed.

## Choices

1. No `Array.map`, `Array.fold`, `Map.empty`, `Set.union`: these are `Functor.map`,
   `Foldable.fold`, `Empty.empty` and `++`.
2. Left out as short combinations: `take` and `drop` (`slice`), `Array.first` (a pattern), `flatten`
   (`Monad.flatMap`), `partition`, `distinct` (through `Set`), `trimStart`, `Option` and `Result`
   helpers beyond `getOr` and `orFail`.
3. `Array.contains`, `indexed` and `last`, and the `isEmpty` of each module, are short combinations
   too, and stay because they are needed constantly or because the other containers have them.
4. `Option` and `Result` have no modules, since section 16 lists none; their helpers are in the
   prelude.
5. `mapError` is in the prelude: turning one layer's errors into the next layer's is in every
   service.
6. `bind` becomes `flatMap`, the name section 14 uses. `min` and `max` are methods of `Ord`.
7. `Foldable` holds what goes through values (`fold`, `forEach`, `any`, `all`, `find`, `sum`);
   `length` and `isEmpty` stay in modules, because strings and bytes have them too.
8. `Map.update` receives and returns an `Option`, so it covers adding, changing and removing.
9. Maps and sets are equal whatever their order. `Hash.hash` takes a seed; the hashed
   collections pass one chosen when the process starts, against crafted keys, and their insertion
   order keeps it invisible.
10. Numeric conversions go through `Int` or `Float`. Only `Int`, `UInt64` and `Float` have `parse`.
11. `Fractional` stops at `squareRoot` and `power`. Logarithms and trigonometry are pure calls to
    Go's `math`.
12. `String.fromBytes` rejects invalid UTF-8; `Go.bytesToString` replaces it, as section 16 says.
13. `Bits` is a class, because natives take no dictionaries: `import Std.Bits (Bits)`.
14. `Chan.receive` and `Chan.send` accept Go's one-directional channels through two small classes.
15. Functions given to `Chan.select` cases are pure: match on the result to act on it. `select` has
    no default case; `Task.timeout` bounds the waiting.
16. No `Task.cancel`: `Task.race` ends a background loop, and closing a channel ends its workers.
17. `Process.exit` is immediate, as in Go; nothing is released.
18. The effects `Test` and `Bench` are in the prelude and `forAll` in `Std.Test`; `Test.assert`
    and `Test.forAll` read alike.
19. A property reports its failing value by structure, like `assertEqual`, so functions can be
    inputs.
20. Everything in `Go` that touches a slice, map or byte slice requires `Go`, the conversions
    included, because Go code may change them. The older `intsToArray`, `arrayToInts`,
    `stringsToSlice`, `intToInt64` and `int64ToInt` are replaced by the generic ones, `Go.toInt` and
    `Go.fromInt`.
21. JSON: a variant without fields is its name, `"Free"`, and a type whose variants all have none is
    always a name, also when variants are written as a field; unknown fields are ignored; the depth
    limit is 512; the naming policy is a function and covers fields and variants; object keys go
    through the class `JsonKey`; `Bytes` has no JSON form, since several are common. A `UInt64`
    beyond the largest `Int` is text, half a surrogate pair reads as U+FFFD, and of two fields of
    one name the last counts. An error quotes what it found, except inside a `Secret`.
22. `Secret` has only `Show`, and decoding from JSON for configuration.
23. `FromJson.whenMissing` is what lets a missing field be `None`: only `Option` defines it.
24. The parts derivation is written with (`Record`, `Field`, `Variants`, `Known` and so on) are in
    `Prelude.kelp`; SPEC.md section 8 shows how they are used.
25. `File` functions require `Go`, not an effect of their own. An operation cannot require `Fail`, so
    an effect would need every function twice, and a test can use real files through
    `File.temporary`. Code that should not know about files defines its own effect, as
    `UsersRepository` does.
26. `Clock`, `Random` and `Log` are effects because a test cannot otherwise control or see them.
27. `Clock` is the wall clock, and only `now`. Waiting is `Task.sleep`, and `Task.timeout` is not
    affected when the clock is set.
28. `Time` has no calendar dates and no time zones other than UTC in `format`; for those, import Go's
    `time`.
29. `Random.run` is always the secure source, so no one has to choose. `Random.pick` returns an
    `Option`, while `Test.oneOf` takes the first value apart, because its values are written out.
30. `Log` entries carry text values only, written under `values` so that none can hide the time.
    The levels are functions; `Log.write` is for handlers.
31. `Bench.measure` lets the action use `Go` and `Async`, since benchmarks are never cached.
32. A `Duration` has no JSON form, since services disagree on the unit; an `Instant` is RFC 3339.

## Decided

The owner's rulings of 2026-12-22, all as recommended:

1. `Option` in JSON: `Some(x)` is `x`, `None` is `null`, a missing field decodes to `None`.
2. Time has a module, `Time`, with the effect `Clock`; `Task` takes a `Duration`.
3. Files have a module, `File`, failing with `FileError`.
4. Parsing returns an `Option` when there is one thing to say, and uses `Fail` when the reason
   matters.
5. There is one `Array.sort`, and it takes a key.
6. Ranges leave out their end.
7. `Json.encode` is pure; NaN and the infinities are `null`.
8. `Chan.send` returns whether the value was sent.
9. `Task.all` takes the items, a stated limit and the work.
10. Loops go through the class, `Foldable.fold(items, ...)`.
11. The first SIGINT or SIGTERM cancels `main`'s scope when it requires `Async`; the second ends the
    process.
12. Random numbers have a module, `Random`, an effect with a system and a seeded handler.
13. Environment variables are `Process.variable`, and the console is in `Process`.
14. Logging has a module, `Log`, an effect.
15. Regular expressions are a wrapper library, not part of `Std`.
16. `Bytes` and `Go.Bytes` are two types, converted by copying.
17. There is no module `Lazy`; `lazy` and `force` are in the prelude.
18. An empty collection is `Empty.empty()`.
19. A benchmark is a function that requires `Bench`.
20. Written JSON instances use the `Json` tree; derived ones may read the text directly.
21. Making a Go fixed-size array is decided with stage 4; reading one is `Go.fixedToArray`.

Approved with them: `Monad.bind` becomes `flatMap`, and the conversions of `Std.Go` are the generic
ones that require `Go`.

## Order of building

Rows 1, 3 and 7 are built, and with row 1 `Array` and the slices, pointers and `Int` of `Go`. "Now" for the others
means the checker has what the file needs. Each row is one engineer's, and no file is in two rows. Natives go in a runtime file per
module, so rows do not meet there either.

| Row | Files, in order | Starts | Now | Waits |
|---|---|---|---|---|
| 1 | `Prelude`, with the renames in `std/`, `examples/` and `tests/` | First, alone | Effects, `Option`, `Result`, classes, instances for the built-in types, `mapError`, `orFail`, `Secret`, `lazy` and `force`, `using` for failure, abort and crash; all built | Derived `Eq`, `Ord`, `Show`, `Hash`: derivation. `Eq` and the like for `Ordering` and for tuples of more than two: derivation. `Hash` of the number types beyond `Int32` and of `Char`. `using` under cancellation: concurrency. `Bench`: its runner, stage 7 |
| 2 | `String`, `Char`, `Bytes` | After 1 | Most of `String` | `Char`, and in `String` `get`, `toArray`, `fromArray`, `padStart`, `padEnd`: `Char`. `Bytes` and `String.fromBytes`: `UInt8` |
| 3 | `Map`, `Set`, `SortedMap`, `SortedSet` | After 1 | Built; how they work is in `doc/collections.md` | Nothing |
| 4 | `Int`, `Int32`, `Float`, `Bits`, then the other number modules | After 1 | `Int`, `Int32`, `Float` and `Bits` for `Int` and `Int32` | The rest: number types; `Int.fromChar`: `Char` |
| 5 | `Time`, `Process`, `Debug`, `Random`, `File` | After 1 | All but what is on the right; `File.info` follows `Time` | `File.readBytes` and `writeBytes`: `Bytes`. The release-build error of `Debug`: release builds. Signals: concurrency |
| 6 | `Go` | After 1 | Built: `errorMessage`, `ptr`, `deref`, `fromInt`, `toInt`, text and bytes, slices | Maps: the emitter cannot write a Go map whose key type is a variable. `toBytes`, `fromBytes`: `Bytes`. `UInt`, `Complex`, fixed-size arrays, `nil`, `optional`, `update`: stage 4 |
| 7 | `Json`, then `Log` | After 3 and `Time` | Built | Reading a derived type straight from the text, without the tree |
| 8 | `Test` | After 3, `Time` and `Bytes` | Generators and `forAll` for types with a written instance | `Arbitrary` for declared types: derivation. `--seed`: stage 7 |
| 9 | `Task`, `Chan` | After `Time` | Nothing | Concurrency, stage 5 |

Rows 2 to 6 can run side by side. What unblocks most is, in order: `Char` and the number types
(rows 2, 4, 5, 6, 8), then derivation (1, 7, 8), then concurrency (1, 5, 9). Of the samples, `Slug`
needs `Char` and row 8, `Orders` derivation, and `WordCount` row 9; all three also need string
interpolation.
