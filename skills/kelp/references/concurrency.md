# Tasks and channels

Anything that starts or waits for tasks requires `Async`; `main[Go, Async]()`
and tests may have it. Tasks live in a scope: the scope waits for them, and when
one fails the others are cancelled. There are no locks and no data races.

- `Task.all(items, limit, work)`: the work on every item, `limit` at once,
  results in order. Reach for this first.
- `Task.scope` with `Task.spawn` and `Task.await`; `Task.race(first, second)`;
  `Task.timeout(Time.seconds(1), action)` gives `None` when time is up;
  `Task.sleep`; `Task.attempt` turns a crash into a `Result`.
- `State` is the only shared mutable cell, and each operation is atomic. Change
  it with `update` or `modify`; `get` then `update` with the old value loses
  work.
- A task uses the handlers in scope where it was spawned, so handler arms may
  run in several tasks at once.
- `Chan.make(capacity)`, `Chan.send` (`False` when closed), `Chan.receive`
  (`None` when closed and empty), `Chan.close`, `Chan.forEach`; wait for
  several with `Chan.select([Chan.onReceive(...), Chan.onSend(...)])`, and for a
  message or a moment with `Chan.onTimeout(duration, () -> ...)` among them.
  Never put `Task.timeout` around `Chan.receive`: it can lose a message.
- Do not wait by polling: receive from a channel.

```kelp
import Std.Array
import Std.Chan
import Std.Task
import Std.Time

// Four at a time, in order.
Array<Int> doubled[Async](Array<Int> numbers) {
  Task.all(numbers, 4, (n) -> n * 2)
}

Int slowly[Async](Int n) {
  Task.sleep(Time.milliseconds(n))
  n
}

(Int, Int) both[Async]() {
  Task.scope(() -> {
    first = Task.spawn(() -> slowly(2))
    second = Task.spawn(() -> slowly(1))
    (Task.await(first), Task.await(second))
  })
}

// One task produces, the caller consumes.
Int produced[Async]() {
  channel = Chan.make(0)
  Task.scope(() -> {
    _ = Task.spawn(() -> {
      Foldable.forEach([1, 2, 3], (n) -> {
        _ = Chan.send(channel, n)
        ()
      })
      Chan.close(channel)
    })
    (_, total) = runState(0, () -> Chan.forEach(channel, (n) -> State.update((sum) -> sum + n)))
    total
  })
}

tasks[Test, Async]() {
  Test.assertEqual([2, 4], doubled([1, 2]))
  Test.assertEqual((2, 1), both())
  Test.assertEqual(6, produced())
  Test.assertEqual(None, Task.timeout(Time.milliseconds(1), () -> slowly(1000)))
  (_, hits) =
    runState(0, () -> Task.all(Array.range(0, 100), 10, (_) -> State.update((n) -> n + 1)))
  Test.assertEqual(100, hits)
}
```
