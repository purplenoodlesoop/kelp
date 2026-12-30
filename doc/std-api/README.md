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
| `Prelude` | 15 | Effects, `Option`, `Result`, `Lazy`, `Secret`, `Bench`, 15 classes, the few bare functions | Kelp. Native: `State`, `using`, what `lazy` remembers, `unreachable`, the operations of built-in types, `Fractional` included |
| `Array` | 20 | Immutable sequences | Kelp on natives for length, reading, slicing, building; the sort is a native that takes a comparing function |
| `Map` | 13 | Hash map in insertion order | Kelp on one native array primitive |
| `SortedMap` | 15 | Map ordered by key | Kelp |
| `Set` | 11 | Hash set in insertion order | Kelp, on `Map` |
| `SortedSet` | 14 | Set ordered by item | Kelp, on `SortedMap` |
| `String` | 26 | Text, counted in characters | Go: `strings`, `unicode/utf8`. Native where Go returns a slice (`split`, `toArray`). Kelp: the rest |
| `Char` | 8 | Single characters | Go: `unicode` |
| `Bytes` | 13 | Immutable bytes, searched and cut without copying | Go: `bytes` |
| `Int` | 11 | Parsing, safe division, conversions to `Int` | Go: `strconv`. Native: conversions. Kelp: division |
| `Int8` `Int16` `Int32` `UInt8` `UInt16` `UInt32` | 3 each | Conversion from `Int`, safe division | As `Int` |
| `UInt64` | 4 | The same, and parsing | As `Int` |
| `Float` | 7 | Parsing, formatting, conversions, `nan`, `infinity` | Go: `strconv`, `math` |
| `Float32` | 1 | Conversion from `Float` | Native |
| `Math` | 15 | Logarithms and angles of `Float` | Native: Go's `math` |
| `Bits` | 0 | The class `Bits`, 7 methods | Native |
| `Json` | 7 | `decode`, `encode`, options, the `Json` tree, 3 classes | Kelp. Native: reading tokens. Go: `strconv` for numbers |
| `Task` | 12 | Scopes, tasks, timeouts, isolation | Native: `scope`, `spawn`, `await`, `attempt`, `sleep`, `withContext`. Kelp: `all`, `race`, `timeout`, `start`. Go: `context` |
| `Chan` | 9 | Channels and `select` | Native; Kelp: `forEach` |
| `Test` | 5 | Property testing | Kelp. Native: the seed |
| `Process` | 7 | Arguments, environment variables, console, exit | Go: `os`, `bufio` |
| `Debug` | 1 | `log` | Native |
| `Go` | 32 | Pointers, nil, and Go's numbers, bytes, slices, maps, arrays | Native; `update`, `nil` and `optional` are known to the compiler |
| `Time` | 31 | `Duration`, `Instant`, `Date`, `Weekday`, `Zone`, the effect `Clock` and a limit that goes by it | Go: `time` for the clock, RFC 3339 and zones. Native: the limit. Kelp: the rest |
| `File` | 14 | Reading, writing, listing, removing, `FileError` | Go: `os`. Kelp: errors, `temporary` |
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
  `Process.readLine`, `Chan.receive`, `Task.sleep`, `Time.runClock`. Reading a file ends by itself and does not.
- A row counts `Go` and `Async` once, so a function that requires one of them and also runs the
  caller's function names it once: `a runClock[Go, Async, r](a fn[Clock, r]() action)`. `Fail` counts every
  time, so `mapError` and `File.temporary` name it in both places.
- The handler that runs an effect for real is `run` in its module, `Random.run`, `Log.run`, and
  `Time.runClock` for `Clock`. A test handles the effect with a `match`, or with
  `Random.runSeeded` and `Time.runClockFrom`. `Random.runSeeded` requires `Test`: what it gives can be
  worked out from the seed, and must not become the key of a program.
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
    limit is 512; the naming policy is a function and covers fields and variants; object keys are
    types with an instance of `Textual`; `Bytes` has no JSON form, since several are common. A `UInt64`
    beyond the largest `Int` is text, half a surrogate pair reads as U+FFFD, and of two fields of
    one name the last counts. An error quotes what it found, except inside a `Secret`.
