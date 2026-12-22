# Standard library API, draft

Signatures and documentation only; nothing here is built. It follows section 16 of `SPEC.md` and
waits for the owner's approval before stage 3. Each file is one module of `Std`, and `samples/`
holds three programs written only against it.

## Modules

"Count" is functions and constants, without class methods and effect operations. "Made of" says how
a module is meant to be built; Go functions are wrapped where the purity rule allows, and a native is
a small runtime function where neither Kelp nor a wrapper can do it.

| Module | Count | What it holds | Made of |
|---|---|---|---|
| `Prelude` | 12 | Effects, `Option`, `Result`, `Lazy`, `Secret`, 15 classes, the few bare functions | Kelp. Native: `State`, `using`, `lazy`, `force`, `unreachable`, arithmetic and comparison of built-in types. Go: `math` for `Fractional` |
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
| `Task` | 9 | Scopes, tasks, timeouts, isolation | Native: `scope`, `spawn`, `await`, `attempt`, `sleep`, `withContext`. Kelp: `all`, `race`, `timeout` |
| `Chan` | 8 | Channels and `select` | Native; Kelp: `forEach` |
| `Test` | 5 | Property testing | Kelp. Native: the seed |
| `Process` | 6 | Arguments, console, exit | Go: `os`, `bufio` |
| `Debug` | 1 | `log` | Native |
| `Go` | 32 | Pointers, nil, and Go's numbers, bytes, slices, maps, arrays | Native; `update`, `nil` and `optional` are known to the compiler |
| `Lazy` | 0 | Nothing (question 17) | |

## Conventions

- The subject comes first. A function that runs an action takes the action last.
- One idea has one name everywhere: `length`, `isEmpty`, `get`, `contains`, `insert`, `remove`,
  `update`, `filter`, `slice`, `first`, `last`, `fromArray`, `toArray`, `parse`, `format`,
  `errorMessage`, `forEach`.
- A range is `start` and `end`, the start included and the end not (question 6).
- Missing gives `Option`. Positions outside a range are cut to it, never an error.
- `parse` gives an `Option`; what can fail for several reasons uses `Fail` with an error type
  (question 4).
- `...With` is the same function with its settings stated: `Json.decodeWith`, `Test.forAllWith`.
- A conversion is in the module of the type it makes: `Int.fromChar`, `String.fromBytes`.
- A function that takes a function names a row variable, unless it must be pure.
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
9. Maps and sets are equal whatever their order. `Map` mixes a seed per process into its hashes
   against crafted keys; insertion order keeps that invisible.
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
18. The effect `Test` is in the prelude and `forAll` in `Std.Test`; both are written `Test.name`.
19. A property reports its failing value by structure, like `assertEqual`, so functions can be
    inputs.
20. Everything in `Go` that touches a slice, map or byte slice requires `Go`, the conversions
    included, because Go code may change them. The older `intsToArray`, `arrayToInts`,
    `stringsToSlice`, `intToInt64` and `int64ToInt` are replaced by the generic ones, `Go.toInt` and
    `Go.fromInt`.
21. JSON: a variant without fields is its name, `"Free"`; unknown fields are ignored; the depth
    limit is 512; the naming policy is a function and covers fields and variants; object keys go
    through the class `JsonKey`; `Bytes` has no JSON form, since several are common.
22. `Secret` has only `Show`, and decoding from JSON for configuration.
23. The parts derivation is written with (`Record`, `Field`, `Variants`, `Known` and so on) belong
    to stage 2 and are not drafted.

## Questions for the owner

There are 21, more than the 15 aimed at: six ask for a home for something section 16 leaves out.

1. **How is an `Option` written in JSON?** Section 8 gives `Some(1)` as `{"Some": 1}`, so an
   optional field would read `{"nickname": {"Some": "Al"}}`, which no other system sends.
   Recommendation: `Some(x)` is `x`, `None` is `null`, and a missing field decodes to `None`; the
   sample in section 8 uses another type.
   ```
   type User(String id, Option<String> nickname)
   // {"id": "1", "nickname": "Al"}, {"id": "1", "nickname": null} and {"id": "1"} all decode
   ```
2. **Does time get a module?** `Task.timeout` and `Task.sleep` take milliseconds as an `Int` today,
   and nothing gives the current time. Recommendation: yes, `Std.Time` with `Duration`, `Instant`,
   parsing and formatting of RFC 3339, and an effect `Clock` that tests can handle; `Task` then takes
   a `Duration`.
   ```
   Task.timeout(Time.seconds(5), () -> load(id))
   now = Clock.now()
   ```
3. **Do files get a module?** Go's `os` works but gives `Go.Error`, `Go.Bytes` and nil checks in
   every small tool; the sample tool reads standard input for this reason. Recommendation: yes,
   `Std.File` with reading, writing, listing and removing, failing with a `FileError`.
   ```
   text = File.read("orders.json")        // [Go, Fail<FileError>]
   ```
