# Tasks, channels and waiting

A program that keeps state while events arrive has a shape of its own: read
`programs.md`.

Anything that starts or waits for tasks requires `Async`; `main[Go, Async]()`
and tests may have it. Tasks live in a scope: the scope waits for them, and when
one fails the others are cancelled. There are no locks and no data races.

- `Task.all(items, limit, work)`: the work on every item, `limit` at once,
  results in order. Reach for this first.
- `Task.scope` with `Task.start(() -> ...)`, or with `Task.spawn` and `task.await`
  for a result; `Task.race(first, second)`;
  `Task.timeout(Time.seconds(1), action)` gives `None` when time is up;
  `Task.sleep`; `Task.attempt` turns a crash into a `Result`.
- `State` is the only shared mutable cell, and each operation is atomic. Change
  it with `update` or `modify`; `get` then `update` with the old value loses
  work.
- A task uses the handlers in scope where it was spawned, so handler arms may
  run in several tasks at once.
- `Chan.make(capacity)`, `channel.send` (nothing happens when closed;
  `channel.offer` also waits, and tells whether it was sent), `channel.receive`
  (`None` when closed and empty), `channel.close`, `channel.forEach`; wait for
  several with `Chan.select([Chan.onReceive(...), Chan.onSend(...)])`.
- Cancelling reaches a task where it waits or runs code that requires `Async`. Pure
  work runs to its end, under `Task.timeout` and `Task.race` too. To make long work
  stop, let the function that loops require `Async`, as `countTo` below does.
- A task that is cancelled before its first step does nothing at all, so cleanup
  that must happen (`using`, `finally`) belongs around the scope, not inside the task.
- Do not wait by polling: receive from a channel. Do not put `channel.receive` under
  `Task.timeout` or `Task.race` either: a value received just as the time runs out
  is lost. `Chan.onTimeout(duration, () -> ...)` is a case of `Chan.select`.
- `Chan.make(0)` hands over directly: a send waits for a receiver, so sending and
  receiving in one task with it waits forever.

To wait for one value and no longer than a while:

```kelp
import Std.Chan (Chan)
import Std.Time (Duration)

/// The next value, `None` when none came within the patience or the channel is closed.
Option<a> receiveWithin[Async](Chan<a> channel, Duration patience) {
  Chan.select([channel.onReceive((value) -> value), Chan.onTimeout(patience, () -> None)])
}

aValueInTimeIsReceived[Test, Async]() {
  channel = Chan.make(1)
  Test.assertEqual(None, receiveWithin(channel, Time.milliseconds(1)))
  channel.send(5)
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

// A long computation that ends with its task: every round is a place to stop.
Int countTo[Async](Int end, Int n) {
  if n == end { n } else { countTo(end, n + 1) }
}

(Int, Int) both[Async]() {
  Task.scope(() -> {
    first = Task.spawn(() -> slowly(2))
    second = Task.spawn(() -> slowly(1))
    (first.await(), second.await())
  })
}

// One task produces, the caller consumes.
Int produced[Async]() {
  channel = Chan.make(0)
  Task.scope(() -> {
    Task.start(() -> {
      [1, 2, 3].forEach((n) -> channel.send(n))
      channel.close()
    })
    (_, total) = runState(0, () -> channel.forEach((n) -> State.update((sum) -> sum + n)))
    total
  })
}

tasks[Test, Async]() {
  Test.assertEqual([2, 4], doubled([1, 2]))
  Test.assertEqual((2, 1), both())
  Test.assertEqual(6, produced())
  Test.assertEqual(None, Task.timeout(Time.milliseconds(1), () -> slowly(1000)))
  Test.assertEqual(None, Task.timeout(Time.milliseconds(1), () -> countTo(-1, 0)))
  (_, hits) =
    runState(0, () -> Task.all(Array.range(0, 100), 10, (_) -> State.update((n) -> n + 1)))
  Test.assertEqual(100, hits)
}
```

## Waiting and trying again

What waits says `Clock.sleep(duration)`. Under `start.runClockFrom(action)` nobody
waits: each sleep moves the clock on and returns at once.

```kelp
import Std.Time (Clock, Duration)

/// Asks until there is an answer, after 1 s, 2 s, 4 s and so on.
a answer[Clock, r](Duration pause, Option<a> fn[r]() ask) {
  match ask() {
    Some(found) -> found,
    None -> {
      Clock.sleep(pause)
      answer(Time.milliseconds(pause.toMilliseconds() * 2), ask)
    }
  }
}

theThirdAnswerComesAfterThreeSeconds[Test]() {
  after = Time.fromUnix(0).runClockFrom(() -> {
    ask = () ->
      State.modify((Int asked) -> (if asked == 2 { Some("yes") } else { None }, asked + 1))
    _ = runState(0, () -> answer(Time.seconds(1), ask))
    Clock.now()
  })
  Test.assertEqual(Time.fromUnix(3), after)
}
```

Tasks share that clock, so each sleep moves it on for all of them, and a loop that sleeps
for ever must be raced against what the test waits for. `Task.sleep`, `Task.timeout` and
`Chan.onTimeout` go by the real time in a test too. A limit that is to be tested is
`Time.timeout(duration, action)`, which goes by the `Clock`:

```kelp
import Std.Time (Clock)

/// The answer, unless it takes ten seconds.
Option<a> soon[Clock, Async, r](a fn[Clock, r]() ask) {
  Time.timeout(Time.seconds(10), ask)
}

aSlowAnswerIsGivenUp[Test, Async]() {
  after = (Int seconds) -> Time.fromUnix(0).runClockFrom(() -> soon(() -> {
    Clock.sleep(Time.seconds(seconds))
    "yes"
  }))
  Test.assertEqual([Some("yes"), None], [after(9), after(10)])
}
```
