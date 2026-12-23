# Failures

Expected failures are `Fail<YourError>`. A missing value is `Option`. A crash
(`unreachable("why")`, division by zero) is only for bugs.

```kelp
import Std.Int

type Invalid = NotANumber(String text) | Negative(Int value)

Int amount[Fail<Invalid>](String text) {
  // `orFail` turns an Option into a failure.
  number = orFail(Int.parse(text), NotANumber(text))
  if number < 0 { fail(Negative(value = number)) } else { number }
}

type Refused(String reason)

// `mapError` turns one layer's errors into the next layer's, with a pure function.
Int order[Fail<Refused>](String text) {
  mapError(
    (error) -> match error {
      NotANumber(text = bad) -> Refused(reason = "${bad} is not a number"),
      Negative(value) -> Refused(reason = "${value} is below zero")
    },
    () -> amount(text)
  )
}

failing[Test]() {
  // `try` turns failure into a Result: `Ok` or `Err`. Of two failures it takes the one that the
  // type of the result says, `Result<Invalid, Int> read = try(...)`; the other goes on.
  Test.assertEqual(Ok(5), try(() -> amount("5")))
  Test.assertEqual(Err(Negative(value = -1)), try(() -> amount("-1")))
  Test.assertEqual(Err(Refused(reason = "x is not a number")), try(() -> order("x")))
  Test.assertEqual(0, getOr(Int.parse("x"), 0))
}
```

Errors pass through layers as they are: a function names those of the layers below
in its brackets, and `main`, or whoever can act on them, has an arm for each. The
function that an arm gives its error to tells the arms apart:

```kelp
import Std.File (FileError)
import Std.Json (JsonError)
import Std.Process

type Order(String id, Int cents)

Order load[Go, Fail<FileError>, Fail<JsonError>](String path) {
  Json.decode(File.read(path))
}

main[Go]() {
  match load("order.json") {
    Fail.raise(error) -> abort Process.printError(File.errorMessage(error)),
    Fail.raise(error) -> abort Process.printError(Json.errorMessage(error)),
    else order -> Process.print("${order.id}: ${order.cents}")
  }
}
```

`mapError` goes around one call, never around another `mapError`.

To release something whatever happens, also on failure:
`with handle = using(() -> open(), (handle) -> close(handle))`, and
without a resource `finally(() -> cleanup(), () -> work())`.

## Two failures where one is meant

`try` takes one failure out. When its function fails in two ways and nothing says which is
meant (E0409), state the type of the result; the other failure goes on:

```kelp
import Std.Int

Int parsed[Fail<String>, Fail<Int>](String text) {
  if text == "" { fail(0) }
  orFail(Int.parse(text), "not a number")
}

Bool isGood[Fail<Int>](String text) {
  Result<String, Int> result = try(() -> parsed(text))
  match result {
    Ok(_) -> True,
    Err(_) -> False
  }
}
```
