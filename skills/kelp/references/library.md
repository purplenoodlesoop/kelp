# The standard library

`kelp doc Std.<Module>` prints every signature with its documentation. Read it
before using a module for the first time; these lists are only an index.

Import a module to call it (`import Std.Array`, then `Array.length`). `Int` and
`String` the types need no import, their modules do. A module's own types are
imported by name: `import Std.Time (Clock, Instant, Duration)`,
`import Std.File (FileError)`, `import Std.Bytes (Bytes)`,
`import Std.Test (Arbitrary, Generator)`.

## Prelude, `Std.Prelude` (no import)

- `Option<a> = None | Some(a)`, `Result<e, a> = Err(e) | Ok(a)`,
  `Ordering = Less | Equal | Greater`, `Byte = UInt8`.
- `fail`, `try`, `mapError`, `orFail`, `getOr`, `unreachable`, `runState`,
  `using`, `lazy`, `force`, `secret`, `expose` (a `Secret<a>` shows as `***`).
- Effects `Go`, `Async`, `Fail<e>`, `State<s>`, `Test`, `Bench`.
- Classes, always used as `Class.method`: `Functor.map`, `Monad.flatMap`,
  `Foldable.fold`, `Foldable.forEach`, `Foldable.any`, `Foldable.all`,
  `Foldable.find`, `Foldable.sum`, `Traversable.traverse`, `Ord.compare`,
  `Ord.min`, `Ord.max`, `Show.show`, `Num.abs`, `Bounded.minimum`,
  `Bounded.maximum`, `Empty.empty`, `Fractional.round`.

There are no `Option` or `Result` modules: use `match`, `getOr`, `orFail`,
`Functor.map` and `Monad.flatMap`.

## Collections and text

- `Std.Array`, immutable: `Array.length`, `Array.isEmpty`, `Array.get`,
  `Array.last`, `Array.set`, `Array.slice`, `Array.contains`,
  `Array.findIndex`, `Array.filter`, `Array.filterMap`, `Array.reverse`,
  `Array.sort` (by a key: `Array.sort(users, (u) -> u.age)`), `Array.minimum`,
  `Array.maximum`, `Array.zip`, `Array.indexed`, `Array.chunk`, `Array.range`
  (end left out), `Array.repeat`. Join with `++`, map with `Functor.map`.
- `Std.String`, counts characters: `String.length`, `String.isEmpty`,
  `String.get`, `String.slice`, `String.toArray`, `String.fromArray`,
  `String.fromBytes`, `String.contains`, `String.startsWith`,
  `String.endsWith`, `String.stripPrefix`, `String.stripSuffix`,
  `String.split`, `String.splitOnce`, `String.lines`, `String.words`,
  `String.join`, `String.replace`, `String.trim`, `String.toUpper`,
  `String.toLower`, `String.repeat`, `String.padStart`, `String.padEnd`.
- `Std.Char`: `Char.fromInt`, `Char.isLetter`, `Char.isDigit`, `Char.isSpace`,
  `Char.isUpper`, `Char.isLower`, `Char.toUpper`, `Char.toLower`.
- `Std.Bytes`: `Bytes.fromString`, `Bytes.fromArray`, `Bytes.toArray`,
  `Bytes.length`, `Bytes.isEmpty`, `Bytes.get`, `Bytes.slice`.

- `Std.Map` (insertion order, hashed) and `Std.SortedMap` (key order):
  `Map.fromArray`, `Map.groupBy`, `Map.toArray`, `Map.keys`, `Map.values`,
  `Map.length`, `Map.isEmpty`, `Map.get`, `Map.contains`, `Map.insert`,
  `Map.remove`, `Map.update` (an `Option` in, an `Option` out), `Map.filter`;
  `SortedMap.first`, `SortedMap.last`, `SortedMap.slice` besides. `++` joins,
  the right side winning; `Functor.map` changes values, `Foldable` goes through
  them.
- `Std.Set` and `Std.SortedSet`: `Set.fromArray`, `Set.toArray`, `Set.length`,
  `Set.isEmpty`, `Set.contains`, `Set.insert`, `Set.remove`, `Set.filter`,
  `Set.intersection`, `Set.difference`, `Set.isSubset`; union is `++`.
  `SortedSet.first`, `SortedSet.last`, `SortedSet.slice` besides.
- An empty one is `Empty.empty()`.

## Numbers

- `Std.Int`: `Int.parse`, `Int.divide`, `Int.remainder`, `Int.fromInt32`
  and the other widenings, `Int.fromUInt64`, `Int.fromChar`.
- `Std.Float`: `Float.parse`, `Float.format`, `Float.fromInt`,
  `Float.truncate`, `Float.nan`, `Float.infinity`, `Float.fromFloat32`.
- `Std.Int8`, `Std.Int16`, `Std.Int32`, `Std.UInt8`, `Std.UInt16`,
  `Std.UInt32`, `Std.UInt64`: `fromInt` (an `Option`), `divide`, `remainder`;
  `Std.UInt64` also `parse`.