22. `Secret` has only `Show`, and decoding from JSON for configuration.
23. `FromJson.whenMissing` is what lets a missing field be `None`: only `Option` defines it. Its
    counterpart is `ToJson.isLeftOut`, for the option `nones = LeftOut`. That is for fields alone,
    where a missing one reads as the same value: an entry of a `Map` or an item of an array would be
    lost, and what a nameless field holds would be missing.
24. The parts derivation is written with (`Record`, `Field`, `Variants`, `Known` and so on) are in
    `Prelude.kelp`; SPEC.md section 8 shows how they are used.
25. `File` functions require `Go`, not an effect of their own. An operation cannot require `Fail`, so
    an effect would need every function twice, and a test can use real files through
    `File.temporary`. Code that should not know about files defines its own effect, as
    `UsersRepository` does.
26. `Clock`, `Random` and `Log` are effects because a test cannot otherwise control or see them.
27. `Clock` is the wall clock, `now` and `sleep`. A program that waits with `Clock.sleep` can be tested
    without waiting: under `Time.runClockFrom` a sleep moves `now` on and returns. `Task.sleep` stays
    for code that is about real time. `Task.timeout` goes by the real time under any handler and is
    not affected when the clock is set: it limits work that is under way, and how long that takes no
    clock of a test can say. `Time.timeout` is the limit that does go by the handled clock. `Clock.sleep` is an operation, so its caller needs no `Async`;
    `runClock` does, since it waits.
28. `Time` has calendar days, `Date`, with their `Weekday`, and zones to place them in; it has no months or years to add
    and no time of day of its own. `format` writes UTC and `formatIn` the time in a zone; for other
    forms, import Go's `time`.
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
8. `Chan.send` returns nothing, and `Chan.offer` whether the value was sent (changed 2026-12-23).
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
20. Written JSON instances use the `Json` tree; derived ones read and write the text directly.
21. Making a Go fixed-size array is decided with stage 4; reading one is `Go.fixedToArray`.

Approved with them: `Monad.bind` becomes `flatMap`, and the conversions of `Std.Go` are the generic
ones that require `Go`.

## Order of building

"Now" says what is built, "Waits" what is left and what it waits for. Each row was one engineer's,
and no file is in two rows. Natives go in a runtime file per module.

| Row | Files, in order | Starts | Now | Waits |
|---|---|---|---|---|
| 1 | `Prelude`, with the renames in `std/`, `examples/` and `tests/` | First, alone | Built: effects, `Option`, `Result`, classes, instances for the built-in types, `mapError`, `orFail`, `Secret`, `lazy` and `force`, `using` for failure, abort and crash, `Bench` | Nothing |
| 2 | `String`, `Char`, `Bytes` | After 1 | Built | Nothing |
| 3 | `Map`, `Set`, `SortedMap`, `SortedSet` | After 1 | Built; how they work is in `doc/collections.md` | Nothing |
| 4 | `Int`, `Int32`, `Float`, `Bits`, then the other number modules | After 1 | Built | Nothing |
| 5 | `Time`, `Process`, `Debug`, `Random`, `File` | After 1 | Built | The release-build error of `Debug`: release builds |
| 6 | `Go` | After 1 | Built | Nothing |
| 7 | `Json`, then `Log` | After 3 and `Time` | Built | |
| 8 | `Test` | After 3, `Time` and `Bytes` | Built: generators and `forAll` for types with a written instance, `--seed` | Nothing |
| 9 | `Task`, `Chan` | After `Time` | Built | Nothing |
33. `Textual` says how a type is written as a text. A type with an instance keeps functions of its own,
    `Int.parse`, `Time.parse`, `Ip.format`, and those are what ordinary code calls, since they say
    what they read. `Textual.parse` and `Textual.toText` are for libraries and code for any type:
    JSON, columns, options, fields of messages. One is made of the other, never a second time, and
    tests/wrappers/TextualTest.kelp holds every type to the law and to the equality of both.
34. `Binary`, in `Std.Bytes`, is the same for types that are bytes of their own, such as a public key:
    `fromBytes` and `toBytes`. Fields of messages use it.
