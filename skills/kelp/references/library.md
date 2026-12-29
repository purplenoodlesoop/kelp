# The standard library

Which module has what you need. `nix build .#doc` writes its signatures and documentation into
`result/Std.<Module>.txt`; these lists are only an index.

What takes a value of the module's type first is called after a dot and needs no import:
`xs.length()`, `text.trim()`. For the rest import the module: `import Std.Array`, then
`Array.range(0, 3)`. A module's own types are imported by name: `import Std.Time (Clock, Instant, Duration, Date)`,
`import Std.File (FileError)`, `import Std.Bytes (Bytes)`,
`import Std.Map (Map)`, `import Std.Chan (Chan)`,
`import Std.Test (Arbitrary, Generator)`. That import also gives the module's
functions.

## Prelude, `Std.Prelude` (no import)

- `Option<a> = None | Some(a)`, `Result<e, a> = Err(e) | Ok(a)`,
  `Ordering = Less | Equal | Greater`, `Byte = UInt8`.
- `fail`, `try`, `mapError`, `orFail`, `orRaise` (a `Result` back into a failure),
  `toOption` (a `Result` without its error), `getOr`, `require` and `orEnd` (`style.md`), `unreachable`, `runState`,
  `using`, `finally`, `lazy`, `force`, `secret`, `expose` (a `Secret<a>` shows as `***`).
- Effects `Go`, `Async`, `Fail<e>`, `State<s>`, `Test`, `Bench`.
- Classes, whose methods are called after a dot, `xs.map(f)`: `Functor.map`, `Monad.flatMap`,
  `Foldable.fold`, `Foldable.forEach`, `Foldable.any`, `Foldable.all`,
  `Foldable.find`, `Foldable.sum`, `Traversable.traverse`, `Ord.compare`,
  `Ord.min`, `Ord.max`, `Show.show`, `Num.abs`, `Bounded.minimum`,
  `Bounded.maximum`, `Empty.empty`, `Fractional.round`, `Fractional.floor`,
  `Fractional.squareRoot`, `Fractional.power`, `Hash.hash`, `Applicative.pure`. Those that
  take no value first are called through the class: `Empty.empty()`, `Bounded.maximum()`;
  `Num`, `Integral`, `Append` (`++`) and `Eq` are behind the operators. To write an
  instance, the methods are `Eq.eq`, `Ord.compare`, `Show.show`, `Hash.hash` and
  `Empty.empty`; the rest have defaults or are in `result/Std.Prelude.txt`.

There are no `Option` or `Result` modules: use `match`, `option.getOr(other)`,
`option.orFail(error)`, `option.map(f)` and `option.flatMap(f)`.

## Collections and text

- `Std.Array`, immutable: `Array.length`, `Array.isEmpty`, `Array.get`,
  `Array.last`, `Array.set`, `Array.slice`, `Array.copy`, `Array.contains`, `Array.count`,
  `Array.findIndex`, `Array.filter`, `Array.filterMap`, `Array.reverse`,
  `Array.sort` (by a key, smallest first: `users.sort((u) ->
  (Descending(u.age), u.name))` puts the oldest first, after
  `import Std.Array (Descending)`), `Array.minimum`,
  `Array.maximum`, `Array.zip`, `Array.indexed`, `Array.chunk`, `Array.range`
  (end left out), `Array.repeat`. Join with `++`, map with `xs.map(f)`.
- `Std.String`, counts characters: `String.length`, `String.isEmpty`,
  `String.get`, `String.slice`, `String.copy`, `String.toArray`, `String.fromArray`,
  `String.fromBytes`, `String.fromBytesLossy`, `String.contains`, `String.startsWith`,
  `String.endsWith`, `String.stripPrefix`, `String.stripSuffix`,
  `String.split`, `String.splitOnce`, `String.lines`, `String.words`,
  `String.join`, `String.replace`, `String.trim`, `String.toUpper`,
  `String.toLower`, `String.repeat`, `String.padStart`, `String.padEnd`.
- `Std.Char`: `Char.fromInt`, `Char.isLetter`, `Char.isDigit`, `Char.isSpace`,
  `Char.isUpper`, `Char.isLower`, `Char.toUpper`, `Char.toLower`.
- `Std.Bytes`: `Bytes.fromString`, `Bytes.fromArray`, `Bytes.toArray`,
  `Bytes.length`, `Bytes.isEmpty`, `Bytes.get`, `Bytes.slice`, `Bytes.copy`, `Bytes.lines`, `Bytes.contains`,
  `Bytes.startsWith`, `Bytes.findIndex` (of a part, from a position on), `Bytes.findLastIndex`.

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
  `Std.UInt64` also `parse`. A smaller type that always fits converts directly:
  `UInt32.fromUInt16`, `Int32.fromInt8`, `Float.fromInt32`.
- `Std.Float32`: `Float32.fromFloat`.
- `Std.Math`: `Math.pi`, `Math.sine`, `Math.arcTangent2(y, x)`, `Math.radians`, `Math.logarithm`,
  `Math.exponential` and so on. Roots and powers are `Fractional`.
- `Std.Bits`, after `import Std.Bits (Bits)`: `Bits.and`, `Bits.or`,
  `Bits.xor`, `Bits.not`, `Bits.shiftLeft`, `Bits.shiftRight`,
  `Bits.countOnes`.

## The outside world

- `Std.Process`: `Process.arguments`, `Process.variable` (environment),
  `Process.print`, `Process.printError`, `Process.exit`; `Process.readLine`
  (`None` at the end) and `Process.readAll` wait for input, so they need `Async`
  besides `Go`: `main[Go, Async]()`.
