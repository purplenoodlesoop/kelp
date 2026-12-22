# JSON and logging

## JSON

`Json.encode` and `Json.decode` work on any type by themselves. A record is an
object, `Some(x)` is `x`, `None` is `null` and a missing field, a variant
without fields is its name, one with fields is `{"Circle": {"radius": 1.0}}`.
`decode` needs the type to be known and fails with `Fail<JsonError>`;
`Json.errorMessage` says where. Fields the type does not have are ignored. `String id as "user_id"` sets the JSON name of
a field. Options: `Json.encodeWith(value, JsonOptions(...Json.defaults, naming =
Json.snakeCase))`. A shape not known in advance decodes to the `Json` tree.
A variant whose field has no name holds it directly, `{"Running": 5}`. `Instant`,
`Date`, `Set` and `Map` have their forms already; a map is an object when its
keys are text or numbers, or a type of yours with a `JsonKey` instance.

An opaque type needs instances, so that reading keeps its rule. The classes are in
the import list:

```kelp
import Std.Json (FromJson, Json, JsonError, ToJson)
import Std.String

opaque type Name(String text)

Option<Name> parse(String text) {
  if String.isEmpty(text) { None } else { Some(Name(text)) }
}

instance ToJson<Name> {
  toJson(name, options) { JsonString(name.text) }
}

instance FromJson<Name> {
  fromJson(value, options) {
    // The path is filled in by what surrounds the value.
    refusal = JsonMismatch(path = "", message = "expected a name")
    match value {
      JsonString(text) -> orFail(parse(text), refusal),
      else -> fail(refusal)
    }
  }
}

anEmptyNameIsRefused[Test]() {
  Result<JsonError, Array<Name>> read = try(() -> Json.decode("[\"Ann\", \"\"]"))
  Test.assertEqual("[1]: expected a name", match read {
    Ok(_) -> "read",
    Err(error) -> Json.errorMessage(error)
  })
}
```

## A record and a variant

```kelp
import Std.Json (JsonError, JsonOptions)

type Order(String id as "order_id", Int totalCents, Option<String> note)

type Status = Open | Paid(Int cents)

Result<JsonError, Order> read(String text) {
  try(() -> {
    Order order = Json.decode(text)
    order
  })
}

json[Test]() {
  order = Order(id = "a", totalCents = 5, note = None)
  text = Json.encode(order)
  Test.assertEqual("{\"order_id\":\"a\",\"totalCents\":5,\"note\":null}", text)
  Test.assertEqual(Ok(order), read(text))
  Test.assertEqual("[\"Open\",{\"Paid\":{\"cents\":2}}]", Json.encode([Open, Paid(cents = 2)]))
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
