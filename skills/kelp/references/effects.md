# Effects and handlers

An effect is a set of operations a function needs from its caller. It is the
way to talk to a database, a clock or a service: the logic stays pure and
testable, and only the handler touches the world.

```kelp
type User(String id, String name)

effect Users {
  Option<User> find(String id),
  save(User user)
}

type Missing(String id)

// Everything needed is in the brackets: effects and class constraints.
User rename[Users, Fail<Missing>](String id, String name) {
  user = Users.find(id).orFail(Missing(id))
  renamed = User(...user, name)
  Users.save(renamed)
  renamed
}

// A handler is a `match` with an arm per operation, `Effect.operation(args)`.
// An arm's value is what the operation returns to its caller. `abort` leaves
// the whole match instead. `else name` receives the normal result.
Result<Missing, User> renameIn(User only, String id, String name) {
  match rename(id, name) {
    Users.find(wanted) -> if wanted == only.id { Some(only) } else { None },
    Users.save(_) -> (),
    Fail.raise(error) -> abort Err(error),
    else renamed -> Ok(renamed)
  }
}

// A handler that keeps state uses `State`, run by `runState`.
(a, Array<User>) inMemory[r](Array<User> users, a fn[Users, r]() action) {
  runState(users, () -> match action() {
    Users.find(id) -> State.get().find((user) -> user.id == id),
    Users.save(user) -> State.update((all) ->
      all.fold([user], (kept, other) -> if other.id == user.id { kept } else { kept ++ [other] })
    )
  })
}

renaming[Test]() {
  ann = User(id = "1", name = "Ann")
  Test.assertEqual(Ok(User(...ann, name = "Anna")), ann.renameIn("1", "Anna"))
  Test.assertEqual(Err(Missing(id = "2")), ann.renameIn("2", "Bo"))
  (result, users) = inMemory([ann], () -> try(() -> rename("1", "Anna")))
  Test.assertEqual(Ok(User(...ann, name = "Anna")), result)
  Test.assertEqual([User(...ann, name = "Anna")], users)
}
```

- `r` in brackets is a row variable: "whatever else the action needs". A
  function that runs an action names it in both places, as `inMemory` does.
- An effect operation is always written with its effect: `Users.find(id)`. One that
  can fail returns a `Result`: an operation has no brackets of its own.
- A `match` that handles an effect needs an arm for each of its operations.
- `abort` is only valid in an operation arm, never inside a lambda.
- An arm runs outside the `match` it is in: when it fails itself, the `Fail.raise`
  arm beside it does not see that. Give the arm a function that handles its own
  failures.
- `State.get()`, `State.update(change)`, `State.modify((s) -> (result, new))`
  are all there is. There is no `State.set`.
- Built in: `Go` (impure calls into Go) and `Async` (tasks), which have no
  handler; `Fail<e>`, `State<s>`, `Test`, `Bench`. From the library: `Clock` (`Time.runClock`,
  `Time.runClockFrom` in a test), `Random`
  (`Random.run`, `Random.runSeeded`).
- List only what the function needs: an effect that nothing in it needs is an error. Only `Async`
  may stand alone, for a long computation that is to end with its task.
- `type Storage = [Users, Fail<Missing>]` names a set of effects for brackets. `Go` does not belong
  in one: it is listed beside it, `[Storage, Go]`, by the few functions that need it.
  A type can take such a set as an argument: `Route<[Users, Go]>`, `Route<[]>`.

## `with`: the rest of the block is the action

Handlers and scopes nest: each is given the rest of the work. A step `with f(x)` gives `f`
the rest of the block as its last argument, `with name = f(x)` binds what it gives.

```kelp
import Std.Log (Log, LogLevel)
import Std.Time (Clock)

a prepared[Go, Async, r](a fn[Log, Clock, r](String) action) {
  with Log.run(LogInfo)
  with Time.runClock()
  with path = using(() -> "notes.md", (path) -> Log.info("done", [("path", path)]))
  action(path)
}

namesWhatItIsGiven[Test, Go, Async]() {
  with path = prepared()
  Test.assertEqual("notes.md", path)
}
```

- Use it for what lasts to the end of the block: handlers, `using`, `Task.scope`, the world
  that a test runs in. A test then begins with `with` and has no indentation for it.
- Keep the lambda where the action ends before the block does, where it is run for each item or
  repeatedly (`xs.forEach`), where it is short, and where it has two parameters.
- After `with` stands a call, with its parentheses, and something has to follow. In a lambda or
  an arm it needs braces: `(request) -> {`, then the `with`.
- The block's value is what the function returns. `abort` cannot follow it.

## A handler that needs what its action needs

A handler with an effect in its own brackets, around an action that uses the same effect, names
it on both sides: in its brackets and in those of the parameter. Otherwise there are two of
them, the message speaks of "a second one", and each wants a handler.

```kelp
effect Log {
  write(String line)
}

effect Store {
  String read(String path)
}

// Without the Log in fn[Store, Log, r], an action that writes would bring its own.
a run[Log, r](a fn[Store, Log, r]() action) {
  match action() {
    Store.read(path) -> {
      Log.write("reads ${path}")
      "text"
    }
  }
}

String opened[Log]() {
  run(() -> {
    Log.write("opens")
    Store.read("a")
  })
}
```

`Go` and `Async` are there once however often they are named. A function in a field is
the same, `fn[Log, r](a fn[Store, Log, r]()) handle`, and the type it is in then leaves
`Log` out of `r`: `Handler<[]>`.
