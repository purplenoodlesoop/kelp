# JSON and logging

## JSON

`Json.encode` and `Json.decode` work on any type by themselves. A record is an
object, `Some(x)` is `x`, `None` is `null` and a missing field, a variant
without fields is its name, one with fields is `{"Circle": {"radius": 1.0}}`.
`decode` needs the type to be known and fails with `Fail<JsonError>`;
`Json.errorMessage` says where. `String id as "user_id"` sets the JSON name of
a field. Options: `Json.encodeWith(value, JsonOptions(...Json.defaults, naming =
Json.snakeCase))`. A shape not known in advance decodes to the `Json` tree.
Opaque types need `ToJson` and `FromJson` instances.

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
