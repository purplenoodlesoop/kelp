# What costs what

For code whose input can be large: a file, a list that grows, an answer from a server. *n* is
the length of what is asked. The times are of a release build on a laptop, to compare.

| | Constant, no copy | Goes through all of it | Makes a new one of *n* items |
|---|---|---|---|
| `Array` | `length`, `get`, `last`, `slice` | `contains`, `find`, `findIndex`, `minimum`, `count` | `++`, `set`, `reverse`, `map`, `filter`, `indexed`; `sort` a little more |
| `Map`, `Set` | `get`, `contains`, `length`, `insert`, `update`, `remove` | `fold` | `keys`, `values`, `toArray`, `fromArray` |
| `SortedMap`, `SortedSet` | `length`; nearly, as they grow with the logarithm: `get`, `insert`, `first`, `slice` | `fold` | as `Map` |
| `String` | `isEmpty`, `stripPrefix`, `startsWith`, `Bytes.fromString` | **`length`, `get`, `slice`**, `contains`, `String.fromBytes` | `++`, `replace`, `toArray`; `split` and `lines`: an array, but no text |
| `Bytes` | `length`, `get`, `slice`, `toArray` | `findIndex`, `contains`, `==` | `++`; `lines`: an array, but no bytes |

A constant step takes 2 to 10 ns, an insertion that keeps the old map 0.4 µs. Of 100,000
items `Array.set` takes 0.05 ms, `sort` 11 ms. Search is fast: 1 MB of `Bytes` or text in 0.35 ms.

## What you keep for long

A slice, a line, a piece of `split` and `String.fromBytes` share the whole they come from, and the
whole stays in memory as long as one of them lives. What a decoder builds, of JSON or Protocol
Buffers, is its own. Sharing is right for
what is used and forgotten. The sign to look for is a small part of something large that goes
**into a `State`, a `Map` or an array that lives on**: give it memory of its own, `line.copy()`,
`name.copy()`, `items.copy()`. Copy the part, never the whole.

## A step that is not constant, in a loop

is the one thing that makes a program unusably slow: 100,000 items are then 10,000,000,000
steps. Look for it in every `fold`, `map`, `filter` and recursion:

| Instead of | Write |
|---|---|
| `xs.filter((x) -> others.contains(x))`, others an array | a `Set` of the others, made before |
| `texts.fold("", (all, text) -> all ++ text)` | `String.join(texts, "")` |
| `xs.fold([], (all, x) -> all ++ [f(x)])` | `xs.map(f)`, `filterMap`, `flatMap` |
| `text.get(i)` or `text.slice(i, i + 1)` for each `i` | `text.toArray()` once, then `get`; or `split` |
| `xs.reverse().find(...)`, `keys().get(0)` for each item | once before the loop |
| `xs.sort(key).get(0)` | `xs.minimum(key)` |
| going through the items of a group for each item | `Map.groupBy` once |

`all ++ [x]` in a fold, or in the call by which a function calls itself, copies nothing: the array
grows where it is, also as a part of the value, `(all ++ [x], n + 1)`. In a fold the step has to be
written in place, and the append has to be what the step gives. `[x] ++ all`, and `++` in
`State.update`, copy at each step. `Map.insert` in a fold is good everywhere.

`nix run .#bench.<Module>` shows time and memory (`testing.md`). Measure two sizes, one ten times the
other: a hundred times as long is quadratic.

## A large text

Read a file once as `Bytes`. `lines()` copies nothing, `contains` throws out most lines before
anything is decoded, and `String.fromBytes` only checks.

**Decode to a type with the fields that you need, not to `Json`.** All of the text is checked, but the
rest is not built: two fields of 100 MB of JSON lines take 0.16 s and 25 MB of memory so, and
0.35 s and 300 MB as a tree of `Json`.

```kelp
import Std.Array
import Std.Bytes (Bytes)
import Std.Json (JsonError)
import Std.String

type Row(String id, Option<String> parent)

/// The rows that answer another one. A line that is no row is passed over.
Array<Row> answers(Bytes log) {
  mark = Bytes.fromString("\"parent\"")
  log.lines().filter((line) -> line.contains(mark)).filterMap(parse)
}

Option<Row> parse(Bytes line) {
  String.fromBytes(line).flatMap((text) -> {
    Result<JsonError, Row> read = try(() -> Json.decode(text))
    read.toOption()
  })
}

/// What follows the last mark, all when there is none. No byte of it is copied.
Bytes sinceLast(Bytes log, Bytes mark) {
  start = log.findLastIndex(mark).fold(0, (_, at) -> at + mark.length())
  log.slice(start, log.length())
}

Bytes log(Int size) {
  Bytes.fromString("{\"id\":\"a\",\"text\":\"x\"}\n{\"id\":\"b\",\"parent\":\"a\"}\n".repeat(size))
}

onlyAnswers[Test]() {
  Test.assertEqual([Row(id = "b", parent = Some("a"))], answers(log(1)))
  Test.assertEqual(
    Bytes.fromString("c"),
    sinceLast(Bytes.fromString("a|b|c"), Bytes.fromString("|"))
  )
  Test.assertEqual(3, answers(log(3)).length())
}
```

Of a file that is too large to read whole, `File.readPart` gives the beginning or the end.