- `Std.Float32`: `Float32.fromFloat`.
- `Std.Bits`, after `import Std.Bits (Bits)`: `Bits.and`, `Bits.or`,
  `Bits.xor`, `Bits.not`, `Bits.shiftLeft`, `Bits.shiftRight`,
  `Bits.countOnes`.

## The outside world

- `Std.Process`: `Process.arguments`, `Process.variable` (environment),
  `Process.print`, `Process.printError`, `Process.readLine` and `Process.readAll`
  (these two need `Async` too),
  `Process.exit`.
- `Std.File` (`File.read` is for UTF-8 text, `File.readBytes` and
  `File.writeBytes` for the rest; `File.info` follows links), needs `Go` and
  `Fail<FileError>`: `File.readBytes`, `File.writeBytes`, `File.read`, `File.write`,
  `File.append`, `File.replace` (never half written), `File.writePrivate` and
  `File.createPrivateFolder` (only the owner can read, for keys), `File.list`, `File.info`, `File.createFolder`, `File.remove`,
  `File.temporary`, `File.errorMessage`.
- `Std.Time`, after `import Std.Time (Clock)`: `Clock.now()`, handled by
  `Time.runClock`; `Time.milliseconds`, `Time.seconds`, `Time.minutes`,
  `Time.hours`, `Time.toMilliseconds`, `Time.elapsed`, `Time.add`,
  `Time.parse`, `Time.format`, `Time.fromUnix`, `Time.toUnix`.
- `Std.Random`, after `import Std.Random (Random)`: `Random.between(1, 7)`
  (end left out) and `Random.fraction()`, handled by `Random.run` or
  `Random.runSeeded`; `Random.pick`, `Random.shuffle`.
- `Std.Debug`: `Debug.log(value)` prints a value and returns it.
- `Std.Test`: `Test.forAll`, `Test.forAllWith`, `Test.between`, `Test.oneOf`,
  `Test.arrayOf`, the class `Arbitrary`.
- `Std.Go`: Go's pointers, slices, bytes and `Go.Error` (`references/go.md`).

## Maps and sets

`Std.Map` and `Std.Set` are persistent and iterate in insertion order;
`Std.SortedMap` and `Std.SortedSet` in key order.

```kelp
import Std.Array
import Std.Map (Map)

type UserId(Int)

Map<String, Int> counts(Array<String> words) {
  Foldable.fold(words, Empty.empty(), (seen, word) ->
    Map.update(seen, word, (old) -> Some(getOr(old, 0) + 1))
  )
}

counting[Test]() {
  seen = counts(["b", "a", "b"])
  Test.assertEqual(Some(2), Map.get(seen, "b"))
  Test.assertEqual(["b", "a"], Map.keys(seen))
  names = Map.insert(Empty.empty(), UserId(1), "Ann")
  Test.assert(Map.contains(names, UserId(1)))
}
```

## Tasks, JSON, logging

- `Std.Task`, needs `Async`: `Task.scope`, `Task.spawn`, `Task.await`,
  `Task.all`, `Task.race`, `Task.timeout`, `Task.sleep`, `Task.attempt`,
  `Task.withContext` (`concurrency.md`).
- `Std.Chan`: `Chan.make`, `Chan.send`, `Chan.receive`, `Chan.close`,
  `Chan.forEach`, `Chan.select`, `Chan.onReceive`, `Chan.onSend`,
  `Chan.onTimeout`.
- `Std.Json`: `Json.encode`, `Json.decode`, `Json.encodeWith`,
  `Json.decodeWith`, `Json.defaults`, `Json.snakeCase`, `Json.errorMessage`
  (`json-and-log.md`).
- `Std.Log`, after `import Std.Log (Log)`: `Log.info`, `Log.debug`,
  `Log.warning`, `Log.error`, handled by `Log.run`.

## A sample

```kelp
import Std.Array
import Std.File (FileError)
import Std.Int
import Std.Process
import Std.String

// The pure part: text in, text out.
String report(String text) {
  amounts = String.lines(text) |> Array.filterMap(Int.parse)
  "${Array.length(amounts)} amounts, ${Foldable.sum(amounts)} in total"
}

main[Go]() {
  match Array.get(Process.arguments(), 0) {
    None -> Process.printError("usage: report <file>"),
    Some(path) -> match File.read(path) {
      Fail.raise(error) -> abort Process.printError(File.errorMessage(error)),
      else text -> Process.print(report(text))
    }
  }
}

reports[Test]() {
  Test.assertEqual("2 amounts, 5 in total", report("2\nx\n3\n"))
}

files[Test, Go]() {
  written = try(() -> File.temporary((folder) -> {
    File.write(folder ++ "/a", "1\n")
    report(File.read(folder ++ "/a"))
  }))
  Test.assertEqual(Ok("1 amounts, 1 in total"), written)
}
```
