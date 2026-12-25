# JSON and logging

## JSON

`Json.encode` and `Json.decode` work on any type by themselves. A record is an
object, `Some(x)` is `x`, `None` is `null` and a missing field, a variant
without fields is its name, one with fields is `{"Circle": {"radius": 1.0}}`.
`decode` needs the type to be known and fails with `Fail<JsonError>`;
`Json.errorMessage` says where. Fields the type does not have are ignored. `String id as "user_id"` sets
the JSON name of a field, and `type Risk = Low as "low" | High as "high"` that of a variant.
A tuple has no JSON form: write a record, `Json.encode((id = id, total = total))`. Options: `Json.encodeWith(value, JsonOptions(...Json.defaults, naming =
Json.snakeCase))`. A shape not known in advance decodes to the `Json` tree.
To read two fields of a large text, decode to a type with those two: the rest is checked and
not built. Of `Bytes`, `String.fromBytes(line)` makes the text without a copy.
A variant whose field has no name holds it directly, `{"Running": 5}`. `Instant`,
`Date`, `Set` and `Map` have their forms already; a map is an object when its
keys are text or numbers, or a type with an instance of `Textual`. A type whose variants
all have no fields has that by itself: its text is the name, the one after `as` if there is one.

An opaque type needs an instance, so that reading keeps its rule. For one that is
written as a text, an instance of `Textual` is all: JSON, a column of `Lib.Sqlite`
and a command-line option take it from there.

```kelp
import Std.Json (JsonError)
import Std.String

opaque type Name(String text)

/// `None` for an empty text.
Option<Name> parse(String text) {
  if text.isEmpty() { None } else { Some(Name(text)) }
}

String format(Name name) {
  name.text
}

instance Textual<Name> {
  parse(text) { parse(text) },
  toText(name) { name.format() }
}

anEmptyNameIsRefused[Test]() {
  Result<JsonError, Array<Name>> read = try(() -> Json.decode("[\"Ann\", \"\"]"))
  Test.assertEqual("[1]: \"\" is not a valid Name", match read {
    Ok(_) -> "read",
    Err(error) -> error.errorMessage()
  })
}
```

Code that knows the type calls its own functions, `Ip.parse(text)`, `Int.parse(text)`,
`Time.parseDate(text)`: they say what they read. `Textual.parse` is for libraries and
for functions with `[Textual<a>]`. Any other form is written with the classes `ToJson`
and `FromJson`, in terms of `Json` values; both are in the import list.

## A record and a variant

```kelp
import Std.Json (JsonError, JsonOptions)

type Order(String id as "order_id", Int totalCents, Option<String> note)

type Status = Open as "open" | Paid(Int cents) as "paid"

Order read[Fail<JsonError>](String text) {
  Json.decode(text)
}

json[Test]() {
  order = Order(id = "a", totalCents = 5, note = None)
  text = Json.encode(order)
  Test.assertEqual("{\"order_id\":\"a\",\"totalCents\":5,\"note\":null}", text)
  Test.assertEqual(Ok(order), try(() -> read(text)))
  Test.assertEqual("[\"open\",{\"paid\":{\"cents\":2}}]", Json.encode([Open, Paid(cents = 2)]))
  snake = JsonOptions(...Json.defaults, naming = Json.snakeCase)
  Test.assertEqual(
    "{\"order_id\":\"a\",\"total_cents\":5,\"note\":null}",
    Json.encodeWith(order, snake)
  )
}
```

## Logging

`Log` is an effect: logic calls `Log.info(message, values)` (also `debug`,
`warning`, `error`), `main` handles it with `Log.run`, which writes JSON lines
to standard error, and a test keeps the entries.

```kelp
import Std.Log (Log, LogLevel)

pay[Log](String id) {
  Log.info("paid", [("order", id)])
}

main[Go]() {
  Log.run(LogInfo, () -> pay("1"))
}

logs[Test]() {
  (_, messages) = runState([], () -> match pay("1") {
    Log.write(level, message, values) -> State.update((all) -> all ++ [message])
  })
  Test.assertEqual(["paid"], messages)
}
```
