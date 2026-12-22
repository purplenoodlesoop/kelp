# Tasks and channels

A program that keeps state while events arrive has a shape of its own: read
`programs.md`.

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
  several with `Chan.select([Chan.onReceive(...), Chan.onSend(...)])`.
- Do not wait by polling: receive from a channel. Do not put `Chan.receive` under
  `Task.timeout` or `Task.race` either: a value received just as the time runs out
  is lost. Let a task send what time brings into the channel (`programs.md`).
- `Chan.make(0)` hands over directly: a send waits for a receiver, so sending and
  receiving in one task with it waits forever.

To wait for one value and no longer than a while, let the time come through a
channel too:

```kelp
import Std.Chan (Chan)
import Std.Task
import Std.Time (Duration)

/// The next value, `None` when none came within the patience or the channel is closed.
Option<a> receiveWithin[Async](Chan<a> channel, Duration patience) {
  timeUp = Chan.make(1)
  Task.race(
    () ->
      Chan.select([Chan.onReceive(channel, (value) -> value), Chan.onReceive(timeUp, (_) -> None)]),
    () -> {
      Task.sleep(patience)
      _ = Chan.send(timeUp, ())
      // Waits until it is cancelled: the other side gives the answer.
      Chan.select([])
    }
  )
}

aValueInTimeIsReceived[Test, Async]() {
  channel = Chan.make(1)
  Test.assertEqual(None, receiveWithin(channel, Time.milliseconds(1)))
  _ = Chan.send(channel, 5)
  Test.assertEqual(Some(5), receiveWithin(channel, Time.seconds(10)))
}
```

The rest at work:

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
