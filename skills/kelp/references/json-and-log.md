# JSON and logging

## JSON

`Json.encode` and `Json.decode` work on any type by themselves. A record is an
object, `Some(x)` is `x`, `None` is `null` and a missing field, a variant
without fields is its name, one with fields is `{"Circle": {"radius": 1.0}}`.
`decode` needs the type to be known and fails with `Fail<JsonError>`;
`Json.errorMessage` says where. Fields the type does not have are ignored. `String id as "user_id"` sets
the JSON name of a field, and `type Risk = Low as "low" | High as "high"` that of a variant.
A tuple has no JSON form: write a record with its names, `Json.encode((id = id, total = total))`;
`(id, total)` is a tuple. The fields of such a record come in the order of their names, however
they are written, since it has no declaration; those of a declared type come as declared. Options: `Json.encodeWith(value, JsonOptions(...Json.defaults, naming =
Json.snakeCase))`. With `nones = Json.LeftOut` a field that is `None` is not written, where it is `null` else; a `null` in
an array or a map stays. A shape not known in advance decodes to the `Json` tree.
To read two fields of a large text, decode to a type with those two: the rest is checked and
not built. Of `Bytes`, `String.fromBytes(line)` makes the text without a copy.
A field cannot be called `type`: `String kind as "type"`. Where `type` names the variant,
`{"type": "circle", "radius": 1.0}`, the option `variants = Json.VariantAsField(name = "type")` reads and
writes it. A variant whose field has no name holds it directly, `{"Running": 5}`. `Instant`,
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
  short = Json.encodeWith(order, JsonOptions(...Json.defaults, nones = Json.LeftOut))
  Test.assertEqual("{\"order_id\":\"a\",\"totalCents\":5}", short)
}
```

## A `Json` already in hand

A part of a message whose shape depends on another part is a `Json` field, and is read when that is
known: `FromJson.fromJson(json, Json.defaults)` is `decode` for a `Json`, and
`value.toJson(Json.defaults)` is `encode`. The import lists the classes, `FromJson` and `ToJson`.

A type refuses the whole message for one field that does not fit, also where the field is an
`Option`. That is right for your own files. Where others write the message and one odd field must not
lose the rest, read the fields one by one, with two helpers:

```kelp
import Std.Array
import Std.Json (FromJson, Json, JsonError, ToJson)
import Std.Map

type Call(String method, Json params)

type Tool(String id, Option<String> title, Option<Int> line)

/// A field that has to be there.
a given[FromJson<a>, Fail<JsonError>](Json json, String name) {
  field = match json {
    JsonObject(fields) -> fields.get(name),
    else -> None
  }
  FromJson.fromJson(field.orFail(JsonMismatch(path = name, message = "is missing")), Json.defaults)
}

/// One that may be there: `None` also when it is something else.
Option<a> maybe[FromJson<a>](Json json, String name) {
  try(() -> given(json, name)).toOption()
}

Tool tool[Fail<JsonError>](Json json) {
  Tool(id = given(json, "id"), title = maybe(json, "title"), line = maybe(json, "line"))
}

aWrongFieldLosesOnlyItself[Test]() {
  Result<JsonError, Tool> read = try(() -> {
    Call(method, params) = Json.decode(
      "{\"method\":\"tool\",\"params\":{\"id\":\"a\",\"title\":\"Read\",\"line\":\"x\"}}"
    )
    Test.assertEqual("tool", method)
    tool(params)
  })
  Test.assertEqual(Ok(Tool(id = "a", title = Some("Read"), line = None)), read)
  Test.assertEqual(JsonObject(Map.fromArray([("a", JsonInt(1))])), (a = 1).toJson(Json.defaults))
}
```

## What is stored, or sent to another version

The names of the fields and variants are then a format, and changing one, also with `as`, is a change
of the format: the old files no longer read.

- Give it a type of its own, `StoredOrder` beside `Order`, with one function each way. The types that
  the program works with can then change freely.
- A new field is an `Option`, or the function that reads gives its default: old values lack it.
- A field that got another name is read under both for as long as old values exist: keep the old one
  as an `Option`.
- A test reads recorded values of each version before, as they were written, and stays for ever.

```kelp
import Std.Json (JsonError)

type Order(String id, Int cents)

/// Version 1 had `total`, in whole units. Version 2 has `cents`.
type StoredOrder(String id, Option<Int> cents, Option<Int> total)

Order fromStored[Fail<JsonError>](StoredOrder stored) {
  cents = match (stored.cents, stored.total) {
    (None, Some(total)) -> Some(total * 100),
    (cents, _) -> cents
  }
  Order(id = stored.id, cents = cents.orFail(JsonMismatch(path = "cents", message = "is missing")))
}

Result<JsonError, Order> read(String text) {
  try(() -> fromStored(Json.decode(text)))
}

everyVersionIsRead[Test]() {
  Test.assertEqual(Ok(Order(id = "a", cents = 500)), read("{\"id\":\"a\",\"total\":5}"))
  Test.assertEqual(Ok(Order(id = "b", cents = 250)), read("{\"id\":\"b\",\"cents\":250}"))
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