- `Std.File` (`File.read` is for UTF-8 text, `File.readBytes` and
  `File.writeBytes` for the rest; `File.info` follows links, and `File.resolved` says where they lead), needs `Go` and
  `Fail<FileError>`: `File.readBytes`, `File.readPart`, `File.writeBytes`, `File.read`, `File.write`,
  `File.replace` (never half written: for state that must not be lost),
  `File.writePrivate`, `File.appendPrivate` and `File.createPrivateFolder` (only the owner can read:
  for keys), `File.append`, `File.list`, `File.info`, `File.createFolder`,
  `File.remove`, `File.temporary`, `File.errorMessage`. Setting other permissions, renaming,
  streaming and walking a tree are for a wrapper over Go's `os`.
- `Std.Time`, after `import Std.Time (Clock)`: `Clock.now()` and
  `Clock.sleep(duration)`, handled by `Time.runClock`, and in a test by
  `start.runClockFrom(action)`, where a sleep takes no time; a limit by that clock, `Time.timeout`; `Time.milliseconds`, `Time.seconds`, `Time.minutes`,
  `Time.hours`, `Time.toMilliseconds`, `Time.nanoseconds`, `Time.toNanoseconds`, `Time.elapsed`, `Time.add`,
  `Time.parse`, `Time.format`, `Time.fromUnix`, `Time.toUnix`. An `Instant` is a
  moment; a calendar day is a `Date`: `Time.parseDate` (`2026-12-22`),
  `Time.formatDate`, `Time.year`, `Time.month`, `Time.day`, `date.weekday()` (`Monday` to `Sunday`), `Time.addDays`, `Time.daysBetween`, `zone.today()`,
  `instant.dateIn(zone)`, `instant.formatIn(zone)`
  (`2026-12-22T18:30:00+02:00`), `date.at(hour, minute, zone)`, with
  `Time.utc`, `Time.zone("Europe/Kyiv")` (an `Option`) and `Time.localZone()`.
- `Std.Random`, after `import Std.Random (Random)`: `Random.between(1, 7)`
  (end left out) and `Random.fraction()`, handled by `Random.run` or
  `Random.runSeeded`; `Random.pick`, `Random.shuffle`.
- `Std.Debug`: `Debug.log(value)` prints a value and returns it.
- `Std.Test`: `Test.forAll`, `Test.forAllWith`,
  `Test.forAllOf` (values of a generator), `Test.between`, `Test.oneOf`,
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
  words.fold(Empty.empty(), (seen, word) -> seen.update(word, (old) -> Some(old.getOr(0) + 1)))
}

counting[Test]() {
  seen = counts(["b", "a", "b"])
  Test.assertEqual(Some(2), seen.get("b"))
  Test.assertEqual(["b", "a"], seen.keys())
  names = Map.insert(Empty.empty(), UserId(1), "Ann")
  Test.assert(names.contains(UserId(1)))
}
```

## Days

```kelp
import Std.Time (Clock, Date, Instant, Zone)

type Loan(String title, Date due)

/// Days are compared with `<`; a loan is late from the day after it is due.
Int daysLate[Clock](Loan loan, Zone zone) {
  loan.due.daysBetween(zone.today()).max(0)
}

aLoanIsLateFromTheNextDay[Test]() {
  loan = Loan(title = "Dune", due = day("2026-12-20"))
  lateOn = (String date) -> noonOn(day(date)).runClockFrom(() -> loan.daysLate(Time.utc))
  Test.assertEqual([0, 0, 2], ["2026-12-19", "2026-12-20", "2026-12-22"].map(lateOn))
}

Date day(String text) {
  match Time.parseDate(text) {
    Some(date) -> date,
    None -> unreachable("the test's day is wrong: ${text}")
  }
}

Instant noonOn(Date date) {
  match date.at(12, 0, Time.utc) {
    Some(noon) -> noon,
    None -> unreachable("noon is on every clock")
  }
}
```

## Tasks, JSON, logging

- `Std.Task`, needs `Async`: `Task.scope`, `Task.start`, `Task.spawn`, `Task.await`,
  `Task.all`, `Task.race`, `Task.timeout`, `Task.sleep`, `Task.attempt`,
  `Task.withContext` (`concurrency.md`).
- `Std.Chan`: `Chan.make`, `Chan.send`, `Chan.offer`, `Chan.receive`, `Chan.close`,
  `Chan.forEach`, `Chan.select`, `Chan.onReceive`, `Chan.onSend`,
  `Chan.onTimeout`.
- `Std.Json`: `Json.encode`, `Json.decode`, `Json.encodeWith`,
  `Json.decodeWith`, `Json.defaults`, `Json.snakeCase`, `Json.errorMessage`
  (`json-and-log.md`).
- `Std.Log`, after `import Std.Log (Log)`: `Log.info`, `Log.debug`,
  `Log.warning`, `Log.error`, handled by `Log.run`.

## A sample

```kelp
import Std.File (FileError)
import Std.Int
import Std.Process
import Std.String

// The pure part: text in, text out.
String report(String text) {
  amounts = text.lines().filterMap(Int.parse)
  "${amounts.length()} amounts, ${amounts.sum()} in total"
}

main[Go]() {
  match Process.arguments().get(0) {
    None -> Process.printError("usage: report <file>"),
    Some(path) -> match File.read(path) {
      Fail.raise(error) -> abort Process.printError(error.errorMessage()),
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