4. **`Option` or `Fail` for parsing?** Recommendation: `Option` when there is only one thing to say,
   "it is not a number", and `Fail` when the reason matters, as in JSON. `orFail` joins them.
   ```
   port = Int.parse(text) |> orFail(BadPort(text))
   ```
5. **One `Array.sort`, always with a key?** Recommendation: yes. A second function without a key
   would save `(name) -> name`, and a tuple as key covers sorting by several things.
   ```
   Array.sort(users, (user) -> (-user.score, user.name))
   Array.sort(names, (name) -> name)
   ```
6. **Does `Array.range(1, 10)` include 10?** Section 14 names it without saying. Recommendation: no;
   every range in the library leaves its end out, so `range(0, length)` is every position.
7. **Can `Json.encode` fail?** Section 16 reads as if both directions have `Fail<JsonError>`; only
   NaN and the infinities can cause it, and every request handler then carries the error.
   Recommendation: `encode` is pure and writes those as `null`, as JavaScript does.
8. **What does sending on a closed channel do?** Go panics, and section 15 does not list that as a
   crash. Recommendation: `Chan.send` returns whether the value was sent, as `receive` returns
   `None`; ignoring it is written `_ = Chan.send(...)`.
   ```
   if Chan.send(lines, line) { readInto(lines) }
   ```
9. **What shape has `Task.all`?** Recommendation: a function over items with a limit that must be
   stated, so nobody starts ten thousand requests by accident. A few different things are spawned one
   by one.
   ```
   pages = Task.all(urls, 8, (url) -> fetch(url))
   ```
10. **Is `Foldable.fold(items, ...)` how loops should read?** The rule against second copies forces
    the class name for `fold`, `forEach`, `any`, `all`, `find` and `sum`, while `Array.filter` and
    `Array.sort` keep the module. Recommendation: keep it; the rule is worth more than the few
    letters.
    ```
    Foldable.forEach(users, (user) -> notify(user))
    ```
11. **How does a service stop on SIGTERM?** Nothing says so, and Go's default skips `using`.
    Recommendation: the runtime cancels `main`'s scope on the first SIGINT or SIGTERM when `main`
    requires `Async`, so cleanup runs; a second signal ends the process. No API.
12. **Do random numbers get a module?** Property tests have their own. Recommendation: yes,
    `Std.Random`, an effect with a handler from the system and one from a seed, so code that uses it
    can be tested.
    ```
    Random.between(1, 7)                   // [Random]
    ```
13. **Where do environment variables go?** Recommendation: `Process`, beside the arguments. The
    console functions (`print`, `printError`, `readLine`, `readAll`) were put there too, because every
    example had its own `say`; confirm both.
    ```
    port = getOr(Process.variable("PORT"), "8080")
    ```
14. **Does logging get a module?** Libraries in `lib/` need one to share. Recommendation: yes,
    `Std.Log`, an effect with levels and named values, whose usual handler writes JSON lines to
    standard error.
    ```
    Log.info("order placed", [("order", order.id)])
    ```
15. **Do regular expressions get a module?** `splitOnce`, `stripPrefix` and `words` cover commands
    and simple formats. Recommendation: not in `Std`; a `Lib.Regex` when a rewrite needs it.
16. **Are `Bytes` and `Go.Bytes` one type?** One is immutable and the other is not, but the
    `Io.Writer` sample in section 9 calls `Bytes.length` on what Go passes in. Recommendation: two
    types, converted by copying, and the sample is corrected.
    ```
    Io.Writer(Write = (bytes) -> Bytes.length(Go.toBytes(bytes)))
    ```
17. **Is there a module `Lazy`?** Section 16 lists it, but `lazy` and `force` are written bare, which
    puts them and the type in the prelude, and nothing is left. Recommendation: remove it from the
    list.
18. **Is `Empty.empty()` how an empty map is written?** A constant `Map.empty` would be a second copy
    of a method. Recommendation: keep `Empty.empty()`.
    ```
    (_, counts) = runState(Empty.empty(), () -> countAll(lines))
    ```
19. **How is a benchmark declared?** `kelp bench` exists, but nothing says what it runs.
    Recommendation: an effect `Bench` like `Test`; a function without parameters that requires it is
    a benchmark.
    ```
    sortsUsers[Bench]() { Bench.measure(() -> Array.sort(users, (user) -> user.name)) }
    ```
20. **How is JSON decoded fast?** Written instances go through a `Json` tree, which is simple but
    allocates, and the target is 1.5 times Go. Recommendation: keep the tree for written instances,
    and let derived ones read the text directly if the benchmark asks for it; the API stays the same.
21. **How is a Go fixed-size array made?** `Go.Array<T>` does not carry its size, so Kelp can read
    one (`Go.fixedToArray`) but not make one. Recommendation: decide with stage 4, where the compiler
    can take the size from the Go parameter it is passed to.
