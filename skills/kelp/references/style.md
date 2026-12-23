# How to write it well

One answer for each question that comes up while writing, the most frequent first.
Every "after" is a piece of the library or of the examples, and the "before" is how such
code was written at first. Concise means fewer ideas to hold, never denser lines.

## While writing

### An Option: match only when both cases say something

When `None` means nothing special, there is a function that says so:

| `None` means | Write |
|---|---|
| nothing happens | `Foldable.forEach(option, action)` |
| `None` again | `Functor.map`, `Monad.flatMap` |
| a default | `getOr(option, fallback)` |
| a failure | `orFail(option, error)` |
| `False` | `Foldable.any(option, test)`, or `option != None` |

```text
match process.Process {
  Some(running) -> running.Signal(signal),
  None -> ()
}
```

```kelp from=lib/Lib/Command.kelp
  Foldable.forEach(process.Process, (running) -> running.Signal(signal))
```

Match all the same where that would put a lambda inside a lambda, and where the
function calls itself for `Some`: a call inside a lambda is no tail call. Several
Options at once are one match on a tuple, `match (first, second) { (Some(a), Some(b))
-> ..., else -> None }`, not a match inside a match.

### A failure: `mapError` around one call, arms in `main`

`try` is for code that looks at both outcomes. To turn one error into the next
layer's, use `mapError`; in `main`, an arm for each error. An effect's operation gives a
`Result`: `orRaise(result)` makes it a failure again, `toOption(result)` forgets why. An
error type has an `errorMessage`, one line for people. A type that is only a text,
`StoreError(String message)`, says nothing a caller can act on.

```text
match try(action) {
  Ok(value) -> value,
  Err(error) -> fail(SocketFailed(message = Go.errorMessage(error)))
}
```

```kelp from=lib/Lib/LocalSocket.kelp
  mapError((error) -> SocketFailed(message = Go.errorMessage(error)), action)
```

Check first and go on flat: `if !isOpen(task) { fail(AlreadyDone(id)) }` is a step, and
the rest needs no `else`.

### Take a value apart where it arrives

```text
Array.filter(fields, (field) -> {
  (other, _) = field
  other == number
})
```

```kelp from=lib/Lib/Protobuf.kelp
  Array.filter(fields, ((other, _)) -> other == number)
```

A parameter that is not used is `_`. A lambda that only passes its argument on is the
function itself: `Functor.map(change(x), Some)`, not `(y) -> Some(y)`.

### Text is written as it will read

```text
"ok: " ++ user.id ++ " is " ++ user.name
```

```kelp from=examples/users/Main.kelp
    Ok(user) -> "ok: ${user.id} is ${user.name}",
```

A text too long for its line ends in `++` and goes on in the next line. One of several
lines, such as SQL or help, is a `"""` text.

### A condition is a value

```text
match task.completed {
  Some(_) -> False,
  None -> True
}
```

```kelp from=examples/todo/Todo.kelp
  task.completed == None
```

A `Bool` is named as a claim, `isOpen`, `hasMoved`, and a condition with three parts
gets a name before the `if`.

### Name the steps, or let one value flow

A result that is used twice, or needs a word to be understood, gets a name. A value that
goes through several functions, each of them one step, is a pipe:

```text
day = match task.due {
  Some(due) -> Time.formatDate(due),
  None -> "          "
}
```

```kelp from=examples/todo/App.kelp
  day = task.due |> Functor.map(Time.formatDate) |> getOr(String.repeat(" ", 10))
```

A call in a call in a call is neither: name the inner one.

### Clean up with `finally`, release with `using`

`using` is for something acquired. Without one it is `finally`, and to wait for ever is
`Task.forever()`.

```text
using(() -> (), (_) -> Chan.close(parts), (_) -> upload((part) -> Chan.offer(parts, part)))
```

```kelp from=lib/Lib/Http.kelp
      finally(() -> Chan.close(parts), () -> upload((part) -> Chan.offer(parts, part)))
```

### `_ =` says that ignoring this is on purpose

`_ = try(() -> stream.Close())` is news: the error does not matter here. It is for effects
only: `Map.insert(ages, name, 41)` gives a new map and changes none, so dropping it does
nothing. If nearly every caller of a function writes `_ =`, it should return nothing, as
`Chan.send` and `Task.start` do; `Chan.offer` and `Task.spawn` are for a caller that uses
the answer.

### A change of state has one place

A field that several functions change gets one small function that changes it, so that
each of them says what is new and not how a record is rebuilt:

```kelp from=examples/uptime/Monitor.kelp
Monitor put(Monitor monitor, Watched watched) {
  Monitor(...monitor, watched = Map.insert(monitor.watched, watched.report.site.id, watched))
}
```

### A long match is a table

One line for each arm. An arm with work of its own calls a function named for that
work. Arms that do the same are one arm with `|`.

### The same requirements three times get a name

`type Deciding = [State<Edge>, Secrets, Random, Log]`, then `[Deciding]`.

## The shape of a module

1. **A module is one idea**, and its first lines say it in the words of the domain. Then
   come its types, what can be done with them, and its private `_helpers`. A type with
   rules of its own has its own module. A long module has plain comments between its
   parts, `// The server`; a module that needs many of them is several.
2. **Meaning has a type.** A name, a number of something, a key or an amount is never a
   bare `String` or `Int`. A value that breaks a rule cannot be made: `opaque type` with a `parse` that may
   refuse, and variants instead of flags. Two flags that are never both set are one type.
3. **Names follow the library.** What reads text and may refuse is `parse`, what writes it
   `format`; a plain conversion says what it gives, `tokenOf(code)`. The module's name is
   part of the name: `Cart.add`, not `Cart.addToCart`. The subject is the first parameter,
   so that `cart |> Cart.add(5)` reads well.
4. **A secret has no `Show`**, so printing it does not compile.
5. **A failure says what the caller can act on**, and no more. When there is only one thing
   to say, return an `Option`; never a sentinel like `-1`.
6. **A rule is a pure function** from the old state to the new, `(result, next)`, the shape
   `State.modify` takes. Time and randomness come in as arguments.
7. **An effect is small and named for the domain** (`Orders`, `Mailer`), with one handler
   for the real thing and one in tests. The handler is the only place that touches the
   world. Do not add `Go` to logic to silence an error.
8. **Nothing is written twice**: not in two modules, not in a field that another field
   already holds, not in an event that repeats what it answers. Values that belong together
   are a record. No layer that only passes on, and no option nobody uses.
9. **Tests are the rules, one each**, named as sentences, `aCodeAdmitsOneDevice`, through
   the public functions. A property (`Test.forAll`) where a rule covers many values. A test
   waits for the event and never for a time.
